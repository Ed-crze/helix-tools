// Package bridge lets the Helix Tools browser extension hand links to the
// app. It is a tiny web server that listens only on this computer
// (127.0.0.1) and only answers the extension:
//
//   - requests must come from a browser extension (Origin chrome-extension://
//     or moz-extension://). Web pages cannot fake that header, so a website
//     cannot send downloads to Helix Tools;
//   - the Host must be 127.0.0.1 or localhost, which stops DNS-rebinding
//     tricks from websites;
//   - an offered link only opens the download popup; nothing starts until the
//     user presses Download.
package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Ports are tried in order; the extension looks for the app on the same list.
var Ports = []int{47621, 47622, 47623, 47624, 47625}

// AppName is what /v1/ping answers, so the extension knows it found us.
const AppName = "Helix Tools"

// Offer is a link the extension sends.
type Offer struct {
	URL       string `json:"url"`
	Referrer  string `json:"referrer"`
	Cookies   string `json:"cookies"`   // the site's cookies, for downloads that need a sign-in
	UserAgent string `json:"userAgent"` // some sites only serve the browser that asked
	FileName  string `json:"fileName"`  // the name the browser would have used, if known
	Source    string `json:"source"`    // "download" (caught), "link", "media", "page" or "video"
}

// Header turns the browser details into request headers for the download.
func (o Offer) Header() http.Header {
	h := http.Header{}
	if o.Cookies != "" {
		h.Set("Cookie", o.Cookies)
	}
	if strings.HasPrefix(o.Referrer, "http://") || strings.HasPrefix(o.Referrer, "https://") {
		h.Set("Referer", o.Referrer)
	}
	if o.UserAgent != "" {
		h.Set("User-Agent", o.UserAgent)
	}
	return h
}

// Option is one quality the browser can offer for a link.
type Option struct {
	Preset string `json:"preset"` // pass back to Start
	Label  string `json:"label"`  // "1080p", "MP3"
	Detail string `json:"detail"` // "MP4", "Audio only"
	Size   int64  `json:"size"`   // estimated bytes, 0 when unknown
	Audio  bool   `json:"audio"`
}

// Inspection is what the app found out about a link, for the quality panel
// the extension shows in the page. Problems are reported in Error and Code.
type Inspection struct {
	Token       string   `json:"token"` // pass to Start
	Kind        string   `json:"kind"`  // "file" or "video"
	Title       string   `json:"title"`
	Uploader    string   `json:"uploader"`
	Site        string   `json:"site"`
	Thumbnail   string   `json:"thumbnail"`
	DurationSec float64  `json:"durationSec"`
	FileName    string   `json:"fileName"`
	Size        int64    `json:"size"` // plain files; -1 when unknown
	Options     []Option `json:"options"`
	Error       string   `json:"error"`
	Code        string   `json:"code"` // "tools-missing", "sign-in", "cookies"
}

// Started says what Start did.
type Started struct {
	ID       string `json:"id"`
	FileName string `json:"fileName"`
	Error    string `json:"error"`
}

type Server struct {
	Version string
	// OnOffer is called for each accepted link: the app comes forward with its
	// download popup. It must not block for long.
	OnOffer func(Offer)
	// Inspect checks a link in the background (it may take a while for videos).
	Inspect func(ctx context.Context, o Offer) Inspection
	// Start begins the download of an inspected link at once, without the window.
	Start func(token, preset string) Started
	// Open brings the app forward to fix something: "setup" (the video tools)
	// or "sign-in" (YouTube's "are you a bot?" check); detail explains it.
	Open func(reason, detail string)

	seen atomic.Bool // the extension has talked to us

	mu     sync.Mutex
	recent map[string]time.Time // url → when it was last offered
	times  []time.Time          // when the last offers arrived, for the rate limit
	port   int
	srv    *http.Server
}

const (
	maxBody        = 64 << 10
	repeatAfter    = 3 * time.Second // the same link twice within this is one click
	burst          = 20              // requests allowed per minute
	inspectTimeout = 2 * time.Minute
)

// Listen listens on the first free port of Ports and serves until ctx ends.
// It returns the port, or an error when every port is taken.
func (s *Server) Listen(ctx context.Context) (int, error) {
	var ln net.Listener
	var err error
	for _, p := range Ports {
		ln, err = net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
		if err == nil {
			s.mu.Lock()
			s.port = p
			s.mu.Unlock()
			break
		}
	}
	if ln == nil {
		return 0, fmt.Errorf("the browser extension cannot connect: ports %d-%d are all in use (%w)", Ports[0], Ports[len(Ports)-1], err)
	}
	s.srv = &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      inspectTimeout + 15*time.Second, // checking a video can take a while
	}
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.srv.Shutdown(shut)
	}()
	go func() { _ = s.srv.Serve(ln) }()
	return s.Port(), nil
}

// Port is the port the server listens on (0 before Start).
func (s *Server) Port() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.port
}

// Seen reports whether a browser extension has talked to the app since it started.
func (s *Server) Seen() bool { return s.seen.Load() }

// Handler serves the bridge. Exposed for tests.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/ping", s.ping)
	mux.HandleFunc("/v1/offer", s.offer)
	mux.HandleFunc("/v1/inspect", s.inspect)
	mux.HandleFunc("/v1/start", s.start)
	mux.HandleFunc("/v1/open", s.open)
	return s.guard(mux)
}

// IsExtensionOrigin reports whether a request came from a browser extension.
func IsExtensionOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	switch u.Scheme {
	case "chrome-extension", "moz-extension", "extension", "safari-web-extension":
		return true
	}
	return false
}

func localHost(host string) bool {
	h, _, err := net.SplitHostPort(host)
	if err != nil {
		h = host
	}
	return h == "127.0.0.1" || h == "localhost" || h == "[::1]" || h == "::1"
}

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !localHost(r.Host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		origin := r.Header.Get("Origin")
		switch {
		case IsExtensionOrigin(origin):
			s.seen.Store(true)
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.Header().Set("Vary", "Origin")
		case origin == "" && r.Method == http.MethodGet && r.URL.Path == "/v1/ping":
			// A ping without an Origin (some browsers omit it on GET) only
			// tells the caller the app is running.
		default:
			http.Error(w, "only the Helix Tools browser extension may use this", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) ping(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "use GET", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"app": AppName, "version": s.Version, "api": 1})
}

// ErrRateLimited means too many links arrived in a short time.
var ErrRateLimited = errors.New("too many links at once, wait a moment")

// readJSON decodes a POSTed JSON body into v, answering the error itself.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return false
	}
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		http.Error(w, "send JSON", http.StatusUnsupportedMediaType)
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return false
	}
	return true
}

// readOffer reads and checks a link sent by the extension.
func readOffer(w http.ResponseWriter, r *http.Request) (Offer, bool) {
	var o Offer
	if !readJSON(w, r, &o) {
		return o, false
	}
	o.URL = strings.TrimSpace(o.URL)
	if isMagnet(o.URL) {
		o.FileName, o.UserAgent, o.Cookies = "", "", "" // nothing to send to a website
		return o, true
	}
	u, err := url.Parse(o.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "only web links (http or https) and magnet links can be downloaded"})
		return o, false
	}
	o.FileName = strings.TrimSpace(o.FileName)
	if len(o.UserAgent) > 512 {
		o.UserAgent = ""
	}
	return o, true
}

func (s *Server) offer(w http.ResponseWriter, r *http.Request) {
	o, ok := readOffer(w, r)
	if !ok {
		return
	}
	switch dup, err := s.admit(o.URL, time.Now()); {
	case err != nil:
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": err.Error()})
		return
	case dup:
		writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
		return
	}
	if s.OnOffer != nil {
		s.OnOffer(o)
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

func (s *Server) inspect(w http.ResponseWriter, r *http.Request) {
	o, ok := readOffer(w, r)
	if !ok {
		return
	}
	if err := s.limit(time.Now()); err != nil {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": err.Error()})
		return
	}
	if s.Inspect == nil {
		http.Error(w, "not available", http.StatusNotImplemented)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), inspectTimeout)
	defer cancel()
	writeJSON(w, http.StatusOK, s.Inspect(ctx, o))
}

func (s *Server) start(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token  string `json:"token"`
		Preset string `json:"preset"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Token == "" || len(in.Token) > 64 || len(in.Preset) > 16 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if s.Start == nil {
		http.Error(w, "not available", http.StatusNotImplemented)
		return
	}
	res := s.Start(in.Token, in.Preset)
	status := http.StatusOK
	if res.Error != "" {
		status = http.StatusUnprocessableEntity
	}
	writeJSON(w, status, res)
}

func (s *Server) open(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reason string `json:"reason"`
		Detail string `json:"detail"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	switch in.Reason {
	case "", "setup", "sign-in":
	default:
		http.Error(w, "unknown reason", http.StatusBadRequest)
		return
	}
	if len(in.Detail) > 1000 {
		in.Detail = in.Detail[:1000]
	}
	if s.Open != nil {
		s.Open(in.Reason, in.Detail)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// limit applies the rate limit only.
func (s *Server) limit(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.limitLocked(now)
}

func (s *Server) limitLocked(now time.Time) error {
	keep := s.times[:0]
	for _, t := range s.times {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	s.times = keep
	if len(s.times) >= burst {
		return ErrRateLimited
	}
	s.times = append(s.times, now)
	return nil
}

// admit applies the duplicate check and the rate limit.
func (s *Server) admit(link string, now time.Time) (duplicate bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recent == nil {
		s.recent = map[string]time.Time{}
	}
	for k, t := range s.recent {
		if now.Sub(t) > repeatAfter {
			delete(s.recent, k)
		}
	}
	if _, ok := s.recent[link]; ok {
		return true, nil
	}
	if err := s.limitLocked(now); err != nil {
		return false, err
	}
	s.recent[link] = now
	return false, nil
}

// isMagnet spots a torrent's magnet link, which the extension may send too.
func isMagnet(s string) bool {
	return len(s) > 20 && len(s) < 8192 && strings.EqualFold(s[:8], "magnet:?") && strings.Contains(strings.ToLower(s), "xt=urn:btih:")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
