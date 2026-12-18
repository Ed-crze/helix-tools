package main

import (
	"context"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"changeme/internal/desktop"
	"changeme/internal/linkwatch"
)

// linkGrabber is the IDM-style grabber: copy a video or file link anywhere
// and Helix Tools comes forward with the download popup for it. Settings →
// Copied links chooses which links count, or turns it off.
type linkGrabber struct {
	app       *application.App
	main      *application.WebviewWindow
	downloads *DownloadService
}

// run watches the clipboard until ctx ends.
func (g *linkGrabber) run(ctx context.Context) {
	w := &linkwatch.Watcher{
		Source: clipboardSource{g.app},
		Mode:   func() string { return g.downloads.mgr.Settings().Watching() },
		// Copying inside Helix Tools itself, or while a game or film is full
		// screen, should not pop anything up.
		Skip:   func() bool { return g.main.IsFocused() || desktop.ForegroundFullscreen() },
		OnLink: g.offer,
	}
	w.Run(ctx)
}

func (g *linkGrabber) offer(link string) {
	g.bringForward()
	g.app.Event.Emit("sheet:paste", link) // checked in the background, as with Ctrl+V
}

// bringForward shows the window on top even when another app has the focus:
// Windows does not let a background app take the focus, but it does let a
// window be put on top for a moment.
func (g *linkGrabber) bringForward() {
	if g.main.IsMinimised() {
		g.main.Restore()
	}
	g.main.Show()
	g.main.SetAlwaysOnTop(true)
	g.main.Focus()
	time.AfterFunc(400*time.Millisecond, func() { g.main.SetAlwaysOnTop(false) })
}

// clipboardSource reads the system clipboard for the watcher.
type clipboardSource struct{ app *application.App }

func (c clipboardSource) Seq() uint64          { return desktop.ClipboardSeq() }
func (c clipboardSource) Text() (string, bool) { return c.app.Clipboard.Text() }
