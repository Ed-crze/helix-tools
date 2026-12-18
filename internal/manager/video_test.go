package manager

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"changeme/internal/video"
)

// fakeVideo stands in for yt-dlp so the manager's behaviour can be tested quickly.
type fakeVideo struct {
	mu        sync.Mutex
	readyErr  error
	probeErr  error
	title     string
	blockOnce bool // first Download waits until it is cancelled, like a long download
	jobs      []video.Job
	calls     int
	inspects  int
	failFirst error          // the first Download returns this (e.g. a bot check)
	options   []video.Option // nil = a typical YouTube list
}

func (f *fakeVideo) Ready() error { return f.readyErr }

func (f *fakeVideo) Inspect(ctx context.Context, url string) (*video.Details, error) {
	f.mu.Lock()
	f.inspects++
	f.mu.Unlock()
	if f.probeErr != nil {
		return nil, f.probeErr
	}
	title := f.title
	if title == "" {
		title = "My Video: Part 1?"
	}
	opts := f.options
	if opts == nil {
		opts = []video.Option{
			{Preset: video.P1080, Label: "1080p", Detail: "MP4", Size: 6000, Streams: 2},
			{Preset: video.P720, Label: "720p", Detail: "MP4", Size: 4000, Streams: 2},
			{Preset: video.MP3, Label: "MP3", Detail: "Audio only", Size: 900, Audio: true, Streams: 1},
			{Preset: video.M4A, Label: "M4A", Detail: "Audio only", Size: 700, Audio: true, Streams: 1},
		}
	}
	return &video.Details{Title: title, Uploader: "Some Channel", Thumbnail: "http://img/x.jpg", Site: "Youtube", DurationSec: 213, Options: opts}, nil
}

func (f *fakeVideo) Download(ctx context.Context, j video.Job, on func(video.Progress)) (string, error) {
	f.mu.Lock()
	f.calls++
	f.jobs = append(f.jobs, j)
	block := f.blockOnce && f.calls == 1
	fail := f.failFirst
	if f.calls > 1 {
		fail = nil
	}
	f.mu.Unlock()
	if fail != nil {
		return "", fail
	}

	os.MkdirAll(j.TempDir, 0o755)
	os.WriteFile(filepath.Join(j.TempDir, "partial.part"), []byte("half"), 0o644)
	on(video.Progress{Downloaded: 1000, Total: 4000, Speed: 500, ETA: 6 * time.Second})
	if block {
		<-ctx.Done()
		return "", ctx.Err()
	}
	on(video.Progress{Downloaded: 4000, Total: 4000, Phase: "Merging video and audio…"})
	out := filepath.Join(j.Dir, j.BaseName+"."+j.Preset.Ext())
	if err := os.WriteFile(out, []byte("finished video"), 0o644); err != nil {
		return "", err
	}
	os.RemoveAll(j.TempDir)
	return out, nil
}

func htmlPage() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html>watch</html>"))
	}))
}

func videoManager(t *testing.T, e env, fv *fakeVideo) *Manager {
	t.Helper()
	m, err := New(Config{BaseDir: e.base, StatePath: e.state, MaxActive: 3, Connections: 4, Video: fv})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestVideoLinkBecomesAVideoDownload(t *testing.T) {
	page := htmlPage()
	defer page.Close()
	e := newEnv(t)
	fv := &fakeVideo{}
	m := videoManager(t, e, fv)
	defer m.Shutdown()

	tk, err := m.Add(context.Background(), page.URL, AddOptions{Preset: "720"})
	if err != nil {
		t.Fatal(err)
	}
	if tk.Kind != "video" || tk.Category != "Video" || tk.Preset != "720" || tk.Thumbnail == "" || tk.Site != "Youtube" {
		t.Fatalf("unexpected task: %+v", tk)
	}
	if tk.FileName != "My Video_ Part 1_.mp4" {
		t.Fatalf("characters Windows forbids must be replaced, got %q", tk.FileName)
	}
	if tk.Size != 4000 {
		t.Fatalf("the expected size should be known up front, got %d", tk.Size)
	}
	waitFor(t, "completion", func() bool { return find(m, tk.ID).State == StateCompleted })
	done := find(m, tk.ID)
	if done.Phase != "" || done.Downloaded != done.Size || done.Size != int64(len("finished video")) {
		t.Fatalf("finished task should show the real size and no phase: %+v", done)
	}
	if got, _ := os.ReadFile(filepath.Join(e.base, "Video", "My Video_ Part 1_.mp4")); string(got) != "finished video" {
		t.Fatal("the file should be in the Video folder")
	}
	if fv.jobs[0].Streams != 2 || fv.jobs[0].Connections != 4 {
		t.Fatalf("the job should carry stream count and connections: %+v", fv.jobs[0])
	}
}

func TestAudioPresetsGoToMusic(t *testing.T) {
	page := htmlPage()
	defer page.Close()
	e := newEnv(t)
	m := videoManager(t, e, &fakeVideo{})
	defer m.Shutdown()

	tk, err := m.Add(context.Background(), page.URL, AddOptions{Preset: "mp3"})
	if err != nil {
		t.Fatal(err)
	}
	if tk.Category != "Music" || !strings.HasSuffix(tk.FileName, ".mp3") {
		t.Fatalf("an MP3 request belongs in Music: %+v", tk)
	}
	waitFor(t, "completion", func() bool { return find(m, tk.ID).State == StateCompleted })
}

func TestMissingToolsAreReportedAndNothingIsQueued(t *testing.T) {
	page := htmlPage()
	defer page.Close()
	m := videoManager(t, newEnv(t), &fakeVideo{readyErr: video.ErrToolsMissing})
	defer m.Shutdown()

	_, err := m.Add(context.Background(), page.URL, AddOptions{})
	if !errors.Is(err, video.ErrToolsMissing) {
		t.Fatalf("expected ErrToolsMissing, got %v", err)
	}
	if len(m.List()) != 0 {
		t.Fatal("nothing should be queued")
	}
}

func TestBadPresetAndPlaylistsAreRefused(t *testing.T) {
	page := htmlPage()
	defer page.Close()
	m := videoManager(t, newEnv(t), &fakeVideo{})
	if _, err := m.Add(context.Background(), page.URL, AddOptions{Preset: "--exec"}); err == nil {
		t.Fatal("an unknown quality must be refused")
	}
	m.Shutdown()

	m2 := videoManager(t, newEnv(t), &fakeVideo{probeErr: video.ErrPlaylist})
	defer m2.Shutdown()
	if _, err := m2.Add(context.Background(), page.URL, AddOptions{}); !errors.Is(err, video.ErrPlaylist) {
		t.Fatalf("expected ErrPlaylist, got %v", err)
	}
}

func TestVideoPauseKeepsPartialFilesAndResumeFinishes(t *testing.T) {
	page := htmlPage()
	defer page.Close()
	e := newEnv(t)
	fv := &fakeVideo{blockOnce: true}
	m := videoManager(t, e, fv)
	defer m.Shutdown()

	tk, _ := m.Add(context.Background(), page.URL, AddOptions{})
	waitFor(t, "progress", func() bool { return find(m, tk.ID).Downloaded == 1000 })
	if find(m, tk.ID).Speed != 500 || find(m, tk.ID).ETASeconds != 6 {
		t.Fatalf("speed and ETA should come from yt-dlp: %+v", find(m, tk.ID))
	}
	_ = m.Pause(tk.ID)
	waitFor(t, "paused", func() bool { return find(m, tk.ID).State == StatePaused })
	temp := filepath.Join(e.base, "Video", ".helix-"+tk.ID, "partial.part")
	if !exists(temp) {
		t.Fatal("partial files must be kept while paused, so yt-dlp can continue")
	}

	_ = m.Resume(tk.ID)
	waitFor(t, "completion", func() bool { return find(m, tk.ID).State == StateCompleted })
	if fv.calls != 2 || fv.jobs[0].TempDir != fv.jobs[1].TempDir || fv.jobs[0].BaseName != fv.jobs[1].BaseName {
		t.Fatalf("resume must reuse the same temp folder and name: %+v", fv.jobs)
	}
}

func TestVideoCancelAndRemoveCleanUpTempFolders(t *testing.T) {
	page := htmlPage()
	defer page.Close()
	e := newEnv(t)
	fv := &fakeVideo{blockOnce: true}
	m := videoManager(t, e, fv)
	defer m.Shutdown()

	tk, _ := m.Add(context.Background(), page.URL, AddOptions{})
	waitFor(t, "progress", func() bool { return find(m, tk.ID).Downloaded > 0 })
	temp := filepath.Join(e.base, "Video", ".helix-"+tk.ID)
	_ = m.Cancel(tk.ID)
	waitFor(t, "canceled", func() bool { return find(m, tk.ID).State == StateCanceled })
	if exists(temp) {
		t.Fatal("cancel should delete the partial files")
	}

	fv2 := &fakeVideo{blockOnce: true}
	m2 := videoManager(t, newEnv(t), fv2)
	defer m2.Shutdown()
	tk2, _ := m2.Add(context.Background(), page.URL, AddOptions{})
	waitFor(t, "progress", func() bool { return find(m2, tk2.ID).Downloaded > 0 })
	temp2 := fv2.jobs[0].TempDir
	_ = m2.Remove(tk2.ID, false)
	waitFor(t, "entry gone", func() bool { return len(m2.List()) == 0 })
	waitFor(t, "temp folder gone", func() bool { return !exists(temp2) })
}

func TestRequestRefusedToPlainClientsStillWorksThroughYtDlp(t *testing.T) {
	forbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no bots", http.StatusForbidden)
	}))
	defer forbidden.Close()

	m := videoManager(t, newEnv(t), &fakeVideo{})
	defer m.Shutdown()
	tk, err := m.Add(context.Background(), forbidden.URL, AddOptions{})
	if err != nil || tk.Kind != "video" {
		t.Fatalf("a 403 to our probe should fall back to yt-dlp, got %+v, %v", tk, err)
	}
	waitFor(t, "completion", func() bool { return find(m, tk.ID).State == StateCompleted })

	// With no tools installed, the user sees the real HTTP error, not a tools prompt.
	m2 := videoManager(t, newEnv(t), &fakeVideo{readyErr: video.ErrToolsMissing})
	defer m2.Shutdown()
	if _, err := m2.Add(context.Background(), forbidden.URL, AddOptions{}); err == nil || errors.Is(err, video.ErrToolsMissing) || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected the plain 403 error, got %v", err)
	}
}

func TestVideoDetailsSurviveARestartAndNamesStayUnique(t *testing.T) {
	page := htmlPage()
	defer page.Close()
	e := newEnv(t)
	fv := &fakeVideo{blockOnce: true, title: strings.Repeat("long title ", 40)}
	m1 := videoManager(t, e, fv)

	a, _ := m1.Add(context.Background(), page.URL, AddOptions{})
	b, _ := m1.Add(context.Background(), page.URL, AddOptions{})
	if len([]rune(a.FileName)) > 160 {
		t.Fatalf("very long titles must be shortened, got %d characters", len([]rune(a.FileName)))
	}
	if a.FileName == b.FileName {
		t.Fatal("two downloads of the same title must not share a file name")
	}
	waitFor(t, "progress", func() bool { return find(m1, a.ID).Downloaded > 0 })
	if err := m1.Shutdown(); err != nil {
		t.Fatal(err)
	}

	m2 := videoManager(t, e, &fakeVideo{})
	defer m2.Shutdown()
	got := find(m2, a.ID)
	if got.Kind != "video" || got.Thumbnail == "" || got.Preset != "1080" || got.Streams != 2 || got.State != StatePaused {
		t.Fatalf("video details should be restored, paused: %+v", got)
	}
	_ = m2.Resume(a.ID)
	waitFor(t, "completion after restart", func() bool { return find(m2, a.ID).State == StateCompleted })
}

func TestInspectChecksWithoutQueueingAndStartUsesTheChoice(t *testing.T) {
	page := htmlPage()
	defer page.Close()
	fv := &fakeVideo{}
	m := videoManager(t, newEnv(t), fv)
	defer m.Shutdown()

	ins, err := m.Inspect(context.Background(), page.URL, AddOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ins.Kind != "video" || ins.Title == "" || ins.Uploader != "Some Channel" || ins.DurationSec != 213 || len(ins.Options) != 4 || ins.Token == "" {
		t.Fatalf("unexpected inspection: %+v", ins)
	}
	if len(m.List()) != 0 {
		t.Fatal("checking a link must not start or queue anything")
	}

	tk, err := m.StartInspected(ins.Token, "mp3")
	if err != nil {
		t.Fatal(err)
	}
	if tk.Preset != "mp3" || tk.Category != "Music" || tk.Size != 900 || tk.Streams != 1 {
		t.Fatalf("the chosen option's size and streams should be used: %+v", tk)
	}
	if fv.inspects != 1 {
		t.Fatalf("starting must reuse the check, but yt-dlp was asked %d times", fv.inspects)
	}
	waitFor(t, "completion", func() bool { return find(m, tk.ID).State == StateCompleted })
}

func TestATokenWorksOnceAndBadChoicesKeepItAlive(t *testing.T) {
	page := htmlPage()
	defer page.Close()
	m := videoManager(t, newEnv(t), &fakeVideo{})
	defer m.Shutdown()

	ins, _ := m.Inspect(context.Background(), page.URL, AddOptions{})
	if _, err := m.StartInspected(ins.Token, "4k"); err == nil {
		t.Fatal("an unknown quality must be refused")
	}
	if _, err := m.StartInspected(ins.Token, "480"); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("a quality this video does not offer must be refused clearly, got %v", err)
	}
	if _, err := m.StartInspected(ins.Token, "720"); err != nil {
		t.Fatalf("after refused choices the same token must still work: %v", err)
	}
	if _, err := m.StartInspected(ins.Token, "720"); !errors.Is(err, ErrInspectionExpired) {
		t.Fatalf("a token must work only once (double-clicking Download), got %v", err)
	}
	if _, err := m.StartInspected("no-such-token", ""); !errors.Is(err, ErrInspectionExpired) {
		t.Fatalf("unknown token: %v", err)
	}
	if n := len(m.List()); n != 1 {
		t.Fatalf("exactly one download expected, got %d", n)
	}
}

func TestDefaultQualityFallsBackToWhatTheVideoOffers(t *testing.T) {
	page := htmlPage()
	defer page.Close()
	fv := &fakeVideo{options: []video.Option{
		{Preset: video.P480, Label: "480p", Detail: "MP4", Size: 2000, Streams: 2},
		{Preset: video.P360, Label: "360p", Detail: "MP4", Size: 1000, Streams: 2},
	}}
	m := videoManager(t, newEnv(t), fv)
	defer m.Shutdown()

	tk, err := m.Add(context.Background(), page.URL, AddOptions{}) // no quality chosen, default 1080p is not offered
	if err != nil || tk.Preset != "480" {
		t.Fatalf("expected the best video option (480p), got %+v, %v", tk, err)
	}
}

func TestPlainFilesAreInspectedWithNameSizeAndCategory(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="report.pdf"`)
		http.ServeContent(w, r, "report.pdf", time.Unix(0, 0), bytes.NewReader(make([]byte, 5000)))
	}))
	defer srv.Close()
	m := videoManager(t, newEnv(t), &fakeVideo{})
	defer m.Shutdown()

	ins, err := m.Inspect(context.Background(), srv.URL, AddOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ins.Kind != "file" || ins.FileName != "report.pdf" || ins.Size != 5000 || ins.Category != "Documents" || !ins.Resumable {
		t.Fatalf("unexpected inspection: %+v", ins)
	}
	tk, err := m.StartInspected(ins.Token, "") // the preset is ignored for files
	if err != nil || tk.Kind == "video" || tk.Category != "Documents" {
		t.Fatalf("%+v %v", tk, err)
	}
	waitFor(t, "completion", func() bool { return find(m, tk.ID).State == StateCompleted })
}

func TestOldInspectionsExpire(t *testing.T) {
	page := htmlPage()
	defer page.Close()
	m := videoManager(t, newEnv(t), &fakeVideo{})
	defer m.Shutdown()
	ins, _ := m.Inspect(context.Background(), page.URL, AddOptions{})
	m.mu.Lock()
	m.pend[ins.Token].at = time.Now().Add(-pendingTTL - time.Minute)
	m.mu.Unlock()
	if _, err := m.StartInspected(ins.Token, "720"); !errors.Is(err, ErrInspectionExpired) {
		t.Fatalf("an old check must expire, got %v", err)
	}
	// and the cache never grows without bound
	for i := 0; i < pendingMax+20; i++ {
		if _, err := m.Inspect(context.Background(), page.URL, AddOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	m.mu.Lock()
	n := len(m.pend)
	m.mu.Unlock()
	if n > pendingMax {
		t.Fatalf("%d remembered checks, the limit is %d", n, pendingMax)
	}
}

func TestBotCheckFailuresKeepTheirCodeAndAreRetriedWithABrowser(t *testing.T) {
	page := htmlPage()
	defer page.Close()
	e := newEnv(t)
	bot := &video.Error{Code: video.CodeSignIn, Msg: "YouTube wants proof you're not a bot."}
	fv := &fakeVideo{failFirst: bot}
	m := videoManager(t, e, fv)

	a, _ := m.Add(context.Background(), page.URL, AddOptions{Preset: "720"})
	waitFor(t, "failed", func() bool { return find(m, a.ID).State == StateFailed })
	got := find(m, a.ID)
	if got.ErrorCode != video.CodeSignIn || !strings.Contains(got.Error, "not a bot") {
		t.Fatalf("the failure should carry its code: %+v", got)
	}

	// an ordinary failure must NOT be retried by switching browsers
	plain := &fakeVideo{failFirst: errors.New("Video unavailable")}
	m2 := videoManager(t, newEnv(t), plain)
	other, _ := m2.Add(context.Background(), page.URL, AddOptions{})
	waitFor(t, "failed", func() bool { return find(m2, other.ID).State == StateFailed })
	if n, _ := m2.UseSignIn("firefox"); n != 0 || find(m2, other.ID).ErrorCode != "" {
		t.Fatalf("plain failures are not sign-in problems: retried %d, %+v", n, find(m2, other.ID))
	}
	m2.Shutdown()

	if _, err := m.UseSignIn("safari --exec calc"); err == nil {
		t.Fatal("an unknown browser must be refused")
	}
	n, err := m.UseSignIn("firefox")
	if err != nil || n != 1 {
		t.Fatalf("choosing a browser should retry the one bot-check failure: %d, %v", n, err)
	}
	waitFor(t, "completed after retry", func() bool { return find(m, a.ID).State == StateCompleted })
	if done := find(m, a.ID); done.ErrorCode != "" || done.Error != "" {
		t.Fatalf("the error must be cleared once it works: %+v", done)
	}
	if m.SignInBrowser() != "firefox" {
		t.Fatal("the browser choice should be in effect")
	}
	if err := m.Shutdown(); err != nil {
		t.Fatal(err)
	}

	m3 := videoManager(t, e, &fakeVideo{})
	defer m3.Shutdown()
	if m3.SignInBrowser() != "firefox" || m3.Settings().SignIn != "firefox" {
		t.Fatal("the browser choice must survive a restart")
	}
	if _, err := m3.UpdateSettings(Settings{MaxActive: 3, Connections: 8, SignIn: ""}); err != nil || m3.SignInBrowser() != "" {
		t.Fatalf("turning sign-in off must work: %v", err)
	}
}
