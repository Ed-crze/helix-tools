package main

import (
	"context"
	"errors"
	"log"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"changeme/internal/bridge"
	"changeme/internal/convert"
	"changeme/internal/manager"
	"changeme/internal/shell"
	"changeme/internal/tools"
	"changeme/internal/torrent"
	"changeme/internal/video"
)

// DownloadItem is one row in the download list, as the interface sees it.
type DownloadItem struct {
	ID          string  `json:"id"`
	URL         string  `json:"url"`
	FileName    string  `json:"fileName"`
	Category    string  `json:"category"`
	Dir         string  `json:"dir"`
	Size        int64   `json:"size"` // -1 when the server did not say
	Downloaded  int64   `json:"downloaded"`
	Speed       float64 `json:"speed"` // bytes per second
	EtaSeconds  int64   `json:"etaSeconds"`
	State       string  `json:"state"` // queued | downloading | paused | completed | failed | canceled
	Error       string  `json:"error"`
	ErrorCode   string  `json:"errorCode"` // "sign-in" or "cookies": the interface offers the browser sign-in fix
	Connections int     `json:"connections"`
	Resumable   bool    `json:"resumable"`
	AddedAt     int64   `json:"addedAt"`     // unix milliseconds
	CompletedAt int64   `json:"completedAt"` // unix milliseconds, 0 if not finished

	// Video downloads (YouTube and similar)
	Kind      string `json:"kind"` // "file", "video" or "convert"
	Title     string `json:"title"`
	Thumbnail string `json:"thumbnail"`
	Preset    string `json:"preset"` // best | 1080 | 720 | 480 | 360 | mp3 | m4a
	Site      string `json:"site"`
	Phase     string `json:"phase"` // "Merging video and audio…" while FFmpeg works

	// Conversions (kind "convert")
	Source   string  `json:"source"`   // the original file
	Format   string  `json:"format"`   // mp3, m4a, mp4…
	Quality  string  `json:"quality"`  // high, standard, small, same, smaller, smallest, or ""
	Progress float64 `json:"progress"` // 0 to 1
	SpeedX   float64 `json:"speedX"`   // 2.5 = two and a half times faster than playback

	SpeedLimit int64  `json:"speedLimit"` // this download's own limit, bytes per second; 0 = none
	Later      bool   `json:"later"`      // waiting for the scheduler
	Segments   string `json:"segments"`   // '0'…'9' per slice of the file: which parts have arrived

	FileCount int `json:"fileCount"` // torrents: files inside
	Chosen    int `json:"chosen"`    // torrents: files being downloaded (0 = all)
	Seeds     int `json:"seeds"`     // torrents: connected computers that have everything
}

// LinkOption is one quality offered for a video, with its estimated size.
type LinkOption struct {
	Preset string `json:"preset"` // best | 1080 | 720 | 480 | 360 | mp3 | m4a
	Label  string `json:"label"`  // "1080p", "MP3"
	Detail string `json:"detail"` // "MP4", "Audio only"
	Size   int64  `json:"size"`   // estimated bytes, 0 when unknown
	Audio  bool   `json:"audio"`
}

// LinkInfo is what the "new download" popup shows after a link was checked in
// the background. Errors are returned inside it (Error/Code), so one bad link
// never hides the others.
type LinkInfo struct {
	URL   string `json:"url"`
	Token string `json:"token"` // pass to Start to begin the download
	Kind  string `json:"kind"`  // "file", "video" or "torrent"

	// plain files (and a torrent's name and total size)
	FileName    string `json:"fileName"`
	Size        int64  `json:"size"` // -1 when unknown
	Category    string `json:"category"`
	ContentType string `json:"contentType"`
	Resumable   bool   `json:"resumable"`

	// videos
	Title       string       `json:"title"`
	Uploader    string       `json:"uploader"`
	Site        string       `json:"site"`
	Thumbnail   string       `json:"thumbnail"`
	DurationSec float64      `json:"durationSec"`
	Options     []LinkOption `json:"options"`

	// torrents: the files inside, to choose from (Start's preset "files:0,2")
	Files    []TorrentFile `json:"files"`
	InfoHash string        `json:"infoHash"`

	Error string `json:"error"`
	// Code lets the interface offer a fix: "tools-missing" means the one-time
	// video setup has not been done yet.
	Code string `json:"code"`
}

// TorrentFile is one file inside a torrent.
type TorrentFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// ToolUpdate tells the interface whether to remind the user to update yt-dlp.
type ToolUpdate struct {
	Outdated  bool   `json:"outdated"`
	Installed string `json:"installed"`
	Latest    string `json:"latest"`
}

// ToolStatus describes one helper program for the Settings screen.
type ToolStatus struct {
	Tool      string `json:"tool"`
	Label     string `json:"label"`
	Purpose   string `json:"purpose"`
	Installed bool   `json:"installed"`
	Version   string `json:"version"`
	Source    string `json:"source"` // "app" or "system"
	Required  bool   `json:"required"`
}

// ToolsProgress is sent while the video tools install.
type ToolsProgress struct {
	Tool       string `json:"tool"`
	Label      string `json:"label"`
	Stage      string `json:"stage"` // checking | downloading | verifying | installing | done
	Downloaded int64  `json:"downloaded"`
	Total      int64  `json:"total"`
	Finished   bool   `json:"finished"` // the whole install is over
	Error      string `json:"error"`
}

// AppSettings are the options shown in the Settings window.
type AppSettings struct {
	MaxActive   int              `json:"maxActive"`
	Connections int              `json:"connections"`
	BaseDir     string           `json:"baseDir"`
	SignIn      string           `json:"signIn"`     // browser for YouTube sign-in: "", firefox, chrome, edge, brave, opera, vivaldi
	WatchLinks  string           `json:"watchLinks"` // copied links that open the download popup: "media" (default), "all" or "off"
	SpeedLimit  int64            `json:"speedLimit"` // all downloads together, bytes per second; 0 = no limit
	Windows     bool             `json:"windows"`    // open a progress window for each new download
	Schedule    ScheduleSettings `json:"schedule"`
}

// ScheduleSettings start the "Download later" queue at a set time.
type ScheduleSettings struct {
	Enabled  bool   `json:"enabled"`
	Start    string `json:"start"`    // "HH:MM"
	Stop     string `json:"stop"`     // "HH:MM" or "" to run until done
	Days     []int  `json:"days"`     // 0 = Sunday … 6 = Saturday; empty = every day
	WhenDone string `json:"whenDone"` // "" or "shutdown"
}

// DownloadService is the bridge between the Svelte interface and the Go
// download manager. Every exported method below can be called from the UI.
type DownloadService struct {
	mgr   *manager.Manager
	tools *tools.Manager
	conv  *convert.Backend
	// torrents runs aria2 for torrents and magnet links
	torrents *torrent.Backend
	app      *application.App

	installing  atomic.Bool
	stopInstall context.CancelFunc

	browser browserOffers  // details the browser extension sent with its links
	bridge  *bridge.Server // the link with the browser extension (set in main)

	// OnFinish is told when a download finishes or fails (for notifications).
	OnFinish func(DownloadItem)
	statesMu sync.Mutex
	states   map[string]string // last known state of each download

	launchMu    sync.Mutex
	launch      []string // links the app was started with, for the interface to collect
	launchTaken bool     // the interface has collected them; later links are sent as events
}

func NewDownloadService() *DownloadService { return &DownloadService{} }

// start creates the manager and wires its events to the window. It is
// unexported on purpose, so it is NOT exposed to the interface.
func (s *DownloadService) start(app *application.App) error {
	tm, err := tools.New("")
	if err != nil {
		return err
	}
	s.tools, s.app, s.conv = tm, app, &convert.Backend{Tools: tm}
	s.torrents = &torrent.Backend{Tools: tm}
	// Swap an older single-file yt-dlp for the faster unpacked build, quietly
	// in the background; until it is done the old one keeps working.
	if tm.OldYtDlp() && s.installing.CompareAndSwap(false, true) {
		go func() {
			defer s.installing.Store(false)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			if err := tm.Install(ctx, []tools.Tool{tools.YtDlp}, nil); err != nil {
				log.Println("could not switch to the faster yt-dlp:", err)
			}
		}()
	}
	mgr, err := manager.New(manager.Config{
		Convert: s.conv,
		Torrent: s.torrents,
		Video: &video.Backend{Tools: tm, SignIn: func() string {
			if s.mgr == nil {
				return ""
			}
			return s.mgr.SignInBrowser()
		}},
		OnChange: func(t manager.Task) {
			item := toItem(t)
			app.Event.Emit("download:update", item)
			s.noticeFinish(item)
		},
		OnScheduleDone: s.scheduleDone,
		OnRemove:       func(id string) { app.Event.Emit("download:removed", id) },
	})
	if err != nil {
		return err
	}
	s.mgr = mgr
	return nil
}

// ServiceShutdown is called by Wails when the app quits: running downloads
// are paused and saved, so they can continue next time.
func (s *DownloadService) ServiceShutdown() error {
	if s.stopInstall != nil {
		s.stopInstall()
	}
	if s.mgr == nil {
		return nil
	}
	err := s.mgr.Shutdown()
	s.torrents.Close() // after the torrents have paused
	return err
}

// ---------------------------------------------------------------- the list

func (s *DownloadService) List() []DownloadItem {
	tasks := s.mgr.List()
	out := make([]DownloadItem, len(tasks))
	for i, t := range tasks {
		out[i] = toItem(t)
	}
	return out
}

// Inspect checks one link in the background: for a file its name and size,
// for a video page its title, thumbnail and the qualities on offer. Nothing is
// downloaded. The interface calls it for every pasted link, in parallel.
func (s *DownloadService) Inspect(rawURL string) LinkInfo {
	return s.inspect(context.Background(), rawURL)
}

func (s *DownloadService) inspect(ctx context.Context, rawURL string) LinkInfo {
	info := LinkInfo{URL: rawURL}
	var ao manager.AddOptions
	if h, name, ok := s.browser.lookup(rawURL); ok { // sent by the browser extension
		ao.Header, ao.FileName = h, name
	}
	ins, err := s.mgr.Inspect(ctx, rawURL, ao)
	if err != nil {
		info.Error, info.Code = err.Error(), codeFor(err)
		var ve *video.Error
		if errors.As(err, &ve) {
			info.Code = ve.Code // "sign-in" or "cookies"
		}
		return info
	}
	info.Token, info.Kind = ins.Token, ins.Kind
	info.FileName, info.Size, info.Category = ins.FileName, ins.Size, string(ins.Category)
	info.ContentType, info.Resumable = ins.ContentType, ins.Resumable
	info.Title, info.Uploader, info.Site = ins.Title, ins.Uploader, ins.Site
	info.Thumbnail, info.DurationSec = ins.Thumbnail, ins.DurationSec
	info.InfoHash = ins.InfoHash
	for _, f := range ins.Files {
		info.Files = append(info.Files, TorrentFile{Path: f.Path, Size: f.Size})
	}
	for _, o := range ins.Options {
		info.Options = append(info.Options, LinkOption{
			Preset: string(o.Preset), Label: o.Label, Detail: o.Detail, Size: o.Size, Audio: o.Audio,
		})
	}
	return info
}

// Start begins downloading a link that Inspect checked. preset is the quality
// chosen for a video; it is ignored for plain files.
func (s *DownloadService) Start(token, preset string) (DownloadItem, error) {
	task, err := s.mgr.StartInspected(token, preset)
	if err != nil {
		return DownloadItem{}, err
	}
	s.openWindowIfWanted(task.ID)
	return toItem(task), nil
}

// StartLater puts a checked link in the "Download later" queue, for the
// scheduler (or "Start now").
func (s *DownloadService) StartLater(token, preset string) (DownloadItem, error) {
	task, err := s.mgr.StartLater(token, preset)
	if err != nil {
		return DownloadItem{}, err
	}
	return toItem(task), nil
}

// SetSpeedLimit sets one download's own speed limit in bytes per second (0 = none).
func (s *DownloadService) SetSpeedLimit(id string, bps int64) error {
	return s.mgr.SetSpeedLimit(id, bps)
}

// StartScheduledNow starts every "Download later" item at once and returns how many.
func (s *DownloadService) StartScheduledNow() int { return s.mgr.StartScheduledNow() }

// ----------------------------------------------------------------- controls

func (s *DownloadService) Pause(id string) error  { return s.mgr.Pause(id) }
func (s *DownloadService) Resume(id string) error { return s.mgr.Resume(id) }
func (s *DownloadService) Cancel(id string) error { return s.mgr.Cancel(id) }

func (s *DownloadService) Remove(id string, deleteFile bool) error {
	return s.mgr.Remove(id, deleteFile)
}

func (s *DownloadService) PauseAll() {
	for _, t := range s.mgr.List() {
		if t.State == manager.StateDownloading || t.State == manager.StateQueued {
			_ = s.mgr.Pause(t.ID)
		}
	}
}

func (s *DownloadService) ResumeAll() {
	for _, t := range s.mgr.List() {
		if t.State == manager.StatePaused || t.State == manager.StateFailed {
			_ = s.mgr.Resume(t.ID)
		}
	}
}

// ClearCompleted removes finished downloads from the list (files are kept).
func (s *DownloadService) ClearCompleted() {
	for _, t := range s.mgr.List() {
		if t.State == manager.StateCompleted {
			_ = s.mgr.Remove(t.ID, false)
		}
	}
}

// ------------------------------------------------------------ files & folders
// These take a download id, never a path, so the interface cannot ask Go to
// open arbitrary files.

func (s *DownloadService) OpenFile(id string) error {
	t, ok := s.mgr.Get(id)
	if !ok {
		return manager.ErrNotFound
	}
	if t.State != manager.StateCompleted {
		return errors.New("this download is not finished yet")
	}
	if _, err := os.Stat(t.Path()); err != nil {
		return errors.New("the file is no longer there (moved or deleted)")
	}
	return shell.Open(t.Path())
}

func (s *DownloadService) ShowInFolder(id string) error {
	t, ok := s.mgr.Get(id)
	if !ok {
		return manager.ErrNotFound
	}
	return revealOrOpen(t.Path(), t.Dir)
}

// revealOrOpen selects the file in Explorer, or just opens the folder when
// the file is not there (yet).
func revealOrOpen(path, dir string) error {
	if _, err := os.Stat(path); err == nil {
		return shell.Reveal(path)
	}
	for _, p := range []string{path + ".part", path + convert.PartSuffix} {
		if _, err := os.Stat(p); err == nil {
			return shell.Reveal(p)
		}
	}
	return shell.Open(dir)
}

// -------------------------------------------------------------- video tools

// VideoToolsStatus reports whether yt-dlp, FFmpeg and Deno are available.
func (s *DownloadService) VideoToolsStatus() []ToolStatus {
	all := s.tools.Status(context.Background())
	out := make([]ToolStatus, len(all))
	for i, t := range all {
		out[i] = ToolStatus{
			Tool: string(t.Tool), Label: t.Label, Purpose: t.Purpose, Installed: t.Installed,
			Version: t.Version, Source: t.Source, Required: t.Required,
		}
	}
	return out
}

// InstallVideoTools downloads and installs whatever is missing. It returns at
// once; progress arrives as "tools:progress" events.
func (s *DownloadService) InstallVideoTools() error {
	var missing []tools.Tool
	for _, t := range tools.All {
		// aria2 on macOS comes from Homebrew; the setup window shows how.
		if p, _ := s.tools.Path(t); p == "" && s.tools.CanInstall(t) {
			missing = append(missing, t)
		}
	}
	if len(missing) == 0 {
		s.app.Event.Emit("tools:progress", ToolsProgress{Stage: "done", Finished: true})
		return nil
	}
	return s.runInstall(missing)
}

// UpdateYtDlp installs the newest yt-dlp. Video sites change often, and an old
// yt-dlp is the most common reason a download that used to work stops working.
func (s *DownloadService) UpdateYtDlp() error {
	return s.runInstall([]tools.Tool{tools.YtDlp})
}

// CheckToolUpdates asks whether a newer yt-dlp exists. It never complains when
// offline or when yt-dlp is the user's own copy; it simply reports "not outdated".
func (s *DownloadService) CheckToolUpdates() ToolUpdate {
	u, err := s.tools.CheckYtDlp(context.Background())
	if err != nil {
		return ToolUpdate{}
	}
	return ToolUpdate{Outdated: u.Outdated, Installed: u.Installed, Latest: u.Latest}
}

func (s *DownloadService) runInstall(which []tools.Tool) error {
	if !s.installing.CompareAndSwap(false, true) {
		return errors.New("an install is already running")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.stopInstall = cancel
	go func() {
		defer s.installing.Store(false)
		defer cancel()
		err := s.tools.Install(ctx, which, func(p tools.Progress) {
			s.app.Event.Emit("tools:progress", ToolsProgress{
				Tool: string(p.Tool), Label: p.Tool.Label(), Stage: p.Stage, Downloaded: p.Downloaded, Total: p.Total,
			})
		})
		final := ToolsProgress{Stage: "done", Finished: true}
		if err != nil {
			final.Stage, final.Error = "error", err.Error()
		}
		s.app.Event.Emit("tools:progress", final)
	}()
	return nil
}

// ----------------------------------------------------------------- settings

func (s *DownloadService) GetSettings() AppSettings {
	return toAppSettings(s.mgr.Settings())
}

func toAppSettings(st manager.Settings) AppSettings {
	sc := st.Schedule
	days := sc.Days
	if days == nil {
		days = []int{}
	}
	return AppSettings{
		MaxActive: st.MaxActive, Connections: st.Connections, BaseDir: st.BaseDir, SignIn: st.SignIn,
		WatchLinks: st.WatchLinks, SpeedLimit: st.SpeedLimit, Windows: st.Windows,
		Schedule: ScheduleSettings{Enabled: sc.Enabled, Start: sc.Start, Stop: sc.Stop, Days: days, WhenDone: sc.WhenDone},
	}
}

// UseBrowserSignIn lets video downloads use a browser's YouTube sign-in
// ("" turns it off), then retries every video that failed for want of it.
// It returns the new settings and how many downloads were retried.
func (s *DownloadService) UseBrowserSignIn(browser string) (SignInResult, error) {
	n, err := s.mgr.UseSignIn(browser)
	if err != nil {
		return SignInResult{}, err
	}
	set := toAppSettings(s.mgr.Settings())
	s.app.Event.Emit("settings:changed", set)
	return SignInResult{Settings: set, Retried: n}, nil
}

// SignInResult is what UseBrowserSignIn did.
type SignInResult struct {
	Settings AppSettings `json:"settings"`
	Retried  int         `json:"retried"`
}

func (s *DownloadService) SaveSettings(in AppSettings) (AppSettings, error) {
	st, err := s.mgr.UpdateSettings(manager.Settings{
		MaxActive: in.MaxActive, Connections: in.Connections, BaseDir: in.BaseDir, SignIn: in.SignIn,
		WatchLinks: in.WatchLinks, SpeedLimit: in.SpeedLimit, Windows: in.Windows,
		Schedule: manager.Schedule{
			Enabled: in.Schedule.Enabled, Start: in.Schedule.Start, Stop: in.Schedule.Stop,
			Days: in.Schedule.Days, WhenDone: in.Schedule.WhenDone,
		},
	})
	if err != nil {
		return AppSettings{}, err
	}
	out := toAppSettings(st)
	s.app.Event.Emit("settings:changed", out)
	return out, nil
}

// ------------------------------------------------------------------ helpers

func toItem(t manager.Task) DownloadItem {
	item := DownloadItem{
		ID:          t.ID,
		URL:         t.URL,
		FileName:    t.FileName,
		Category:    string(t.Category),
		Dir:         t.Dir,
		Size:        t.Size,
		Downloaded:  t.Downloaded,
		Speed:       t.Speed,
		EtaSeconds:  t.ETASeconds,
		State:       string(t.State),
		Error:       t.Error,
		ErrorCode:   t.ErrorCode,
		Connections: t.Connections,
		Resumable:   t.Ranges,
		AddedAt:     t.AddedAt.UnixMilli(),
	}
	if t.CompletedAt != nil {
		item.CompletedAt = t.CompletedAt.UnixMilli()
	}
	item.Kind, item.Title, item.Thumbnail = t.Kind, t.Title, t.Thumbnail
	item.Preset, item.Site, item.Phase = t.Preset, t.Site, t.Phase
	item.Source, item.Format, item.Quality, item.Progress, item.SpeedX = t.Source, t.Format, t.Quality, t.Progress, t.SpeedX
	item.SpeedLimit, item.Later, item.Segments = t.SpeedLimit, t.Later, t.Segments
	item.FileCount, item.Chosen, item.Seeds = t.FileCount, len(t.Select), t.Seeds
	if item.Kind == "" {
		item.Kind = "file"
	}
	return item
}

// noticeFinish calls OnFinish when a download has just finished or failed
// (not for downloads that were already finished when the app started).
func (s *DownloadService) noticeFinish(d DownloadItem) {
	s.statesMu.Lock()
	if s.states == nil {
		s.states = map[string]string{}
	}
	before, known := s.states[d.ID]
	s.states[d.ID] = d.State
	s.statesMu.Unlock()
	if known && before != d.State && (d.State == "completed" || d.State == "failed") && s.OnFinish != nil {
		s.OnFinish(d)
	}
}
