package main

import (
	"context"
	_ "embed"
	"fmt"
	"log"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// Like IDM, Helix Tools keeps running in the background: closing the window
// only hides it, so the browser extension, copied links and the scheduler keep
// working. Quit in the tray menu (the menu bar icon on a Mac, or ⌘Q) really
// closes it.

//go:embed trayicon.png
var trayIcon []byte

// The Mac menu bar wants a black "template" picture that macOS tints itself.
//
//go:embed trayicon-mac.png
var trayIconMac []byte

const isMac = runtime.GOOS == "darwin"

type background struct {
	app       *application.App
	main      *application.WebviewWindow
	grabber   *linkGrabber
	downloads *DownloadService
	notes     *notifier
	quitting  atomic.Bool
	tray      *application.SystemTray
}

func (b *background) setup() {
	// Closing the window hides it instead of quitting.
	b.main.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if b.quitting.Load() {
			return
		}
		e.Cancel()
		b.main.Hide()
		if isMac {
			b.notes.once("hidden", "Helix Tools is still running",
				"It keeps catching downloads from the menu bar. To close it, choose Quit there or press ⌘Q.")
		} else {
			b.notes.once("hidden", "Helix Tools is still running",
				"It keeps catching downloads by the clock. Right-click its icon there and choose Quit to close it.")
		}
	})

	menu := application.NewMenu()
	menu.Add("Open Helix Tools").OnClick(func(*application.Context) { b.grabber.bringForward() })
	menu.AddSeparator()
	menu.Add("Pause all").OnClick(func(*application.Context) { b.downloads.PauseAll() })
	menu.Add("Resume all").OnClick(func(*application.Context) { b.downloads.ResumeAll() })
	menu.AddSeparator()
	menu.Add("Quit Helix Tools").OnClick(func(*application.Context) { b.quit() })

	b.tray = b.app.SystemTray.New()
	b.tray.SetTooltip("Helix Tools")
	b.tray.SetMenu(menu)
	if isMac {
		// A click on a menu bar icon opens its menu, as everywhere on a Mac.
		b.tray.SetTemplateIcon(trayIconMac)
	} else {
		b.tray.SetIcon(trayIcon)
		b.tray.OnClick(func() { b.grabber.bringForward() })
		b.tray.OnDoubleClick(func() { b.grabber.bringForward() })
	}
}

// quitting is called by Wails whenever the app really quits (the Quit menu
// item, ⌘Q, logging out), so the window is closed instead of hidden.
func (b *background) quittingNow() bool {
	b.quitting.Store(true)
	return true
}

func (b *background) quit() {
	b.quitting.Store(true)
	b.app.Quit()
}

// watch keeps the tray tooltip current ("2 downloading · 4.1 MB/s").
func (b *background) watch(stop <-chan struct{}) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	last := ""
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		active, speed := 0, 0.0
		for _, d := range b.downloads.List() {
			if d.State == "downloading" {
				active++
				speed += d.Speed
			}
		}
		tip := "Helix Tools"
		if active > 0 {
			tip = fmt.Sprintf("Helix Tools: %d downloading · %s/s", active, roughBytes(speed))
		}
		if tip != last && b.tray != nil {
			b.tray.SetTooltip(tip)
			last = tip
		}
	}
}

// windowHidden reports whether the user cannot see the main window right now,
// which is when a finished download deserves a notification.
func (b *background) windowHidden() bool {
	return !b.main.IsVisible() || b.main.IsMinimised() || !b.main.IsFocused()
}

func roughBytes(n float64) string {
	units := []string{"B", "KB", "MB", "GB"}
	i := 0
	for n >= 1024 && i < len(units)-1 {
		n /= 1024
		i++
	}
	if i == 0 || n >= 100 {
		return fmt.Sprintf("%.0f %s", n, units[i])
	}
	return fmt.Sprintf("%.1f %s", n, units[i])
}

// ---------------------------------------------------------- notifications

// notifier shows Windows notifications ("Download complete"). If Windows'
// notifications cannot be set up, the app carries on without them.
type notifier struct {
	ns     *notifications.NotificationService
	ok     atomic.Bool
	mu     sync.Mutex
	shown  map[string]bool
	onOpen func(id string)
}

func newNotifier() *notifier {
	return &notifier{ns: notifications.New(), shown: map[string]bool{}}
}

func (n *notifier) ServiceName() string { return "Helix Tools notifications" }

func (n *notifier) ServiceStartup(ctx context.Context, opts application.ServiceOptions) error {
	if err := n.ns.ServiceStartup(ctx, opts); err != nil {
		log.Println("notifications are off:", err)
		return nil
	}
	n.ok.Store(true)
	if isMac {
		// macOS asks the user once whether Helix Tools may show notifications.
		go func() {
			if ok, err := n.ns.RequestNotificationAuthorization(); err != nil || !ok {
				log.Println("notifications are not allowed:", err)
			}
		}()
	}
	n.ns.OnNotificationResponse(func(r notifications.NotificationResult) {
		if r.Error != nil || n.onOpen == nil {
			return
		}
		id, _ := r.Response.UserInfo["id"].(string)
		n.onOpen(id)
	})
	return nil
}

func (n *notifier) ServiceShutdown() error {
	if n.ok.Load() {
		return n.ns.ServiceShutdown()
	}
	return nil
}

func (n *notifier) send(id, title, body string) {
	if !n.ok.Load() {
		return
	}
	err := n.ns.SendNotification(notifications.NotificationOptions{
		ID: "helix-" + id, Title: title, Body: body, Data: map[string]interface{}{"id": id},
	})
	if err != nil {
		log.Println("notification:", err)
	}
}

// once shows a note only the first time this session.
func (n *notifier) once(key, title, body string) {
	n.mu.Lock()
	seen := n.shown[key]
	n.shown[key] = true
	n.mu.Unlock()
	if !seen {
		n.send(key, title, body)
	}
}

// downloadFinished tells the user about a finished or failed download while
// the window is hidden. Clicking the notification shows the file in Explorer.
func (b *background) downloadFinished(d DownloadItem) {
	if !b.windowHidden() {
		return
	}
	switch d.State {
	case "completed":
		title := "Download complete"
		if d.Kind == "convert" {
			title = "Conversion complete"
		}
		b.notes.send(d.ID, title, d.FileName)
	case "failed":
		b.notes.send(d.ID, "Download failed", d.FileName+": "+d.Error)
	}
}

func (b *background) notificationClicked(id string) {
	if id == "" || id == "hidden" {
		b.grabber.bringForward()
		return
	}
	if err := b.downloads.ShowInFolder(id); err != nil {
		b.grabber.bringForward()
	}
}
