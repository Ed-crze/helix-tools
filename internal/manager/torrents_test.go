package manager

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"changeme/internal/category"
	"changeme/internal/torrent"
	"changeme/internal/torrent/torrenttest"
)

func torrentManager(t *testing.T, e env, exe string) *Manager {
	t.Helper()
	b := &torrent.Backend{Exe: exe, DataDir: t.TempDir()}
	m, err := New(Config{BaseDir: e.base, StatePath: e.state, MaxActive: 3, Connections: 4, Torrent: b})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Shutdown(); b.Close() })
	return m
}

func TestTorrentsFromMagnetWebAndFile(t *testing.T) {
	exe, tr := torrenttest.Swarm(t)
	files := []torrenttest.File{
		{Path: "Season 1/Episode 1.mkv", Data: torrenttest.RandomData(400<<10, 11)},
		{Path: "Season 1/Episode 2.mkv", Data: torrenttest.RandomData(300<<10, 12)},
		{Path: "cover.jpg", Data: torrenttest.RandomData(20<<10, 13)},
	}
	raw := torrenttest.MakeTorrent("My Show", tr, files)
	meta, _ := torrent.ParseTorrent(raw)
	seedDir := t.TempDir()
	for _, f := range files {
		p := filepath.Join(seedDir, "My Show", filepath.FromSlash(f.Path))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, f.Data, 0o644)
	}
	torrenttest.Seed(t, exe, seedDir, raw, "")

	e := newEnv(t)
	m := torrentManager(t, e, exe)
	magnet := "magnet:?xt=urn:btih:" + meta.InfoHash + "&dn=My+Show&tr=" + url.QueryEscape(tr)
	ins, err := m.Inspect(context.Background(), magnet, AddOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ins.Kind != kindTorrent || ins.FileName != "My Show" || len(ins.Files) != 3 || ins.Size != meta.Total || ins.Category != category.Video {
		t.Fatalf("inspection = %+v", ins)
	}
	// Only episode 2.
	tk, err := m.StartInspected(ins.Token, "files:1")
	if err != nil {
		t.Fatal(err)
	}
	if tk.Kind != kindTorrent || tk.Site != "Magnet link" || tk.FileCount != 3 || tk.Size != 300<<10 || tk.InfoHash != meta.InfoHash {
		t.Fatalf("task = %+v", tk)
	}
	waitFor(t, "torrent done", func() bool { return find(m, tk.ID).State == StateCompleted })
	done := find(m, tk.ID)
	if done.Path() != filepath.Join(e.base, "Video", "My Show") {
		t.Fatalf("saved at %s", done.Path())
	}
	got, err := os.ReadFile(filepath.Join(done.Path(), "Season 1", "Episode 2.mkv"))
	if err != nil || !bytes.Equal(got, files[1].Data) {
		t.Fatalf("episode 2 differs: %v", err)
	}
	if _, err := os.Stat(filepath.Join(done.Path(), "cover.jpg")); err == nil {
		t.Fatal("a file that was not chosen was kept")
	}

	// The same torrent again is refused, by magnet, web link or file.
	if _, err := m.Inspect(context.Background(), magnet, AddOptions{}); !errors.Is(err, ErrTorrentInList) {
		t.Fatalf("again: %v", err)
	}
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-bittorrent")
		w.Write(raw)
	}))
	defer web.Close()
	if _, err := m.Inspect(context.Background(), web.URL+"/get?id=7", AddOptions{}); !errors.Is(err, ErrTorrentInList) {
		t.Fatalf("web link to the same torrent: %v", err)
	}

	// Removing it with its files deletes the folder and the kept .torrent.
	if err := m.Remove(tk.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(done.Path()); err == nil {
		t.Fatal("folder still there")
	}
	if _, err := os.Stat(m.torrentFile(meta.InfoHash)); err == nil {
		t.Fatal("kept .torrent still there")
	}

	// Now from a web link (a site serving the .torrent), all files.
	ins2, err := m.Inspect(context.Background(), web.URL+"/get?id=7", AddOptions{})
	if err != nil || ins2.Kind != kindTorrent {
		t.Fatalf("web inspection = %+v %v", ins2, err)
	}
	tk2, err := m.StartInspected(ins2.Token, "")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "web torrent done", func() bool { return find(m, tk2.ID).State == StateCompleted })
	if find(m, tk2.ID).Site != "127.0.0.1" {
		t.Fatalf("site = %q", find(m, tk2.ID).Site)
	}
	for _, f := range files {
		got, _ := os.ReadFile(filepath.Join(find(m, tk2.ID).Path(), filepath.FromSlash(f.Path)))
		if !bytes.Equal(got, f.Data) {
			t.Fatalf("%s differs", f.Path)
		}
	}

	// A .torrent file on this computer, while a folder of that name is there
	// already: it goes into a new sub-folder instead of mixing with it.
	_ = m.Remove(tk2.ID, false) // keep the folder
	tf := filepath.Join(t.TempDir(), "show.torrent")
	_ = os.WriteFile(tf, raw, 0o644)
	ins3, err := m.Inspect(context.Background(), tf, AddOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tk3, _ := m.StartInspected(ins3.Token, "files:1")
	if want := filepath.Join(e.base, "Video", "My Show (1)", "My Show"); tk3.Path() != want {
		t.Fatalf("placed at %s, want %s", tk3.Path(), want)
	}
	waitFor(t, "file torrent done", func() bool { return find(m, tk3.ID).State == StateCompleted })
	got3, _ := os.ReadFile(filepath.Join(find(m, tk3.ID).Path(), "Season 1", "Episode 2.mkv"))
	if !bytes.Equal(got3, files[1].Data) {
		t.Fatal("episode 2 differs")
	}
}

func TestTorrentPauseCancelAndRestart(t *testing.T) {
	exe, tr := torrenttest.Swarm(t)
	data := torrenttest.RandomData(1<<20, 21)
	raw := torrenttest.MakeTorrent("big.iso", tr, []torrenttest.File{{Path: "big.iso", Data: data}})
	seedDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(seedDir, "big.iso"), data, 0o644)
	torrenttest.Seed(t, exe, seedDir, raw, "200K")
	tf := filepath.Join(t.TempDir(), "big.torrent")
	_ = os.WriteFile(tf, raw, 0o644)

	e := newEnv(t)
	b := &torrent.Backend{Exe: exe, DataDir: t.TempDir()}
	m, err := New(Config{BaseDir: e.base, StatePath: e.state, MaxActive: 3, Torrent: b})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := m.Add(context.Background(), tf, AddOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if tk.Category != category.Programs {
		t.Fatalf("category = %s", tk.Category)
	}
	waitFor(t, "some progress", func() bool { s := find(m, tk.ID); return s.Downloaded > 100<<10 && s.Connections > 0 })

	// The app closes mid-download and opens again: it continues.
	if err := m.Shutdown(); err != nil {
		t.Fatal(err)
	}
	b.Close()
	b2 := &torrent.Backend{Exe: exe, DataDir: t.TempDir()}
	defer b2.Close()
	m2, err := New(Config{BaseDir: e.base, StatePath: e.state, MaxActive: 3, Torrent: b2})
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Shutdown()
	if s := find(m2, tk.ID); s.State != StatePaused || s.Kind != kindTorrent || s.InfoHash == "" {
		t.Fatalf("after restart = %+v", s)
	}
	_ = m2.Resume(tk.ID)
	waitFor(t, "running again", func() bool { return find(m2, tk.ID).State == StateDownloading })
	waitFor(t, "done", func() bool { return find(m2, tk.ID).State == StateCompleted })
	got, _ := os.ReadFile(find(m2, tk.ID).Path())
	if !bytes.Equal(got, data) {
		t.Fatal("file differs after restart")
	}

	// Cancel throws away what was downloaded (and aria2's progress file).
	_ = m2.Remove(tk.ID, true)
	tk2, err := m2.Add(context.Background(), tf, AddOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "started", func() bool { return find(m2, tk2.ID).Downloaded > 50<<10 })
	_ = m2.Cancel(tk2.ID)
	waitFor(t, "cancelled", func() bool { return find(m2, tk2.ID).State == StateCanceled })
	p := find(m2, tk2.ID).Path()
	if _, err := os.Stat(p); err == nil {
		t.Fatal("cancel kept the partial file")
	}
	if _, err := os.Stat(p + ".aria2"); err == nil {
		t.Fatal("cancel kept aria2's progress file")
	}
}

func TestTorrentWithoutAria2(t *testing.T) {
	e := newEnv(t)
	m, err := New(Config{BaseDir: e.base, StatePath: e.state, Torrent: &torrent.Backend{}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()
	_, err = m.Inspect(context.Background(), "magnet:?xt=urn:btih:"+string(bytes.Repeat([]byte("ab"), 20)), AddOptions{})
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("aria2")) {
		t.Fatalf("err = %v", err)
	}
	m2 := e.manager(t, 3) // no torrent support at all
	defer m2.Shutdown()
	if _, err := m2.Inspect(context.Background(), "magnet:?xt=urn:btih:"+string(bytes.Repeat([]byte("cd"), 20)), AddOptions{}); !errors.Is(err, ErrNoTorrents) {
		t.Fatalf("err = %v", err)
	}
}
