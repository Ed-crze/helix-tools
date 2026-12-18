package manager

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"changeme/internal/category"
	"changeme/internal/torrent"
)

// TorrentBackend downloads torrents and magnet links (aria2). It is
// optional: without one, torrent links are refused with a clear message.
type TorrentBackend interface {
	// Ready returns nil when aria2 is installed, or a video.ErrToolsMissing error.
	Ready() error
	// FetchTorrent gets the .torrent behind a magnet link, web link or file path.
	FetchTorrent(ctx context.Context, link string) ([]byte, *torrent.Meta, error)
	// FetchWeb gets a .torrent from the web with the browser's cookies.
	FetchWeb(ctx context.Context, link string, hdr http.Header) ([]byte, *torrent.Meta, error)
	Download(ctx context.Context, j torrent.Job, on func(torrent.Progress)) error
}

const kindTorrent = "torrent"

var (
	ErrNoTorrents     = errors.New("torrents are not available in this build")
	ErrTorrentInList  = errors.New("this torrent is already in your list")
	errTorrentMissing = errors.New("the torrent's details are missing. Remove it and add the link again")
)

// magnetTimeout is how long to wait for other computers to send a magnet
// link's details before giving up.
const magnetTimeout = 90 * time.Second

// isTorrentLink spots magnet links and .torrent files on this computer.
func isTorrentLink(s string) bool {
	if torrent.IsMagnet(s) {
		return true
	}
	return strings.EqualFold(filepath.Ext(s), ".torrent") && filepath.IsAbs(s)
}

// looksLikeTorrentFile spots web links that serve a .torrent file.
func looksLikeTorrentFile(name, contentType string) bool {
	ct := strings.ToLower(contentType)
	return strings.HasPrefix(ct, "application/x-bittorrent") || strings.EqualFold(filepath.Ext(name), ".torrent")
}

func (m *Manager) torrentDir() string {
	return filepath.Join(filepath.Dir(m.cfg.StatePath), "torrents")
}

func (m *Manager) torrentFile(hash string) string {
	return filepath.Join(m.torrentDir(), hash+".torrent")
}

// inspectTorrent reads a torrent's name and files. web is true for an http(s)
// link to a .torrent file (fetched with the browser's headers, if any).
func (m *Manager) inspectTorrent(ctx context.Context, link string, web bool, ao AddOptions, set Settings) (*Inspection, error) {
	if m.cfg.Torrent == nil {
		return nil, ErrNoTorrents
	}
	if err := m.cfg.Torrent.Ready(); err != nil {
		return nil, err
	}
	var (
		raw  []byte
		meta *torrent.Meta
		err  error
	)
	if web {
		pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		raw, meta, err = m.cfg.Torrent.FetchWeb(pctx, link, ao.Header)
		cancel()
	} else {
		pctx, cancel := context.WithTimeout(ctx, magnetTimeout)
		raw, meta, err = m.cfg.Torrent.FetchTorrent(pctx, link)
		cancel()
	}
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	for _, t := range m.tasks {
		if t.InfoHash == meta.InfoHash && t.State != StateCanceled {
			m.mu.Unlock()
			return nil, ErrTorrentInList
		}
	}
	m.mu.Unlock()

	return m.remember(&pending{
		tor: raw, meta: meta, ao: ao, set: set,
		ins: Inspection{
			Kind: kindTorrent, URL: link, FileName: meta.Name, Title: meta.Name, Size: meta.Total,
			Category: category.Classify(meta.Largest(nil).Path, ""), Resumable: true,
			Files: meta.Files, InfoHash: meta.InfoHash,
		},
	}), nil
}

// newTorrentTask makes the task for a torrent. preset chooses the files
// ("files:0,2"; "" = all).
func (m *Manager) newTorrentTask(p *pending, preset string) (*Task, error) {
	sel, err := torrent.ParseSelection(preset, len(p.meta.Files))
	if err != nil {
		return nil, err
	}
	cat := category.Classify(p.meta.Largest(sel).Path, "")
	dir := p.ao.Dir
	if dir == "" {
		dir = category.Folder(p.set.BaseDir, cat)
	}
	if err := os.MkdirAll(m.torrentDir(), 0o755); err != nil {
		return nil, err
	}
	// Kept so the torrent can continue after the app restarts.
	if err := os.WriteFile(m.torrentFile(p.meta.InfoHash), p.tor, 0o644); err != nil {
		return nil, err
	}
	return &Task{
		ID: newID(), URL: p.ins.URL, FileName: p.meta.Name, Category: cat, Dir: dir,
		Size: p.meta.Size(sel), State: StateQueued, Ranges: true, AddedAt: time.Now(),
		Kind: kindTorrent, Title: p.meta.Name, InfoHash: p.meta.InfoHash, Select: sel,
		FileCount: len(p.meta.Files), Site: torrentSource(p.ins.URL), Header: p.ao.Header,
	}, nil
}

// placeTorrentLocked keeps a torrent from landing on an existing file or
// folder of the same name: aria2 cannot rename a torrent, so it goes into a
// new sub-folder instead ("Name (1)/Name").
func (m *Manager) placeTorrentLocked(t *Task) {
	if unique := m.uniqueNameLocked(t.Dir, t.FileName); unique != t.FileName {
		t.Dir = filepath.Join(t.Dir, unique)
	}
}

func (m *Manager) runTorrent(ctx context.Context, id string) error {
	if m.cfg.Torrent == nil {
		return ErrNoTorrents
	}
	m.mu.Lock()
	t := m.tasks[id]
	if t == nil {
		m.mu.Unlock()
		return errors.New("download was removed")
	}
	file, dir, sel := m.torrentFile(t.InfoHash), t.Dir, append([]int(nil), t.Select...)
	m.mu.Unlock()

	raw, err := os.ReadFile(file)
	if err != nil {
		return errTorrentMissing
	}
	limit := func() int64 {
		m.mu.Lock()
		defer m.mu.Unlock()
		own := int64(0)
		if t := m.tasks[id]; t != nil {
			own = t.SpeedLimit
		}
		return lowest(m.limit.Rate(), own)
	}
	return m.cfg.Torrent.Download(ctx, torrent.Job{Torrent: raw, Dir: dir, Select: sel, Limit: limit},
		func(p torrent.Progress) { m.torrentProgress(id, p) })
}

func (m *Manager) torrentProgress(id string, p torrent.Progress) {
	m.mu.Lock()
	t := m.tasks[id]
	if t == nil {
		m.mu.Unlock()
		return
	}
	t.Downloaded = p.Downloaded
	if p.Total > 0 {
		t.Size = p.Total
	}
	t.Speed, t.ETASeconds = p.Speed, int64(p.ETA.Seconds())
	t.Connections, t.Seeds = p.Peers, p.Seeds
	t.Phase = ""
	if p.Peers == 0 && p.Downloaded < p.Total {
		t.Phase = "Looking for people sharing it…"
	}
	snap := view(t)
	m.mu.Unlock()
	m.changed(snap)
}

// discardTorrent deletes what an unfinished torrent downloaded, with aria2's
// progress file. A finished torrent's files are never touched here.
func discardTorrent(t *Task) {
	if t.FileName == "" || t.Dir == "" || t.State == StateCompleted {
		return
	}
	_ = os.RemoveAll(t.Path())
	_ = os.Remove(t.Path() + ".aria2")
}

// torrentSource is how a torrent link shows as "from" in the interface.
func torrentSource(link string) string {
	if torrent.IsMagnet(link) {
		return "Magnet link"
	}
	if u, err := url.Parse(link); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return filepath.Base(link)
}
