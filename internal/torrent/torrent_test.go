package torrent

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"changeme/internal/torrent/torrenttest"
)

// ------------------------------------------------------ parsing

func TestParseTorrentAndMagnet(t *testing.T) {
	raw := torrenttest.MakeTorrent("Holiday Pics", "http://tracker.example/announce", []torrenttest.File{
		{Path: "day 1/a.jpg", Data: []byte("aaaa")}, {Path: "day 2/../../evil.exe", Data: []byte("bbbbbbbb")}, {Path: "notes.txt", Data: []byte("c")},
	})
	m, err := ParseTorrent(raw)
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "Holiday Pics" || m.Single || len(m.Files) != 3 || m.Total != 13 || m.Trackers[0] != "http://tracker.example/announce" {
		t.Fatalf("meta = %+v", m)
	}
	if m.Files[1].Path != "day 2/evil.exe" {
		t.Fatalf("path that tries to leave the folder = %q", m.Files[1].Path)
	}
	if m.Largest(nil).Path != "day 2/evil.exe" || m.Size([]int{0, 2}) != 5 {
		t.Fatal("largest or chosen size wrong")
	}
	// The ID is the SHA-1 of the exact "info" bytes.
	start := bytes.Index(raw, []byte("4:infod")) + len("4:info")
	want := sha1.Sum(raw[start : len(raw)-1])
	if m.InfoHash != hex.EncodeToString(want[:]) {
		t.Fatalf("info hash %s, want %x", m.InfoHash, want)
	}

	single, err := ParseTorrent(torrenttest.MakeTorrent("song.mp3", "", []torrenttest.File{{Path: "song.mp3", Data: []byte("xyz")}}))
	if err != nil || !single.Single || single.Files[0].Path != "song.mp3" || single.Total != 3 {
		t.Fatalf("single = %+v %v", single, err)
	}
	for _, bad := range [][]byte{nil, []byte("hello"), []byte("d4:infoi1ee"), []byte("d4:name3:abce"), raw[:len(raw)-5]} {
		if _, err := ParseTorrent(bad); !errors.Is(err, ErrNotTorrent) {
			t.Errorf("%q: err = %v", bad, err)
		}
	}

	mg, err := ParseMagnet("magnet:?xt=urn:btih:" + strings.ToUpper(m.InfoHash) + "&dn=Holiday%20Pics&tr=udp%3A%2F%2Ft.example%3A80")
	if err != nil || mg.InfoHash != m.InfoHash || mg.Name != "Holiday Pics" || mg.Trackers[0] != "udp://t.example:80" {
		t.Fatalf("magnet = %+v %v", mg, err)
	}
	// The older base32 form of the same ID.
	b32, _ := ParseMagnet("magnet:?xt=urn:btih:CI3NJ4EM5JPV6JN5BZ4H2TSRZQRQ2IIE")
	if b32 == nil || len(b32.InfoHash) != 40 {
		t.Fatalf("base32 magnet = %+v", b32)
	}
	for _, bad := range []string{"magnet:?dn=x", "magnet:?xt=urn:btih:xyz", "http://x"} {
		if _, err := ParseMagnet(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestParseSelection(t *testing.T) {
	if s, err := ParseSelection("", 3); s != nil || err != nil {
		t.Fatal("empty should mean all")
	}
	if s, err := ParseSelection("files:2,0,2", 3); err != nil || len(s) != 2 || s[0] != 0 || s[1] != 2 {
		t.Fatalf("got %v %v", s, err)
	}
	if s, _ := ParseSelection("files:0,1,2", 3); s != nil {
		t.Fatal("every file should mean all")
	}
	for _, bad := range []string{"files:3", "files:-1", "files:", "720", "files:a"} {
		if _, err := ParseSelection(bad, 3); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func backend(t *testing.T, exe string) *Backend {
	b := &Backend{Exe: exe, DataDir: t.TempDir()}
	t.Cleanup(b.Close)
	return b
}

func TestDownloadFromASwarm(t *testing.T) {
	exe, tr := torrenttest.Swarm(t)
	files := []torrenttest.File{{Path: "a/one.bin", Data: torrenttest.RandomData(300<<10, 1)}, {Path: "two.bin", Data: torrenttest.RandomData(200<<10, 2)}, {Path: "three.txt", Data: []byte("three")}}
	raw := torrenttest.MakeTorrent("My Folder", tr, files)
	seedDir := t.TempDir()
	for _, f := range files {
		p := filepath.Join(seedDir, "My Folder", filepath.FromSlash(f.Path))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, f.Data, 0o644)
	}
	torrenttest.Seed(t, exe, seedDir, raw, "")

	b := backend(t, exe)
	dest := t.TempDir()
	var last Progress
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// Only the first two files.
	err := b.Download(ctx, Job{Torrent: raw, Dir: dest, Select: []int{0, 1}}, func(p Progress) { last = p })
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range files[:2] {
		got, err := os.ReadFile(filepath.Join(dest, "My Folder", filepath.FromSlash(f.Path)))
		if err != nil || !bytes.Equal(got, f.Data) {
			t.Fatalf("file %d differs (%v)", i, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dest, "My Folder", "three.txt")); err == nil {
		t.Fatal("a file that was not chosen was kept")
	}
	// aria2 counts whole pieces, so a little of an unchosen file that shares a
	// piece with a chosen one can be included.
	if last.Downloaded != last.Total || last.Total < 500<<10 || last.Total > 500<<10+16<<10 {
		t.Fatalf("last progress %+v", last)
	}
	if _, err := os.Stat(filepath.Join(dest, "My Folder.aria2")); err == nil {
		t.Fatal("aria2's progress file was left behind")
	}
}

func TestMagnetAndPauseResume(t *testing.T) {
	exe, tr := torrenttest.Swarm(t)
	data := torrenttest.RandomData(1<<20, 3)
	raw := torrenttest.MakeTorrent("video.mp4", tr, []torrenttest.File{{Path: "video.mp4", Data: data}})
	meta, _ := ParseTorrent(raw)
	seedDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(seedDir, "video.mp4"), data, 0o644)
	torrenttest.Seed(t, exe, seedDir, raw, "256K") // slow, so there is time to pause

	b := backend(t, exe)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	magnet := "magnet:?xt=urn:btih:" + meta.InfoHash + "&dn=video.mp4&tr=" + url.QueryEscape(tr)
	got, m, err := b.FetchTorrent(ctx, magnet)
	if err != nil {
		t.Fatal(err)
	}
	if m.InfoHash != meta.InfoHash || m.Name != "video.mp4" || m.Total != int64(len(data)) || !bytes.Contains(raw, got[bytes.Index(got, []byte("4:info")) : len(got)-1][:20]) {
		t.Fatalf("magnet details = %+v", m)
	}

	dest := t.TempDir()
	run, stop := context.WithCancel(ctx)
	var mu sync.Mutex
	var seen Progress
	done := make(chan error, 1)
	go func() {
		done <- b.Download(run, Job{Torrent: got, Dir: dest}, func(p Progress) { mu.Lock(); seen = p; mu.Unlock() })
	}()
	deadline := time.Now().Add(30 * time.Second)
	for {
		mu.Lock()
		p := seen
		mu.Unlock()
		if p.Downloaded > 100<<10 {
			if p.Peers < 1 {
				t.Fatalf("progress without peers: %+v", p)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no progress: %+v", p)
		}
		time.Sleep(100 * time.Millisecond)
	}
	stop() // pause
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("pause err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "video.mp4.aria2")); err != nil {
		t.Fatal("the progress file should stay while paused")
	}
	mu.Lock()
	paused := seen.Downloaded
	mu.Unlock()

	// Resume continues: the first report already has the earlier bytes.
	var first int64 = -1
	limit := int64(0)
	err = b.Download(ctx, Job{Torrent: got, Dir: dest, Limit: func() int64 { return limit }}, func(p Progress) {
		if first < 0 {
			first = p.Downloaded
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if first < paused/2 {
		t.Fatalf("resumed from %d after pausing at %d", first, paused)
	}
	out, _ := os.ReadFile(filepath.Join(dest, "video.mp4"))
	if !bytes.Equal(out, data) {
		t.Fatal("file differs after pause and resume")
	}
}

func TestNoOneSharing(t *testing.T) {
	exe, tr := torrenttest.Swarm(t)
	b := backend(t, exe)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _, err := b.FetchTorrent(ctx, "magnet:?xt=urn:btih:"+strings.Repeat("ab", 20)+"&tr="+url.QueryEscape(tr))
	if !errors.Is(err, ErrNoPeers) {
		t.Fatalf("err = %v", err)
	}
	if _, _, err := b.FetchTorrent(context.Background(), "magnet:?dn=nothing"); !errors.Is(err, ErrBadMagnet) {
		t.Fatalf("err = %v", err)
	}
	if _, _, err := b.FetchTorrent(context.Background(), filepath.Join(t.TempDir(), "gone.torrent")); err == nil {
		t.Fatal("missing file accepted")
	}
	// aria2 is not installed: the one-time setup is offered.
	if err := (&Backend{}).Ready(); err == nil || !strings.Contains(err.Error(), "aria2") {
		t.Fatalf("ready = %v", err)
	}
}
