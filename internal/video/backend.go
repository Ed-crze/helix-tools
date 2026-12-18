package video

import (
	"context"
	"fmt"
	"strings"

	"changeme/internal/tools"
)

// Backend connects the video downloader to the installed programs. It looks
// the programs up on every call, so installing or updating them in Settings
// takes effect immediately, without restarting the app.
type Backend struct {
	Tools *tools.Manager
	// SignIn returns the browser whose sign-in yt-dlp may use ("" = none).
	// It is asked on every run, so changing it takes effect at once.
	SignIn func() string
}

func (b *Backend) runner() (*Runner, error) {
	y, _ := b.Tools.Path(tools.YtDlp)
	f, _ := b.Tools.Path(tools.FFmpeg)
	d, _ := b.Tools.Path(tools.Deno)

	var missing []string
	if y == "" {
		missing = append(missing, "yt-dlp")
	}
	if f == "" {
		missing = append(missing, "FFmpeg")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("%w (%s missing)", ErrToolsMissing, strings.Join(missing, " and "))
	}
	r := &Runner{YtDlp: y, FFmpeg: f, Deno: d}
	if b.SignIn != nil {
		r.CookiesFrom = b.SignIn()
	}
	return r, nil
}

// Ready returns nil when video downloads can run, or an ErrToolsMissing error.
func (b *Backend) Ready() error {
	_, err := b.runner()
	return err
}

func (b *Backend) Inspect(ctx context.Context, url string) (*Details, error) {
	r, err := b.runner()
	if err != nil {
		return nil, err
	}
	return r.Inspect(ctx, url)
}

func (b *Backend) Download(ctx context.Context, j Job, on func(Progress)) (string, error) {
	r, err := b.runner()
	if err != nil {
		return "", err
	}
	return r.Download(ctx, j, on)
}
