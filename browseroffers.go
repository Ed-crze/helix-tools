package main

import (
	"context"
	"net/http"
	"sync"
	"time"

	"changeme/internal/bridge"
)

// browserOffers remembers, for links the browser extension sent, what the
// browser knew about them: its cookies, the page the link was on and the
// browser's name. Many download sites only serve the file with those. They
// are kept in memory only, for a while, and never written to disk.
type browserOffers struct {
	mu sync.Mutex
	m  map[string]browserOffer
}

type browserOffer struct {
	header   http.Header
	fileName string
	at       time.Time
}

const browserOfferTTL = 30 * time.Minute

func (b *browserOffers) remember(o bridge.Offer) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.m == nil {
		b.m = map[string]browserOffer{}
	}
	for k, v := range b.m {
		if time.Since(v.at) > browserOfferTTL {
			delete(b.m, k)
		}
	}
	b.m[o.URL] = browserOffer{header: o.Header(), fileName: o.FileName, at: time.Now()}
}

// lookup returns what the browser sent with this link, if it sent it recently.
func (b *browserOffers) lookup(url string) (http.Header, string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	v, ok := b.m[url]
	if !ok || time.Since(v.at) > browserOfferTTL {
		return nil, "", false
	}
	return v.header.Clone(), v.fileName, true
}

// inspectForBrowser checks a link for the quality panel the extension shows
// in the page. The window stays where it is.
func (s *DownloadService) inspectForBrowser(ctx context.Context, o bridge.Offer) bridge.Inspection {
	s.browser.remember(o)
	info := s.inspect(ctx, o.URL)
	out := bridge.Inspection{
		Token: info.Token, Kind: info.Kind, Title: info.Title, Uploader: info.Uploader, Site: info.Site, Thumbnail: info.Thumbnail,
		DurationSec: info.DurationSec, FileName: info.FileName, Size: info.Size, Error: info.Error, Code: info.Code,
	}
	for _, op := range info.Options {
		out.Options = append(out.Options, bridge.Option{Preset: op.Preset, Label: op.Label, Detail: op.Detail, Size: op.Size, Audio: op.Audio})
	}
	return out
}

// startForBrowser starts a download chosen in the page's quality panel. It
// appears in the list like any other, without bringing the window forward.
func (s *DownloadService) startForBrowser(token, preset string) bridge.Started {
	t, err := s.mgr.StartInspected(token, preset)
	if err != nil {
		return bridge.Started{Error: err.Error()}
	}
	s.openWindowIfWanted(t.ID)
	return bridge.Started{ID: t.ID, FileName: t.FileName}
}
