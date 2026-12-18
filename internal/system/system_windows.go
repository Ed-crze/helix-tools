//go:build windows

package system

import (
	"errors"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	runKey     = `Software\Microsoft\Windows\CurrentVersion\Run`
	runName    = "Helix Tools"
	classes    = `Software\Classes`
	magnetID   = "HelixTools.magnet"
	torrentID  = "HelixTools.torrent"
	capsKey    = `Software\HelixTools\Capabilities`
	appsKey    = `Software\RegisteredApplications`
	appName    = "Helix Tools"
	backupKey  = `Software\HelixTools\Previous` // what magnet links and .torrent opened with before
	magnetDesc = "URL:Magnet link"
)

func readString(path, name string) string {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue(name)
	return v
}

func writeStrings(path string, values map[string]string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	for name, v := range values {
		if err := k.SetStringValue(name, v); err != nil {
			return err
		}
	}
	return nil
}

func deleteValue(path, name string) {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	_ = k.DeleteValue(name)
}

// deleteTree removes a key and everything under it.
func deleteTree(path string) {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.ENUMERATE_SUB_KEYS)
	if err == nil {
		names, _ := k.ReadSubKeyNames(-1)
		k.Close()
		for _, n := range names {
			deleteTree(path + `\` + n)
		}
	}
	_ = registry.DeleteKey(registry.CURRENT_USER, path)
}

func isOurs(command, exe string) bool {
	return strings.Contains(strings.ToLower(command), strings.ToLower(exe))
}

// Get reads which options are on, for this copy of the program.
func Get(exe string) Status {
	return Status{
		Supported:        true,
		StartWithWindows: isOurs(readString(runKey, runName), exe),
		OpensTorrents:    isOurs(readString(classes+`\`+magnetID+`\shell\open\command`, ""), exe),
	}
}

// SetStartWithWindows starts Helix Tools, minimised, when the user signs in,
// so scheduled downloads can begin without opening it by hand.
func SetStartWithWindows(exe string, on bool) error {
	if !on {
		if isOurs(readString(runKey, runName), exe) {
			deleteValue(runKey, runName)
		}
		return nil
	}
	return writeStrings(runKey, map[string]string{runName: quoted(exe) + " " + BackgroundFlag})
}

// SetOpensTorrents makes magnet links and .torrent files open in Helix Tools.
// It also lists Helix Tools in Windows' Default apps, where the user can
// confirm it if another torrent app had been chosen before.
func SetOpensTorrents(exe string, on bool) error {
	open := quoted(exe, "%1")
	icon := exe + ",0"
	if !on {
		prevMagnet := readString(backupKey, "magnet")
		prevTorrent := readString(backupKey, "torrent")
		deleteTree(classes + `\` + magnetID)
		deleteTree(classes + `\` + torrentID)
		deleteValue(classes+`\.torrent\OpenWithProgids`, torrentID)
		if readString(classes+`\.torrent`, "") == torrentID {
			if prevTorrent != "" {
				_ = writeStrings(classes+`\.torrent`, map[string]string{"": prevTorrent})
			} else {
				deleteValue(classes+`\.torrent`, "")
			}
		}
		if isOurs(readString(classes+`\magnet\shell\open\command`, ""), exe) {
			if prevMagnet != "" { // give magnet links back to the app that had them
				_ = writeStrings(classes+`\magnet\shell\open\command`, map[string]string{"": prevMagnet})
				deleteValue(classes+`\magnet\DefaultIcon`, "")
			} else {
				deleteTree(classes + `\magnet`) // only the user's own copy, and only if it is ours
			}
		}
		deleteTree(`Software\HelixTools`)
		deleteValue(appsKey, appName)
		notifyAssociations()
		return nil
	}

	// Remember what was there, so turning this off gives it back.
	backup := map[string]string{}
	if prev := readString(classes+`\magnet\shell\open\command`, ""); prev != "" && !isOurs(prev, exe) {
		backup["magnet"] = prev
	}
	if prev := readString(classes+`\.torrent`, ""); prev != "" && prev != torrentID {
		backup["torrent"] = prev
	}
	if len(backup) > 0 {
		if err := writeStrings(backupKey, backup); err != nil {
			return err
		}
	}

	steps := []struct {
		path   string
		values map[string]string
	}{
		// What a magnet link and a .torrent file open with.
		{classes + `\` + magnetID, map[string]string{"": magnetDesc, "URL Protocol": ""}},
		{classes + `\` + magnetID + `\DefaultIcon`, map[string]string{"": icon}},
		{classes + `\` + magnetID + `\shell\open\command`, map[string]string{"": open}},
		{classes + `\` + torrentID, map[string]string{"": "Torrent file"}},
		{classes + `\` + torrentID + `\DefaultIcon`, map[string]string{"": icon}},
		{classes + `\` + torrentID + `\shell\open\command`, map[string]string{"": open}},
		{classes + `\.torrent\OpenWithProgids`, map[string]string{torrentID: ""}},
		{classes + `\.torrent`, map[string]string{"": torrentID}},
		// The magnet: link itself, for this user.
		{classes + `\magnet`, map[string]string{"": magnetDesc, "URL Protocol": ""}},
		{classes + `\magnet\DefaultIcon`, map[string]string{"": icon}},
		{classes + `\magnet\shell\open\command`, map[string]string{"": open}},
		// Listed in Settings > Apps > Default apps.
		{capsKey, map[string]string{"ApplicationName": appName, "ApplicationDescription": "Downloads, torrents and media tools"}},
		{capsKey + `\URLAssociations`, map[string]string{"magnet": magnetID}},
		{capsKey + `\FileAssociations`, map[string]string{".torrent": torrentID}},
		{appsKey, map[string]string{appName: capsKey}},
	}
	for _, s := range steps {
		if err := writeStrings(s.path, s.values); err != nil {
			return errors.New("Windows did not allow the change: " + err.Error())
		}
	}
	notifyAssociations()
	return nil
}

// notifyAssociations tells Explorer that file types changed, so icons and
// "Open with" update at once.
func notifyAssociations() {
	const shcneAssocChanged = 0x08000000
	proc := windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify")
	if proc.Find() == nil {
		_, _, _ = proc.Call(shcneAssocChanged, 0, 0, 0)
	}
}
