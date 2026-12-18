// Package manager runs many downloads at once, like IDM's main window:
// a queue with a limit on simultaneous downloads, pause / resume / cancel,
// automatic category folders, and a saved list that survives restarts.
//
// It knows nothing about Wails or the UI. The UI layer calls its methods and
// listens to Config.OnChange.
package manager

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"changeme/internal/category"
	"changeme/internal/convert"
	"changeme/internal/engine"
	"changeme/internal/linkwatch"
	"changeme/internal/torrent"
	"changeme/internal/video"
)

type State string

const (
	StateQueued      State = "queued"
	StateDownloading State = "downloading"
	StatePaused      State = "paused"
	StateCompleted   State = "completed"
	StateFailed      State = "failed"
	StateCanceled    State = "canceled"
)

var (
	ErrNotFound          = errors.New("download not found")
	ErrInspectionExpired = errors.New("that link check has expired, paste the link again")
)

// ErrWebPage is returned for links that open a web page instead of a file.
var ErrWebPage = errors.New("that link is a web page, not a file. Video sites like YouTube need the video downloader, which is not built in yet")

// isWebPage reports whether the server answered with an HTML page that is not
// marked as a download. Saving that would just store the site's HTML.
func isWebPage(info *engine.Info) bool {
	ct := strings.ToLower(strings.TrimSpace(info.ContentType))
	return (strings.HasPrefix(ct, "text/html") || strings.HasPrefix(ct, "application/xhtml")) && !info.Attachment
}

// Task is one entry in the download list. The JSON tags are what the UI sees.
type Task struct {
	ID          string            `json:"id"`
	URL         string            `json:"url"`
	FileName    string            `json:"fileName"`
	Category    category.Category `json:"category"`
	Dir         string            `json:"dir"`
	Size        int64             `json:"size"` // -1 if unknown
	Downloaded  int64             `json:"downloaded"`
	Speed       float64           `json:"speed"` // bytes per second
	ETASeconds  int64             `json:"etaSeconds"`
	State       State             `json:"state"`
	Error       string            `json:"error,omitempty"`
	ErrorCode   string            `json:"errorCode,omitempty"` // "sign-in" or "cookies": a problem the user can fix
	Connections int               `json:"connections"`
	Ranges      bool              `json:"ranges"`
	ETag        string            `json:"etag,omitempty"`
	AddedAt     time.Time         `json:"addedAt"`
	CompletedAt *time.Time        `json:"completedAt,omitempty"`

	// Video downloads (YouTube and similar) carry extra details.
	Kind      string `json:"kind,omitempty"` // "" or "file" for plain files, "video" for yt-dlp downloads
	Title     string `json:"title,omitempty"`
	Thumbnail string `json:"thumbnail,omitempty"`
	Preset    string `json:"preset,omitempty"` // best | 1080 | 720 | 480 | 360 | mp3 | m4a
	Site      string `json:"site,omitempty"`
	Streams   int    `json:"streams,omitempty"` // 2 = video and audio fetched separately
	Phase     string `json:"phase,omitempty"`   // "Merging video and audio…" while ffmpeg works

	// Conversions (Kind "convert") turn a file on disk into another format.
	Source   string  `json:"source,omitempty"`   // the original file
	Format   string  `json:"format,omitempty"`   // mp3, m4a, mp4… (see convert.Formats)
	Quality  string  `json:"quality,omitempty"`  // high, standard, small, same, smaller, smallest, or ""
	Progress float64 `json:"progress,omitempty"` // 0 to 1
	SpeedX   float64 `json:"speedX,omitempty"`   // 2.5 = two and a half times faster than playback

	// SpeedLimit caps this download (bytes per second, 0 = none), on top of
	// the overall limit in Settings.
	SpeedLimit int64 `json:"speedLimit,omitempty"`
	// Torrents (Kind "torrent"). The .torrent itself is kept in the app's
	// folder under its info hash.
	InfoHash  string `json:"infoHash,omitempty"`
	Select    []int  `json:"select,omitempty"`    // files chosen (0-based); empty = all
	FileCount int    `json:"fileCount,omitempty"` // files in the torrent
	Seeds     int    `json:"seeds,omitempty"`     // connected computers that have everything

	// Later marks downloads waiting for the scheduler ("Download later").
	Later bool `json:"later,omitempty"`
	// Segments pictures which parts of the file have arrived (see
	// engine.ResumeState.Map). Filled in for the interface only.
	Segments string `json:"segments,omitempty"`

	// Resume is saved to disk but hidden from the UI (see view()).
	Resume *engine.ResumeState `json:"resume,omitempty"`
	// Header (Referer, Cookie...) is kept in memory only: cookies should not
	// be written to disk in plain text. Browser integration will revisit this.
	Header http.Header `json:"-"`
}

// Path is where the finished file is saved.
func (t Task) Path() string { return filepath.Join(t.Dir, t.FileName) }

// VideoBackend downloads from video sites. It is optional: without one the
// manager only handles direct file links.
type VideoBackend interface {
	// Ready returns nil when the needed programs are installed.
	Ready() error
	Inspect(ctx context.Context, url string) (*video.Details, error)
	Download(ctx context.Context, j video.Job, on func(video.Progress)) (string, error)
}

const kindVideo = "video"

type Config struct {
	Video       VideoBackend   // optional
	Convert     Converter      // optional
	Torrent     TorrentBackend // optional
	SignIn      string         // browser whose sign-in video downloads may use (see video.Browsers); "" = none
	WatchLinks  string         // copied links that open the download popup: linkwatch.ModeMedia (default), ModeAll or ModeOff
	BaseDir     string         // root folder; default ~/Downloads/Helix Tools
	StatePath   string         // saved list; default <config dir>/HelixTools/downloads.json
	MaxActive   int            // simultaneous downloads; default 3
	Connections int            // connections per download; default 8
	SpeedLimit  int64          // overall speed limit, bytes per second; 0 = none
	Windows     bool           // open a progress window for each new download
	Schedule    Schedule       // when "Download later" items start and stop
	OnChange    func(Task)     // called when a task changes; never with locks held
	OnRemove    func(string)   // called with the id after a task is removed; never with locks held
	// OnScheduleDone is called when a scheduled run has finished and the
	// schedule says to shut the computer down.
	OnScheduleDone func()
	Now            func() time.Time // the clock (tests replace it)
}

// AddOptions are optional overrides for Add.
type AddOptions struct {
	Preset      string // quality for video links: best, 1080, 720, 480, 360, mp3, m4a
	Dir         string
	FileName    string
	Connections int
	Header      http.Header
}

type why int

const (
	whyNone why = iota
	whyPause
	whyCancel
	whyRemove
)

type run struct {
	cancel context.CancelFunc
	why    why
}

type Manager struct {
	cfg    Config
	client *http.Client
	limit  *engine.Limiter            // the overall speed limit
	limits map[string]*engine.Limiter // each running download's own limit
	sched  schedRun

	mu    sync.Mutex
	tasks map[string]*Task
	order []string
	runs  map[string]*run
	pend  map[string]*pending // inspected links waiting for the user to press Download
	// inflight are links being checked right now
	inflight map[string]*inspectCall
	wg       sync.WaitGroup

	dirty    atomic.Bool
	saveMu   sync.Mutex
	quit     chan struct{}
	quitOnce sync.Once
	saverWG  sync.WaitGroup
}

// New loads the saved list (if any), starts the background saver, and
// resumes anything that was waiting in the queue.
func New(cfg Config) (*Manager, error) {
	if cfg.BaseDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		cfg.BaseDir = filepath.Join(home, "Downloads", "Helix Tools")
	}
	if cfg.StatePath == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		cfg.StatePath = filepath.Join(dir, "HelixTools", "downloads.json")
	}
	if cfg.MaxActive <= 0 {
		cfg.MaxActive = 3
	}
	if cfg.Connections <= 0 {
		cfg.Connections = 8
	}
	m := &Manager{
		cfg:      cfg,
		client:   engine.NewClient(32),
		limit:    engine.NewLimiter(0),
		limits:   map[string]*engine.Limiter{},
		tasks:    map[string]*Task{},
		runs:     map[string]*run{},
		pend:     map[string]*pending{},
		inflight: map[string]*inspectCall{},
		quit:     make(chan struct{}),
	}
	if m.cfg.Now == nil {
		m.cfg.Now = time.Now
	}
	if err := m.load(); err != nil {
		return nil, err
	}
	m.limit.SetRate(m.cfg.SpeedLimit)
	m.saverWG.Add(1)
	go m.saveLoop()
	m.saverWG.Add(1)
	go m.scheduleLoop()

	m.mu.Lock()
	m.scheduleLocked()
	m.mu.Unlock()
	return m, nil
}

// Settings are the options the user can change at runtime. They are saved
// next to the download list.
type Settings struct {
	MaxActive   int    `json:"maxActive"`   // simultaneous downloads, 1-10
	Connections int    `json:"connections"` // connections per download, 1-32
	BaseDir     string `json:"baseDir"`     // root folder for new downloads
	// SignIn is the browser whose YouTube sign-in video downloads may use
	// ("firefox", "chrome", …), for "are you a bot?" checks. "" = none.
	SignIn string `json:"signIn"`
	// WatchLinks says which copied links open the download popup: "media"
	// (video sites and file links, the default), "all" or "off".
	WatchLinks string `json:"watchLinks"`
	// SpeedLimit caps all downloads together, in bytes per second (0 = none).
	SpeedLimit int64 `json:"speedLimit"`
	// Windows opens a small progress window for each new download, like IDM.
	Windows bool `json:"windows"`
	// Schedule starts and stops the "Download later" queue.
	Schedule Schedule `json:"schedule"`
}

// Watching returns the copied-link mode, with the default filled in.
func (s Settings) Watching() string {
	if s.WatchLinks == "" {
		return linkwatch.ModeMedia
	}
	return s.WatchLinks
}

// Settings returns the current settings.
func (m *Manager) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settingsLocked()
}

func (m *Manager) settingsLocked() Settings {
	return Settings{
		MaxActive: m.cfg.MaxActive, Connections: m.cfg.Connections, BaseDir: m.cfg.BaseDir,
		SignIn: m.cfg.SignIn, WatchLinks: m.cfg.WatchLinks, SpeedLimit: m.cfg.SpeedLimit, Windows: m.cfg.Windows,
		Schedule: m.cfg.Schedule.clone(),
	}
}

// UpdateSettings validates and applies new settings. Changes affect new
// downloads; downloads already running keep their connection count.
func (m *Manager) UpdateSettings(s Settings) (Settings, error) {
	s.MaxActive = min(max(s.MaxActive, 1), 10)
	s.Connections = min(max(s.Connections, 1), 32)
	s.BaseDir = strings.TrimSpace(s.BaseDir)
	if !video.ValidBrowser(s.SignIn) {
		return Settings{}, fmt.Errorf("unknown browser %q", s.SignIn)
	}
	if !linkwatch.ValidMode(s.WatchLinks) {
		return Settings{}, fmt.Errorf("unknown link watching mode %q", s.WatchLinks)
	}
	s.SpeedLimit = max(s.SpeedLimit, 0)
	sch, err := s.Schedule.normalize()
	if err != nil {
		return Settings{}, err
	}
	s.Schedule = sch

	m.mu.Lock()
	if s.BaseDir == "" {
		s.BaseDir = m.cfg.BaseDir
	}
	m.mu.Unlock()
	if err := os.MkdirAll(s.BaseDir, 0o755); err != nil {
		return Settings{}, fmt.Errorf("cannot use that folder: %w", err)
	}

	m.mu.Lock()
	m.cfg.MaxActive, m.cfg.Connections, m.cfg.BaseDir, m.cfg.SignIn = s.MaxActive, s.Connections, s.BaseDir, s.SignIn
	m.cfg.WatchLinks, m.cfg.SpeedLimit, m.cfg.Windows, m.cfg.Schedule = s.WatchLinks, s.SpeedLimit, s.Windows, s.Schedule
	m.limit.SetRate(s.SpeedLimit)
	m.scheduleLocked() // a higher limit may let queued downloads start now
	m.mu.Unlock()

	m.dirty.Store(true)
	_ = m.save()
	return s, nil
}

// UseSignIn switches the browser sign-in for video downloads and retries every
// video that failed because the site wanted a sign-in or the browser's sign-in
// could not be read. It returns how many downloads were retried.
func (m *Manager) UseSignIn(browser string) (int, error) {
	set := m.Settings()
	set.SignIn = browser
	if _, err := m.UpdateSettings(set); err != nil {
		return 0, err
	}
	var retry []string
	m.mu.Lock()
	for _, id := range m.order {
		if t := m.tasks[id]; t.State == StateFailed && (t.ErrorCode == video.CodeSignIn || t.ErrorCode == video.CodeCookies) {
			retry = append(retry, id)
		}
	}
	m.mu.Unlock()
	for _, id := range retry {
		_ = m.Resume(id)
	}
	return len(retry), nil
}

// SignInBrowser is the browser video downloads currently use ("" = none).
func (m *Manager) SignInBrowser() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg.SignIn
}

// Get returns one task.
func (m *Manager) Get(id string) (Task, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok {
		return Task{}, false
	}
	return view(t), true
}

// ---------------------------------------------------------------- public API

// Inspection is what Inspect learned about a link. The interface shows it in
// the "new download" popup, then calls StartInspected with the Token.
type Inspection struct {
	Token string
	Kind  string // "file" or "video"
	URL   string

	// plain files
	FileName    string
	Size        int64 // -1 when the server does not say
	Category    category.Category
	ContentType string
	Resumable   bool

	// videos
	Title       string
	Uploader    string
	Site        string
	Thumbnail   string
	DurationSec float64
	Options     []video.Option

	// torrents (FileName is the torrent's name, Size its total)
	Files    []torrent.File
	InfoHash string
}

type pending struct {
	at   time.Time
	ins  Inspection
	info *engine.Info   // plain files
	vd   *video.Details // videos
	tor  []byte         // torrents: the .torrent file
	meta *torrent.Meta
	ao   AddOptions
	set  Settings
}

const (
	pendingTTL = 15 * time.Minute
	pendingMax = 64
)

// remember keeps an inspection for a while so Download does not have to ask
// the network all over again.
func (m *Manager) remember(p *pending) *Inspection {
	p.at = time.Now()
	p.ins.Token = newID()
	m.mu.Lock()
	m.prunePendingLocked()
	m.pend[p.ins.Token] = p
	m.mu.Unlock()
	ins := p.ins
	return &ins
}

// prunePendingLocked drops expired checks, and the oldest when there are too
// many, making room for one more.
func (m *Manager) prunePendingLocked() {
	for tok, old := range m.pend { // drop expired entries, and the oldest if there are too many
		if time.Since(old.at) > pendingTTL {
			delete(m.pend, tok)
		}
	}
	for len(m.pend) >= pendingMax {
		var oldest string
		for tok, old := range m.pend {
			if oldest == "" || old.at.Before(m.pend[oldest].at) {
				oldest = tok
			}
		}
		delete(m.pend, oldest)
	}
}

// reuseFor is how long a check of a link is reused when the same link is
// checked again (the browser panel checks while you point at a video; pasting
// the same link in the app then opens at once).
const reuseFor = 10 * time.Minute

type inspectCall struct {
	done chan struct{}
	ins  *Inspection
	err  error
}

// Inspect checks a link without downloading it: for a file its name and size,
// for a video page its title, thumbnail and every quality on offer. Checking
// a link that was checked a moment ago, or is being checked right now, gives
// the same answer without asking the site again.
func (m *Manager) Inspect(ctx context.Context, rawURL string, ao AddOptions) (*Inspection, error) {
	key := strings.TrimSpace(rawURL)
	if ao.Dir != "" || ao.FileName != "" {
		return m.inspect(ctx, key, ao)
	}
	m.mu.Lock()
	if ins := m.reuseLocked(key); ins != nil {
		m.mu.Unlock()
		return ins, nil
	}
	if c := m.inflight[key]; c != nil { // the same link is being checked: wait for that
		m.mu.Unlock()
		select {
		case <-c.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if c.err != nil {
			return nil, c.err
		}
		m.mu.Lock()
		ins := m.reuseLocked(key)
		m.mu.Unlock()
		if ins == nil {
			return m.inspect(ctx, key, ao)
		}
		return ins, nil
	}
	c := &inspectCall{done: make(chan struct{})}
	m.inflight[key] = c
	m.mu.Unlock()

	c.ins, c.err = m.inspect(ctx, key, ao)
	m.mu.Lock()
	delete(m.inflight, key)
	m.mu.Unlock()
	close(c.done)
	return c.ins, c.err
}

// reuseLocked hands out a fresh token for a recent check of the same link, so
// each caller can start its own download from it.
func (m *Manager) reuseLocked(link string) *Inspection {
	var best *pending
	for _, p := range m.pend {
		if p.ins.URL == link && time.Since(p.at) < reuseFor && (best == nil || p.at.After(best.at)) {
			best = p
		}
	}
	if best == nil {
		return nil
	}
	cp := *best
	cp.ins.Token = newID()
	m.prunePendingLocked()
	m.pend[cp.ins.Token] = &cp
	ins := cp.ins
	return &ins
}

func (m *Manager) inspect(ctx context.Context, rawURL string, ao AddOptions) (*Inspection, error) {
	rawURL = strings.TrimSpace(rawURL)
	set := m.Settings()
	if isTorrentLink(rawURL) { // magnet links and .torrent files on this computer
		return m.inspectTorrent(ctx, rawURL, false, ao, set)
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("not a valid http(s) link: %q", rawURL)
	}

	pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	info, err := engine.Probe(pctx, rawURL, engine.Options{Header: ao.Header, Client: m.client})
	if err != nil {
		// Some video sites refuse a plain request but let yt-dlp through.
		if m.cfg.Video != nil && strings.Contains(err.Error(), "server returned") && m.cfg.Video.Ready() == nil {
			if ins, verr := m.inspectVideo(ctx, rawURL, ao, set); verr == nil {
				return ins, nil
			}
		}
		return nil, err
	}
	if looksLikeTorrentFile(info.FileName, info.ContentType) && m.cfg.Torrent != nil {
		return m.inspectTorrent(ctx, rawURL, true, ao, set)
	}
	if isWebPage(info) {
		if m.cfg.Video == nil {
			return nil, ErrWebPage
		}
		return m.inspectVideo(ctx, rawURL, ao, set)
	}

	name := info.FileName
	if ao.FileName != "" {
		name = engine.SafeFileName(ao.FileName)
	}
	return m.remember(&pending{
		info: info, ao: ao, set: set,
		ins: Inspection{
			Kind: "file", URL: rawURL, FileName: name, Size: info.Size,
			Category: category.Classify(name, info.ContentType), ContentType: info.ContentType, Resumable: info.Ranges,
		},
	}), nil
}

func (m *Manager) inspectVideo(ctx context.Context, rawURL string, ao AddOptions, set Settings) (*Inspection, error) {
	if err := m.cfg.Video.Ready(); err != nil {
		return nil, err
	}
	pctx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	vd, err := m.cfg.Video.Inspect(pctx, rawURL)
	if err != nil {
		return nil, err
	}
	if len(vd.Options) == 0 {
		return nil, errors.New("no downloadable video or audio was found on that page")
	}
	return m.remember(&pending{
		vd: vd, ao: ao, set: set,
		ins: Inspection{
			Kind: "video", URL: rawURL, Title: vd.Title, Uploader: vd.Uploader, Site: vd.Site,
			Thumbnail: vd.Thumbnail, DurationSec: vd.DurationSec, Options: vd.Options,
		},
	}), nil
}

// StartInspected queues the download for a link that Inspect checked. preset
// only matters for videos (best, 1080, 720, 480, 360, mp3, m4a); leave it empty
// for the default.
func (m *Manager) StartInspected(token, preset string) (Task, error) {
	return m.startInspected(token, preset, false)
}

// StartLater adds an inspected link to the "Download later" queue: it waits
// for the scheduler (or Start now) instead of starting.
func (m *Manager) StartLater(token, preset string) (Task, error) {
	return m.startInspected(token, preset, true)
}

func (m *Manager) startInspected(token, preset string, later bool) (Task, error) {
	m.mu.Lock()
	p, ok := m.pend[token]
	m.mu.Unlock()
	if !ok || time.Since(p.at) > pendingTTL {
		return Task{}, ErrInspectionExpired
	}
	var (
		t   *Task
		err error
	)
	switch p.ins.Kind {
	case "video":
		t, err = m.newVideoTask(p, preset)
	case kindTorrent:
		t, err = m.newTorrentTask(p, preset)
	default:
		t, err = m.newFileTask(p)
	}
	if err != nil {
		return Task{}, err
	}

	m.mu.Lock()
	if _, still := m.pend[token]; !still { // someone else started it first
		m.mu.Unlock()
		return Task{}, ErrInspectionExpired
	}
	delete(m.pend, token)
	if t.Kind == kindTorrent {
		for _, other := range m.tasks { // the same torrent started from another check
			if other.InfoHash == t.InfoHash && other.State != StateCanceled {
				m.mu.Unlock()
				return Task{}, ErrTorrentInList
			}
		}
		m.placeTorrentLocked(t)
	} else {
		t.FileName = m.uniqueNameLocked(t.Dir, t.FileName)
	}
	t.Later = later
	m.tasks[t.ID] = t
	m.order = append(m.order, t.ID)
	m.scheduleLocked()
	snap := view(t)
	m.mu.Unlock()

	m.changed(snap)
	_ = m.save()
	return snap, nil
}

// Add inspects a link and starts it straight away.
func (m *Manager) Add(ctx context.Context, rawURL string, ao AddOptions) (Task, error) {
	ins, err := m.Inspect(ctx, rawURL, ao)
	if err != nil {
		return Task{}, err
	}
	return m.StartInspected(ins.Token, ao.Preset)
}

func (m *Manager) newFileTask(p *pending) (*Task, error) {
	cat := p.ins.Category
	dir := p.ao.Dir
	if dir == "" {
		dir = category.Folder(p.set.BaseDir, cat)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	conns := p.ao.Connections
	if conns <= 0 {
		conns = p.set.Connections
	}
	return &Task{
		ID: newID(), URL: p.ins.URL, FileName: p.ins.FileName, Category: cat, Dir: dir,
		Size: p.info.Size, State: StateQueued, Connections: conns, Ranges: p.info.Ranges,
		ETag: p.info.ETag, AddedAt: time.Now(), Header: p.ao.Header,
	}, nil
}

func (m *Manager) newVideoTask(p *pending, preset string) (*Task, error) {
	pr := video.Default
	if preset != "" {
		parsed, ok := video.ParsePreset(preset)
		if !ok {
			return nil, fmt.Errorf("unknown quality %q", preset)
		}
		pr = parsed
	}
	opt, ok := p.vd.Option(pr)
	if !ok && preset == "" { // no choice made and the default is not offered: take the best video option
		for _, fallback := range []video.Preset{video.P1080, video.P720, video.P480, video.P360, video.Best, video.MP3} {
			if opt, ok = p.vd.Option(fallback); ok {
				pr = fallback
				break
			}
		}
	}
	if !ok {
		return nil, fmt.Errorf("the quality %q is not available for this video", preset)
	}

	cat := category.Video
	if pr.IsAudio() {
		cat = category.Music
	}
	dir := p.ao.Dir
	if dir == "" {
		dir = category.Folder(p.set.BaseDir, cat)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	conns := p.ao.Connections
	if conns <= 0 {
		conns = p.set.Connections
	}
	size := opt.Size
	if size <= 0 {
		size = -1
	}
	return &Task{
		ID: newID(), URL: p.ins.URL, FileName: titleToFileName(p.vd.Title, pr.Ext()), Category: cat, Dir: dir,
		Size: size, State: StateQueued, Connections: conns, Ranges: true, // yt-dlp can always continue from its partial files
		AddedAt: time.Now(), Header: p.ao.Header,
		Kind: kindVideo, Title: p.vd.Title, Thumbnail: p.vd.Thumbnail, Preset: string(pr), Site: p.vd.Site, Streams: opt.Streams,
	}, nil
}

// titleToFileName makes a safe, not-too-long file name from a video title.
func titleToFileName(title, ext string) string {
	base := strings.TrimSuffix(engine.SafeFileName(title), ".")
	if r := []rune(base); len(r) > 150 {
		base = strings.TrimSpace(string(r[:150]))
	}
	if base == "" || base == "download" {
		base = "video"
	}
	return base + "." + ext
}

// videoTemp is where yt-dlp keeps partial files for a task.
func videoTemp(t *Task) string { return filepath.Join(t.Dir, ".helix-"+t.ID) }

// discardPartial deletes whatever a stopped download left behind.
func discardPartial(t *Task) {
	switch t.Kind {
	case kindVideo:
		_ = os.RemoveAll(videoTemp(t))
		return
	case kindConvert:
		_ = os.Remove(t.Path() + convert.PartSuffix)
		return
	case kindTorrent:
		discardTorrent(t)
		return
	}
	_ = os.Remove(t.Path() + ".part")
}

// List returns every task in the order it was added.
func (m *Manager) List() []Task {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Task, 0, len(m.order))
	for _, id := range m.order {
		out = append(out, view(m.tasks[id]))
	}
	return out
}

// Pause stops a download but keeps what has been downloaded so far.
func (m *Manager) Pause(id string) error {
	m.mu.Lock()
	t, ok := m.tasks[id]
	if !ok {
		m.mu.Unlock()
		return ErrNotFound
	}
	var snap *Task
	if r := m.runs[id]; r != nil {
		r.why = whyPause
		r.cancel() // execute() finishes the state change
	} else if t.State == StateQueued {
		t.State = StatePaused
		s := view(t)
		snap = &s
	}
	m.mu.Unlock()
	if snap != nil {
		m.changed(*snap)
	}
	return nil
}

// Resume continues a paused, failed or cancelled download.
func (m *Manager) Resume(id string) error {
	m.mu.Lock()
	t, ok := m.tasks[id]
	if !ok {
		m.mu.Unlock()
		return ErrNotFound
	}
	var snap *Task
	switch t.State {
	case StatePaused, StateFailed, StateCanceled:
		t.State, t.Later = StateQueued, false
		t.Error, t.ErrorCode = "", ""
		m.scheduleLocked()
		s := view(t)
		snap = &s
	case StateQueued:
		if !t.Later {
			break
		}
		t.Later = false // "Start now" on a download waiting for the schedule
		m.scheduleLocked()
		s := view(t)
		snap = &s
	}
	m.mu.Unlock()
	if snap != nil {
		m.changed(*snap)
	}
	return nil
}

// Cancel stops a download and throws away the partial file.
// The entry stays in the list (as "canceled") so it can be retried.
func (m *Manager) Cancel(id string) error {
	m.mu.Lock()
	t, ok := m.tasks[id]
	if !ok {
		m.mu.Unlock()
		return ErrNotFound
	}
	var snap *Task
	if r := m.runs[id]; r != nil {
		r.why = whyCancel
		r.cancel()
	} else if t.State != StateCompleted {
		discardPartial(t)
		t.State, t.Resume, t.Downloaded = StateCanceled, nil, 0
		s := view(t)
		snap = &s
	}
	m.mu.Unlock()
	if snap != nil {
		m.changed(*snap)
	}
	return nil
}

// Remove deletes the entry. With deleteFile it also deletes the finished file.
// Any partial download is always deleted.
func (m *Manager) Remove(id string, deleteFile bool) error {
	m.mu.Lock()
	t, ok := m.tasks[id]
	if !ok {
		m.mu.Unlock()
		return ErrNotFound
	}
	if r := m.runs[id]; r != nil {
		r.why = whyRemove
		r.cancel() // execute() deletes the .part file and the entry
		m.mu.Unlock()
		return nil
	}
	discardPartial(t)
	if deleteFile && t.State == StateCompleted {
		if t.Kind == kindTorrent {
			_ = os.RemoveAll(t.Path()) // a torrent can be a whole folder
		} else {
			_ = os.Remove(t.Path())
		}
	}
	m.removeLocked(id)
	if t.Kind == kindTorrent {
		_ = os.Remove(m.torrentFile(t.InfoHash))
	}
	m.mu.Unlock()
	m.dirty.Store(true)
	_ = m.save()
	if m.cfg.OnRemove != nil {
		m.cfg.OnRemove(id)
	}
	return nil
}

// Shutdown pauses running downloads, waits for them to stop, and saves.
func (m *Manager) Shutdown() error {
	m.mu.Lock()
	for _, r := range m.runs {
		if r.why == whyNone {
			r.why = whyPause
		}
		r.cancel()
	}
	m.mu.Unlock()

	m.wg.Wait()
	m.quitOnce.Do(func() { close(m.quit) })
	m.saverWG.Wait()
	m.client.CloseIdleConnections()
	return m.save()
}

// ------------------------------------------------------------------ internals

// scheduleLocked starts queued tasks: downloads until MaxActive are running,
// and conversions one at a time (each one already uses every processor core).
// The two never wait for each other.
func (m *Manager) scheduleLocked() {
	downloads, conversions := 0, 0
	for id := range m.runs {
		if t := m.tasks[id]; t != nil && t.Kind == kindConvert {
			conversions++
		} else {
			downloads++
		}
	}
	for _, id := range m.order {
		t := m.tasks[id]
		if t.State != StateQueued || t.Later || m.runs[id] != nil {
			continue
		}
		if t.Kind == kindConvert {
			if conversions >= maxConversions {
				continue
			}
			conversions++
		} else {
			if downloads >= m.cfg.MaxActive {
				continue
			}
			downloads++
		}
		ctx, cancel := context.WithCancel(context.Background())
		r := &run{cancel: cancel}
		m.runs[id] = r
		t.State, t.Error, t.ErrorCode = StateDownloading, "", ""
		m.wg.Add(1)
		go m.execute(ctx, id, r)
		// Tell the UI outside the lock; a goroutine keeps this simple.
		snap := view(t)
		go m.changed(snap)
	}
}

// execute runs one download and records how it ended.
func (m *Manager) execute(ctx context.Context, id string, r *run) {
	defer m.wg.Done()
	err := m.runDownload(ctx, id)

	m.mu.Lock()
	delete(m.runs, id)
	var snap *Task
	removed := false
	if t := m.tasks[id]; t != nil {
		t.Speed, t.ETASeconds, t.Phase, t.SpeedX = 0, 0, "", 0
		switch {
		case r.why == whyRemove:
			discardPartial(t)
			m.removeLocked(id)
			removed = true
		case err == nil:
			now := time.Now()
			t.State, t.CompletedAt, t.Resume = StateCompleted, &now, nil
			if t.Size <= 0 {
				t.Size = t.Downloaded
			}
			t.Downloaded = t.Size
			if t.Kind == kindConvert {
				t.Progress = 1
			}
			s := view(t)
			snap = &s
		case r.why == whyCancel:
			discardPartial(t)
			t.State, t.Resume, t.Downloaded, t.Progress = StateCanceled, nil, 0, 0
			s := view(t)
			snap = &s
		case r.why == whyPause:
			t.State = StatePaused
			if t.Kind == kindConvert { // FFmpeg cannot continue; it starts over on Resume
				t.Progress = 0
			}
			s := view(t)
			snap = &s
		default:
			t.State, t.Error = StateFailed, err.Error()
			var ve *video.Error
			if errors.As(err, &ve) {
				t.ErrorCode = ve.Code
			} else if errors.Is(err, video.ErrToolsMissing) {
				t.ErrorCode = CodeToolsMissing
			}
			s := view(t)
			snap = &s
		}
	}
	m.scheduleLocked() // a slot is free: start the next queued download
	m.mu.Unlock()

	m.dirty.Store(true)
	if snap != nil {
		m.changed(*snap)
	}
	if removed && m.cfg.OnRemove != nil {
		m.cfg.OnRemove(id)
	}
	_ = m.save()
}

func (m *Manager) runDownload(ctx context.Context, id string) error {
	m.mu.Lock()
	t := m.tasks[id]
	if t == nil {
		m.mu.Unlock()
		return errors.New("download was removed")
	}
	switch t.Kind {
	case kindVideo:
		m.mu.Unlock()
		return m.runVideo(ctx, id)
	case kindConvert:
		m.mu.Unlock()
		return m.runConvert(ctx, id)
	case kindTorrent:
		m.mu.Unlock()
		return m.runTorrent(ctx, id)
	}
	if t.Resume == nil {
		t.Resume = engine.NewResume()
	}
	rs, link, hdr, conns := t.Resume, t.URL, t.Header, t.Connections
	oldETag, oldSize, dest := t.ETag, t.Size, t.Path()
	own := engine.NewLimiter(t.SpeedLimit)
	m.limits[id] = own
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.limits, id)
		m.mu.Unlock()
	}()

	opts := engine.Options{
		Connections: conns,
		Header:      hdr,
		Client:      m.client,
		Resume:      rs,
		Limits:      []*engine.Limiter{m.limit, own},
		OnProgress:  func(p engine.Progress) { m.progress(id, p) },
	}
	info, err := engine.Probe(ctx, link, opts) // also refreshes expired redirect links
	if err != nil {
		return err
	}

	// If the file changed on the server, the chunks we already have are useless.
	if (oldETag != "" && info.ETag != oldETag) || (oldSize > 0 && info.Size != oldSize) {
		rs.Reset()
	}

	m.mu.Lock()
	if t := m.tasks[id]; t != nil {
		t.Size, t.Ranges, t.ETag = info.Size, info.Ranges, info.ETag
	}
	m.mu.Unlock()

	return engine.Download(ctx, info, dest, opts)
}

// runVideo downloads a video task with yt-dlp. Pausing stops yt-dlp; running
// it again later continues from its partial files in the task's temp folder.
func (m *Manager) runVideo(ctx context.Context, id string) error {
	if m.cfg.Video == nil {
		return errors.New("video downloads are not available in this build")
	}
	m.mu.Lock()
	t := m.tasks[id]
	if t == nil {
		m.mu.Unlock()
		return errors.New("download was removed")
	}
	job := video.Job{
		URL:           t.URL,
		Dir:           t.Dir,
		TempDir:       videoTemp(t),
		BaseName:      strings.TrimSuffix(t.FileName, filepath.Ext(t.FileName)),
		Preset:        video.Preset(t.Preset),
		Connections:   t.Connections,
		ExpectedBytes: max(t.Size, 0),
		Streams:       t.Streams,
		RateLimit:     lowest(m.cfg.SpeedLimit, t.SpeedLimit), // yt-dlp takes it when it starts
	}
	m.mu.Unlock()

	path, err := m.cfg.Video.Download(ctx, job, func(p video.Progress) { m.videoProgress(id, p) })
	if err != nil {
		return err
	}
	m.mu.Lock()
	if t := m.tasks[id]; t != nil {
		t.FileName, t.Dir = filepath.Base(path), filepath.Dir(path) // the real name and type yt-dlp chose
		if st, e := os.Stat(path); e == nil {
			t.Size, t.Downloaded = st.Size(), st.Size()
		}
	}
	m.mu.Unlock()
	return nil
}

func (m *Manager) videoProgress(id string, p video.Progress) {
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
	t.Speed, t.ETASeconds, t.Phase = p.Speed, int64(p.ETA.Seconds()), p.Phase
	snap := view(t)
	m.mu.Unlock()
	m.changed(snap)
}

func (m *Manager) progress(id string, p engine.Progress) {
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
	t.Speed = p.Speed
	t.ETASeconds = int64(p.ETA.Seconds())
	snap := view(t)
	m.mu.Unlock()
	m.changed(snap)
}

func (m *Manager) changed(t Task) {
	m.dirty.Store(true)
	if m.cfg.OnChange != nil {
		m.cfg.OnChange(t)
	}
}

func (m *Manager) removeLocked(id string) {
	delete(m.tasks, id)
	for i, o := range m.order {
		if o == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
}

// uniqueNameLocked avoids overwriting files: "a.mp3" -> "a (1).mp3".
func (m *Manager) uniqueNameLocked(dir, name string) string {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	taken := func(n string) bool {
		p := filepath.Join(dir, n)
		if exists(p) || exists(p+".part") || exists(p+convert.PartSuffix) {
			return true
		}
		for _, t := range m.tasks {
			if t.Dir == dir && strings.EqualFold(t.FileName, n) && t.State != StateCanceled {
				return true
			}
		}
		return false
	}
	candidate := name
	for i := 1; taken(candidate); i++ {
		candidate = fmt.Sprintf("%s (%d)%s", base, i, ext)
	}
	return candidate
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// view copies a task for the outside world (no Resume data, no shared state).
func view(t *Task) Task {
	c := *t
	c.Resume = nil
	if t.Resume != nil && t.Size > 0 && t.State != StateCompleted {
		c.Segments = t.Resume.Map(t.Size, segmentCells)
	}
	return c
}

// segmentCells is how many cells the picture of a download's parts has.
const segmentCells = 64

// lowest is the tighter of two speed limits, where 0 means none.
func lowest(a, b int64) int64 {
	switch {
	case a <= 0:
		return max(b, 0)
	case b <= 0:
		return a
	}
	return min(a, b)
}

// SetSpeedLimit sets one download's own limit (bytes per second, 0 = none).
// A running file download slows down or speeds up at once; a video download
// takes the new limit when it next starts.
func (m *Manager) SetSpeedLimit(id string, bps int64) error {
	m.mu.Lock()
	t, ok := m.tasks[id]
	if !ok {
		m.mu.Unlock()
		return ErrNotFound
	}
	t.SpeedLimit = max(bps, 0)
	if l := m.limits[id]; l != nil {
		l.SetRate(t.SpeedLimit)
	}
	snap := view(t)
	m.mu.Unlock()
	m.changed(snap)
	return nil
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---------------------------------------------------------------- persistence

type stateFile struct {
	Version  int       `json:"version"`
	Settings *Settings `json:"settings,omitempty"`
	Tasks    []*Task   `json:"tasks"`
	// ScheduleRan is the day ("2006-01-02") the scheduler last started the
	// queue, so restarting the app does not start it twice.
	ScheduleRan string `json:"scheduleRan,omitempty"`
}

func (m *Manager) load() error {
	raw, err := os.ReadFile(m.cfg.StatePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var sf stateFile
	if err := json.Unmarshal(raw, &sf); err != nil {
		// Keep the damaged file for inspection instead of silently losing it.
		_ = os.Rename(m.cfg.StatePath, m.cfg.StatePath+".corrupt")
		return nil
	}
	if st := sf.Settings; st != nil { // the user's saved choices win over defaults
		if st.MaxActive > 0 {
			m.cfg.MaxActive = min(st.MaxActive, 10)
		}
		if st.Connections > 0 {
			m.cfg.Connections = min(st.Connections, 32)
		}
		if st.BaseDir != "" {
			m.cfg.BaseDir = st.BaseDir
		}
		if video.ValidBrowser(st.SignIn) {
			m.cfg.SignIn = st.SignIn
		}
		if linkwatch.ValidMode(st.WatchLinks) {
			m.cfg.WatchLinks = st.WatchLinks
		}
		m.cfg.SpeedLimit, m.cfg.Windows = max(st.SpeedLimit, 0), st.Windows
		if sch, err := st.Schedule.normalize(); err == nil {
			m.cfg.Schedule = sch
		}
	}
	m.sched.ranOn = sf.ScheduleRan
	for _, t := range sf.Tasks {
		if t.State == StateDownloading {
			t.State = StatePaused // the app closed while it was running
		}
		t.Speed, t.ETASeconds, t.SpeedX = 0, 0, 0
		if t.Kind == kindConvert && t.State == StatePaused {
			t.Progress = 0 // a stopped conversion starts over
		}
		m.tasks[t.ID] = t
		m.order = append(m.order, t.ID)
	}
	return nil
}

func (m *Manager) save() error {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()

	m.mu.Lock()
	sf := stateFile{
		Version:     1,
		Settings:    func() *Settings { st := m.settingsLocked(); return &st }(),
		Tasks:       make([]*Task, 0, len(m.order)),
		ScheduleRan: m.sched.ranOn,
	}
	for _, id := range m.order {
		c := *m.tasks[id]
		if c.Resume != nil {
			c.Resume = c.Resume.Snapshot()
		}
		sf.Tasks = append(sf.Tasks, &c)
	}
	m.mu.Unlock()

	raw, err := json.MarshalIndent(sf, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.cfg.StatePath), 0o755); err != nil {
		return err
	}
	tmp := m.cfg.StatePath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, m.cfg.StatePath) // atomic: never leaves half a file
}

func (m *Manager) saveLoop() {
	defer m.saverWG.Done()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if m.dirty.Swap(false) {
				_ = m.save()
			}
		case <-m.quit:
			return
		}
	}
}
