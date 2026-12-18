package convert

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"changeme/internal/tools"
	"changeme/internal/video"
)

// Backend connects conversions to the installed FFmpeg. It looks FFmpeg up on
// every call, so finishing the video tools setup takes effect at once.
type Backend struct {
	Tools *tools.Manager
}

func (b *Backend) runner() (*Runner, error) {
	ff, _ := b.Tools.Path(tools.FFmpeg)
	if ff == "" {
		return nil, fmt.Errorf("%w (FFmpeg missing)", video.ErrToolsMissing)
	}
	// ffprobe comes in the same download as FFmpeg, so look next to it first.
	probe := filepath.Join(filepath.Dir(ff), "ffprobe"+filepath.Ext(ff)) // ".exe" on Windows
	if st, err := os.Stat(probe); err != nil || st.IsDir() {
		p, err := exec.LookPath("ffprobe")
		if err != nil {
			return nil, fmt.Errorf("%w (ffprobe missing)", video.ErrToolsMissing)
		}
		probe = p
	}
	return &Runner{FFmpeg: ff, FFprobe: probe}, nil
}

// Ready returns nil when conversions can run, or an ErrToolsMissing error.
func (b *Backend) Ready() error {
	_, err := b.runner()
	return err
}

func (b *Backend) Probe(ctx context.Context, path string) (*Info, error) {
	r, err := b.runner()
	if err != nil {
		return nil, err
	}
	return r.Probe(ctx, path)
}

func (b *Backend) Convert(ctx context.Context, j Job, on func(Progress)) error {
	r, err := b.runner()
	if err != nil {
		return err
	}
	return r.Convert(ctx, j, on)
}
