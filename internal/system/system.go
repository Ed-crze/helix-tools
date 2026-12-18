// Package system connects Helix Tools to the operating system: starting when
// the user signs in (Windows) or logs in (macOS), and opening magnet links and
// .torrent files. Everything is written for the
// current user only (no administrator rights), and turning an option off
// removes exactly what turning it on added.
package system

import (
	"os"
	"path/filepath"
	"strings"
)

// Status says which options are on.
type Status struct {
	Supported        bool `json:"supported"`        // Windows and macOS
	StartWithWindows bool `json:"startWithWindows"` // starts at sign-in (Windows) or login (macOS)
	OpensTorrents    bool `json:"opensTorrents"`    // magnet links and .torrent files open in Helix Tools
}

// BackgroundFlag starts the app minimised (used when Windows starts it).
const BackgroundFlag = "--background"

// LaunchLinks picks out what Helix Tools was asked to open when it was
// started: magnet links, web links and .torrent files (from Windows, when a
// magnet link is clicked or a .torrent file is opened).
func LaunchLinks(args []string) []string { return LaunchLinksFrom("", args) }

// LaunchLinksFrom is LaunchLinks for a launch that started in folder dir
// (a second copy of the app hands over its arguments and its folder), so a
// file given by a relative path is found where it was meant.
func LaunchLinksFrom(dir string, args []string) []string {
	var out []string
	for _, a := range args {
		a = strings.TrimSpace(strings.Trim(a, `"`))
		low := strings.ToLower(a)
		switch {
		case a == "" || strings.HasPrefix(a, "-"):
		case strings.HasPrefix(low, "magnet:?"), strings.HasPrefix(low, "http://"), strings.HasPrefix(low, "https://"):
			out = append(out, a)
		case strings.HasSuffix(low, ".torrent"):
			if dir != "" && !filepath.IsAbs(a) {
				a = filepath.Join(dir, a)
			}
			if abs, err := filepath.Abs(a); err == nil {
				if st, err := os.Stat(abs); err == nil && !st.IsDir() {
					out = append(out, abs)
				}
			}
		}
	}
	return out
}

// HasFlag reports whether args contain flag.
func HasFlag(args []string, flag string) bool {
	for _, a := range args {
		if strings.EqualFold(a, flag) {
			return true
		}
	}
	return false
}

// quoted builds a Windows command line: "C:\path\app.exe" "%1".
func quoted(exe string, args ...string) string {
	parts := []string{`"` + exe + `"`}
	for _, a := range args {
		parts = append(parts, `"`+a+`"`)
	}
	return strings.Join(parts, " ")
}
