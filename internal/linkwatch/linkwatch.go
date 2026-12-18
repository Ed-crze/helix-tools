// Package linkwatch notices when a downloadable link is copied anywhere on the
// computer, the way IDM's browser grabber does, so Helix Tools can offer it.
package linkwatch

import (
	"context"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"changeme/internal/category"
)

// Which copied links are offered.
const (
	ModeMedia = "media" // video sites and direct file links (the default)
	ModeAll   = "all"   // every web link
	ModeOff   = "off"   // do not watch the clipboard
)

// ValidMode reports whether m is a known mode ("" means the default, ModeMedia).
func ValidMode(m string) bool {
	return m == "" || m == ModeMedia || m == ModeAll || m == ModeOff
}

// FirstLink returns the link when text is a single web address, as it is when
// someone presses "Copy link". A paragraph that merely contains a link is not
// treated as a request to download it.
func FirstLink(text string) (string, bool) {
	t := strings.TrimSpace(text)
	// Magnet links carry their tracker list, so they are often far longer
	// than a web address (5–10 KB is not unusual).
	if isMagnet(t) && len(t) <= 64<<10 && !strings.ContainsAny(t, " \t\r\n") {
		return t, true
	}
	if m, ok := onlyMagnet(t); ok {
		return m, true
	}
	if t == "" || len(t) > 2048 || strings.ContainsAny(t, " \t\r\n") {
		return "", false
	}
	u, err := url.Parse(t)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", false
	}
	return t, true
}

// onlyMagnet finds the magnet link in copied text that holds exactly one,
// such as a forum post or chat message with the link in it. A magnet link is
// unmistakable, unlike a web address in a paragraph, which may just be a
// reference.
func onlyMagnet(text string) (string, bool) {
	if len(text) > 256<<10 || !strings.Contains(strings.ToLower(text), "magnet:?") {
		return "", false
	}
	found := ""
	for _, f := range strings.FieldsFunc(text, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '"' || r == '\'' || r == '<' || r == '>'
	}) {
		i := strings.Index(strings.ToLower(f), "magnet:?")
		if i < 0 {
			continue
		}
		m := strings.TrimRight(f[i:], ".,;)]")
		if !isMagnet(m) || len(m) > 64<<10 {
			continue
		}
		if found != "" && found != m {
			return "", false // several torrents: not a request for one
		}
		found = m
	}
	return found, found != ""
}

// isMagnet spots a torrent's magnet link (magnet:?xt=urn:btih:…).
func isMagnet(s string) bool {
	return len(s) > 20 && strings.EqualFold(s[:8], "magnet:?") && strings.Contains(strings.ToLower(s), "xt=urn:btih:")
}

// Interesting decides whether a copied link should be offered in this mode.
func Interesting(link, mode string) bool {
	if mode == ModeOff {
		return false
	}
	if isMagnet(link) {
		return true
	}
	u, err := url.Parse(link)
	if err != nil || u.Host == "" {
		return false
	}
	if mode == ModeAll {
		return true
	}
	return isVideoPage(u) || isFile(u)
}

// isVideoPage recognises pages on the big video and audio sites that point at
// one video or track, not a home page, channel or search.
func isVideoPage(u *url.URL) bool {
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	host = strings.TrimPrefix(host, "m.")
	p := strings.ToLower(u.Path)
	switch host {
	case "youtube.com", "music.youtube.com":
		return p == "/watch" || strings.HasPrefix(p, "/shorts/") || strings.HasPrefix(p, "/live/") || strings.HasPrefix(p, "/embed/")
	case "youtu.be":
		return len(p) > 1
	case "vimeo.com":
		return len(p) > 1 && strings.Trim(p, "/0123456789") == ""
	case "tiktok.com":
		return strings.Contains(p, "/video/")
	case "instagram.com":
		return strings.HasPrefix(p, "/reel/") || strings.HasPrefix(p, "/reels/") || strings.HasPrefix(p, "/p/") || strings.HasPrefix(p, "/tv/")
	case "facebook.com":
		return strings.Contains(p, "/videos/") || strings.HasPrefix(p, "/watch") || strings.HasPrefix(p, "/reel/")
	case "fb.watch", "v.redd.it", "dai.ly":
		return len(p) > 1
	case "x.com", "twitter.com":
		return strings.Contains(p, "/status/")
	case "dailymotion.com":
		return strings.HasPrefix(p, "/video/")
	case "twitch.tv":
		return strings.HasPrefix(p, "/videos/") || strings.Contains(p, "/clip/")
	case "clips.twitch.tv":
		return len(p) > 1
	case "soundcloud.com":
		return strings.Count(strings.Trim(p, "/"), "/") >= 1 // artist/track
	case "rumble.com":
		return strings.HasPrefix(p, "/v")
	case "bilibili.com":
		return strings.HasPrefix(p, "/video/")
	}
	return strings.HasSuffix(host, ".bandcamp.com") && strings.HasPrefix(p, "/track/")
}

// isFile recognises a direct link to a file by its extension (zip, mp4, pdf…).
// Web pages (.html, .php, …) are not files for this purpose.
func isFile(u *url.URL) bool {
	name := path.Base(u.Path)
	if name == "/" || name == "." || !strings.Contains(name, ".") {
		return false
	}
	return strings.EqualFold(path.Ext(name), ".torrent") || category.Classify(name, "") != category.Other
}

// ------------------------------------------------------------------ watcher

// Source reads the clipboard. Seq returns a number that changes whenever the
// clipboard changes (0 if the system has none, in which case Text is compared).
type Source interface {
	Seq() uint64
	Text() (string, bool)
}

// Watcher polls the clipboard and reports newly copied links.
type Watcher struct {
	Source   Source
	Mode     func() string // ModeMedia, ModeAll or ModeOff; asked on every change
	Skip     func() bool   // true while links should be ignored (Helix itself is focused)
	OnLink   func(link string)
	Interval time.Duration // default 600 ms
	Repeat   time.Duration // the same link is not offered twice within this; default 20 s

	mu       sync.Mutex
	started  bool
	lastSeq  uint64
	lastText string
	recent   map[string]time.Time
}

// Run polls until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	iv := w.Interval
	if iv <= 0 {
		iv = 600 * time.Millisecond
	}
	tick := time.NewTicker(iv)
	defer tick.Stop()
	w.Poll(time.Now())
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			w.Poll(now)
		}
	}
}

// Poll checks the clipboard once. The first call only records what is there
// already: a link copied before Helix Tools started is not offered.
func (w *Watcher) Poll(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.recent == nil {
		w.recent = map[string]time.Time{}
	}

	seq := w.Source.Seq()
	if w.started && seq != 0 && seq == w.lastSeq {
		return // nothing changed: the clipboard is not even read
	}
	text, ok := w.Source.Text()
	if !ok {
		text = ""
	}
	first := !w.started
	changed := text != w.lastText
	w.started, w.lastSeq, w.lastText = true, seq, text
	if first || !changed {
		return
	}

	link, ok := FirstLink(text)
	if !ok || (w.Skip != nil && w.Skip()) {
		return
	}
	mode := ModeMedia
	if w.Mode != nil && w.Mode() != "" {
		mode = w.Mode()
	}
	if !Interesting(link, mode) {
		return
	}
	repeat := w.Repeat
	if repeat <= 0 {
		repeat = 20 * time.Second
	}
	for l, at := range w.recent {
		if now.Sub(at) > repeat {
			delete(w.recent, l)
		}
	}
	if _, seen := w.recent[link]; seen {
		return
	}
	w.recent[link] = now
	if w.OnLink != nil {
		go w.OnLink(link) // checking a link takes seconds; never block the watcher
	}
}
