package manager

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"changeme/internal/category"
	"changeme/internal/convert"
)

// Converter turns files into other formats (FFmpeg). It is optional: without
// one the manager only downloads.
type Converter interface {
	// Ready returns nil when FFmpeg is installed, or a video.ErrToolsMissing error.
	Ready() error
	Probe(ctx context.Context, path string) (*convert.Info, error)
	Convert(ctx context.Context, j convert.Job, on func(convert.Progress)) error
}

const (
	kindConvert    = "convert"
	maxConversions = 1

	// CodeToolsMissing marks a task that failed because FFmpeg (or yt-dlp) is
	// not installed; the interface offers the one-time setup.
	CodeToolsMissing = "tools-missing"
)

// AddConversion queues a conversion of the file at source. The result is
// saved next to the original, which is never changed. The file is checked
// first, so a problem ("that file has no sound") is reported at once instead
// of as a failed entry in the list.
func (m *Manager) AddConversion(ctx context.Context, source, format, quality string) (Task, error) {
	if m.cfg.Convert == nil {
		return Task{}, errors.New("conversions are not available in this build")
	}
	f, ok := convert.Find(format)
	if !ok {
		return Task{}, fmt.Errorf("unknown format %q", format)
	}
	quality, err := f.QualityOrDefault(quality)
	if err != nil {
		return Task{}, err
	}
	source, err = filepath.Abs(source)
	if err != nil {
		return Task{}, err
	}
	st, err := os.Stat(source)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return Task{}, errors.New("that file is no longer there")
	case err != nil:
		return Task{}, err
	case st.IsDir():
		return Task{}, errors.New("that is a folder; choose the files inside it")
	}
	if err := m.cfg.Convert.Ready(); err != nil {
		return Task{}, err
	}
	info, err := m.cfg.Convert.Probe(ctx, source)
	if err != nil {
		return Task{}, err
	}
	if err := convert.Check(f, info); err != nil {
		return Task{}, err
	}

	dir := filepath.Dir(source)
	name := convert.OutputName(source, f, quality)
	cat := category.Classify(name, "")

	m.mu.Lock()
	t := &Task{
		ID: newID(), FileName: m.uniqueNameLocked(dir, name), Category: cat, Dir: dir,
		Size: -1, State: StateQueued, AddedAt: time.Now(),
		Kind: kindConvert, Title: filepath.Base(source), Source: source, Format: f.ID, Quality: quality,
	}
	m.tasks[t.ID] = t
	m.order = append(m.order, t.ID)
	m.scheduleLocked()
	snap := view(t)
	m.mu.Unlock()

	m.changed(snap)
	_ = m.save()
	return snap, nil
}

func (m *Manager) runConvert(ctx context.Context, id string) error {
	if m.cfg.Convert == nil {
		return errors.New("conversions are not available in this build")
	}
	m.mu.Lock()
	t := m.tasks[id]
	if t == nil {
		m.mu.Unlock()
		return errors.New("conversion was removed")
	}
	t.Progress = 0
	job := convert.Job{Input: t.Source, Output: t.Path(), Format: t.Format, Quality: t.Quality}
	m.mu.Unlock()

	if err := m.cfg.Convert.Convert(ctx, job, func(p convert.Progress) { m.convertProgress(id, p) }); err != nil {
		return err
	}
	if st, err := os.Stat(job.Output); err == nil {
		m.mu.Lock()
		if t := m.tasks[id]; t != nil {
			t.Size, t.Downloaded = st.Size(), st.Size()
		}
		m.mu.Unlock()
	}
	return nil
}

func (m *Manager) convertProgress(id string, p convert.Progress) {
	m.mu.Lock()
	t := m.tasks[id]
	if t == nil {
		m.mu.Unlock()
		return
	}
	t.Progress, t.SpeedX, t.ETASeconds = p.Fraction, p.SpeedX, int64(p.ETA.Seconds())
	snap := view(t)
	m.mu.Unlock()
	m.changed(snap)
}
