package main

import (
	"context"
	"embed"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"changeme/internal/bridge"
	"changeme/internal/proc"
	"changeme/internal/system"
)

// OpenRequest asks the interface to show something the browser extension
// cannot fix itself: "setup" (video tools) or "sign-in" (YouTube's bot check).
type OpenRequest struct {
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

// appVersion is shown to the browser extension.
const appVersion = "0.10.0"

// The built frontend (frontend/dist) is embedded into the program, so the
// finished app is a single .exe with no loose files.
//
//go:embed all:frontend/dist
var assets embed.FS

func init() {
	// Registering events lets the binding generator give the frontend
	// strongly typed versions of them.
	application.RegisterEvent[DownloadItem]("download:update")
	application.RegisterEvent[string]("download:removed")
	application.RegisterEvent[ToolsProgress]("tools:progress")
	application.RegisterEvent[AppSettings]("settings:changed")
	application.RegisterEvent[string]("sheet:paste")
	application.RegisterEvent[[]string]("files:dropped")
	application.RegisterEvent[OpenRequest]("app:open")
	application.RegisterEvent[ShutdownNotice]("schedule:shutdown")
	application.RegisterEvent[[]string]("links:open")
}

func main() {
	downloads := NewDownloadService()
	notes := newNotifier()
	startHidden := system.HasFlag(os.Args[1:], system.BackgroundFlag)
	// Links Windows asked us to open (a clicked magnet link, an opened
	// .torrent file). The interface collects them once it has loaded.
	downloads.launch = system.LaunchLinks(os.Args[1:])
	// Then move out of wherever Windows started us (often C:\Windows\System32,
	// where yt-dlp may not write its temporary files) into our own folder.
	useOwnFolder()

	var grabber *linkGrabber
	var bg *background
	app := application.New(application.Options{
		Name:        "Helix Tools",
		Description: "Fast downloads and media tools that run entirely on your computer",
		// Only one Helix Tools runs. Opening a magnet link or .torrent file while
		// it is running hands the link to the running one instead.
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.helixtools.app",
			OnSecondInstanceLaunch: func(d application.SecondInstanceData) {
				if grabber == nil {
					return
				}
				grabber.bringForward()
				downloads.openLinks(system.LaunchLinksFrom(d.WorkingDir, d.Args))
			},
		},
		Services: []application.Service{
			application.NewService(downloads),
			application.NewService(notes),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		// Closing the window hides it (tray.go); a real quit closes it.
		ShouldQuit: func() bool {
			if bg != nil {
				return bg.quittingNow()
			}
			return true
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
	})

	// macOS hands over magnet links and .torrent files with "open" events
	// rather than on the command line, also while Helix Tools is running.
	if runtime.GOOS == "darwin" {
		openFromMac := func(links []string) {
			downloads.openLinks(links)
			if grabber != nil && len(links) > 0 {
				grabber.bringForward()
			}
		}
		app.Event.OnApplicationEvent(events.Common.ApplicationLaunchedWithUrl, func(e *application.ApplicationEvent) {
			openFromMac(system.LaunchLinks([]string{e.Context().URL()}))
		})
		app.Event.OnApplicationEvent(events.Common.ApplicationOpenedWithFile, func(e *application.ApplicationEvent) {
			openFromMac(system.LaunchLinks([]string{e.Context().Filename()}))
		})
		// Clicking the Dock icon while the window is hidden shows it again.
		app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) {
			if grabber != nil {
				grabber.bringForward()
			}
		})
	}

	// The manager needs the app to send live progress events to the window.
	if err := downloads.start(app); err != nil {
		log.Fatal(err)
	}

	mainWindow := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:      "main",
		Title:     "Helix Tools",
		Width:     1040,
		Height:    680,
		MinWidth:  820,
		MinHeight: 520,
		// The page draws its own top bar and lets it drag the window
		// (--wails-draggable in TopBar.svelte); an invisible native title bar
		// would also swallow clicks on the search box and buttons up there.
		Mac: application.MacWindow{
			Backdrop: application.MacBackdropTranslucent,
			TitleBar: application.MacTitleBarHiddenInset,
		},
		BackgroundColour: application.NewRGB(0, 0, 0),
		URL:              "/",
		EnableFileDrop:   true,
		// Started at sign-in / login: wait in the tray or menu bar, no window.
		Hidden: startHidden,
	})

	// Files dropped on the window open the Convert window with them.
	mainWindow.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) {
		if files := e.Context().DroppedFiles(); len(files) > 0 {
			app.Event.Emit("files:dropped", files)
		}
	})

	// Copy a video or file link anywhere: the download popup comes up.
	ctx, stopGrabbing := context.WithCancel(context.Background())
	defer stopGrabbing()
	grabber = &linkGrabber{app: app, main: mainWindow, downloads: downloads}
	go grabber.run(ctx)

	// Keep running by the clock, like IDM: closing the window hides it.
	bg = &background{app: app, main: mainWindow, grabber: grabber, downloads: downloads, notes: notes}
	bg.setup()
	downloads.OnFinish = bg.downloadFinished
	notes.onOpen = bg.notificationClicked
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	go bg.watch(stopWatch)

	// The browser extension hands over downloads, links and videos here.
	browser := &bridge.Server{
		Version: appVersion,
		// Right-click menu, toolbar button and caught downloads: the app comes
		// forward with its download popup.
		OnOffer: func(o bridge.Offer) {
			downloads.browser.remember(o)
			grabber.offer(o.URL)
		},
		// The Download button on videos: qualities are shown in the page and the
		// chosen one starts at once, while the window stays where it is.
		Inspect: downloads.inspectForBrowser,
		Start:   downloads.startForBrowser,
		Open: func(reason, detail string) {
			grabber.bringForward()
			app.Event.Emit("app:open", OpenRequest{Reason: reason, Detail: detail})
		},
	}
	downloads.bridge = browser
	if _, err := browser.Listen(ctx); err != nil {
		log.Println(err) // the app still works; only the extension cannot reach it
	}

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

// useOwnFolder makes %APPDATA%\HelixTools\work (on a Mac, ~/Library/Application
// Support/HelixTools/work) the working folder of the app and of the tools it
// runs (yt-dlp, FFmpeg, aria2). A Mac app starts in "/", where it may not write.
func useOwnFolder() {
	dir := ""
	if base, err := os.UserConfigDir(); err == nil {
		dir = filepath.Join(base, "HelixTools", "work")
	}
	proc.UseWorkDir(dir)
}
