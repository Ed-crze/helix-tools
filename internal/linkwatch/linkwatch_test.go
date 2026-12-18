package linkwatch

import (
	"sync"
	"testing"
	"time"
)

func TestFirstLinkOnlyAcceptsACopiedLink(t *testing.T) {
	good := []string{
		"https://youtu.be/s3EPaBCzwXM?si=xFA2CsF4afWmaotw",
		"  https://www.youtube.com/watch?v=abc  \n",
		"http://example.com/file.zip",
	}
	for _, s := range good {
		if _, ok := FirstLink(s); !ok {
			t.Errorf("%q should count as a copied link", s)
		}
	}
	bad := []string{
		"", "hello", "check this out https://youtu.be/abc", // a sentence containing a link
		"ftp://example.com/a.zip", "javascript:alert(1)", "https://",
		"https://a.com/x\nhttps://b.com/y", // several lines
	}
	for _, s := range bad {
		if _, ok := FirstLink(s); ok {
			t.Errorf("%q must not count as a copied link", s)
		}
	}
}

func TestInterestingInMediaMode(t *testing.T) {
	yes := []string{
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://youtu.be/s3EPaBCzwXM?si=x",
		"https://m.youtube.com/watch?v=abc",
		"https://www.youtube.com/shorts/abc123",
		"https://music.youtube.com/watch?v=abc",
		"https://vimeo.com/123456789",
		"https://www.tiktok.com/@someone/video/7312345678901234567",
		"https://www.instagram.com/reel/Cabc123/",
		"https://x.com/someone/status/1234567890",
		"https://soundcloud.com/artist/track-name",
		"https://artist.bandcamp.com/track/song",
		"https://cdn.example.com/files/report-2026.pdf",
		"https://example.com/downloads/setup.exe?token=abc",
		"https://example.com/music/song.mp3",
	}
	for _, l := range yes {
		if !Interesting(l, ModeMedia) {
			t.Errorf("%s should be offered", l)
		}
	}
	no := []string{
		"https://www.youtube.com/",             // home page
		"https://www.youtube.com/@SomeChannel", // channel
		"https://www.youtube.com/results?search_query=x",
		"https://vimeo.com/channels/staffpicks",
		"https://x.com/someone", // profile
		"https://www.google.com/search?q=helix",
		"https://example.com/blog/post.html", // a web page, not a file
		"https://example.com/index.php",
		"https://github.com/wailsapp/wails",
	}
	for _, l := range no {
		if Interesting(l, ModeMedia) {
			t.Errorf("%s must not be offered in media mode", l)
		}
	}
	if !Interesting("https://github.com/wailsapp/wails", ModeAll) {
		t.Error("every link is offered in 'all' mode")
	}
	if Interesting("https://youtu.be/abc", ModeOff) {
		t.Error("nothing is offered when watching is off")
	}
	for _, m := range []string{"", ModeMedia, ModeAll, ModeOff} {
		if !ValidMode(m) {
			t.Errorf("%q should be valid", m)
		}
	}
	if ValidMode("sometimes") {
		t.Error("unknown modes must be refused")
	}
}

// fakeClipboard behaves like Windows: a sequence number that changes with every copy.
type fakeClipboard struct {
	mu    sync.Mutex
	seq   uint64
	text  string
	reads int
	noSeq bool // behave like a system without a change counter
}

func (f *fakeClipboard) copy(s string) { f.mu.Lock(); f.seq++; f.text = s; f.mu.Unlock() }
func (f *fakeClipboard) Seq() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.noSeq {
		return 0
	}
	return f.seq
}
func (f *fakeClipboard) Text() (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return f.text, true
}

type collector struct {
	mu    sync.Mutex
	links []string
}

func (c *collector) add(l string) { c.mu.Lock(); c.links = append(c.links, l); c.mu.Unlock() }
func (c *collector) wait(t *testing.T, n int) []string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		got := append([]string(nil), c.links...)
		c.mu.Unlock()
		if len(got) >= n {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.links...)
}

func TestWatcher(t *testing.T) {
	cb := &fakeClipboard{}
	cb.copy("https://youtu.be/already-there-at-launch")
	got := &collector{}
	focused := false
	mode := ModeMedia
	w := &Watcher{Source: cb, OnLink: got.add, Skip: func() bool { return focused }, Mode: func() string { return mode }, Repeat: time.Minute}
	now := time.Unix(1000, 0)
	step := func() { now = now.Add(time.Second); w.Poll(now) }

	step()
	if l := got.wait(t, 0); len(l) != 0 {
		t.Fatalf("what was copied before launch must not be offered: %v", l)
	}
	readsBefore := cb.reads
	step()
	step()
	if cb.reads != readsBefore {
		t.Fatal("with an unchanged sequence number the clipboard must not be read")
	}

	cb.copy("https://youtu.be/first")
	step()
	cb.copy("just some text")
	step()
	cb.copy("https://www.google.com/search?q=x") // not a video page
	step()
	focused = true
	cb.copy("https://youtu.be/copied-inside-helix")
	step()
	focused = false
	cb.copy("https://youtu.be/first") // the same link again, soon after
	step()
	cb.copy("https://cdn.example.com/a.zip")
	step()
	mode = ModeOff
	cb.copy("https://youtu.be/while-off")
	step()

	links := got.wait(t, 2)
	if len(links) != 2 || !contains(links, "https://youtu.be/first") || !contains(links, "https://cdn.example.com/a.zip") {
		t.Fatalf("offered %v, want exactly the first video and the zip", links)
	}

	// After the repeat window the same link may be offered again.
	mode = ModeMedia
	now = now.Add(2 * time.Minute)
	cb.copy("https://youtu.be/first")
	step()
	if links := got.wait(t, 3); len(links) != 3 {
		t.Fatalf("after the repeat window the link should be offered again, got %v", links)
	}
}

func TestWatcherWithoutSequenceNumbers(t *testing.T) {
	cb := &fakeClipboard{noSeq: true}
	got := &collector{}
	w := &Watcher{Source: cb, OnLink: got.add}
	now := time.Unix(0, 0)
	w.Poll(now)
	cb.copy("https://vimeo.com/123456")
	w.Poll(now.Add(time.Second))
	w.Poll(now.Add(2 * time.Second)) // same text: not offered twice
	if l := got.wait(t, 1); len(l) != 1 {
		t.Fatalf("got %v", l)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestTorrentLinks(t *testing.T) {
	m := "magnet:?xt=urn:btih:c12fe1c06bba254a9dc9f519b335aa7c1367a88a&dn=Big+Buck+Bunny"
	if got, ok := FirstLink("  " + m + "\n"); !ok || got != m {
		t.Fatalf("magnet = %q %v", got, ok)
	}
	if _, ok := FirstLink("magnet:?dn=no-id"); ok {
		t.Fatal("a magnet link without an ID was taken")
	}
	if !Interesting(m, ModeMedia) || Interesting(m, ModeOff) {
		t.Fatal("magnet links should pop up in media mode only when not off")
	}
	if !Interesting("https://example.org/files/ubuntu.iso.torrent", ModeMedia) {
		t.Fatal(".torrent links should pop up")
	}
}

func TestLongMagnetLinkIsOffered(t *testing.T) {
	m := "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=Some+Film"
	for i := 0; i < 60; i++ {
		m += "&tr=udp%3A%2F%2Ftracker" + string(rune('a'+i%26)) + ".example.org%3A1337%2Fannounce"
	}
	if len(m) < 3000 {
		t.Fatalf("test link too short: %d", len(m))
	}
	got, ok := FirstLink("  " + m + "\n")
	if !ok || got != m {
		t.Fatalf("a %d-character magnet link was not offered", len(m))
	}
	if !Interesting(got, ModeMedia) {
		t.Fatal("magnet links count in the default mode")
	}
}

func TestMagnetInsideCopiedText(t *testing.T) {
	m := "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=Film&tr=udp%3A%2F%2Ft.example%3A80"
	cases := map[string]bool{
		"Here you go:\n" + m + "\nenjoy": true,
		`<a href="` + m + `">Magnet</a>`: true,
		"(" + m + ").":                   true,
		m + "\n" + m:                     true, // the same one twice
		m + "\nmagnet:?xt=urn:btih:ffffffffffffffffffffffffffffffffffffffff": false,
		"see https://example.com/file.zip for details":                       false,
	}
	for text, want := range cases {
		got, ok := FirstLink(text)
		if ok != want || (want && got != m) {
			t.Errorf("FirstLink(%q) = %q, %v; want ok=%v", text, got, ok, want)
		}
	}
}
