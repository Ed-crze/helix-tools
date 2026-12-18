//go:build darwin

package system

import (
	"os"
	"path/filepath"
)

// On macOS "start with Windows" is "Open at login" (a LaunchAgent), and
// magnet links and .torrent files are set through Launch Services.

func home() string {
	h, _ := os.UserHomeDir()
	return h
}

func dataDir() string {
	cfg, err := os.UserConfigDir()
	if err != nil {
		return filepath.Join(home(), "Library", "Application Support", "HelixTools")
	}
	return filepath.Join(cfg, "HelixTools")
}

// Get reads which options are on, for this copy of the program.
func Get(exe string) Status {
	return Status{
		Supported:        true,
		StartWithWindows: agentIsOurs(home(), exe),
		OpensTorrents:    opensTorrents(macLS{}),
	}
}

// SetStartWithWindows opens Helix Tools in the background at login.
func SetStartWithWindows(exe string, on bool) error {
	return setLoginAgent(home(), exe, on)
}

// SetOpensTorrents makes magnet links and .torrent files open in Helix Tools.
func SetOpensTorrents(exe string, on bool) error {
	if b := BundleOf(exe); b != "" {
		registerApp(b) // make sure macOS knows this copy of the app
	}
	return setOpensTorrents(macLS{}, dataDir(), on)
}

// macLS is the real Launch Services (launchservices_darwin.go).
type macLS struct{}

func (macLS) current() handlers {
	return handlers{Magnet: schemeHandler("magnet"), Torrent: torrentHandler()}
}

func (macLS) set(h handlers) error {
	if h.Magnet != "" {
		if err := setSchemeHandler("magnet", h.Magnet); err != nil {
			return err
		}
	}
	if h.Torrent != "" {
		if err := setTorrentHandler(h.Torrent); err != nil {
			return err
		}
	}
	return nil
}
