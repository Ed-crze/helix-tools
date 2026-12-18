package manager

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"changeme/internal/category"
	"changeme/internal/convert"
	"changeme/internal/video"
)

// fakeConverter pretends to convert. Each Convert waits for a value on
// release (or for cancellation) and then writes the output.
type fakeConverter struct {
	readyErr   error
	info       convert.Info
	release    chan error
	running    chan string // receives the output path when a conversion starts
	convertErr error
}

func newFakeConverter() *fakeConverter {
	return &fakeConverter{
		info:    convert.Info{Duration: 10, VideoCodec: "h264", AudioCodec: "aac"},
		release: make(chan error, 8), running: make(chan string, 8),
	}
}

func (f *fakeConverter) Ready() error { return f.readyErr }

func (f *fakeConverter) Probe(ctx context.Context, path string) (*convert.Info, error) {
	in := f.info
	return &in, nil
}

func (f *fakeConverter) Convert(ctx context.Context, j convert.Job, on func(convert.Progress)) error {
	if f.convertErr != nil {
		return f.convertErr
	}
	part := j.Output + convert.PartSuffix
	if err := os.WriteFile(part, []byte("partial"), 0o644); err != nil {
		return err
	}
	f.running <- j.Output
	on(convert.Progress{Fraction: 0.5, SpeedX: 3})
	select {
	case err := <-f.release:
		if err != nil {
			_ = os.Remove(part)
			return err
		}
		return os.Rename(part, j.Output)
	case <-ctx.Done():
		_ = os.Remove(part)
		return ctx.Err()
	}
}

func convertManager(t *testing.T, e env, c Converter, maxActive int) *Manager {
	t.Helper()
	m, err := New(Config{BaseDir: e.base, StatePath: e.state, MaxActive: maxActive, Connections: 2, Convert: c})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Shutdown() })
	return m
}

func sourceFile(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestConversionWithRealFFmpeg(t *testing.T) {
	ff, e1 := exec.LookPath("ffmpeg")
	fp, e2 := exec.LookPath("ffprobe")
	if e1 != nil || e2 != nil {
		t.Skip("ffmpeg and ffprobe are needed for this test")
	}
	src := filepath.Join(t.TempDir(), "voice note.m4a")
	if b, err := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "sine=duration=2", "-c:a", "aac", src).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	before, _ := os.ReadFile(src)

	m := convertManager(t, newEnv(t), &convert.Runner{FFmpeg: ff, FFprobe: fp}, 3)
	tk, err := m.AddConversion(context.Background(), src, "mp3", "")
	if err != nil {
		t.Fatal(err)
	}
	if tk.FileName != "voice note.mp3" || tk.Quality != "standard" || tk.Category != category.Music {
		t.Fatalf("task = %+v", tk)
	}
	waitFor(t, "conversion done", func() bool { return find(m, tk.ID).State == StateCompleted })
	done := find(m, tk.ID)
	if done.Progress != 1 || done.Size <= 0 || done.Path() != filepath.Join(filepath.Dir(src), "voice note.mp3") {
		t.Fatalf("finished task = %+v", done)
	}
	after, _ := os.ReadFile(src)
	if string(before) != string(after) {
		t.Fatal("the original changed")
	}

	// The same file again gets a new name instead of overwriting.
	again, err := m.AddConversion(context.Background(), src, "mp3", "")
	if err != nil {
		t.Fatal(err)
	}
	if again.FileName != "voice note (1).mp3" {
		t.Fatalf("second name = %q", again.FileName)
	}

	// A sound file cannot become a video; nothing is added to the list.
	n := len(m.List())
	if _, err := m.AddConversion(context.Background(), src, "mp4", ""); !errors.Is(err, convert.ErrNoVideo) {
		t.Fatalf("err = %v", err)
	}
	if len(m.List()) != n {
		t.Fatal("a doomed conversion was added")
	}
}

func TestConversionsRunOneAtATimeBesideDownloads(t *testing.T) {
	data := testData(2 << 20)
	srv := server(data, 30*time.Millisecond)
	defer srv.Close()

	fc := newFakeConverter()
	m := convertManager(t, newEnv(t), fc, 1)
	dl, err := m.Add(context.Background(), srv.URL+"/song.m4a", AddOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "download running", func() bool { return find(m, dl.ID).State == StateDownloading })

	a, err := m.AddConversion(context.Background(), sourceFile(t, "a.mkv"), "mp4", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.AddConversion(context.Background(), sourceFile(t, "b.mkv"), "mp4", "")
	if err != nil {
		t.Fatal(err)
	}
	<-fc.running // the first conversion starts although the one download slot is taken
	if s := find(m, a.ID).State; s != StateDownloading {
		t.Fatalf("first conversion = %s", s)
	}
	waitFor(t, "progress", func() bool { return find(m, a.ID).Progress == 0.5 && find(m, a.ID).SpeedX == 3 })
	if s := find(m, b.ID).State; s != StateQueued {
		t.Fatalf("second conversion should wait, is %s", s)
	}
	fc.release <- nil
	<-fc.running
	waitFor(t, "first done", func() bool { return find(m, a.ID).State == StateCompleted })
	if s := find(m, b.ID).State; s != StateDownloading {
		t.Fatalf("second conversion = %s", s)
	}
	fc.release <- nil
	waitFor(t, "second done", func() bool { return find(m, b.ID).State == StateCompleted })
	if !exists(find(m, a.ID).Path()) {
		t.Fatal("output missing")
	}
}

func TestCancelAndRemoveConversion(t *testing.T) {
	fc := newFakeConverter()
	m := convertManager(t, newEnv(t), fc, 3)
	src := sourceFile(t, "clip.mkv")
	tk, err := m.AddConversion(context.Background(), src, "mp4", "smaller")
	if err != nil {
		t.Fatal(err)
	}
	out := <-fc.running
	if err := m.Cancel(tk.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "cancelled", func() bool { return find(m, tk.ID).State == StateCanceled })
	if exists(out+convert.PartSuffix) || exists(out) || find(m, tk.ID).Progress != 0 {
		t.Fatal("cancel left something behind")
	}

	// Retry, finish, then remove with its file: the converted file goes, the original stays.
	if err := m.Resume(tk.ID); err != nil {
		t.Fatal(err)
	}
	<-fc.running
	fc.release <- nil
	waitFor(t, "done", func() bool { return find(m, tk.ID).State == StateCompleted })
	if err := m.Remove(tk.ID, true); err != nil {
		t.Fatal(err)
	}
	if exists(out) || !exists(src) {
		t.Fatalf("after remove: output exists=%v, original exists=%v", exists(out), exists(src))
	}
}

func TestConversionErrors(t *testing.T) {
	fc := newFakeConverter()
	m := convertManager(t, newEnv(t), fc, 3)
	src := sourceFile(t, "clip.mkv")

	fc.readyErr = fmt.Errorf("%w (FFmpeg missing)", video.ErrToolsMissing)
	if _, err := m.AddConversion(context.Background(), src, "mp3", ""); !errors.Is(err, video.ErrToolsMissing) {
		t.Fatalf("err = %v", err)
	}
	fc.readyErr = nil

	if _, err := m.AddConversion(context.Background(), src, "mp3", "smallest"); err == nil {
		t.Fatal("MP3 accepted a video quality")
	}
	if _, err := m.AddConversion(context.Background(), src, "gif", ""); err == nil {
		t.Fatal("unknown format accepted")
	}
	if _, err := m.AddConversion(context.Background(), filepath.Join(t.TempDir(), "gone.mkv"), "mp3", ""); err == nil {
		t.Fatal("missing file accepted")
	}

	// FFmpeg removed after the file was checked: the entry fails with a code
	// the interface can act on.
	fc.convertErr = fmt.Errorf("%w (FFmpeg missing)", video.ErrToolsMissing)
	tk, err := m.AddConversion(context.Background(), src, "mp3", "")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "failed", func() bool { return find(m, tk.ID).State == StateFailed })
	if c := find(m, tk.ID).ErrorCode; c != CodeToolsMissing {
		t.Fatalf("code = %q", c)
	}
}
