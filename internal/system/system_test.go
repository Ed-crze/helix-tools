package system

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLaunchLinks(t *testing.T) {
	dir := t.TempDir()
	tf := filepath.Join(dir, "Ubuntu ISO.torrent")
	_ = os.WriteFile(tf, []byte("d4:infod4:name1:xee"), 0o644)
	got := LaunchLinks([]string{
		BackgroundFlag,
		"magnet:?xt=urn:btih:c12fe1c06bba254a9dc9f519b335aa7c1367a88a&dn=x",
		`"` + tf + `"`,
		filepath.Join(dir, "missing.torrent"),
		"https://example.com/a.zip",
		"notes.txt",
		"",
	})
	want := []string{"magnet:?xt=urn:btih:c12fe1c06bba254a9dc9f519b335aa7c1367a88a&dn=x", tf, "https://example.com/a.zip"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if !HasFlag([]string{"x", "--BACKGROUND"}, BackgroundFlag) || HasFlag(nil, BackgroundFlag) {
		t.Fatal("HasFlag")
	}
	if q := quoted(`C:\Program Files\Helix Tools\helix-tools.exe`, "%1"); q != `"C:\Program Files\Helix Tools\helix-tools.exe" "%1"` {
		t.Fatalf("quoted = %s", q)
	}
}

func TestLaunchLinksFromAnotherFolder(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "film.torrent"), []byte("d4:infod4:name1:xee"), 0o644)
	got := LaunchLinksFrom(dir, []string{"film.torrent", "magnet:?xt=urn:btih:aa"})
	if len(got) != 2 || got[0] != filepath.Join(dir, "film.torrent") {
		t.Fatalf("LaunchLinksFrom = %v", got)
	}
	if got := LaunchLinksFrom(t.TempDir(), []string{"film.torrent"}); len(got) != 0 {
		t.Fatalf("a file that is not in the given folder was accepted: %v", got)
	}
}
