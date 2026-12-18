package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"errors"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testData(n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(1)).Read(b)
	return b
}

// rangeServer supports Range requests. If flaky is set, every 3rd request
// fails with 503 so we can watch the retry logic recover.
func rangeServer(data []byte, flaky bool, slow bool) (*httptest.Server, *atomic.Int64) {
	var reqs atomic.Int64
	reqs.Store(0)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := reqs.Add(1)
		if flaky && n%3 == 0 {
			http.Error(w, "boom", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Disposition", `attachment; filename="my: file & more.bin"`)
		var rs readSeeker = bytes.NewReader(data)
		if slow {
			rs = slowSeeker{bytes.NewReader(data)}
		}
		http.ServeContent(w, r, "x.bin", time.Unix(0, 0), rs)
	})), &reqs
}

type readSeeker interface {
	Read([]byte) (int, error)
	Seek(int64, int) (int64, error)
}

type slowSeeker struct{ *bytes.Reader }

func (s slowSeeker) Read(p []byte) (int, error) {
	time.Sleep(20 * time.Millisecond)
	return s.Reader.Read(p)
}

// noRangeServer ignores Range completely, like a simple old server.
func noRangeServer(data []byte) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Write(data)
	}))
}

func sameFile(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(got) != sha256.Sum256(want) {
		t.Fatalf("downloaded file differs (got %d bytes, want %d)", len(got), len(want))
	}
}

func TestSegmentedDownload(t *testing.T) {
	data := testData(20 << 20) // 20 MiB
	srv, _ := rangeServer(data, false, false)
	defer srv.Close()

	ctx := context.Background()
	info, err := Probe(ctx, srv.URL, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !info.Ranges || info.Size != int64(len(data)) {
		t.Fatalf("probe wrong: ranges=%v size=%d", info.Ranges, info.Size)
	}
	if info.FileName != "my_ file & more.bin" {
		t.Fatalf("unexpected file name %q", info.FileName)
	}

	var last Progress
	dest := filepath.Join(t.TempDir(), info.FileName)
	err = Download(ctx, info, dest, Options{Connections: 8, OnProgress: func(p Progress) { last = p }})
	if err != nil {
		t.Fatal(err)
	}
	sameFile(t, dest, data)
	if last.Downloaded != int64(len(data)) || last.Total != int64(len(data)) {
		t.Fatalf("final progress wrong: %+v", last)
	}
	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Fatal(".part file should be gone")
	}
}

func TestNoRangeFallsBackToSingleStream(t *testing.T) {
	data := testData(5 << 20)
	srv := noRangeServer(data)
	defer srv.Close()

	info, err := Probe(context.Background(), srv.URL, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if info.Ranges {
		t.Fatal("server has no range support but probe says it does")
	}
	dest := filepath.Join(t.TempDir(), "f.bin")
	if err := Download(context.Background(), info, dest, Options{}); err != nil {
		t.Fatal(err)
	}
	sameFile(t, dest, data)
}

func TestRetriesRecoverFromServerErrors(t *testing.T) {
	data := testData(10 << 20)
	srv, _ := rangeServer(data, true, false)
	defer srv.Close()

	opts := Options{Connections: 4, Retries: 8}
	info, err := Probe(context.Background(), srv.URL, opts)
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "f.bin")
	if err := Download(context.Background(), info, dest, opts); err != nil {
		t.Fatal(err)
	}
	sameFile(t, dest, data)
}

func TestCancel(t *testing.T) {
	data := testData(20 << 20)
	srv, _ := rangeServer(data, false, true)
	defer srv.Close()

	info, err := Probe(context.Background(), srv.URL, Options{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	dest := filepath.Join(t.TempDir(), "f.bin")
	err = Download(ctx, info, dest, Options{})
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		t.Fatalf("expected a cancel error, got %v", err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("final file must not exist after a cancelled download")
	}
}

func TestPermanentErrorIsNotRetried(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	_, err := Probe(context.Background(), srv.URL, Options{})
	if err == nil {
		t.Fatal("expected an error for 404")
	}
	if hits.Load() != 1 {
		t.Fatalf("404 should not be retried, got %d requests", hits.Load())
	}
}

func TestSafeFileName(t *testing.T) {
	cases := map[string]string{
		`a<b>c:d.mp3`:         "a_b_c_d.mp3",
		`../../etc/passwd`:    "passwd",
		`C:\Windows\evil.exe`: "evil.exe",
		`  ...  `:             "download",
		`DEEP & WORSHIP.m4a`:  "DEEP & WORSHIP.m4a",
	}
	for in, want := range cases {
		if got := SafeFileName(in); got != want {
			t.Errorf("SafeFileName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestResumeSkipsFinishedChunks(t *testing.T) {
	data := testData(20 << 20)
	srv, reqs := rangeServer(data, false, true)
	defer srv.Close()

	info, err := Probe(context.Background(), srv.URL, Options{})
	if err != nil {
		t.Fatal(err)
	}
	rs := NewResume()
	dest := filepath.Join(t.TempDir(), "f.bin")

	// First attempt: interrupted part-way through.
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	if err := Download(ctx, info, dest, Options{Resume: rs}); err == nil {
		t.Fatal("expected the first attempt to be interrupted")
	}
	done, total := rs.Chunks()
	if done == 0 || done == total {
		t.Fatalf("expected partial progress, got %d/%d chunks", done, total)
	}

	// The state must survive a JSON round trip (that is how it is saved to disk).
	raw, err := json.Marshal(rs.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	restored := NewResume()
	if err := json.Unmarshal(raw, restored); err != nil {
		t.Fatal(err)
	}

	// Second attempt: should fetch only the chunks that are missing.
	before := reqs.Load()
	var last Progress
	err = Download(context.Background(), info, dest, Options{Resume: restored, OnProgress: func(p Progress) { last = p }})
	if err != nil {
		t.Fatal(err)
	}
	sameFile(t, dest, data)
	if got, want := int(reqs.Load()-before), total-done; got != want {
		t.Fatalf("resume fetched %d chunks, expected only the %d missing ones", got, want)
	}
	if last.Downloaded != int64(len(data)) {
		t.Fatalf("progress should end at the full size, got %d", last.Downloaded)
	}
}

func TestResumeIgnoredWhenPartFileMissing(t *testing.T) {
	data := testData(3 << 20)
	srv, _ := rangeServer(data, false, false)
	defer srv.Close()
	info, err := Probe(context.Background(), srv.URL, Options{})
	if err != nil {
		t.Fatal(err)
	}
	// Claims everything is done, but there is no .part file on disk.
	rs := NewResume()
	rs.reset(512*1024, int((info.Size+512*1024-1)/(512*1024)))
	for i := range rs.Done {
		rs.Done[i] = true
	}
	dest := filepath.Join(t.TempDir(), "f.bin")
	if err := Download(context.Background(), info, dest, Options{Resume: rs}); err != nil {
		t.Fatal(err)
	}
	sameFile(t, dest, data)
}

// TLS server that offers HTTP/2, like nearly every real website. The engine
// deliberately uses HTTP/1.1 (separate connections), so it must tell the
// server so during the TLS handshake. Plain http:// test servers cannot
// catch a mistake here, which is how this bug once slipped through.
func TestWorksWithHTTPSServersThatOfferHTTP2(t *testing.T) {
	data := testData(6 << 20)
	var protos sync.Map
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		protos.Store(r.Proto, true)
		http.ServeContent(w, r, "x.bin", time.Unix(0, 0), bytes.NewReader(data))
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	client := NewClient(4)
	client.Transport.(*http.Transport).TLSClientConfig.RootCAs = pool // trust the test certificate
	opts := Options{Connections: 4, Client: client}

	info, err := Probe(context.Background(), srv.URL, opts)
	if err != nil {
		t.Fatalf("probe over https failed: %v", err)
	}
	dest := filepath.Join(t.TempDir(), "f.bin")
	if err := Download(context.Background(), info, dest, opts); err != nil {
		t.Fatalf("download over https failed: %v", err)
	}
	sameFile(t, dest, data)

	if _, h2 := protos.Load("HTTP/2.0"); h2 {
		t.Fatal("engine used HTTP/2, but parallel segments need separate HTTP/1.1 connections")
	}
}
