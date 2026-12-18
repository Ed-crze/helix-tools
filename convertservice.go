package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"changeme/internal/convert"
	"changeme/internal/manager"
	"changeme/internal/video"
)

// ConvertQuality is one quality choice for a format.
type ConvertQuality struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// ConvertFormat is a format files can be converted to.
type ConvertFormat struct {
	ID        string           `json:"id"`
	Label     string           `json:"label"`
	Ext       string           `json:"ext"`
	Audio     bool             `json:"audio"` // the result is sound only
	Note      string           `json:"note"`
	Qualities []ConvertQuality `json:"qualities"`
	Default   string           `json:"default"`
}

// MediaFile is what the Convert window shows about a chosen file.
type MediaFile struct {
	Path        string  `json:"path"`
	Name        string  `json:"name"`
	Size        int64   `json:"size"`
	DurationSec float64 `json:"durationSec"`
	HasVideo    bool    `json:"hasVideo"`
	HasAudio    bool    `json:"hasAudio"`
	Error       string  `json:"error"`
	Code        string  `json:"code"` // "tools-missing": FFmpeg is not set up yet
}

// ConvertResult says whether one file was added to the list.
type ConvertResult struct {
	Path  string `json:"path"`
	ID    string `json:"id"` // the new row, when it worked
	Error string `json:"error"`
	Code  string `json:"code"`
}

// ConvertFormats lists the formats in the order the Convert window offers them.
func (s *DownloadService) ConvertFormats() []ConvertFormat {
	out := make([]ConvertFormat, len(convert.Formats))
	for i, f := range convert.Formats {
		qs := make([]ConvertQuality, len(f.Qualities))
		for j, q := range f.Qualities {
			qs[j] = ConvertQuality{ID: q.ID, Label: q.Label}
		}
		out[i] = ConvertFormat{ID: f.ID, Label: f.Label, Ext: f.Ext, Audio: f.Audio, Note: f.Note, Qualities: qs, Default: f.Default}
	}
	return out
}

// InspectFiles reads each file's length and whether it has picture and sound,
// so the Convert window can grey out formats that cannot work. The files are
// only read, never changed.
func (s *DownloadService) InspectFiles(paths []string) []MediaFile {
	out := make([]MediaFile, len(paths))
	for i, p := range paths {
		mf := MediaFile{Path: p, Name: filepath.Base(p)}
		st, err := os.Stat(p)
		switch {
		case err != nil:
			mf.Error = "That file is no longer there."
		case st.IsDir():
			mf.Error = "That is a folder. Choose the files inside it."
		default:
			mf.Size = st.Size()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			info, err := s.conv.Probe(ctx, p)
			cancel()
			if err != nil {
				mf.Error, mf.Code = err.Error(), codeFor(err)
			} else {
				mf.DurationSec, mf.HasVideo, mf.HasAudio = info.Duration, info.HasVideo(), info.HasAudio()
			}
		}
		out[i] = mf
	}
	return out
}

// ConvertFiles adds a conversion for each file. Each result says whether that
// file was added; one bad file never stops the others.
func (s *DownloadService) ConvertFiles(paths []string, format, quality string) []ConvertResult {
	out := make([]ConvertResult, len(paths))
	for i, p := range paths {
		t, err := s.mgr.AddConversion(context.Background(), p, format, quality)
		out[i] = result(p, t, err)
	}
	return out
}

// ShowOriginal opens the folder of the file a conversion was made from.
func (s *DownloadService) ShowOriginal(id string) error {
	t, ok := s.mgr.Get(id)
	if !ok {
		return manager.ErrNotFound
	}
	if t.Source == "" {
		return errors.New("this row is not a conversion")
	}
	return revealOrOpen(t.Source, filepath.Dir(t.Source))
}

func result(path string, t manager.Task, err error) ConvertResult {
	r := ConvertResult{Path: path}
	if err != nil {
		r.Error, r.Code = err.Error(), codeFor(err)
		return r
	}
	r.ID = t.ID
	return r
}

func codeFor(err error) string {
	if errors.Is(err, video.ErrToolsMissing) {
		return manager.CodeToolsMissing
	}
	return ""
}
