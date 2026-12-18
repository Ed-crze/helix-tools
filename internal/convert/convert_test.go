package convert

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func runner(t *testing.T) *Runner {
	t.Helper()
	ff, err1 := exec.LookPath("ffmpeg")
	fp, err2 := exec.LookPath("ffprobe")
	if err1 != nil || err2 != nil {
		t.Skip("ffmpeg and ffprobe are needed for this test")
	}
	return &Runner{FFmpeg: ff, FFprobe: fp}
}

// sample makes a small media file with FFmpeg's built-in test sources.
func sample(t *testing.T, r *Runner, name string, args ...string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), name)
	cmd := exec.Command(r.FFmpeg, append(append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...), out)...)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("making %s: %v\n%s", name, err, b)
	}
	return out
}

var (
	tone  = []string{"-f", "lavfi", "-i", "sine=frequency=440:duration=3"}
	movie = []string{"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25:duration=3", "-f", "lavfi", "-i", "sine=duration=3"}
)

func TestM4AToMP3(t *testing.T) {
	r := runner(t)
	src := sample(t, r, "song – live.m4a", append(tone, "-c:a", "aac", "-b:a", "128k")...)
	out := filepath.Join(filepath.Dir(src), OutputName(src, mustFind(t, "mp3"), ""))
	if filepath.Base(out) != "song – live.mp3" {
		t.Fatalf("output name = %q", filepath.Base(out))
	}
	var last Progress
	var count int
	err := r.Convert(context.Background(), Job{Input: src, Output: out, Format: "mp3"}, func(p Progress) {
		if p.Fraction < last.Fraction {
			t.Errorf("progress went backwards: %v then %v", last.Fraction, p.Fraction)
		}
		last = p
		count++
	})
	if err != nil {
		t.Fatal(err)
	}
	if last.Fraction != 1 || count == 0 {
		t.Fatalf("last progress %v after %d reports", last.Fraction, count)
	}
	info, err := r.Probe(context.Background(), out)
	if err != nil {
		t.Fatal(err)
	}
	if info.AudioCodec != "mp3" || info.HasVideo() || info.Duration < 2.5 {
		t.Fatalf("result = %+v", info)
	}
	if _, err := os.Stat(out + PartSuffix); !os.IsNotExist(err) {
		t.Fatal("temporary file left behind")
	}
}

func TestVideoToAudioFormats(t *testing.T) {
	r := runner(t)
	src := sample(t, r, "clip.mp4", append(movie, "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-shortest")...)
	for _, id := range []string{"m4a", "opus", "wav", "flac"} {
		t.Run(id, func(t *testing.T) {
			f := mustFind(t, id)
			out := filepath.Join(t.TempDir(), OutputName(src, f, ""))
			if err := r.Convert(context.Background(), Job{Input: src, Output: out, Format: id}, nil); err != nil {
				t.Fatal(err)
			}
			info, err := r.Probe(context.Background(), out)
			if err != nil {
				t.Fatal(err)
			}
			if info.HasVideo() || !info.HasAudio() {
				t.Fatalf("%s result = %+v", id, info)
			}
		})
	}
}

func TestAACIntoM4AIsCopied(t *testing.T) {
	in := &Info{AudioCodec: "aac", Duration: 10}
	a, err := Args(mustFind(t, "m4a"), "", in)
	if err != nil {
		t.Fatal(err)
	}
	if !hasPair(a, "-c:a", "copy") {
		t.Fatalf("AAC to M4A should copy: %v", a)
	}
	a, _ = Args(mustFind(t, "m4a"), "small", in)
	if !hasPair(a, "-c:a", "aac") {
		t.Fatalf("a smaller M4A must re-encode: %v", a)
	}
}

func TestMP4(t *testing.T) {
	r := runner(t)
	// VP9 + Opus in WebM, as YouTube often serves: must be re-encoded for MP4.
	webm := sample(t, r, "clip.webm", append(movie, "-c:v", "libvpx-vp9", "-deadline", "realtime", "-cpu-used", "8", "-c:a", "libopus", "-shortest")...)
	// H.264 + AAC in MKV: only the container changes.
	mkv := sample(t, r, "clip.mkv", append(movie, "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-shortest")...)

	for _, c := range []struct {
		src, quality string
		copyVideo    bool
	}{
		{webm, "same", false},
		{mkv, "same", true},
		{mkv, "smallest", false},
	} {
		info, err := r.Probe(context.Background(), c.src)
		if err != nil {
			t.Fatal(err)
		}
		a, err := Args(mustFind(t, "mp4"), c.quality, info)
		if err != nil {
			t.Fatal(err)
		}
		if got := hasPair(a, "-c:v", "copy"); got != c.copyVideo {
			t.Errorf("%s %s: copy video = %v, args %v", filepath.Ext(c.src), c.quality, got, a)
		}
		out := filepath.Join(t.TempDir(), OutputName(c.src, mustFind(t, "mp4"), c.quality))
		if err := r.Convert(context.Background(), Job{Input: c.src, Output: out, Format: "mp4", Quality: c.quality}, nil); err != nil {
			t.Fatalf("%s %s: %v", filepath.Ext(c.src), c.quality, err)
		}
		res, err := r.Probe(context.Background(), out)
		if err != nil {
			t.Fatal(err)
		}
		if res.VideoCodec != "h264" || res.AudioCodec != "aac" {
			t.Errorf("%s %s: result %+v", filepath.Ext(c.src), c.quality, res)
		}
	}
}

func TestSmallerMP4KeepsTheOriginal(t *testing.T) {
	f := mustFind(t, "mp4")
	if got := OutputName(filepath.Join("Videos", "Trip.MP4"), f, "smaller"); got != "Trip (smaller).mp4" {
		t.Fatalf("got %q", got)
	}
	if got := OutputName("/v/trip.mkv", f, "same"); got != "trip.mp4" {
		t.Fatalf("got %q", got)
	}
	if got := OutputName("/v/song.mp3", mustFind(t, "mp3"), ""); got != "song (converted).mp3" {
		t.Fatalf("got %q", got)
	}
}

func TestMKVAndWebM(t *testing.T) {
	r := runner(t)
	src := sample(t, r, "clip.mp4", append(movie, "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-shortest")...)
	for _, id := range []string{"mkv", "webm"} {
		out := filepath.Join(t.TempDir(), OutputName(src, mustFind(t, id), ""))
		if err := r.Convert(context.Background(), Job{Input: src, Output: out, Format: id}, nil); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		res, err := r.Probe(context.Background(), out)
		if err != nil || !res.HasVideo() || !res.HasAudio() {
			t.Fatalf("%s: %+v %v", id, res, err)
		}
	}
}

func TestAudioCannotBecomeVideo(t *testing.T) {
	r := runner(t)
	src := sample(t, r, "tone.mp3", tone...)
	out := filepath.Join(t.TempDir(), "tone.mp4")
	err := r.Convert(context.Background(), Job{Input: src, Output: out, Format: "mp4"}, nil)
	if !errors.Is(err, ErrNoVideo) {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("an output file was made")
	}
}

func TestCoverArtIsNotVideo(t *testing.T) {
	r := runner(t)
	cover := sample(t, r, "cover.png", "-f", "lavfi", "-i", "color=red:size=64x64", "-frames:v", "1")
	src := sample(t, r, "song.mp3", append(tone, "-i", cover, "-map", "0:a", "-map", "1:v", "-c:a", "libmp3lame", "-c:v", "png", "-disposition:v", "attached_pic")...)
	info, err := r.Probe(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if info.HasVideo() || !info.HasAudio() {
		t.Fatalf("album art counted as video: %+v", info)
	}
}

func TestNotMedia(t *testing.T) {
	r := runner(t)
	src := filepath.Join(t.TempDir(), "notes.mp4")
	if err := os.WriteFile(src, []byte(strings.Repeat("hello ", 500)), 0o644); err != nil {
		t.Fatal(err)
	}
	err := r.Convert(context.Background(), Job{Input: src, Output: src + ".mp3", Format: "mp3"}, nil)
	if err == nil || !strings.Contains(err.Error(), "isn't a media file") {
		t.Fatalf("err = %v", err)
	}
}

func TestCancelRemovesTheTemporaryFile(t *testing.T) {
	r := runner(t)
	// Long enough that it is still running when cancelled.
	src := sample(t, r, "long.mkv", "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=30:duration=60",
		"-f", "lavfi", "-i", "sine=duration=60", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-shortest")
	out := filepath.Join(t.TempDir(), "long.webm")
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- r.Convert(ctx, Job{Input: src, Output: out, Format: "webm"}, func(Progress) {
			select {
			case started <- struct{}{}:
			default:
			}
		})
	}()
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("no progress")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("did not stop")
	}
	for _, p := range []string{out, out + PartSuffix} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s left behind", filepath.Base(p))
		}
	}
}

func TestReadProgress(t *testing.T) {
	in := strings.NewReader("out_time_us=1000000\nspeed=2.0x\nprogress=continue\nout_time_us=500000\nprogress=continue\nout_time_us=4000000\nspeed=N/A\nprogress=end\n")
	var got []Progress
	readProgress(in, 4, func(p Progress) { got = append(got, p) })
	if len(got) != 2 || got[0].Fraction != 0.25 || got[0].SpeedX != 2 || got[0].ETA != 1500*time.Millisecond || got[1].Fraction != 0.999 {
		t.Fatalf("got %+v", got)
	}
}

func TestQualities(t *testing.T) {
	f := mustFind(t, "mp3")
	if q, _ := f.QualityOrDefault(""); q != "standard" {
		t.Fatalf("default = %q", q)
	}
	if _, err := f.QualityOrDefault("smallest"); err == nil {
		t.Fatal("MP3 accepted a video quality")
	}
	if q, err := mustFind(t, "wav").QualityOrDefault("high"); err != nil || q != "" {
		t.Fatalf("WAV quality = %q, %v", q, err)
	}
}

func mustFind(t *testing.T, id string) Format {
	t.Helper()
	f, ok := Find(id)
	if !ok {
		t.Fatalf("no format %q", id)
	}
	return f
}

func hasPair(a []string, k, v string) bool {
	i := slices.Index(a, k)
	return i >= 0 && i+1 < len(a) && a[i+1] == v
}
