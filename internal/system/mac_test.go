package system

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const macExe = "/Applications/Helix Tools.app/Contents/MacOS/Helix Tools"

func TestBundleOf(t *testing.T) {
	if got := BundleOf(macExe); got != "/Applications/Helix Tools.app" {
		t.Fatalf("BundleOf = %q", got)
	}
	if got := BundleOf("/Users/e/dev/helix/bin/helix-tools"); got != "" {
		t.Fatalf("a development build is not a bundle: %q", got)
	}
}

func TestLoginAgent(t *testing.T) {
	home := t.TempDir()
	if agentIsOurs(home, macExe) {
		t.Fatal("on before it was turned on")
	}
	if err := setLoginAgent(home, macExe, true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(home, "Library", "LaunchAgents", "com.helixtools.app.login.plist"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for _, want := range []string{
		"<string>/usr/bin/open</string>", "<string>-g</string>", "<string>/Applications/Helix Tools.app</string>",
		"<string>--background</string>", "<key>RunAtLoad</key>\n\t<true/>",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("the LaunchAgent lacks %q:\n%s", want, s)
		}
	}
	if !agentIsOurs(home, macExe) {
		t.Fatal("not reported as on")
	}
	if agentIsOurs(home, "/Users/e/Downloads/Helix Tools.app/Contents/MacOS/Helix Tools") {
		t.Fatal("another copy of the app counts as on")
	}
	if err := setLoginAgent(home, macExe, false); err != nil || agentIsOurs(home, macExe) {
		t.Fatalf("turning off: %v", err)
	}
	if err := setLoginAgent(home, macExe, false); err != nil {
		t.Fatalf("turning off twice: %v", err)
	}
}

func TestLoginAgentEscapesNames(t *testing.T) {
	exe := "/Users/e/Apps & Tools/Helix <Tools>.app/Contents/MacOS/Helix Tools"
	data := string(agentPlist(exe))
	if !strings.Contains(data, "Apps &amp; Tools/Helix &lt;Tools&gt;.app") {
		t.Fatalf("not escaped:\n%s", data)
	}
	home := t.TempDir()
	setLoginAgent(home, exe, true)
	if !agentIsOurs(home, exe) {
		t.Fatal("an escaped path is not recognised")
	}
}

type fakeLS struct{ h handlers }

func (f *fakeLS) current() handlers { return f.h }
func (f *fakeLS) set(h handlers) error {
	if h.Magnet != "" {
		f.h.Magnet = h.Magnet
	}
	if h.Torrent != "" {
		f.h.Torrent = h.Torrent
	}
	return nil
}

func TestTorrentAppsAreGivenBack(t *testing.T) {
	dir := t.TempDir()
	ls := &fakeLS{handlers{Magnet: "org.qbittorrent.qBittorrent", Torrent: "org.m0k.transmission"}}
	if opensTorrents(ls) {
		t.Fatal("on before it was turned on")
	}
	if err := setOpensTorrents(ls, dir, true); err != nil {
		t.Fatal(err)
	}
	if !opensTorrents(ls) || ls.h.Torrent != BundleID {
		t.Fatalf("not taken over: %+v", ls.h)
	}
	// turning it on again must not forget the apps from before
	if err := setOpensTorrents(ls, dir, true); err != nil {
		t.Fatal(err)
	}
	if err := setOpensTorrents(ls, dir, false); err != nil {
		t.Fatal(err)
	}
	if ls.h.Magnet != "org.qbittorrent.qBittorrent" || ls.h.Torrent != "org.m0k.transmission" {
		t.Fatalf("not given back: %+v", ls.h)
	}
}

func TestNoAppBeforeSaysSo(t *testing.T) {
	dir := t.TempDir()
	ls := &fakeLS{}
	setOpensTorrents(ls, dir, true)
	if err := setOpensTorrents(ls, dir, false); err != errNoPrevious {
		t.Fatalf("err = %v", err)
	}
	if !opensTorrents(ls) {
		t.Fatal("magnet links lost their app")
	}
	// off when it was never on: nothing to do
	if err := setOpensTorrents(&fakeLS{handlers{Magnet: "org.qbittorrent.qBittorrent"}}, dir, false); err != nil {
		t.Fatal(err)
	}
}
