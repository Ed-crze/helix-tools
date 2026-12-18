package engine

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLimiterKeepsTheRate(t *testing.T) {
	l := NewLimiter(1 << 20) // 1 MB/s
	start := time.Now()
	var wg sync.WaitGroup
	for range 4 { // four connections share the limit
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 16 {
				_ = l.Wait(context.Background(), 32<<10)
			}
		}()
	}
	wg.Wait()
	// 2 MB at 1 MB/s: about 2 s (less the first quarter-second burst).
	if d := time.Since(start); d < 1600*time.Millisecond || d > 2600*time.Millisecond {
		t.Fatalf("2 MB took %v at 1 MB/s", d)
	}
}

func TestLimiterChangesWhileWaiting(t *testing.T) {
	l := NewLimiter(10 << 10) // 10 KB/s: a 1 MB read would wait ~100 s
	done := make(chan struct{})
	go func() {
		_ = l.Wait(context.Background(), 1<<20)
		close(done)
	}()
	time.Sleep(100 * time.Millisecond)
	l.SetRate(0) // limit lifted
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("lifting the limit did not release the wait")
	}
	var nilLimiter *Limiter
	if err := nilLimiter.Wait(context.Background(), 1<<30); err != nil || nilLimiter.Rate() != 0 {
		t.Fatal("a nil limiter should mean no limit")
	}
	ctx, cancel := context.WithCancel(context.Background())
	l.SetRate(1 << 10)
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	if err := l.Wait(ctx, 1<<20); err == nil {
		t.Fatal("cancel did not stop the wait")
	}
}

func TestDownloadRespectsTheLimit(t *testing.T) {
	data := make([]byte, 3<<20)
	for i := range data {
		data[i] = byte(i * 7)
	}
	srv, _ := rangeServer(data, false, false)
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "f.bin")
	info, err := Probe(context.Background(), srv.URL+"/f.bin", Options{})
	if err != nil {
		t.Fatal(err)
	}
	rs := NewResume()
	var maps []string
	var mu sync.Mutex
	start := time.Now()
	err = Download(context.Background(), info, dest, Options{
		Connections: 4, Resume: rs, Limits: []*Limiter{nil, NewLimiter(2 << 20)},
		OnProgress: func(Progress) {
			mu.Lock()
			maps = append(maps, rs.Map(info.Size, 24))
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 1100*time.Millisecond {
		t.Fatalf("3 MB at 2 MB/s took only %v", d)
	}
	got, _ := os.ReadFile(dest)
	if sha256.Sum256(got) != sha256.Sum256(data) {
		t.Fatal("file differs")
	}
	// The map fills in while it runs: partly done in the middle, all 9s at the end.
	mu.Lock()
	defer mu.Unlock()
	middle := false
	for _, m := range maps {
		if len(m) == 24 && strings.ContainsAny(m, "123456789") && strings.ContainsAny(m, "012345678") {
			middle = true
		}
	}
	if !middle {
		t.Fatalf("never saw a part-done map: %q", maps)
	}
	if last := rs.Map(info.Size, 24); last != strings.Repeat("9", 24) {
		t.Fatalf("finished map = %q", last)
	}
}
