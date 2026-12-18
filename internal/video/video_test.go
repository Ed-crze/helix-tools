package video

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// ---------------------------------------------------------------- unit tests

func TestPresets(t *testing.T) {
	for _, s := range []string{"best", "1080", "720", "480", "360", "mp3", "m4a", " MP3 "} {
		if _, ok := ParsePreset(s); !ok {
			t.Errorf("%q should be a valid preset", s)
		}
	}
	for _, s := range []string{"", "4k", "1080p", "wav", "--exec"} {
		if _, ok := ParsePreset(s); ok {
			t.Errorf("%q must not be a valid preset", s)
		}
	}
	if P720.Ext() != "mp4" || Best.Ext() != "mkv" || MP3.Ext() != "mp3" || M4A.Ext() != "m4a" {
		t.Error("wrong extensions")
	}
	if !MP3.IsAudio() || P720.IsAudio() {
		t.Error("IsAudio is wrong")
	}
	joined := strings.Join(P720.formatArgs(), " ")
	if !strings.Contains(joined, "height<=720") || !strings.Contains(joined, "--merge-output-format mp4") || !strings.Contains(joined, "res,vcodec:h264") {
		t.Errorf("720p args look wrong: %s", joined)
	}
	if !strings.Contains(strings.Join(MP3.formatArgs(), " "), "--audio-format mp3") {
		t.Error("mp3 args should extract audio")
	}
}

func feed(a *aggregator, status string, done, total int64, name string) Progress {
	p, _ := a.download(status + "|" + itoa(done) + "|" + itoa(total) + "|NA|1000.5|" + name)
	return p
}

func itoa(n int64) string {
	if n == 0 {
		return "NA"
	}
	return strings.TrimSpace(strings.Replace(time.Duration(n).String(), "ns", "", 1))
}

func TestProgressDoesNotJumpBackWhenAudioStarts(t *testing.T) {
	a := &aggregator{expected: 1000, streams: 2, files: map[string]*fileState{}}
	var last int64
	step := func(p Progress) {
		if p.Downloaded < last {
			t.Fatalf("progress went backwards: %d after %d", p.Downloaded, last)
		}
		last = p.Downloaded
		if p.Total != 1000 {
			t.Fatalf("total should stay at the expected 1000, got %d", p.Total)
		}
	}
	step(feed(a, "downloading", 400, 800, "v.mp4"))
	step(feed(a, "finished", 800, 800, "v.mp4"))
	step(feed(a, "downloading", 50, 200, "a.m4a")) // the audio stream starts at 0 again
	p := feed(a, "finished", 200, 200, "a.m4a")
	step(p)
	if p.Downloaded != 1000 {
		t.Fatalf("both streams done should be 1000, got %d", p.Downloaded)
	}
}

func TestProgressWithoutExpectedSizeScalesByStreams(t *testing.T) {
	a := &aggregator{streams: 2, files: map[string]*fileState{}}
	p := feed(a, "downloading", 100, 800, "v.mp4")
	if p.Total != 1600 {
		t.Fatalf("one of two streams known (800) should extrapolate to 1600, got %d", p.Total)
	}
}

func TestProgressNeverExceedsTotal(t *testing.T) {
	a := &aggregator{expected: 500, streams: 1, files: map[string]*fileState{}}
	p := feed(a, "downloading", 900, 900, "v.mp4")
	if p.Downloaded > p.Total {
		t.Fatalf("downloaded %d must not exceed total %d", p.Downloaded, p.Total)
	}
}

func TestProgressSurvivesOutOfOrderUpdatesAndSwingingEstimates(t *testing.T) {
	// Taken from a real yt-dlp run with concurrent fragments.
	a := &aggregator{streams: 1, files: map[string]*fileState{}}
	est := []struct{ done, total int64 }{{1858, 3716}, {1024, 57076}, {3906, 60792}, {8002, 17672}, {29372, 57910}, {26467, 52561}, {22371, 78910}, {29489, 46593}}
	var lastDone int64
	var lastRatio float64
	for _, e := range est {
		p, _ := a.download("downloading|" + itoa2(e.done) + "|NA|" + itoa2(e.total) + "|0|x.mp4")
		if p.Downloaded < lastDone {
			t.Fatalf("downloaded went backwards: %d after %d", p.Downloaded, lastDone)
		}
		if r := float64(p.Downloaded) / float64(p.Total); r+1e-9 < lastRatio {
			t.Fatalf("the percentage went backwards: %.3f after %.3f", r, lastRatio)
		}
		lastDone, lastRatio = p.Downloaded, float64(p.Downloaded)/float64(p.Total)
	}
}

func itoa2(n int64) string { return strconv.FormatInt(n, 10) }

func TestPostprocessPhases(t *testing.T) {
	a := &aggregator{expected: 100, streams: 1, files: map[string]*fileState{}}
	feed(a, "finished", 100, 100, "v.mp4")
	p, ok := a.postprocess("Merger started")
	if !ok || p.Phase != "Merging video and audio…" || p.Downloaded != 100 {
		t.Fatalf("merge should show a phase at 100%%: %+v", p)
	}
	p, _ = a.postprocess("Merger finished")
	if p.Phase != "" {
		t.Fatalf("phase should clear when finished: %+v", p)
	}
	if _, ok := a.postprocess("SomethingInternal started"); ok {
		t.Fatal("unknown postprocessors must not produce updates")
	}
}

func TestExplain(t *testing.T) {
	cases := map[string]string{
		"ERROR: [youtube] abc: Video unavailable. This video is private": "private",
		"ERROR: [youtube] x: Sign in to confirm you’re not a bot":        "Turn off any VPN",
		"ERROR: [youtube] x: n challenge solving failed":                 "Updating yt-dlp",
		"ERROR: Unsupported URL: http://example.com":                     "no video",
		"WARNING: something\nERROR: first\nERROR: the real one":          "the real one",
	}
	for in, want := range cases {
		if got := explain(in, errors.New("exit status 1"), "").Error(); !strings.Contains(got, want) {
			t.Errorf("explain(%q) = %q, want it to contain %q", in, got, want)
		}
	}
	if got := explain("", errors.New("boom"), "").Error(); !strings.Contains(got, "boom") {
		t.Errorf("no error line should fall back to the run error, got %q", got)
	}
}

func TestLineWriterHandlesSplitChunks(t *testing.T) {
	var lines []string
	w := &lineWriter{fn: func(s string) { lines = append(lines, s) }}
	w.Write([]byte("HXP one\r\nHX"))
	w.Write([]byte("P two\nthree"))
	w.Write([]byte("\n"))
	if strings.Join(lines, "|") != "HXP one|HXP two|three" {
		t.Fatalf("got %q", lines)
	}
}

// --------------------------------------------- integration with REAL programs
// These run the real yt-dlp and ffmpeg against a small local web site whose
// video has separate audio and video streams, like YouTube. They are skipped
// on machines that do not have both programs.

func realRunner(t *testing.T) *Runner {
	t.Helper()
	y, err1 := exec.LookPath("yt-dlp")
	f, err2 := exec.LookPath("ffmpeg")
	if err1 != nil || err2 != nil {
		t.Skip("yt-dlp and ffmpeg are not installed here")
	}
	return &Runner{YtDlp: y, FFmpeg: f}
}

// site builds the test web site and returns the page URL. Every request is
// delayed by `delay`, so tests have time to pause or cancel.
func site(t *testing.T, delay time.Duration) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("ffmpeg", append([]string{"-loglevel", "error", "-y"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
		}
	}
	run("-f", "lavfi", "-i", "testsrc=duration=4:size=640x360:rate=25", "-f", "lavfi", "-i", "sine=frequency=440:duration=4",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", filepath.Join(dir, "sample.mp4"))
	run("-i", filepath.Join(dir, "sample.mp4"), "-map", "0:v", "-map", "0:a", "-c", "copy", "-f", "dash", "-seg_duration", "1", filepath.Join(dir, "manifest.mpd"))
	run("-i", filepath.Join(dir, "sample.mp4"), "-frames:v", "1", filepath.Join(dir, "thumb.jpg"))

	fs := http.FileServer(http.Dir(dir))
	mux := http.NewServeMux()
	srv := httptest.NewUnstartedServer(mux)
	base := "http://" + srv.Listener.Addr().String() // known before the server starts, so no race
	mux.HandleFunc("/page.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<!doctype html><html><head><title>Test Clip: Cafe &amp; Songs</title>
<meta property="og:title" content="Test Clip: Cafe &amp; Songs"><meta property="og:image" content="` + base + `/thumb.jpg"></head>
<body><video controls><source src="manifest.mpd" type="application/dash+xml"></video></body></html>`))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(delay)
		fs.ServeHTTP(w, r)
	})
	srv.Start()
	t.Cleanup(srv.Close)
	return base + "/page.html"
}

func streams(t *testing.T, file string) string {
	t.Helper()
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_type", "-of", "csv=p=0", file).Output()
	if err != nil {
		t.Fatalf("ffprobe %s: %v", file, err)
	}
	return strings.Join(strings.Fields(string(out)), ",")
}

func TestRealInspectListsOnlyQualitiesThatExist(t *testing.T) {
	r := realRunner(t)
	d, err := r.Inspect(context.Background(), site(t, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(d.Title, "Test Clip") || d.Thumbnail == "" {
		t.Fatalf("unexpected details: %+v", d)
	}
	var got []string
	for _, o := range d.Options {
		got = append(got, string(o.Preset))
	}
	// The test video is 640x360, so 720p and 1080p must not be offered.
	if strings.Join(got, ",") != "360,mp3,m4a" {
		t.Fatalf("options = %v, want only what a 360p video can offer", got)
	}
	if o, _ := d.Option(P360); o.Streams != 2 {
		t.Fatalf("video and audio are separate streams here, got %d", o.Streams)
	}
}

func TestRealDownloadMergesVideoAndAudio(t *testing.T) {
	r := realRunner(t)
	url := site(t, 0)
	root := t.TempDir()
	job := Job{URL: url, Dir: filepath.Join(root, "out"), TempDir: filepath.Join(root, "tmp"), BaseName: "My 100% Clip", Preset: P720, Connections: 4, Streams: 2}

	var seen []Progress
	path, err := r.Download(context.Background(), job, func(p Progress) { seen = append(seen, p) })
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "My 100% Clip.mp4" {
		t.Fatalf("unexpected file name %q (a %% in the title must survive)", path)
	}
	if got := streams(t, path); !strings.Contains(got, "video") || !strings.Contains(got, "audio") {
		t.Fatalf("the merged file needs both streams, has %q", got)
	}
	if _, err := os.Stat(job.TempDir); err == nil {
		t.Fatal("the temp folder should be gone after a successful download")
	}
	sawMerge := false
	var prev int64
	for _, p := range seen {
		if p.Downloaded < prev {
			t.Fatalf("progress went backwards: %d after %d", p.Downloaded, prev)
		}
		prev = p.Downloaded
		sawMerge = sawMerge || p.Phase == "Merging video and audio…"
	}
	if len(seen) == 0 || !sawMerge {
		t.Fatalf("expected progress updates including the merge phase (got %d updates, merge=%v)", len(seen), sawMerge)
	}
}

func TestRealDownloadExtractsMP3(t *testing.T) {
	r := realRunner(t)
	root := t.TempDir()
	job := Job{URL: site(t, 0), Dir: filepath.Join(root, "out"), TempDir: filepath.Join(root, "tmp"), BaseName: "Song", Preset: MP3, Connections: 2, Streams: 1}

	path, err := r.Download(context.Background(), job, nil)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Ext(path) != ".mp3" {
		t.Fatalf("expected an .mp3, got %s", path)
	}
	if got := streams(t, path); got != "audio" && got != "audio,video" { // cover art counts as a video stream
		t.Fatalf("an MP3 should hold audio (and maybe cover art), has %q", got)
	}
}

func TestRealCancelStopsEverythingAndCanBeResumed(t *testing.T) {
	r := realRunner(t)
	root := t.TempDir()
	url := site(t, 400*time.Millisecond) // slow enough to interrupt
	job := Job{URL: url, Dir: filepath.Join(root, "out"), TempDir: filepath.Join(root, "tmp"), BaseName: "KILLTEST-unique-name", Preset: P720, Connections: 1, Streams: 2}

	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := r.Download(ctx, job, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected the cancel error, got %v", err)
	}
	if took := time.Since(start); took > 8*time.Second {
		t.Fatalf("cancelling took %v, the program was not stopped promptly", took)
	}
	time.Sleep(300 * time.Millisecond)
	if out, _ := exec.Command("pgrep", "-f", "KILLTEST-unique-name").Output(); strings.TrimSpace(string(out)) != "" {
		t.Fatalf("yt-dlp is still running after cancel: pid(s) %s", out)
	}

	// Running the same job again (the "Resume" button) must finish the download.
	fast := site(t, 0)
	job.URL = fast
	path, err := r.Download(context.Background(), job, nil)
	if err != nil {
		t.Fatalf("resume failed: %v", err)
	}
	if got := streams(t, path); !strings.Contains(got, "video") {
		t.Fatalf("resumed file is broken: %q", got)
	}
}

func TestRealErrorsAreReadable(t *testing.T) {
	r := realRunner(t)
	_, err := r.Inspect(context.Background(), "http://127.0.0.1:1/nothing")
	if err == nil || err.Error() == "" || strings.Contains(err.Error(), "exit status") && !strings.Contains(err.Error(), "ERROR") && len(err.Error()) < 20 {
		t.Fatalf("expected a readable error, got %v", err)
	}
	t.Logf("error shown to the user: %v", err)
}

// ------------------------------------------------ choosing the options shown

const MB = 1 << 20

// youtubeLike is shaped like a real YouTube video: separate video-only and
// audio-only streams, H.264 and VP9 at the same heights, and a 4K VP9 stream.
func youtubeLike() *Details {
	d := &Details{DurationSec: 300}
	add := func(id string, h int, vcodec, acodec string, mb int64, rate float64) {
		f := Format{ID: id, Height: h, VCodec: vcodec, ACodec: acodec, Size: mb * MB, Rate: rate}
		f.HasVideo = vcodec != "none"
		f.HasAudio = acodec != "none"
		d.Formats = append(d.Formats, f)
	}
	add("401", 2160, "av01.0.12M.08", "none", 400, 11000)
	add("313", 2160, "vp9", "none", 300, 8000)
	add("137", 1080, "avc1.640028", "none", 100, 2700)
	add("248", 1080, "vp9", "none", 70, 1900)
	add("136", 720, "avc1.4d401f", "none", 50, 1300)
	add("135", 480, "avc1.4d401e", "none", 25, 700)
	add("134", 360, "avc1.4d401e", "none", 15, 400)
	add("160", 144, "avc1.4d400c", "none", 5, 100)
	add("140", 0, "none", "mp4a.40.2", 5, 129)
	add("251", 0, "none", "opus", 4, 140)
	add("18", 360, "avc1.42001E", "mp4a.40.2", 20, 560) // an old muxed stream
	d.Options = buildOptions(d)
	return d
}

func TestOptionsForARealisticVideo(t *testing.T) {
	d := youtubeLike()
	var labels []string
	for _, o := range d.Options {
		labels = append(labels, o.Label)
	}
	if got := strings.Join(labels, ","); got != "4K,1080p,720p,480p,360p,MP3,M4A" {
		t.Fatalf("options = %s", got)
	}
	size := func(p Preset) int64 { o, _ := d.Option(p); return o.Size / MB }
	if size(P1080) != 105 { // H.264 1080p (100) + AAC audio (5), not the smaller VP9
		t.Errorf("1080p should be about 105 MB, got %d", size(P1080))
	}
	if size(P720) != 55 || size(P480) != 30 || size(P360) != 20 {
		t.Errorf("sizes are off: 720p=%d 480p=%d 360p=%d", size(P720), size(P480), size(P360))
	}
	if best, _ := d.Option(Best); best.Size/MB != 404 || best.Label != "4K" { // 4K AV1 (400, the highest bitrate, as yt-dlp would pick) + opus audio (4)
		t.Errorf("best: %+v", best)
	}
	if m, _ := d.Option(M4A); m.Size/MB != 5 || !m.Audio {
		t.Errorf("m4a: %+v", m)
	}
	if mp3, _ := d.Option(MP3); mp3.Size < 8*MB || mp3.Size > 10*MB { // 5 minutes at about 245 kbit/s
		t.Errorf("mp3 estimate looks wrong: %d bytes", mp3.Size)
	}
	if o, _ := d.Option(P1080); o.Streams != 2 {
		t.Errorf("a YouTube 1080p needs a merge, streams = %d", o.Streams)
	}
}

func TestSmallVideosOnlyOfferWhatExists(t *testing.T) {
	d := &Details{DurationSec: 60}
	d.Formats = []Format{{ID: "a", Height: 240, HasVideo: true, HasAudio: true, VCodec: "avc1", ACodec: "mp4a", Size: 3 * MB}}
	d.Options = buildOptions(d)
	if len(d.Options) != 1 || d.Options[0].Preset != Best || d.Options[0].Label != "240p" || d.Options[0].Streams != 1 {
		t.Fatalf("a 240p muxed video should offer just 'Best 240p' as one stream, got %+v", d.Options)
	}
	// 720p source: 720p and below are offered, and "Best" would be a duplicate of 720p.
	d = youtubeLike()
	d.Formats = d.Formats[4:]
	d.Options = buildOptions(d)
	if _, ok := d.Option(Best); ok {
		t.Error("Best adds nothing when 720p is the top quality, so it should be hidden")
	}
	if _, ok := d.Option(P1080); ok {
		t.Error("1080p must not be offered for a 720p video")
	}
}

func TestAudioOnlyLinksOfferAudioChoices(t *testing.T) {
	d := &Details{DurationSec: 200, Formats: []Format{{ID: "x", HasAudio: true, ACodec: "mp3", Rate: 128, Size: 3 * MB}}}
	d.Options = buildOptions(d)
	var got []string
	for _, o := range d.Options {
		got = append(got, string(o.Preset))
	}
	if strings.Join(got, ",") != "mp3,m4a" {
		t.Fatalf("an audio-only link should offer only audio, got %v", got)
	}
}

func TestUnknownSizesStayUnknownInsteadOfWrong(t *testing.T) {
	d := &Details{Formats: []Format{
		{ID: "v", Height: 720, HasVideo: true, VCodec: "avc1"}, // no size, no bitrate, no duration
		{ID: "a", HasAudio: true, ACodec: "mp4a", Size: 5 * MB},
	}}
	d.Options = buildOptions(d)
	if o, _ := d.Option(P720); o.Size != 0 {
		t.Fatalf("with an unknown video size the total must be unknown (0), not just the audio part: %d", o.Size)
	}
}

// ------------------------------------------- Windows text and sign-in fixes

func TestDecodeLegacyRepairsWindowsCodePageText(t *testing.T) {
	cases := map[string]string{
		"Magneto vs. Doctor Doom \x96 4K Clip.mkv": "Magneto vs. Doctor Doom – 4K Clip.mkv", // the real bug
		"Sign in to confirm you\x92re not a bot":   "Sign in to confirm you’re not a bot",   // the "you�re" in the error
		"Caf\xe9 \x93live\x94":                     "Café “live”",
		"already fine – ünïcode":                   "already fine – ünïcode", // valid UTF-8 is never touched
	}
	for in, want := range cases {
		if got := decodeLegacy(in); got != want {
			t.Errorf("decodeLegacy(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLocateOutputNeverLosesAFinishedDownload(t *testing.T) {
	dir := t.TempDir()
	name := "Magneto vs. Doctor Doom – 4K Clip _ Avengers_ Doomsday (2026)"
	real := filepath.Join(dir, name+".mkv")
	if err := os.WriteFile(real, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	garbled := filepath.Join(dir, "Magneto vs. Doctor Doom \x96 4K Clip _ Avengers_ Doomsday (2026).mkv")

	if p, ok := locateOutput(real, dir, name, "mkv"); !ok || p != real {
		t.Fatalf("a correct path must be used as is: %q %v", p, ok)
	}
	if p, ok := locateOutput(garbled, dir, name, "mkv"); !ok || p != real {
		t.Fatalf("a path in the old Windows code page must be repaired: %q %v", p, ok)
	}
	if p, ok := locateOutput("", dir, name, "mp4"); !ok || p != real {
		t.Fatalf("with no usable path, the file must be found by its name (even with another extension): %q %v", p, ok)
	}
	if _, ok := locateOutput("", dir, "something else", "mp4"); ok {
		t.Fatal("an unrelated name must not match")
	}
}

func TestSignInProblemsGetACodeAndAPlainMessage(t *testing.T) {
	type c struct {
		stderr, browser, code, contains string
	}
	cases := []c{
		{"ERROR: [youtube] ITFAGyylx4A: Sign in to confirm you\x92re not a bot. This helps protect our community. Use --cookies-from-browser or --cookies", "", CodeSignIn, "Turn off any VPN"},
		{"ERROR: [youtube] x: Sign in to confirm you're not a bot.", "firefox", CodeSignIn, "signed in to YouTube in Firefox"},
		{"ERROR: [youtube] x: Sign in to confirm your age. This video may be inappropriate for some users.", "", CodeSignIn, "age-restricted"},
		{"ERROR: could not find firefox cookies database in '/home/x/.mozilla/firefox'", "firefox", CodeCookies, "No Firefox sign-in was found"},
		{"ERROR: Could not copy Chrome cookie database. See https://github.com/yt-dlp/yt-dlp/issues/7271 for more info", "edge", CodeCookies, "Close it completely"},
		{"ERROR: Failed to decrypt with DPAPI. See https://github.com/yt-dlp/yt-dlp/issues/10927 for more info", "chrome", CodeCookies, "Chrome protects its sign-in"},
	}
	for _, tc := range cases {
		err := explain(tc.stderr, errors.New("exit status 1"), tc.browser)
		var ve *Error
		if !errors.As(err, &ve) || ve.Code != tc.code {
			t.Errorf("%q: want code %q, got %v", tc.stderr, tc.code, err)
			continue
		}
		if !strings.Contains(ve.Msg, tc.contains) || strings.Contains(ve.Msg, "\uFFFD") {
			t.Errorf("%q: message %q should contain %q and no broken characters", tc.stderr, ve.Msg, tc.contains)
		}
	}
	var ve *Error
	if errors.As(explain("ERROR: [youtube] x: Video unavailable", errors.New("x"), ""), &ve) {
		t.Error("an ordinary failure must not offer a sign-in fix")
	}
}

func TestBrowserSignInIsPassedToYtDlp(t *testing.T) {
	r := &Runner{YtDlp: "yt-dlp", CookiesFrom: "firefox"}
	args := strings.Join(r.baseArgs(), " ")
	if !strings.Contains(args, "--cookies-from-browser firefox") || !strings.Contains(args, "--encoding utf-8") {
		t.Fatalf("args: %s", args)
	}
	if strings.Contains(strings.Join((&Runner{YtDlp: "y"}).baseArgs(), " "), "cookies") {
		t.Fatal("no browser chosen: no cookies flag")
	}
	for _, b := range []string{"", "firefox", "edge"} {
		if !ValidBrowser(b) {
			t.Errorf("%q should be valid", b)
		}
	}
	for _, b := range []string{"firefox --exec x", "FIREFOX"} {
		if ValidBrowser(b) {
			t.Errorf("%q must be refused", b)
		}
	}
	// Safari is offered on a Mac only.
	has := func(list []string, b string) bool {
		for _, x := range list {
			if x == b {
				return true
			}
		}
		return false
	}
	if has(browsersFor("windows"), "safari") || !has(browsersFor("darwin"), "safari") {
		t.Error("Safari belongs on the Mac list only")
	}
}

// The real bug end to end: a title with "–", and a yt-dlp that would print in
// the old Windows code page. The download must succeed and find its file.
func TestRealTitleWithEnDashOnALegacyCodePage(t *testing.T) {
	r := realRunner(t)
	t.Setenv("PYTHONIOENCODING", "cp1252") // what a Windows pipe gives by default
	root := t.TempDir()
	base := "Magneto vs. Doctor Doom – 4K Clip _ Avengers_ Doomsday (2026)"
	job := Job{URL: site(t, 0), Dir: filepath.Join(root, "Video"), TempDir: filepath.Join(root, "tmp"), BaseName: base, Preset: Best, Connections: 2, Streams: 2}
	path, err := r.Download(context.Background(), job, nil)
	if err != nil {
		t.Fatalf("this is the exact error from the screenshot: %v", err)
	}
	if filepath.Base(path) != base+".mkv" {
		t.Fatalf("got %q", path)
	}
}

func TestRealMissingBrowserSignInIsExplained(t *testing.T) {
	r := realRunner(t)
	t.Setenv("HOME", t.TempDir()) // a home with no browsers in it
	r.CookiesFrom = "firefox"
	_, err := r.Inspect(context.Background(), site(t, 0))
	var ve *Error
	if !errors.As(err, &ve) || ve.Code != CodeCookies || !strings.Contains(ve.Msg, "No Firefox sign-in was found") {
		t.Fatalf("got %v", err)
	}
}
