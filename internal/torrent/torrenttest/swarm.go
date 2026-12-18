// Package torrenttest builds a tiny private BitTorrent swarm for tests: a
// tracker, .torrent files and an aria2 that shares them.
package torrenttest

import (
	"bytes"
	"crypto/sha1"
	"fmt"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// ------------------------------------------------------ making torrents

func Benc(v any) []byte {
	var b bytes.Buffer
	var w func(any)
	w = func(v any) {
		switch x := v.(type) {
		case int:
			fmt.Fprintf(&b, "i%de", x)
		case int64:
			fmt.Fprintf(&b, "i%de", x)
		case string:
			fmt.Fprintf(&b, "%d:%s", len(x), x)
		case []byte:
			fmt.Fprintf(&b, "%d:", len(x))
			b.Write(x)
		case []any:
			b.WriteByte('l')
			for _, e := range x {
				w(e)
			}
			b.WriteByte('e')
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			b.WriteByte('d')
			for _, k := range keys {
				w(k)
				w(x[k])
			}
			b.WriteByte('e')
		default:
			panic(fmt.Sprintf("benc %T", v))
		}
	}
	w(v)
	return b.Bytes()
}

type File struct {
	Path string
	Data []byte
}

// makeTorrent builds a .torrent for files (one file: a single-file torrent).
func MakeTorrent(name, tracker string, files []File) []byte {
	const piece = 16 << 10
	var all []byte
	for _, f := range files {
		all = append(all, f.Data...)
	}
	var pieces []byte
	for i := 0; i < len(all); i += piece {
		s := sha1.Sum(all[i:min(i+piece, len(all))])
		pieces = append(pieces, s[:]...)
	}
	info := map[string]any{"name": name, "piece length": piece, "pieces": pieces}
	if len(files) == 1 {
		info["length"] = len(files[0].Data)
	} else {
		var list []any
		for _, f := range files {
			var p []any
			for _, s := range strings.Split(f.Path, "/") {
				p = append(p, s)
			}
			list = append(list, map[string]any{"length": len(f.Data), "path": p})
		}
		info["files"] = list
	}
	return Benc(map[string]any{"announce": tracker, "info": info, "created by": "helix test"})
}

func RandomData(n int, seed int64) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}

// ------------------------------------------------------ a real swarm

// tracker is a tiny BitTorrent tracker: it tells each computer about the others.
type tracker struct {
	mu    sync.Mutex
	peers map[string]map[string]bool // info hash → "ip:port"
}

// ServeHTTP answers announces.
func (tr *tracker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	hash := q.Get("info_hash")
	port, _ := strconv.Atoi(q.Get("port"))
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	tr.mu.Lock()
	if tr.peers == nil {
		tr.peers = map[string]map[string]bool{}
	}
	if tr.peers[hash] == nil {
		tr.peers[hash] = map[string]bool{}
	}
	me := net.JoinHostPort(host, strconv.Itoa(port))
	if q.Get("event") == "stopped" {
		delete(tr.peers[hash], me)
	} else {
		tr.peers[hash][me] = true
	}
	var compact []byte
	for p := range tr.peers[hash] {
		if p == me {
			continue
		}
		h, ps, _ := net.SplitHostPort(p)
		pn, _ := strconv.Atoi(ps)
		compact = append(compact, net.ParseIP(h).To4()...)
		compact = append(compact, byte(pn>>8), byte(pn))
	}
	tr.mu.Unlock()
	w.Write(Benc(map[string]any{"interval": 2, "min interval": 1, "peers": compact}))
}

func Aria2(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("aria2c")
	if err != nil {
		t.Skip("aria2c is needed for this test")
	}
	return p
}

// seed starts an aria2 that shares files (already in dir) forever.
func Seed(t *testing.T, exe, dir string, torrentFile []byte, uploadLimit string) {
	t.Helper()
	tf := filepath.Join(t.TempDir(), "seed.torrent")
	if err := os.WriteFile(tf, torrentFile, 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"--dir=" + dir, "--seed-ratio=0.0", "--check-integrity=true", "--enable-dht=false", "--bt-enable-lpd=false",
		"--enable-peer-exchange=false", "--listen-port=" + strconv.Itoa(40000+rand.Intn(9000)), "--quiet=true", "--summary-interval=0",
		"--bt-tracker-interval=1", "--stop-with-process=" + strconv.Itoa(os.Getpid())}
	if uploadLimit != "" {
		args = append(args, "--max-upload-limit="+uploadLimit)
	}
	cmd := exec.Command(exe, append(args, tf)...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
}

func Swarm(t *testing.T) (exe string, trackerURL string) {
	exe = Aria2(t)
	srv := httptest.NewServer(&tracker{})
	t.Cleanup(srv.Close)
	return exe, srv.URL + "/announce"
}
