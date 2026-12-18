// Package video downloads videos and audio from YouTube and other video
// sites by driving yt-dlp, with FFmpeg joining and converting the result.
//
// yt-dlp is run as a separate program. Its progress is read from a fixed
// output template, and pausing is simply stopping it: yt-dlp keeps its
// partial files and carries on from them next time.
package video

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"changeme/internal/proc"
)

var (
	// ErrToolsMissing means yt-dlp or FFmpeg is not installed yet.
	ErrToolsMissing = errors.New("video tools are not installed")
	// ErrPlaylist is returned for playlist links; only single videos are supported for now.
	ErrPlaylist = errors.New("that link is a playlist. Playlists are not supported yet, open a single video instead")
)

// ---------------------------------------------------------------- presets

// Preset is the quality / format the user picked.
type Preset string

const (
	Best  Preset = "best" // highest quality available (MKV container)
	P1080 Preset = "1080"
	P720  Preset = "720"
	P480  Preset = "480"
	P360  Preset = "360"
	MP3   Preset = "mp3"
	M4A   Preset = "m4a"
)

// Default is used when nothing was chosen.
const Default = P1080

func ParsePreset(s string) (Preset, bool) {
	switch p := Preset(strings.ToLower(strings.TrimSpace(s))); p {
	case Best, P1080, P720, P480, P360, MP3, M4A:
		return p, true
	}
	return "", false
}

func (p Preset) IsAudio() bool { return p == MP3 || p == M4A }

// Ext is the file extension the result will normally have.
func (p Preset) Ext() string {
	switch p {
	case Best:
		return "mkv"
	case MP3:
		return "mp3"
	case M4A:
		return "m4a"
	}
	return "mp4"
}

func (p Preset) Label() string {
	switch p {
	case Best:
		return "Best quality"
	case MP3:
		return "MP3 audio"
	case M4A:
		return "M4A audio"
	}
	return string(p) + "p"
}

// formatArgs are the yt-dlp options that decide WHAT is downloaded.
func (p Preset) formatArgs() []string {
	switch p {
	case Best:
		return []string{"-f", "bv*+ba/b", "--merge-output-format", "mkv"}
	case MP3:
		return []string{"-f", "ba/b", "-x", "--audio-format", "mp3", "--audio-quality", "0", "--embed-thumbnail", "--convert-thumbnails", "jpg"}
	case M4A:
		return []string{"-f", "ba[ext=m4a]/ba/b", "-x", "--audio-format", "m4a", "--embed-thumbnail", "--convert-thumbnails", "jpg"}
	default:
		h := string(p)
		// Highest resolution up to the limit; among equals prefer H.264 + AAC, which play everywhere.
		return []string{
			"-f", fmt.Sprintf("bv*[height<=%s]+ba/b[height<=%s]", h, h),
			"-S", "res,vcodec:h264,acodec:m4a",
			"--merge-output-format", "mp4",
		}
	}
}

// ----------------------------------------------------------------- runner

// Runner knows where the programs are. Zero values for FFmpeg and Deno are fine.
type Runner struct {
	YtDlp  string
	FFmpeg string // path to the ffmpeg program
	Deno   string // path to the deno program (needed for YouTube)
	// CookiesFrom is a browser whose sign-in yt-dlp may use ("firefox", "chrome", …),
	// for sites that ask "are you a bot?" or for age-restricted videos. Empty = none.
	CookiesFrom string
}

// Browsers yt-dlp can read a sign-in from, in the order they are offered.
// Safari exists only on macOS.
var Browsers = browsersFor(runtime.GOOS)

func browsersFor(goos string) []string {
	list := []string{"firefox", "chrome", "edge", "brave", "opera", "vivaldi"}
	if goos == "darwin" {
		list = append(list, "safari")
	}
	return list
}

// ValidBrowser reports whether name is one of Browsers (or empty, meaning none).
func ValidBrowser(name string) bool {
	if name == "" {
		return true
	}
	for _, b := range Browsers {
		if b == name {
			return true
		}
	}
	return false
}

// Error is a failure the interface can offer a fix for.
type Error struct {
	Code string // CodeSignIn or CodeCookies
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

const (
	CodeSignIn  = "sign-in" // the site wants a signed-in browser (bot check, age limit)
	CodeCookies = "cookies" // the browser's sign-in could not be read
)

// command prepares a yt-dlp run. yt-dlp is told to write UTF-8: on Windows it
// otherwise writes the old "ANSI" code page, which turns "–" in a title into a
// byte that is not valid UTF-8, so the saved file's path could not be found.
func (r *Runner) command(ctx context.Context, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, r.YtDlp, args...)
	proc.Prepare(cmd)
	cmd.Cancel = func() error { return proc.Kill(cmd) }
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8", "PYTHONUTF8=1")
	return cmd
}

// Format is one downloadable stream of a video, as reported by the site.
type Format struct {
	ID       string
	Ext      string
	Height   int
	HasVideo bool
	HasAudio bool
	VCodec   string
	ACodec   string
	Rate     float64 // total bitrate in kbit/s
	Size     int64   // bytes; 0 when the site does not say
}

// Option is one choice shown to the user: a quality and its estimated size.
type Option struct {
	Preset  Preset
	Label   string // "1080p", "MP3"
	Detail  string // "MP4", "Audio only"
	Size    int64  // estimated bytes, 0 when unknown
	Audio   bool
	Streams int // 2 = video and audio are fetched separately and merged
}

// Details is everything the link popup shows about a video.
type Details struct {
	Title       string
	Uploader    string
	Site        string
	Thumbnail   string
	DurationSec float64
	Formats     []Format
	Options     []Option
}

// Option returns the option for a preset, if this video offers it.
func (d *Details) Option(p Preset) (Option, bool) {
	for _, o := range d.Options {
		if o.Preset == p {
			return o, true
		}
	}
	return Option{}, false
}

type rawFormat struct {
	FormatID       string   `json:"format_id"`
	Ext            string   `json:"ext"`
	VCodec         string   `json:"vcodec"`
	ACodec         string   `json:"acodec"`
	Height         *float64 `json:"height"`
	TBR            *float64 `json:"tbr"`
	ABR            *float64 `json:"abr"`
	Filesize       *float64 `json:"filesize"`
	FilesizeApprox *float64 `json:"filesize_approx"`
}

type rawInfo struct {
	Type      string      `json:"_type"`
	Title     string      `json:"title"`
	Uploader  string      `json:"uploader"`
	Channel   string      `json:"channel"`
	Extractor string      `json:"extractor_key"`
	Thumbnail string      `json:"thumbnail"`
	Duration  float64     `json:"duration"`
	Formats   []rawFormat `json:"formats"`
	rawFormat             // a page with one plain stream has its details at the top level
}

func num(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func toFormat(r rawFormat, duration float64) Format {
	f := Format{ID: r.FormatID, Ext: r.Ext, Height: int(num(r.Height)), VCodec: r.VCodec, ACodec: r.ACodec}
	f.HasVideo = r.VCodec != "none" && (r.VCodec != "" || f.Height > 0)
	f.HasAudio = r.ACodec != "none" && !(f.HasVideo && r.ACodec == "" && r.VCodec == "")
	f.Rate = num(r.TBR)
	if f.Rate == 0 {
		f.Rate = num(r.ABR)
	}
	switch {
	case num(r.Filesize) > 0:
		f.Size = int64(*r.Filesize)
	case num(r.FilesizeApprox) > 0:
		f.Size = int64(*r.FilesizeApprox)
	case f.Rate > 0 && duration > 0:
		f.Size = int64(f.Rate * 1000 / 8 * duration) // kilobits per second -> bytes
	}
	return f
}

// baseArgs are used by every yt-dlp call.
func (r *Runner) baseArgs() []string {
	args := []string{"--no-playlist", "--no-warnings", "--no-colors", "--socket-timeout", "30", "--encoding", "utf-8"}
	if r.CookiesFrom != "" {
		args = append(args, "--cookies-from-browser", r.CookiesFrom)
	}
	if r.Deno != "" {
		args = append(args, "--js-runtimes", "deno:"+r.Deno)
	}
	if r.FFmpeg != "" {
		args = append(args, "--ffmpeg-location", filepath.Dir(r.FFmpeg))
	}
	return args
}

// Inspect asks yt-dlp what the link contains: title, thumbnail and every
// quality on offer with an estimated size. Nothing is downloaded.
func (r *Runner) Inspect(ctx context.Context, url string) (*Details, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	args := append([]string{"-J"}, r.baseArgs()...)
	args = append(args, "--", url)

	var out, errOut bytes.Buffer
	cmd := r.command(ctx, args)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, explain(errOut.String(), err, r.CookiesFrom)
	}

	var raw rawInfo
	if err := json.Unmarshal(out.Bytes(), &raw); err != nil {
		return nil, fmt.Errorf("could not read what yt-dlp found: %w", err)
	}
	if raw.Type == "playlist" || raw.Type == "multi_video" {
		return nil, ErrPlaylist
	}

	d := &Details{
		Title:       strings.TrimSpace(raw.Title),
		Uploader:    firstNonEmpty(raw.Uploader, raw.Channel),
		Site:        raw.Extractor,
		Thumbnail:   raw.Thumbnail,
		DurationSec: raw.Duration,
	}
	if d.Title == "" {
		d.Title = "video"
	}
	rawFormats := raw.Formats
	if len(rawFormats) == 0 {
		rawFormats = []rawFormat{raw.rawFormat}
	}
	for _, rf := range rawFormats {
		d.Formats = append(d.Formats, toFormat(rf, raw.Duration))
	}
	d.Options = buildOptions(d)
	return d, nil
}

// --------------------------------------------------------- choosing options

var heightPresets = []struct {
	p Preset
	h int
}{{P1080, 1080}, {P720, 720}, {P480, 480}, {P360, 360}}

func isH264(f Format) bool {
	c := strings.ToLower(f.VCodec)
	return strings.HasPrefix(c, "avc1") || strings.HasPrefix(c, "h264")
}

func isAAC(f Format) bool {
	c := strings.ToLower(f.ACodec)
	return strings.HasPrefix(c, "mp4a") || strings.HasPrefix(c, "aac")
}

// pickVideo mirrors what the download will select: the tallest stream up to
// maxHeight (0 = no limit), and among equals one that plays everywhere (H.264).
func (d *Details) pickVideo(maxHeight int, preferH264 bool) (Format, bool) {
	var best Format
	found := false
	better := func(a, b Format) bool { // is a better than b?
		if a.Height != b.Height {
			return a.Height > b.Height
		}
		if preferH264 && isH264(a) != isH264(b) {
			return isH264(a)
		}
		if a.HasAudio != b.HasAudio { // a separate audio stream gives better quality than a muxed one
			return !a.HasAudio
		}
		return a.Rate > b.Rate
	}
	for _, f := range d.Formats {
		if !f.HasVideo || f.Height <= 0 || (maxHeight > 0 && f.Height > maxHeight) {
			continue
		}
		if !found || better(f, best) {
			best, found = f, true
		}
	}
	return best, found
}

func (d *Details) pickAudio(preferAAC bool) (Format, bool) {
	var best Format
	found := false
	for _, f := range d.Formats {
		if !f.HasAudio || f.HasVideo {
			continue
		}
		better := !found || f.Rate > best.Rate
		if preferAAC && found && isAAC(f) != isAAC(best) {
			better = isAAC(f)
		}
		if better {
			best, found = f, true
		}
	}
	return best, found
}

func heightLabel(h int) string {
	switch {
	case h >= 4320:
		return "8K"
	case h >= 2160:
		return "4K"
	}
	return fmt.Sprintf("%dp", h)
}

func buildOptions(d *Details) []Option {
	var opts []Option
	maxH := 0
	for _, f := range d.Formats {
		if f.HasVideo && f.Height > maxH {
			maxH = f.Height
		}
	}

	videoOption := func(p Preset, label string, limit int, preferH264 bool) (Option, bool) {
		v, ok := d.pickVideo(limit, preferH264)
		if !ok {
			return Option{}, false
		}
		o := Option{Preset: p, Label: label, Detail: strings.ToUpper(p.Ext()), Size: v.Size, Streams: 1}
		if !v.HasAudio {
			if a, ok := d.pickAudio(preferH264); ok {
				o.Size += a.Size
				o.Streams = 2
			}
		}
		if v.Size == 0 {
			o.Size = 0 // a partial total would be misleading
		}
		return o, true
	}

	shown := 0
	for _, hp := range heightPresets {
		if hp.h > maxH {
			continue
		}
		if o, ok := videoOption(hp.p, fmt.Sprintf("%dp", hp.h), hp.h, true); ok {
			opts = append(opts, o)
			shown++
		}
	}
	// "Best" only earns a place when it offers something the others do not
	// (1440p, 4K, 8K), or when the video is too small for any fixed choice.
	if maxH > 1080 || (shown == 0 && maxH > 0) {
		if o, ok := videoOption(Best, heightLabel(maxH), 0, false); ok {
			opts = append([]Option{o}, opts...)
		}
	}

	if a, ok := d.pickAudio(true); ok {
		mp3 := Option{Preset: MP3, Label: "MP3", Detail: "Audio only", Audio: true, Streams: 1}
		if d.DurationSec > 0 {
			mp3.Size = int64(d.DurationSec * 245 * 1000 / 8) // best-quality VBR is about 245 kbit/s
		}
		m4a := Option{Preset: M4A, Label: "M4A", Detail: "Audio only", Audio: true, Size: a.Size, Streams: 1}
		opts = append(opts, mp3, m4a)
	}
	return opts
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// ---------------------------------------------------------------- download

// Job is one download.
type Job struct {
	URL           string
	Dir           string // finished file goes here
	TempDir       string // partial files go here (kept when paused, so it can resume)
	BaseName      string // file name without extension
	Preset        Preset
	Connections   int
	ExpectedBytes int64
	Streams       int
	RateLimit     int64 // bytes per second; 0 = no limit (read when the download starts)
}

// Progress is the overall state, across both streams and any conversion.
type Progress struct {
	Downloaded int64
	Total      int64 // 0 when unknown
	Speed      float64
	ETA        time.Duration
	Phase      string // "", or what is happening after the download ("Merging video and audio…")
}

// Download runs yt-dlp and returns the path of the finished file. If ctx is
// cancelled, yt-dlp and everything it started are stopped; partial files stay
// in Job.TempDir so the same Job can be run again to continue.
func (r *Runner) Download(ctx context.Context, j Job, on func(Progress)) (string, error) {
	if on == nil {
		on = func(Progress) {}
	}
	if err := os.MkdirAll(j.Dir, 0o755); err != nil {
		return "", err
	}
	if err := os.MkdirAll(j.TempDir, 0o755); err != nil {
		return "", err
	}
	conns := min(max(j.Connections, 1), 16)

	args := r.baseArgs()
	args = append(args,
		"--newline", "--progress",
		"--progress-template", "download:HXP %(progress.status)s|%(progress.downloaded_bytes)s|%(progress.total_bytes)s|%(progress.total_bytes_estimate)s|%(progress.speed)s|%(progress.filename)s",
		"--progress-template", "postprocess:HXPP %(progress.postprocessor)s %(progress.status)s",
		"--print", "after_move:HXFILE %(filepath)s",
		"--windows-filenames", "--no-mtime", "--embed-metadata",
		"--concurrent-fragments", strconv.Itoa(conns),
		"--retries", "10", "--fragment-retries", "10",
		"-P", "home:"+j.Dir, "-P", "temp:"+j.TempDir,
		"-o", strings.ReplaceAll(j.BaseName, "%", "%%")+".%(ext)s",
	)
	if j.RateLimit > 0 {
		args = append(args, "--limit-rate", strconv.FormatInt(j.RateLimit, 10))
	}
	args = append(args, j.Preset.formatArgs()...)
	args = append(args, "--", j.URL)

	agg := &aggregator{expected: j.ExpectedBytes, streams: max(j.Streams, 1), files: map[string]*fileState{}}
	var (
		mu       sync.Mutex
		finalLoc string
		errTail  tail
	)
	cmd := r.command(ctx, args)
	handle := func(line string) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasPrefix(line, "HXP "):
			if p, ok := agg.download(strings.TrimPrefix(line, "HXP ")); ok {
				on(p)
			}
		case strings.HasPrefix(line, "HXPP "):
			if p, ok := agg.postprocess(strings.TrimPrefix(line, "HXPP ")); ok {
				on(p)
			}
		case strings.HasPrefix(line, "HXFILE "):
			finalLoc = strings.TrimSpace(strings.TrimPrefix(line, "HXFILE "))
		}
	}
	// yt-dlp prints download progress on stdout but merge/convert progress on
	// stderr, so both streams go through the same line handler.
	cmd.Stdout = &lineWriter{fn: handle}
	cmd.Stderr = io.MultiWriter(&errTail, &lineWriter{fn: handle})

	runErr := cmd.Run()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if runErr != nil {
		return "", explain(errTail.String(), runErr, r.CookiesFrom)
	}
	mu.Lock()
	defer mu.Unlock()
	found, ok := locateOutput(finalLoc, j.Dir, j.BaseName, j.Preset.Ext())
	if !ok {
		if finalLoc == "" {
			return "", errors.New("yt-dlp finished but did not say where it saved the file")
		}
		return "", fmt.Errorf("the download finished but the file could not be found in %s", j.Dir)
	}
	_ = os.RemoveAll(j.TempDir) // empty by now; keep the folder tidy
	return found, nil
}

// ------------------------------------------------------------ progress math

type fileState struct{ downloaded, total int64 }

// aggregator turns yt-dlp's per-file progress lines into one overall figure.
// A typical YouTube download is two files (video, then audio), so the bar must
// keep climbing across both instead of jumping back to 0 when audio starts.
type aggregator struct {
	expected int64
	streams  int
	files    map[string]*fileState
	phase    string
	last     Progress
	maxDone  int64   // yt-dlp reports bytes from several threads, slightly out of order
	ratio    float64 // highest fraction shown so far; the bar never moves backwards
}

func parseNum(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return 0
	}
	return f
}

// download handles "status|downloaded|total|estimate|speed|filename".
func (a *aggregator) download(rest string) (Progress, bool) {
	f := strings.SplitN(rest, "|", 6)
	if len(f) < 6 {
		return Progress{}, false
	}
	status, name := f[0], f[5]
	st := a.files[name]
	if st == nil {
		st = &fileState{}
		a.files[name] = st
	}
	if d := int64(parseNum(f[1])); d > st.downloaded {
		st.downloaded = d // never let one file's count go down
	}
	if t := int64(parseNum(f[2])); t > 0 {
		st.total = t
	} else if e := int64(parseNum(f[3])); e > 0 {
		st.total = e
	}
	if status == "finished" && st.total > 0 {
		st.downloaded = st.total
	}
	return a.snapshot(parseNum(f[4])), true
}

func (a *aggregator) snapshot(speed float64) Progress {
	var done, known int64
	withTotal := 0
	for _, s := range a.files {
		done += s.downloaded
		if s.total > 0 {
			known += s.total
			withTotal++
		}
	}
	if done < a.maxDone {
		done = a.maxDone
	}
	a.maxDone = done
	total := a.expected
	if total <= 0 && withTotal > 0 {
		// No size up front: scale what we know by how many streams there are.
		total = known * int64(a.streams) / int64(withTotal)
	}
	if total > 0 && done > total {
		total = done // an estimate that was too low must not give 130 %
	}
	if total > 0 {
		// Size estimates swing around early in a download. Hold the bar where it
		// was until the real numbers catch up, instead of letting it dip.
		if r := float64(done) / float64(total); r < a.ratio {
			total = int64(float64(done) / a.ratio)
		} else {
			a.ratio = r
		}
	}
	p := Progress{Downloaded: done, Total: total, Speed: speed, Phase: a.phase}
	if speed > 0 && total > done {
		p.ETA = time.Duration(float64(total-done) / speed * float64(time.Second))
	}
	a.last = p
	return p
}

// postprocess handles "Postprocessor started|finished".
func (a *aggregator) postprocess(rest string) (Progress, bool) {
	f := strings.Fields(rest)
	if len(f) < 2 {
		return Progress{}, false
	}
	label := map[string]string{
		"Merger":         "Merging video and audio…",
		"ExtractAudio":   "Converting audio…",
		"VideoConvertor": "Converting video…",
		"VideoRemuxer":   "Converting video…",
		"EmbedThumbnail": "Adding cover art…",
		"MoveFiles":      "Saving…",
	}[f[0]]
	if label == "" {
		return Progress{}, false
	}
	if f[1] == "started" {
		a.phase = label
	} else if a.phase == label {
		a.phase = ""
	}
	p := a.last
	p.Phase, p.Speed, p.ETA = a.phase, 0, 0
	if a.phase != "" && p.Total > 0 {
		p.Downloaded = p.Total // the download part is complete
	}
	a.last = p
	return p, true
}

// ------------------------------------------------------------------ helpers

// lineWriter splits whatever is written to it into lines.
type lineWriter struct {
	fn  func(string)
	buf []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.fn(strings.TrimRight(string(w.buf[:i]), "\r"))
		w.buf = w.buf[i+1:]
	}
	if len(w.buf) > 1<<20 { // a single absurdly long line: drop it rather than grow forever
		w.buf = nil
	}
	return len(p), nil
}

// tail keeps only the end of a stream, enough to find the last error message.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 32<<10 {
		t.buf = t.buf[len(t.buf)-(32<<10):]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// locateOutput finds the finished file. It trusts the path yt-dlp printed if
// that exists, then the same path read as Windows' old code page, and finally
// looks for the name Helix Tools asked for (BaseName plus any extension), so a
// garbled line can never make a good download look failed.
func locateOutput(printed, dir, base, wantExt string) (string, bool) {
	exists := func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && !st.IsDir()
	}
	for _, p := range []string{printed, decodeLegacy(printed)} {
		if p != "" && exists(p) {
			return p, true
		}
	}
	if base == "" {
		return "", false
	}
	candidates := []string{wantExt, "mkv", "mp4", "webm", "m4a", "mp3", "opus", "ogg", "mov"}
	for _, ext := range candidates {
		if p := filepath.Join(dir, base+"."+ext); exists(p) {
			return p, true
		}
	}
	return "", false
}

// cp1252 holds the characters Windows-1252 puts at 0x80–0x9F (the rest of the
// range matches Latin-1). 0 marks the five unused bytes.
var cp1252 = [32]rune{
	0x20AC, 0, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0, 0x017D, 0,
	0, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0, 0x017E, 0x0178,
}

// decodeLegacy repairs text that arrived in Windows' old code page instead of
// UTF-8 (for example "\x96" for "–"). Valid UTF-8 is returned unchanged.
func decodeLegacy(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c < 0x80:
			b.WriteByte(c)
		case c < 0xA0:
			if r := cp1252[c-0x80]; r != 0 {
				b.WriteRune(r)
			} else {
				b.WriteRune(utf8.RuneError)
			}
		default:
			b.WriteRune(rune(c))
		}
	}
	return b.String()
}

var browserNames = map[string]string{
	"firefox": "Firefox", "chrome": "Chrome", "edge": "Edge", "brave": "Brave", "opera": "Opera", "vivaldi": "Vivaldi", "safari": "Safari",
}

// BrowserLabel is a browser's display name ("firefox" -> "Firefox").
func BrowserLabel(name string) string {
	if l, ok := browserNames[name]; ok {
		return l
	}
	return name
}

// explain turns yt-dlp's error output into one readable sentence. Failures the
// user can fix get a *Error with a Code, so the interface can offer the fix.
// quotedPath finds the file named in a Python error ("... denied: 'C:\\x.tmp'").
var quotedPath = regexp.MustCompile(`'([^']+)'`)

func explain(stderr string, runErr error, browser string) error {
	stderr = decodeLegacy(stderr)
	msg := ""
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "ERROR:") {
			msg = strings.TrimSpace(strings.TrimPrefix(line, "ERROR:"))
		}
	}
	if msg == "" {
		msg = fmt.Sprintf("yt-dlp stopped unexpectedly (%v)", runErr)
	}
	msg = strings.Join(strings.Fields(msg), " ")
	low := strings.ToLower(strings.ReplaceAll(msg, "\u2019", "'"))

	switch {
	case strings.Contains(low, "operation not permitted") && (browser == "safari" || strings.Contains(low, "safari")):
		return &Error{Code: CodeCookies, Msg: "macOS keeps Safari's sign-in private. Give Helix Tools Full Disk Access (System Settings > Privacy & Security > Full Disk Access), then press Retry, or choose Firefox."}
	case strings.Contains(low, "dpapi") || strings.Contains(low, "app-bound") ||
		(strings.Contains(low, "cookie") && (strings.Contains(low, "could not copy") || strings.Contains(low, "decrypt") ||
			strings.Contains(low, "could not find") || strings.Contains(low, "permission") || strings.Contains(low, "locked") ||
			strings.Contains(low, "unsupported browser"))):
		name := BrowserLabel(browser)
		if name == "" {
			name = "the browser"
		}
		switch {
		case strings.Contains(low, "could not find"):
			msg = fmt.Sprintf("No %s sign-in was found on this computer. Choose the browser you use for YouTube.", name)
		case strings.Contains(low, "decrypt") || strings.Contains(low, "dpapi") || strings.Contains(low, "app-bound"):
			msg = fmt.Sprintf("%s protects its sign-in so other apps can't read it. Choose Firefox instead, where this works.", name)
		default:
			msg = fmt.Sprintf("Could not read your %s sign-in while %s is open. Close it completely (check the system tray too) and press Retry, or choose Firefox.", name, name)
		}
		return &Error{Code: CodeCookies, Msg: msg}
	case strings.Contains(low, "confirm your age") || strings.Contains(low, "age-restricted") || strings.Contains(low, "age restricted"):
		return &Error{Code: CodeSignIn, Msg: "This video is age-restricted, so YouTube needs you to be signed in. Let Helix Tools use your browser's YouTube sign-in."}
	case strings.Contains(low, "not a bot") || strings.Contains(low, "confirm you're"):
		if browser != "" {
			return &Error{Code: CodeSignIn, Msg: fmt.Sprintf(
				"YouTube still wants proof you're not a bot. Make sure you're signed in to YouTube in %s, turn off any VPN, and press Retry.", BrowserLabel(browser))}
		}
		return &Error{Code: CodeSignIn, Msg: "YouTube wants proof you're not a bot. Turn off any VPN and press Retry, or let Helix Tools use your browser's YouTube sign-in."}
	case strings.Contains(low, "javascript runtime") || strings.Contains(low, "n challenge") ||
		strings.Contains(low, "nsig") || strings.Contains(low, "signature") || strings.Contains(low, "po token"):
		msg += ". Updating yt-dlp usually fixes this."
	case strings.Contains(low, "errno 13") || strings.Contains(low, "permission denied"):
		where := ""
		if m := quotedPath.FindStringSubmatch(msg); m != nil {
			where = " (" + strings.ReplaceAll(m[1], `\\`, `\`) + ")"
		}
		msg = "Windows would not let Helix Tools write a file" + where + ". If it is in your download folder, choose another folder in Settings, or check that your antivirus's folder protection is not blocking Helix Tools."
	case strings.Contains(low, "unsupported url"):
		msg += ". That page has no video yt-dlp can find."
	case strings.Contains(low, "ffmpeg") && strings.Contains(low, "not found"):
		msg += ". FFmpeg is missing or could not be run."
	}
	return errors.New(msg)
}
