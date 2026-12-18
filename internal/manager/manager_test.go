package manager

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testData(n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(7)).Read(b)
	return b
}

type slowReader struct {
	*bytes.Reader
	delay time.Duration
}

func (s slowReader) Read(p []byte) (int, error) {
	time.Sleep(s.delay)
	return s.Reader.Read(p)
}

// server serves data as "song.m4a" with Range support. delay slows each read
// so tests have time to pause, resume and observe progress.
func server(data []byte, delay time.Duration) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Disposition", `attachment; filename="song.m4a"`)
		http.ServeContent(w, r, "song.m4a", time.Unix(0, 0), slowReader{bytes.NewReader(data), delay})
	}))
}

type env struct {
	base, state string
}

func newEnv(t *testing.T) env {
	d := t.TempDir()
	return env{base: filepath.Join(d, "dl"), state: filepath.Join(d, "state", "downloads.json")}
}

func (e env) manager(t *testing.T, maxActive int) *Manager {
	t.Helper()
	m, err := New(Config{BaseDir: e.base, StatePath: e.state, MaxActive: maxActive, Connections: 4})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

func find(m *Manager, id string) Task {
	for _, tk := range m.List() {
		if tk.ID == id {
			return tk
		}
	}
	return Task{}
}

func sameFile(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(got) != sha256.Sum256(want) {
		t.Fatalf("%s differs from the original (%d vs %d bytes)", path, len(got), len(want))
	}
}

func TestAddCompletesAndSortsIntoCategoryFolder(t *testing.T) {
	data := testData(3 << 20)
	srv := server(data, 0)
	defer srv.Close()
	e := newEnv(t)
	m := e.manager(t, 3)
	defer m.Shutdown()

	tk, err := m.Add(context.Background(), srv.URL, AddOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if tk.Category != "Music" || tk.FileName != "song.m4a" {
		t.Fatalf("unexpected task: %+v", tk)
	}
	waitFor(t, "completion", func() bool { return find(m, tk.ID).State == StateCompleted })
	sameFile(t, filepath.Join(e.base, "Music", "song.m4a"), data)
	if done := find(m, tk.ID); done.Downloaded != int64(len(data)) || done.CompletedAt == nil {
		t.Fatalf("bad completed task: %+v", done)
	}
}

func TestOnlyMaxActiveRunAtOnce(t *testing.T) {
	data := testData(1 << 20)
	srv := server(data, 15*time.Millisecond)
	defer srv.Close()
	m := newEnv(t).manager(t, 2)
	defer m.Shutdown()

	for i := 0; i < 5; i++ {
		if _, err := m.Add(context.Background(), srv.URL, AddOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	maxSeen := 0
	waitFor(t, "all five complete", func() bool {
		running, done := 0, 0
		for _, tk := range m.List() {
			switch tk.State {
			case StateDownloading:
				running++
			case StateCompleted:
				done++
			}
		}
		maxSeen = max(maxSeen, running)
		return done == 5
	})
	if maxSeen != 2 {
		t.Fatalf("expected exactly 2 downloads at a time, saw %d", maxSeen)
	}
}

func TestPauseThenResume(t *testing.T) {
	data := testData(6 << 20)
	srv := server(data, 15*time.Millisecond)
	defer srv.Close()
	e := newEnv(t)
	m := e.manager(t, 3)
	defer m.Shutdown()

	tk, err := m.Add(context.Background(), srv.URL, AddOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a finished chunk", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		r := m.tasks[tk.ID].Resume
		if r == nil {
			return false
		}
		done, _ := r.Chunks()
		return done > 0
	})
	if err := m.Pause(tk.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "paused", func() bool { return find(m, tk.ID).State == StatePaused })

	if !exists(filepath.Join(e.base, "Music", "song.m4a.part")) {
		t.Fatal("the .part file must be kept while paused")
	}
	m.mu.Lock()
	done, total := m.tasks[tk.ID].Resume.Chunks()
	m.mu.Unlock()
	if done == 0 || done >= total {
		t.Fatalf("expected partial chunk progress, got %d/%d", done, total)
	}

	if err := m.Resume(tk.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "completion after resume", func() bool { return find(m, tk.ID).State == StateCompleted })
	sameFile(t, filepath.Join(e.base, "Music", "song.m4a"), data)
}

func TestSurvivesAppRestart(t *testing.T) {
	data := testData(6 << 20)
	srv := server(data, 15*time.Millisecond)
	defer srv.Close()
	e := newEnv(t)

	m1 := e.manager(t, 3)
	tk, err := m1.Add(context.Background(), srv.URL, AddOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "some progress", func() bool { return find(m1, tk.ID).Downloaded > 0 })
	// The app is closed while the download is running.
	if err := m1.Shutdown(); err != nil {
		t.Fatal(err)
	}

	m2 := e.manager(t, 3)
	defer m2.Shutdown()
	got := find(m2, tk.ID)
	if got.ID == "" || got.State != StatePaused {
		t.Fatalf("task should be back and paused after restart, got %+v", got)
	}
	if err := m2.Resume(tk.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "completion after restart", func() bool { return find(m2, tk.ID).State == StateCompleted })
	sameFile(t, filepath.Join(e.base, "Music", "song.m4a"), data)
}

func TestSameNameIsNotOverwritten(t *testing.T) {
	srv := server(testData(1<<20), 0)
	defer srv.Close()
	m := newEnv(t).manager(t, 3)
	defer m.Shutdown()

	a, _ := m.Add(context.Background(), srv.URL, AddOptions{})
	b, _ := m.Add(context.Background(), srv.URL, AddOptions{})
	if a.FileName != "song.m4a" || b.FileName != "song (1).m4a" {
		t.Fatalf("got %q and %q", a.FileName, b.FileName)
	}
}

func TestRemoveRunningDownloadCleansUp(t *testing.T) {
	srv := server(testData(6<<20), 15*time.Millisecond)
	defer srv.Close()
	e := newEnv(t)
	m := e.manager(t, 3)
	defer m.Shutdown()

	tk, _ := m.Add(context.Background(), srv.URL, AddOptions{})
	waitFor(t, "some progress", func() bool { return find(m, tk.ID).Downloaded > 0 })
	if err := m.Remove(tk.ID, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "entry gone", func() bool { return len(m.List()) == 0 })
	waitFor(t, ".part deleted", func() bool { return !exists(filepath.Join(e.base, "Music", "song.m4a.part")) })
}

func TestCancelKeepsEntryForRetry(t *testing.T) {
	data := testData(4 << 20)
	srv := server(data, 15*time.Millisecond)
	defer srv.Close()
	e := newEnv(t)
	m := e.manager(t, 3)
	defer m.Shutdown()

	tk, _ := m.Add(context.Background(), srv.URL, AddOptions{})
	waitFor(t, "some progress", func() bool { return find(m, tk.ID).Downloaded > 0 })
	_ = m.Cancel(tk.ID)
	waitFor(t, "canceled", func() bool { return find(m, tk.ID).State == StateCanceled })
	if exists(filepath.Join(e.base, "Music", "song.m4a.part")) {
		t.Fatal("partial file should be deleted on cancel")
	}
	_ = m.Resume(tk.ID) // "retry"
	waitFor(t, "completion after retry", func() bool { return find(m, tk.ID).State == StateCompleted })
	sameFile(t, filepath.Join(e.base, "Music", "song.m4a"), data)
}

func TestBadURLIsRejected(t *testing.T) {
	m := newEnv(t).manager(t, 3)
	defer m.Shutdown()
	for _, bad := range []string{"", "not a url", "ftp://example.com/a.zip", "http://"} {
		if _, err := m.Add(context.Background(), bad, AddOptions{}); err == nil {
			t.Errorf("expected an error for %q", bad)
		}
	}
}

func TestSettingsPersistAndApply(t *testing.T) {
	srv := server(testData(1<<20), 0)
	defer srv.Close()
	e := newEnv(t)
	m1 := e.manager(t, 3)

	newBase := filepath.Join(filepath.Dir(e.base), "elsewhere")
	got, err := m1.UpdateSettings(Settings{MaxActive: 99, Connections: 0, BaseDir: newBase})
	if err != nil {
		t.Fatal(err)
	}
	if got.MaxActive != 10 || got.Connections != 1 {
		t.Fatalf("values should be clamped, got %+v", got)
	}
	tk, err := m1.Add(context.Background(), srv.URL, AddOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(tk.Dir) != newBase {
		t.Fatalf("new downloads should use the new folder, got %s", tk.Dir)
	}
	waitFor(t, "completion", func() bool { return find(m1, tk.ID).State == StateCompleted })
	if err := m1.Shutdown(); err != nil {
		t.Fatal(err)
	}

	m2 := e.manager(t, 3) // Config says 3, but the saved choice must win
	defer m2.Shutdown()
	if s := m2.Settings(); s.MaxActive != 10 || s.Connections != 1 || s.BaseDir != newBase {
		t.Fatalf("settings were not restored: %+v", s)
	}
	if _, ok := m2.Get(tk.ID); !ok {
		t.Fatal("Get should find the saved task")
	}
	if _, ok := m2.Get("nope"); ok {
		t.Fatal("Get should not find an unknown id")
	}
}

func TestOnRemoveIsCalled(t *testing.T) {
	srv := server(testData(6<<20), 15*time.Millisecond)
	defer srv.Close()
	e := newEnv(t)
	removed := make(chan string, 4)
	m, err := New(Config{BaseDir: e.base, StatePath: e.state, OnRemove: func(id string) { removed <- id }})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()

	// A running download (removed asynchronously) and a finished one.
	running, _ := m.Add(context.Background(), srv.URL, AddOptions{})
	waitFor(t, "some progress", func() bool { return find(m, running.ID).Downloaded > 0 })
	_ = m.Remove(running.ID, false)
	select {
	case id := <-removed:
		if id != running.ID {
			t.Fatalf("wrong id %s", id)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("OnRemove was not called for a running download")
	}

	_ = m.Pause // (keeps the linter quiet about unused methods in this test file)
	other, _ := m.Add(context.Background(), srv.URL, AddOptions{})
	_ = m.Cancel(other.ID)
	waitFor(t, "canceled", func() bool { return find(m, other.ID).State == StateCanceled })
	_ = m.Remove(other.ID, false)
	select {
	case id := <-removed:
		if id != other.ID {
			t.Fatalf("wrong id %s", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnRemove was not called for an idle download")
	}
}

func TestWebPagesAreRefusedButHTMLDownloadsAreAllowed(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte("<html><body>watch this video</body></html>"))
	}))
	defer page.Close()
	download := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Content-Disposition", `attachment; filename="saved-page.html"`)
		w.Write([]byte("<html>a real download</html>"))
	}))
	defer download.Close()

	m := newEnv(t).manager(t, 3)
	defer m.Shutdown()

	if _, err := m.Add(context.Background(), page.URL, AddOptions{}); !errors.Is(err, ErrWebPage) {
		t.Fatalf("a plain web page should be refused with ErrWebPage, got %v", err)
	}
	if len(m.List()) != 0 {
		t.Fatal("a refused link must not leave an entry behind")
	}
	tk, err := m.Add(context.Background(), download.URL, AddOptions{})
	if err != nil {
		t.Fatalf("an HTML file marked as an attachment is a real download: %v", err)
	}
	waitFor(t, "completion", func() bool { return find(m, tk.ID).State == StateCompleted })
}

func TestCopiedLinkSettingIsValidatedAndKept(t *testing.T) {
	e := newEnv(t)
	m := e.manager(t, 3)
	if s := m.Settings(); s.Watching() != "media" {
		t.Fatalf("default: video sites and files: %+v", s)
	}
	if _, err := m.UpdateSettings(Settings{MaxActive: 3, Connections: 8, WatchLinks: "sometimes"}); err == nil {
		t.Error("an unknown mode must be refused")
	}
	if _, err := m.UpdateSettings(Settings{MaxActive: 3, Connections: 8, WatchLinks: "all"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Shutdown(); err != nil {
		t.Fatal(err)
	}
	m2 := e.manager(t, 3)
	defer m2.Shutdown()
	if s := m2.Settings(); s.Watching() != "all" {
		t.Fatalf("the setting must survive a restart: %+v", s)
	}
}

func TestSameLinkIsCheckedOnce(t *testing.T) {
	data := testData(64 << 10)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(150 * time.Millisecond) // a slow site
		http.ServeContent(w, r, "a.zip", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	m := newEnv(t).manager(t, 3)

	// Two checks at once (the browser panel and the app) ask the site once.
	var wg sync.WaitGroup
	tokens := make([]string, 2)
	for i := range tokens {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ins, err := m.Inspect(context.Background(), srv.URL+"/a.zip", AddOptions{})
			if err != nil {
				t.Error(err)
				return
			}
			tokens[i] = ins.Token
		}()
	}
	wg.Wait()
	first := hits.Load()
	// A third, a moment later, is answered at once.
	start := time.Now()
	ins3, err := m.Inspect(context.Background(), " "+srv.URL+"/a.zip ", AddOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 100*time.Millisecond || hits.Load() != first {
		t.Fatalf("the repeat check went to the site again (%d requests, %v)", hits.Load(), time.Since(start))
	}
	// Each caller has its own token and can start its own download.
	if tokens[0] == "" || tokens[0] == tokens[1] || ins3.Token == tokens[0] {
		t.Fatalf("tokens %v %s", tokens, ins3.Token)
	}
	a, err := m.StartInspected(tokens[0], "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.StartInspected(ins3.Token, "")
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID {
		t.Fatal("same task twice")
	}
	waitFor(t, "both done", func() bool {
		return find(m, a.ID).State == StateCompleted && find(m, b.ID).State == StateCompleted
	})
}
