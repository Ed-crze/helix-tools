package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const ext = "chrome-extension://abcdefghijklmnopabcdefghijklmnop"

type got struct {
	mu     sync.Mutex
	offers []Offer
}

func (g *got) add(o Offer) { g.mu.Lock(); g.offers = append(g.offers, o); g.mu.Unlock() }
func (g *got) n() int      { g.mu.Lock(); defer g.mu.Unlock(); return len(g.offers) }

func do(t *testing.T, h http.Handler, method, path, origin, host, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = host
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestOfferFromTheExtension(t *testing.T) {
	g := &got{}
	srv := &Server{Version: "1.2.3", OnOffer: g.add}
	h := srv.Handler()
	if srv.Seen() {
		t.Fatal("seen before any request")
	}

	rec := do(t, h, "GET", "/v1/ping", ext, "127.0.0.1:47621", "")
	var ping map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &ping)
	if rec.Code != 200 || ping["app"] != AppName || ping["version"] != "1.2.3" {
		t.Fatalf("ping = %d %v", rec.Code, ping)
	}
	if !srv.Seen() {
		t.Fatal("the extension's ping was not noticed")
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != ext {
		t.Fatal("no CORS header for the extension")
	}

	body := `{"url":" https://cdn.example.com/setup.exe ","referrer":"https://example.com/downloads","cookies":"session=abc","userAgent":"Mozilla/5.0 Test","source":"download"}`
	rec = do(t, h, "POST", "/v1/offer", ext, "127.0.0.1:47621", body)
	if rec.Code != http.StatusAccepted || g.n() != 1 {
		t.Fatalf("offer = %d, %d offers", rec.Code, g.n())
	}
	o := g.offers[0]
	hdr := o.Header()
	if o.URL != "https://cdn.example.com/setup.exe" || hdr.Get("Cookie") != "session=abc" || hdr.Get("Referer") != "https://example.com/downloads" || hdr.Get("User-Agent") != "Mozilla/5.0 Test" {
		t.Fatalf("offer = %+v, header = %v", o, hdr)
	}

	// Firefox extensions work too.
	rec = do(t, h, "POST", "/v1/offer", "moz-extension://5b3c1f1e-1111-2222-3333-444455556666", "localhost:47621", `{"url":"https://youtu.be/abc"}`)
	if rec.Code != http.StatusAccepted || g.n() != 2 {
		t.Fatalf("firefox offer = %d", rec.Code)
	}
}

func TestWebsitesAreRefused(t *testing.T) {
	g := &got{}
	h := (&Server{OnOffer: g.add}).Handler()
	cases := []struct{ name, method, path, origin, host string }{
		{"a website posting", "POST", "/v1/offer", "https://evil.example", "127.0.0.1:47621"},
		{"a website pinging", "GET", "/v1/ping", "https://evil.example", "127.0.0.1:47621"},
		{"no origin posting", "POST", "/v1/offer", "", "127.0.0.1:47621"},
		{"null origin", "POST", "/v1/offer", "null", "127.0.0.1:47621"},
		{"DNS rebinding", "POST", "/v1/offer", ext, "evil.example:47621"},
		{"file page", "POST", "/v1/offer", "file://", "127.0.0.1:47621"},
	}
	for _, c := range cases {
		rec := do(t, h, c.method, c.path, c.origin, c.host, `{"url":"https://x.example/a.zip"}`)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", c.name, rec.Code)
		}
	}
	if g.n() != 0 {
		t.Fatal("a refused request got through")
	}
	// A plain ping (no Origin) is allowed: it only says the app is running.
	if rec := do(t, h, "GET", "/v1/ping", "", "127.0.0.1:47621", ""); rec.Code != 200 {
		t.Fatalf("plain ping = %d", rec.Code)
	}
}

func TestBadOffers(t *testing.T) {
	g := &got{}
	h := (&Server{OnOffer: g.add}).Handler()
	for _, body := range []string{
		`{"url":"javascript:alert(1)"}`,
		`{"url":"file:///C:/Windows/win.ini"}`,
		`{"url":"blob:https://x.example/123"}`,
		`{"url":""}`,
		`not json`,
		`{"url":"https://x.example/` + strings.Repeat("a", maxBody) + `"}`,
	} {
		if rec := do(t, h, "POST", "/v1/offer", ext, "127.0.0.1:47621", body); rec.Code < 400 {
			t.Errorf("%.40q accepted (%d)", body, rec.Code)
		}
	}
	if rec := do(t, h, "GET", "/v1/offer", ext, "127.0.0.1:47621", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET offer = %d", rec.Code)
	}
	if g.n() != 0 {
		t.Fatal("a bad offer got through")
	}
	// Magnet links are welcome.
	mg := "magnet:?xt=urn:btih:c12fe1c06bba254a9dc9f519b335aa7c1367a88a&dn=x"
	if rec := do(t, h, "POST", "/v1/offer", ext, "127.0.0.1:47621", `{"url":"`+mg+`","cookies":"a=b"}`); rec.Code != http.StatusAccepted || g.n() != 1 || g.offers[0].URL != mg || g.offers[0].Cookies != "" {
		t.Fatalf("magnet offer = %d %+v", rec.Code, g.offers)
	}
	// Only http(s) referrers become a Referer header.
	if h := (Offer{Referrer: "chrome://newtab"}).Header(); h.Get("Referer") != "" {
		t.Fatal("non-web referrer passed on")
	}
}

func TestDoubleClicksAndFloods(t *testing.T) {
	s := &Server{}
	now := time.Now()
	if dup, err := s.admit("https://a.example/1", now); dup || err != nil {
		t.Fatal("first offer refused")
	}
	if dup, _ := s.admit("https://a.example/1", now.Add(time.Second)); !dup {
		t.Fatal("double click counted twice")
	}
	if dup, _ := s.admit("https://a.example/1", now.Add(5*time.Second)); dup {
		t.Fatal("the same link later was ignored")
	}
	var err error
	for i := 0; i < burst; i++ {
		_, err = s.admit(fmt.Sprintf("https://a.example/f%d", i), now.Add(6*time.Second))
	}
	if err != ErrRateLimited {
		t.Fatalf("flood not limited: %v", err)
	}
	if _, err := s.admit("https://a.example/later", now.Add(2*time.Minute)); err != nil {
		t.Fatal("limit did not reset")
	}
}

func TestStartPicksAFreePort(t *testing.T) {
	// Take the first port, if we can, to see the server move to the next one.
	if l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", Ports[0])); err == nil {
		defer l.Close()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &Server{Version: "t"}
	port, err := s.Listen(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if port == Ports[0] {
		t.Fatalf("used a taken port %d", port)
	}
	req, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/v1/ping", port), nil)
	req.Header.Set("Origin", ext)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(b), AppName) {
		t.Fatalf("ping = %s", b)
	}
	cancel()
	time.Sleep(100 * time.Millisecond)
	if _, err := http.DefaultClient.Do(req); err == nil {
		t.Fatal("still serving after stop")
	}
}

func TestInspectAndStartWithoutTheWindow(t *testing.T) {
	var gotOffer Offer
	var started [2]string
	var opened [2]string
	srv := &Server{
		OnOffer: func(Offer) { t.Error("the window was asked to come forward") },
		Inspect: func(ctx context.Context, o Offer) Inspection {
			if _, ok := ctx.Deadline(); !ok {
				t.Error("no time limit on the check")
			}
			gotOffer = o
			return Inspection{Token: "tok1", Kind: "video", Title: "A video", Options: []Option{{Preset: "720", Label: "720p", Detail: "MP4", Size: 5 << 20}}}
		},
		Start: func(token, preset string) Started {
			started = [2]string{token, preset}
			if token != "tok1" {
				return Started{Error: "that link check has expired, paste the link again"}
			}
			return Started{ID: "d1", FileName: "A video.mp4"}
		},
		Open: func(reason, detail string) { opened = [2]string{reason, detail} },
	}
	h := srv.Handler()

	rec := do(t, h, "POST", "/v1/inspect", ext, "127.0.0.1:47621", `{"url":"https://www.youtube.com/watch?v=x","cookies":"a=b"}`)
	var ins Inspection
	_ = json.Unmarshal(rec.Body.Bytes(), &ins)
	if rec.Code != 200 || ins.Token != "tok1" || len(ins.Options) != 1 || ins.Options[0].Label != "720p" || gotOffer.Header().Get("Cookie") != "a=b" {
		t.Fatalf("inspect = %d %+v (offer %+v)", rec.Code, ins, gotOffer)
	}
	// Checking the same link again is allowed (no double-click rule here).
	if rec := do(t, h, "POST", "/v1/inspect", ext, "127.0.0.1:47621", `{"url":"https://www.youtube.com/watch?v=x"}`); rec.Code != 200 {
		t.Fatalf("second inspect = %d", rec.Code)
	}

	rec = do(t, h, "POST", "/v1/start", ext, "127.0.0.1:47621", `{"token":"tok1","preset":"720"}`)
	var st Started
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if rec.Code != 200 || st.ID != "d1" || started != [2]string{"tok1", "720"} {
		t.Fatalf("start = %d %+v %v", rec.Code, st, started)
	}
	rec = do(t, h, "POST", "/v1/start", ext, "127.0.0.1:47621", `{"token":"old","preset":"720"}`)
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(st.Error, "expired") {
		t.Fatalf("expired start = %d %+v", rec.Code, st)
	}
	if rec := do(t, h, "POST", "/v1/start", ext, "127.0.0.1:47621", `{"token":""}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty token = %d", rec.Code)
	}

	if rec := do(t, h, "POST", "/v1/open", ext, "127.0.0.1:47621", `{"reason":"sign-in","detail":"bot check"}`); rec.Code != 200 || opened != [2]string{"sign-in", "bot check"} {
		t.Fatalf("open = %d %v", rec.Code, opened)
	}
	if rec := do(t, h, "POST", "/v1/open", ext, "127.0.0.1:47621", `{"reason":"format-disk"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown open reason = %d", rec.Code)
	}

	// Websites still cannot use any of it.
	for _, p := range []string{"/v1/inspect", "/v1/start", "/v1/open"} {
		if rec := do(t, h, "POST", p, "https://evil.example", "127.0.0.1:47621", `{"url":"https://x.example/a","token":"tok1"}`); rec.Code != http.StatusForbidden {
			t.Errorf("website on %s = %d", p, rec.Code)
		}
	}
}
