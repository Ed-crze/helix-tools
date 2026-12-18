package main

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"changeme/internal/manager"
	"changeme/internal/power"
)

// ---------------------------------------------------- progress windows

func downloadWindowName(id string) string { return "download-" + id }

// OpenDownloadWindow shows a small window with one download's progress, the
// parts arriving over each connection, its own speed limit and its buttons,
// like IDM's download window. A second call brings the same window forward.
func (s *DownloadService) OpenDownloadWindow(id string) error {
	t, ok := s.mgr.Get(id)
	if !ok {
		return manager.ErrNotFound
	}
	if w, ok := s.app.Window.GetByName(downloadWindowName(id)); ok {
		if w.IsMinimised() {
			w.Restore()
		}
		w.Show()
		w.Focus()
		return nil
	}
	s.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:                downloadWindowName(id),
		Title:               t.FileName,
		Width:               460,
		Height:              318,
		MinWidth:            420,
		MinHeight:           300,
		MaximiseButtonState: application.ButtonHidden,
		BackgroundColour:    application.NewRGB(0, 0, 0),
		URL:                 "/#download/" + id,
		Windows:             application.WindowsWindow{Theme: application.Dark},
		Mac:                 application.MacWindow{Appearance: application.NSAppearanceNameDarkAqua},
	}).Show()
	return nil
}

// openWindowIfWanted opens the progress window for a new download when the
// user turned that on in Settings.
func (s *DownloadService) openWindowIfWanted(id string) {
	if s.mgr.Settings().Windows {
		_ = s.OpenDownloadWindow(id)
	}
}

// ------------------------------------------------------- after a schedule

// shutdownDelay gives the user a minute to cancel.
const shutdownDelay = 60

// ShutdownNotice tells the interface a shutdown is coming.
type ShutdownNotice struct {
	Seconds int    `json:"seconds"`
	Error   string `json:"error"` // shutting down could not be arranged
}

// scheduleDone runs when a scheduled run finished and the schedule says to
// shut down. Windows shows its own notice too; CancelShutdown stops it.
func (s *DownloadService) scheduleDone() {
	n := ShutdownNotice{Seconds: shutdownDelay}
	if err := power.ScheduleShutdown(shutdownDelay, "Helix Tools finished its scheduled downloads."); err != nil {
		n.Error = err.Error()
	}
	s.app.Event.Emit("schedule:shutdown", n)
}

// CancelShutdown stops the shutdown that follows a scheduled run.
func (s *DownloadService) CancelShutdown() error { return power.CancelShutdown() }
