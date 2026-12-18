package torrent

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"changeme/internal/proc"
)

// daemon is one aria2 running in the background, listening only on this
// computer and only to callers that know its random secret.
type daemon struct {
	cmd    *exec.Cmd
	url    string
	secret string
	client *http.Client
	done   chan struct{}
}

// startDaemon starts aria2c. dataDir keeps its DHT table (the list of other
// computers it knows), so finding peers is quick next time.
func startDaemon(exe, dataDir string) (*daemon, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	secret := hex.EncodeToString(b)
	dht := filepath.Join(dataDir, "dht.dat")
	args := []string{
		"--enable-rpc", "--rpc-listen-all=false", "--rpc-listen-port=" + strconv.Itoa(port),
		"--rpc-secret=" + secret,
		"--stop-with-process=" + strconv.Itoa(os.Getpid()), // never outlives Helix Tools
		"--max-concurrent-downloads=50",
		"--enable-dht=true", "--dht-file-path=" + dht, "--enable-peer-exchange=true", "--bt-enable-lpd=true",
		"--seed-time=0",               // stop sharing as soon as the download is complete
		"--bt-save-metadata=false",    //
		"--bt-remove-unselected-file", // files the user did not choose are not kept
		"--file-allocation=none",
		"--auto-save-interval=5",
		"--console-log-level=error", "--summary-interval=0", "--quiet=true",
	}
	cmd := exec.Command(exe, args...)
	proc.Prepare(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not start aria2: %w", err)
	}
	d := &daemon{
		cmd: cmd, url: fmt.Sprintf("http://127.0.0.1:%d/jsonrpc", port), secret: secret,
		client: &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{Proxy: nil}},
		done:   make(chan struct{}),
	}
	go func() { _ = cmd.Wait(); close(d.done) }()

	// Wait until it answers.
	deadline := time.Now().Add(10 * time.Second)
	for {
		var v map[string]any
		if err := d.call(context.Background(), "aria2.getVersion", &v); err == nil {
			return d, nil
		}
		select {
		case <-d.done:
			return nil, fmt.Errorf("aria2 stopped at once: %s", bytes.TrimSpace(stderr.Bytes()))
		case <-time.After(100 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			d.stop()
			return nil, errors.New("aria2 did not start in time")
		}
	}
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func (d *daemon) alive() bool {
	select {
	case <-d.done:
		return false
	default:
		return true
	}
}

func (d *daemon) stop() {
	if d == nil || !d.alive() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = d.call(ctx, "aria2.shutdown", nil) // saves its state cleanly
	select {
	case <-d.done:
	case <-time.After(3 * time.Second):
		_ = proc.Kill(d.cmd)
	}
}

// rpcError is an error aria2 itself reported.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return "aria2: " + e.Message }

var callID struct {
	sync.Mutex
	n int
}

// call runs one aria2 JSON-RPC method. The secret goes first, as aria2 wants.
func (d *daemon) call(ctx context.Context, method string, out any, params ...any) error {
	callID.Lock()
	callID.n++
	id := callID.n
	callID.Unlock()
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": method,
		"params": append([]any{"token:" + d.secret}, params...),
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	var r struct {
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("aria2 answered something unexpected: %w", err)
	}
	if r.Error != nil {
		return r.Error
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(r.Result, out)
}

// status is the part of aria2.tellStatus Helix Tools uses. aria2 sends
// numbers as strings.
type status struct {
	GID             string   `json:"gid"`
	Status          string   `json:"status"` // active, waiting, paused, error, complete, removed
	TotalLength     numStr   `json:"totalLength"`
	CompletedLength numStr   `json:"completedLength"`
	DownloadSpeed   numStr   `json:"downloadSpeed"`
	Connections     numStr   `json:"connections"`
	NumSeeders      numStr   `json:"numSeeders"`
	ErrorCode       string   `json:"errorCode"`
	ErrorMessage    string   `json:"errorMessage"`
	FollowedBy      []string `json:"followedBy"`
	InfoHash        string   `json:"infoHash"`
	Dir             string   `json:"dir"`
}

type numStr int64

func (n *numStr) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		var i int64
		if err2 := json.Unmarshal(b, &i); err2 != nil {
			return err
		}
		*n = numStr(i)
		return nil
	}
	v, _ := strconv.ParseInt(s, 10, 64)
	*n = numStr(v)
	return nil
}

var statusKeys = []string{"gid", "status", "totalLength", "completedLength", "downloadSpeed", "connections", "numSeeders", "errorCode", "errorMessage", "followedBy", "infoHash", "dir"}

func (d *daemon) tellStatus(ctx context.Context, gid string) (*status, error) {
	var s status
	if err := d.call(ctx, "aria2.tellStatus", &s, gid, statusKeys); err != nil {
		return nil, err
	}
	return &s, nil
}

// forget stops a download (keeping its files and its .aria2 progress file, so
// it can continue later) and clears it from aria2's memory.
func (d *daemon) forget(gid string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = d.call(ctx, "aria2.forceRemove", nil, gid)
	for i := 0; i < 20; i++ { // removal finishes in the background
		s, err := d.tellStatus(ctx, gid)
		if err != nil || s.Status == "removed" || s.Status == "complete" || s.Status == "error" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = d.call(ctx, "aria2.removeDownloadResult", nil, gid)
}
