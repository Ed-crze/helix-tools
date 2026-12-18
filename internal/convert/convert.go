// Package convert turns media files into other formats with FFmpeg: M4A to
// MP3, video to MP3 or M4A, MKV to MP4, a smaller MP4, and so on.
//
// When a file is already in a form the target can hold (AAC audio going to
// M4A, H.264 video going to MP4) the streams are copied instead of re-encoded:
// instant, and with no loss of quality.
package convert

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"changeme/internal/proc"
)

// Quality is one choice for a format ("192 kbps", "Smaller file").
type Quality struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Format is a format files can be converted to.
type Format struct {
	ID        string    `json:"id"`
	Label     string    `json:"label"`
	Ext       string    `json:"ext"`
	Audio     bool      `json:"audio"` // the result is sound only
	Note      string    `json:"note"`
	Qualities []Quality `json:"qualities"` // empty: there is nothing to choose (lossless or copied)
	Default   string    `json:"default"`
	muxer     string
}

// Formats lists the targets in the order they are offered.
var Formats = []Format{
	{ID: "mp3", Label: "MP3", Ext: "mp3", Audio: true, Note: "Plays everywhere", muxer: "mp3", Default: "standard",
		Qualities: []Quality{{"high", "320 kbps"}, {"standard", "192 kbps"}, {"small", "128 kbps"}}},
	{ID: "m4a", Label: "M4A", Ext: "m4a", Audio: true, Note: "Better sound for the size", muxer: "ipod", Default: "standard",
		Qualities: []Quality{{"high", "256 kbps"}, {"standard", "192 kbps"}, {"small", "128 kbps"}}},
	{ID: "opus", Label: "Opus", Ext: "opus", Audio: true, Note: "Smallest files", muxer: "opus", Default: "standard",
		Qualities: []Quality{{"high", "160 kbps"}, {"standard", "96 kbps"}, {"small", "64 kbps"}}},
	{ID: "wav", Label: "WAV", Ext: "wav", Audio: true, Note: "Uncompressed, for editing", muxer: "wav"},
	{ID: "flac", Label: "FLAC", Ext: "flac", Audio: true, Note: "Lossless, smaller than WAV", muxer: "flac"},
	{ID: "mp4", Label: "MP4", Ext: "mp4", Note: "Plays everywhere", muxer: "mp4", Default: "same",
		Qualities: []Quality{{"same", "Same quality"}, {"smaller", "Smaller file"}, {"smallest", "Smallest (720p)"}}},
	{ID: "mkv", Label: "MKV", Ext: "mkv", Note: "Instant, keeps every audio track", muxer: "matroska"},
	{ID: "webm", Label: "WebM", Ext: "webm", Note: "For websites, slow to make", muxer: "webm"},
}

// Find returns the format with this id.
func Find(id string) (Format, bool) {
	for _, f := range Formats {
		if f.ID == id {
			return f, true
		}
	}
	return Format{}, false
}

// QualityOrDefault checks a quality for this format; "" means the default.
func (f Format) QualityOrDefault(q string) (string, error) {
	if q == "" || len(f.Qualities) == 0 {
		return f.Default, nil
	}
	for _, x := range f.Qualities {
		if x.ID == q {
			return q, nil
		}
	}
	return "", fmt.Errorf("%s has no %q quality", f.Label, q)
}

// QualityLabel is the display name of a quality ("192 kbps"), or "".
func (f Format) QualityLabel(q string) string {
	for _, x := range f.Qualities {
		if x.ID == q {
			return x.Label
		}
	}
	return ""
}

var (
	ErrNoAudio = errors.New("that file has no sound to convert")
	ErrNoVideo = errors.New("that file has no picture, so it can only become an audio format (MP3, M4A…)")
)

// --------------------------------------------------------------- probing

// Info is what ffprobe says about a file.
type Info struct {
	Duration   float64 // seconds; 0 when unknown
	VideoCodec string  // "" when there is no real picture (album art does not count)
	AudioCodec string  // "" when there is no sound
	VideoIndex int     // stream number of that picture, so cover art is never picked instead
}

func (i *Info) HasVideo() bool { return i.VideoCodec != "" }
func (i *Info) HasAudio() bool { return i.AudioCodec != "" }

// Check reports whether a file can become this format at all.
func Check(f Format, in *Info) error {
	if f.Audio && !in.HasAudio() {
		return ErrNoAudio
	}
	if !f.Audio && !in.HasVideo() {
		return ErrNoVideo
	}
	return nil
}

// Runner knows where FFmpeg and ffprobe are.
type Runner struct {
	FFmpeg  string
	FFprobe string
}

// Ready reports whether both programs are set.
func (r *Runner) Ready() error {
	if r.FFmpeg == "" || r.FFprobe == "" {
		return errors.New("FFmpeg and ffprobe are needed for conversions")
	}
	return nil
}

func (r *Runner) command(ctx context.Context, exe string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, exe, args...)
	proc.Prepare(cmd)
	cmd.Cancel = func() error { return proc.Kill(cmd) }
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

type probeJSON struct {
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
	Streams []struct {
		Index       int    `json:"index"`
		CodecType   string `json:"codec_type"`
		CodecName   string `json:"codec_name"`
		Disposition struct {
			AttachedPic int `json:"attached_pic"`
		} `json:"disposition"`
	} `json:"streams"`
}

// Probe reads a file's length and its first picture and sound streams.
func (r *Runner) Probe(ctx context.Context, path string) (*Info, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var out, errOut bytes.Buffer
	cmd := r.command(ctx, r.FFprobe, "-v", "error", "-print_format", "json",
		"-show_entries", "format=duration:stream=index,codec_type,codec_name:stream_disposition=attached_pic", "--", path)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return nil, explain(errOut.String(), err)
	}
	var p probeJSON
	if err := json.Unmarshal(out.Bytes(), &p); err != nil {
		return nil, fmt.Errorf("could not read what ffprobe found: %w", err)
	}
	info := &Info{}
	info.Duration, _ = strconv.ParseFloat(p.Format.Duration, 64)
	for _, s := range p.Streams {
		switch {
		case s.CodecType == "video" && s.Disposition.AttachedPic == 0 && info.VideoCodec == "":
			info.VideoCodec = s.CodecName
			info.VideoIndex = s.Index
		case s.CodecType == "audio" && info.AudioCodec == "":
			info.AudioCodec = s.CodecName
		}
	}
	if !info.HasAudio() && !info.HasVideo() {
		return nil, errors.New("that file has no sound or picture Helix Tools can convert")
	}
	return info, nil
}

// ------------------------------------------------------------ the recipe

var bitrates = map[string]map[string]string{
	"mp3":  {"high": "320k", "standard": "192k", "small": "128k"},
	"m4a":  {"high": "256k", "standard": "192k", "small": "128k"},
	"opus": {"high": "160k", "standard": "96k", "small": "64k"},
}

// Args builds the FFmpeg arguments that turn input into output (without the
// input, output and progress options, which Convert adds).
func Args(f Format, quality string, in *Info) ([]string, error) {
	if err := Check(f, in); err != nil {
		return nil, err
	}
	q, err := f.QualityOrDefault(quality)
	if err != nil {
		return nil, err
	}
	a := []string{"-map_metadata", "0"}

	if f.Audio {
		a = append(a, "-map", "0:a:0", "-vn", "-sn", "-dn")
		switch f.ID {
		case "mp3":
			a = append(a, "-c:a", "libmp3lame", "-b:a", bitrates["mp3"][q])
		case "m4a":
			if in.AudioCodec == "aac" && q != "small" {
				a = append(a, "-c:a", "copy") // already AAC: keep it as it is
			} else {
				a = append(a, "-c:a", "aac", "-b:a", bitrates["m4a"][q])
			}
			a = append(a, "-movflags", "+faststart")
		case "opus":
			a = append(a, "-c:a", "libopus", "-b:a", bitrates["opus"][q])
		case "wav":
			a = append(a, "-c:a", "pcm_s16le")
		case "flac":
			a = append(a, "-c:a", "flac")
		}
		return a, nil
	}

	video := "0:" + strconv.Itoa(in.VideoIndex)
	switch f.ID {
	case "mp4":
		a = append(a, "-map", video, "-map", "0:a:0?", "-sn", "-dn")
		copyVideo := q == "same" && (in.VideoCodec == "h264" || in.VideoCodec == "hevc")
		if copyVideo {
			a = append(a, "-c:v", "copy")
			if in.VideoCodec == "hevc" {
				a = append(a, "-tag:v", "hvc1") // so Windows, phones and Apple devices play it
			}
		} else {
			crf := map[string]string{"same": "20", "smaller": "26", "smallest": "30"}[q]
			a = append(a, "-c:v", "libx264", "-preset", "veryfast", "-crf", crf, "-pix_fmt", "yuv420p")
			if q == "smallest" {
				a = append(a, "-vf", "scale=-2:'min(720,ih)'")
			}
		}
		switch {
		case !in.HasAudio():
		case in.AudioCodec == "aac" && q == "same":
			a = append(a, "-c:a", "copy")
		default:
			a = append(a, "-c:a", "aac", "-b:a", map[string]string{"same": "192k", "smaller": "128k", "smallest": "96k"}[q])
		}
		a = append(a, "-movflags", "+faststart")
	case "mkv":
		a = append(a, "-map", video, "-map", "0:a?", "-c", "copy") // every audio track (languages, commentary)
	case "webm":
		a = append(a, "-map", video, "-map", "0:a:0?", "-sn", "-dn",
			"-c:v", "libvpx-vp9", "-crf", "33", "-b:v", "0", "-row-mt", "1", "-deadline", "good", "-cpu-used", "4")
		if in.HasAudio() {
			a = append(a, "-c:a", "libopus", "-b:a", "128k")
		}
	}
	return a, nil
}

// OutputName is the file name a conversion gets, next to the original. A file
// that keeps its extension (a smaller MP4 from an MP4) gets a word added so
// the original is never overwritten.
func OutputName(source string, f Format, quality string) string {
	base := strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
	if strings.EqualFold(strings.TrimPrefix(filepath.Ext(source), "."), f.Ext) {
		switch quality {
		case "smaller":
			base += " (smaller)"
		case "smallest":
			base += " (smallest)"
		default:
			base += " (converted)"
		}
	}
	return base + "." + f.Ext
}

// ------------------------------------------------------------- converting

// Job is one conversion.
type Job struct {
	Input   string
	Output  string
	Format  string
	Quality string
}

// Progress is reported a few times a second.
type Progress struct {
	Fraction float64       // 0 to 1
	SpeedX   float64       // 2.5 means two and a half times faster than playback
	ETA      time.Duration // 0 when unknown
}

// PartSuffix marks the file being written; it is renamed when the work is done.
const PartSuffix = ".helixpart"

// Convert runs FFmpeg. The result is written next to Output as a temporary
// file and renamed at the end, so a stopped or failed conversion never leaves
// a broken file that looks finished.
func (r *Runner) Convert(ctx context.Context, j Job, on func(Progress)) error {
	if on == nil {
		on = func(Progress) {}
	}
	f, ok := Find(j.Format)
	if !ok {
		return fmt.Errorf("unknown format %q", j.Format)
	}
	info, err := r.Probe(ctx, j.Input)
	if err != nil {
		return err
	}
	recipe, err := Args(f, j.Quality, info)
	if err != nil {
		return err
	}
	part := j.Output + PartSuffix
	args := []string{"-hide_banner", "-nostdin", "-y", "-loglevel", "error", "-i", j.Input}
	args = append(args, recipe...)
	args = append(args, "-progress", "pipe:1", "-nostats", "-f", f.muxer, part)

	var (
		tail tailBuffer
		wg   sync.WaitGroup
	)
	cmd := r.command(ctx, r.FFmpeg, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = &tail
	if err := cmd.Start(); err != nil {
		return err
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		readProgress(stdout, info.Duration, on)
	}()
	wg.Wait()
	runErr := cmd.Wait()

	if ctx.Err() != nil {
		_ = os.Remove(part)
		return ctx.Err()
	}
	if runErr != nil {
		_ = os.Remove(part)
		return explain(tail.String(), runErr)
	}
	if err := os.Rename(part, j.Output); err != nil {
		_ = os.Remove(part)
		return fmt.Errorf("could not save the converted file: %w", err)
	}
	on(Progress{Fraction: 1})
	return nil
}

// readProgress turns FFmpeg's "-progress" key=value blocks into Progress.
func readProgress(r io.Reader, duration float64, on func(Progress)) {
	sc := bufio.NewScanner(r)
	var outUS, speed float64
	last := -1.0
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok {
			continue
		}
		switch k {
		case "out_time_us", "out_time_ms": // both are microseconds, despite the name
			if n, err := strconv.ParseFloat(v, 64); err == nil && n >= 0 {
				outUS = n
			}
		case "speed":
			speed, _ = strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(v), "x"), 64)
		case "progress":
			if duration <= 0 {
				continue
			}
			frac := min(outUS/1e6/duration, 0.999) // 100% only once the file is saved
			if frac <= last {
				continue
			}
			last = frac
			p := Progress{Fraction: frac, SpeedX: speed}
			if speed > 0 {
				p.ETA = time.Duration((duration - outUS/1e6) / speed * float64(time.Second))
			}
			on(p)
		}
	}
}

type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 16<<10 {
		t.buf = t.buf[len(t.buf)-(16<<10):]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// explain turns FFmpeg's error output into one readable sentence.
func explain(stderr string, runErr error) error {
	low := strings.ToLower(stderr)
	switch {
	case strings.Contains(low, "invalid data found") || strings.Contains(low, "moov atom not found"):
		return errors.New("that file isn't a media file Helix Tools can read (it may be damaged or still downloading)")
	case strings.Contains(low, "no such file"):
		return errors.New("the original file is no longer there")
	case strings.Contains(low, "permission denied") || strings.Contains(low, "access is denied"):
		return errors.New("Helix Tools can't write to that folder. Move the file somewhere else, such as Downloads, and try again")
	case strings.Contains(low, "no space left"):
		return errors.New("the disk is full")
	case strings.Contains(low, "unknown encoder") || strings.Contains(low, "encoder not found"):
		return errors.New("this FFmpeg can't make that format. Reinstall the video tools and try again")
	}
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return fmt.Errorf("FFmpeg: %s", l)
		}
	}
	return fmt.Errorf("FFmpeg stopped unexpectedly (%v)", runErr)
}
