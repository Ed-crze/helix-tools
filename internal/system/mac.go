package system

// The macOS side of the package, kept free of build tags so its logic is
// tested on every system. system_darwin.go wires it to the real Mac.

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// BundleID is Helix Tools' macOS bundle identifier (build/config.yml,
// productIdentifier), which Launch Services uses to name the app.
const BundleID = "com.helixtools.app"

// agentLabel names the LaunchAgent that opens Helix Tools at login.
const agentLabel = BundleID + ".login"

// BundleOf returns the .app folder a program runs from
// (/Applications/Helix Tools.app for /Applications/Helix Tools.app/Contents/MacOS/Helix Tools),
// or "" when it is not inside an app bundle (a development build).
func BundleOf(exe string) string {
	const marker = ".app/Contents/MacOS/"
	i := strings.LastIndex(exe, marker)
	if i < 0 {
		return ""
	}
	return exe[:i+len(".app")]
}

// loginCommand is what the LaunchAgent runs: the app bundle through `open`,
// so macOS starts it like a normal app launch (one copy, its own Dock icon),
// hidden and in the background. A program outside a bundle is run directly.
func loginCommand(exe string) []string {
	if b := BundleOf(exe); b != "" {
		return []string{"/usr/bin/open", "-g", "-a", b, "--args", BackgroundFlag}
	}
	return []string{exe, BackgroundFlag}
}

// agentPlist is the LaunchAgent file that opens Helix Tools when the user logs in.
func agentPlist(exe string) []byte {
	var b bytes.Buffer
	esc := func(s string) string {
		var e bytes.Buffer
		_ = xml.EscapeText(&e, []byte(s))
		return e.String()
	}
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + esc(agentLabel) + `</string>
	<key>ProgramArguments</key>
	<array>
`)
	for _, a := range loginCommand(exe) {
		b.WriteString("\t\t<string>" + esc(a) + "</string>\n")
	}
	b.WriteString(`	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>ProcessType</key>
	<string>Interactive</string>
</dict>
</plist>
`)
	return b.Bytes()
}

// agentPath is where the LaunchAgent lives for the current user.
func agentPath(home string) string {
	return filepath.Join(home, "Library", "LaunchAgents", agentLabel+".plist")
}

// agentIsOurs reports whether the LaunchAgent file starts this copy of the app.
func agentIsOurs(home, exe string) bool {
	data, err := os.ReadFile(agentPath(home))
	if err != nil {
		return false
	}
	target := exe
	if b := BundleOf(exe); b != "" {
		target = b
	}
	var e bytes.Buffer
	_ = xml.EscapeText(&e, []byte(target))
	return bytes.Contains(data, []byte("<string>"+e.String()+"</string>"))
}

// setLoginAgent writes or removes the LaunchAgent. macOS reads it at the
// next login; nothing is started now.
func setLoginAgent(home, exe string, on bool) error {
	p := agentPath(home)
	if !on {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".new"
	if err := os.WriteFile(tmp, agentPlist(exe), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// ------------------------------------------------ magnet links and .torrent files

// handlers are the apps macOS opens magnet links and .torrent files with
// (bundle identifiers; "" when none is set).
type handlers struct {
	Magnet  string `json:"magnet"`
	Torrent string `json:"torrent"`
}

// launchServices is the part of macOS that knows which app opens what.
// system_darwin.go provides the real one; tests use a fake.
type launchServices interface {
	current() handlers
	set(h handlers) error // "" leaves that one as it is
}

// rememberFile keeps the handlers that were set before Helix Tools took
// over, so turning the option off can give the links back to them.
func rememberFile(dataDir string) string {
	return filepath.Join(dataDir, "previous-torrent-apps.json")
}

func loadPrevious(dataDir string) handlers {
	var h handlers
	if raw, err := os.ReadFile(rememberFile(dataDir)); err == nil {
		_ = json.Unmarshal(raw, &h)
	}
	return h
}

// errNoPrevious: macOS cannot "unset" an app for a link type, only choose another.
var errNoPrevious = errors.New("no other app was set for magnet links before, so they stay with Helix Tools. To use another app, choose it in that app's settings, or in Finder: Get Info on a .torrent file > Open with > Change All")

// opensTorrents reports whether Helix Tools opens magnet links (the option's switch).
func opensTorrents(ls launchServices) bool {
	return strings.EqualFold(ls.current().Magnet, BundleID)
}

// setOpensTorrents makes Helix Tools the app for magnet links and .torrent
// files, remembering what was there before, or gives them back.
func setOpensTorrents(ls launchServices, dataDir string, on bool) error {
	now := ls.current()
	if on {
		prev := loadPrevious(dataDir)
		changed := false
		if now.Magnet != "" && !strings.EqualFold(now.Magnet, BundleID) {
			prev.Magnet, changed = now.Magnet, true
		}
		if now.Torrent != "" && !strings.EqualFold(now.Torrent, BundleID) {
			prev.Torrent, changed = now.Torrent, true
		}
		if changed {
			if err := os.MkdirAll(dataDir, 0o755); err != nil {
				return err
			}
			raw, _ := json.Marshal(prev)
			if err := os.WriteFile(rememberFile(dataDir), raw, 0o644); err != nil {
				return err
			}
		}
		return ls.set(handlers{Magnet: BundleID, Torrent: BundleID})
	}

	prev := loadPrevious(dataDir)
	back := handlers{}
	if strings.EqualFold(now.Magnet, BundleID) {
		back.Magnet = prev.Magnet
	}
	if strings.EqualFold(now.Torrent, BundleID) {
		back.Torrent = prev.Torrent
	}
	if back.Magnet == "" && back.Torrent == "" {
		if strings.EqualFold(now.Magnet, BundleID) {
			return errNoPrevious
		}
		return nil
	}
	if err := ls.set(back); err != nil {
		return err
	}
	_ = os.Remove(rememberFile(dataDir))
	if strings.EqualFold(now.Magnet, BundleID) && back.Magnet == "" {
		return errNoPrevious
	}
	return nil
}
