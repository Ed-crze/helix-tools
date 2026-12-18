package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// exe adds ".exe" on Windows, like the real tool names.
func exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// release is a fake GitHub release: three downloads plus their checksum files,
// in the same three layouts the real ones use.
func release(t *testing.T, tamper bool) (*httptest.Server, map[Tool]Spec) {
	t.Helper()
	ytdlp := makeZip(t, map[string]string{exe("yt-dlp"): "pretend yt-dlp program", "_internal/python314.dll": "x", "_internal/yt_dlp_ejs/a.js": "y"})
	ffzip := makeZip(t, map[string]string{
		"ffmpeg-build/bin/" + exe("ffmpeg"):  "pretend ffmpeg",
		"ffmpeg-build/bin/" + exe("ffprobe"): "pretend ffprobe",
		"ffmpeg-build/README.txt":            "not wanted",
	})
	denozip := makeZip(t, map[string]string{exe("deno"): "pretend deno"})
	ariazip := makeZip(t, map[string]string{"aria2-1.37.0-win-64bit-build1/" + exe("aria2c"): "pretend aria2", "aria2-1.37.0-win-64bit-build1/NEWS": "x"})

	files := map[string][]byte{"/yt-dlp_win.zip": ytdlp, "/ff.zip": ffzip, "/deno.zip": denozip, "/aria2.zip": ariazip}
	okSum := sum(ytdlp)
	if tamper {
		okSum = strings.Repeat("0", 64)
	}
	files["/SHA2-256SUMS"] = []byte(fmt.Sprintf("%s  yt-dlp_win.zip\n%s  other-file\n", okSum, strings.Repeat("a", 64)))
	files["/checksums.sha256"] = []byte(fmt.Sprintf("%s  ff-shared.zip\n%s  ff.zip\n", strings.Repeat("b", 64), sum(ffzip)))
	files["/deno.zip.sha256sum"] = []byte(fmt.Sprintf("\r\nAlgorithm : SHA256\r\nHash      : %s\r\n", strings.ToUpper(sum(denozip))))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body, ok := files[r.URL.Path]; ok {
			http.ServeContent(w, r, r.URL.Path, mtime, bytes.NewReader(body))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, map[Tool]Spec{
		YtDlp:  {URL: srv.URL + "/yt-dlp_win.zip", FileName: "yt-dlp_win.zip", ChecksumURL: srv.URL + "/SHA2-256SUMS", Folder: "ytdlp"},
		FFmpeg: {URL: srv.URL + "/ff.zip", FileName: "ff.zip", ChecksumURL: srv.URL + "/checksums.sha256", Extract: []string{exe("ffmpeg"), exe("ffprobe")}},
		Deno:   {URL: srv.URL + "/deno.zip", FileName: "deno.zip", ChecksumURL: srv.URL + "/deno.zip.sha256sum", Extract: []string{exe("deno")}},
		// aria2 publishes no checksum file: the hash is pinned in the spec.
		Aria2: {URL: srv.URL + "/aria2.zip", FileName: "aria2.zip", SHA256: func() string {
			if tamper {
				return strings.Repeat("1", 64)
			}
			return sum(ariazip)
		}(), Extract: []string{exe("aria2c")}},
	}
}

func newManager(t *testing.T, specs map[Tool]Spec) *Manager {
	t.Helper()
	m, err := New(filepath.Join(t.TempDir(), "bin"))
	if err != nil {
		t.Fatal(err)
	}
	m.specs = specs
	t.Setenv("PATH", t.TempDir()) // hide any tools installed on the machine running the tests
	return m
}

func TestInstallVerifiesAndUnpacks(t *testing.T) {
	_, specs := release(t, false)
	m := newManager(t, specs)

	stages := map[string]bool{}
	err := m.Install(context.Background(), All, func(p Progress) { stages[p.Stage] = true })
	if err != nil {
		t.Fatal(err)
	}
	// yt-dlp comes as a folder: the program with its files next to it.
	if p, src := m.Path(YtDlp); src != "app" || p != filepath.Join(m.Dir(), "ytdlp", exe("yt-dlp")) {
		t.Fatalf("yt-dlp at %q (%s)", p, src)
	}
	if _, err := os.Stat(filepath.Join(m.Dir(), "ytdlp", "_internal", "yt_dlp_ejs", "a.js")); err != nil {
		t.Fatal("yt-dlp's own files were not unpacked")
	}
	if m.OldYtDlp() {
		t.Fatal("the new build counts as old")
	}
	// Installing again (an update) replaces the folder cleanly.
	if err := m.Install(context.Background(), []Tool{YtDlp}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(m.Dir(), "ytdlp.old")); err == nil {
		t.Fatal("the old copy was left behind")
	}
	for _, name := range []string{"ffmpeg", "ffprobe", "deno", "aria2c"} {
		st, err := os.Stat(filepath.Join(m.Dir(), exe(name)))
		if err != nil {
			t.Fatalf("%s should be installed: %v", name, err)
		}
		if runtime.GOOS != "windows" && st.Mode()&0o100 == 0 { // Windows has no executable bit
			t.Fatalf("%s should be executable", name)
		}
	}
	if _, err := os.Stat(filepath.Join(m.Dir(), "README.txt")); err == nil {
		t.Fatal("only the wanted files may be unpacked from the archive")
	}
	for _, s := range []string{"checking", "downloading", "verifying", "installing", "done"} {
		if !stages[s] {
			t.Errorf("stage %q was never reported", s)
		}
	}
	if _, err := os.Stat(filepath.Join(m.Dir(), ".download")); err == nil {
		t.Fatal("the temporary download folder should be cleaned up")
	}
	if len(m.Missing()) != 0 {
		t.Fatalf("nothing should be missing now, got %v", m.Missing())
	}
}

func TestWrongChecksumInstallsNothing(t *testing.T) {
	_, specs := release(t, true)
	m := newManager(t, specs)

	err := m.Install(context.Background(), []Tool{YtDlp}, nil)
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("expected a checksum error, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(m.Dir(), "ytdlp")); statErr == nil {
		t.Fatal("a download that fails verification must never be installed")
	}
	// The same for a pinned checksum (aria2).
	err = m.Install(context.Background(), []Tool{Aria2}, nil)
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("expected a checksum error for aria2, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(m.Dir(), exe("aria2c"))); statErr == nil {
		t.Fatal("aria2 was installed although its checksum did not match")
	}
}

func TestUnsupportedPlatformSaysSo(t *testing.T) {
	m := newManager(t, nil)
	if err := m.Install(context.Background(), []Tool{YtDlp}, nil); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("got %v", err)
	}
}

func TestArchiveCannotWriteOutsideTheToolsFolder(t *testing.T) {
	dir := t.TempDir()
	toolsDir := filepath.Join(dir, "bin")
	os.MkdirAll(toolsDir, 0o755)
	zp := filepath.Join(dir, "evil.zip")
	os.WriteFile(zp, makeZip(t, map[string]string{"../../ffmpeg": "evil"}), 0o644)

	if err := extractZip(zp, toolsDir, []string{"ffmpeg"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(toolsDir, "ffmpeg")); err != nil {
		t.Fatal("the file should land INSIDE the tools folder")
	}
	if _, err := os.Stat(filepath.Join(dir, "ffmpeg")); err == nil {
		t.Fatal("path traversal: a file escaped the tools folder")
	}
}

func TestMissingFileInArchiveIsAnError(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "a.zip")
	os.WriteFile(zp, makeZip(t, map[string]string{"x/other": "1"}), 0o644)
	if err := extractZip(zp, dir, []string{"ffmpeg"}); err == nil {
		t.Fatal("expected an error when a wanted file is not in the archive")
	}
}

func TestParseChecksum(t *testing.T) {
	h1, h2 := strings.Repeat("1", 64), strings.Repeat("2", 64)
	cases := []struct{ name, text, file, want string }{
		{"plain list", h1 + "  a.exe\n" + h2 + "  b.exe\n", "b.exe", h2},
		{"star prefix and path", h1 + " *dir/a.exe\n", "a.exe", h1},
		{"powershell block", "\r\nAlgorithm : SHA256\r\nHash      : " + strings.ToUpper(h1) + "\r\n", "whatever.zip", strings.ToUpper(h1)},
		{"similar names", h1 + "  a-shared.zip\n" + h2 + "  a.zip\n", "a.zip", h2},
	}
	for _, c := range cases {
		got, err := parseChecksum(c.text, c.file)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	if _, err := parseChecksum(h1+"  a\n"+h2+"  b\n", "c"); err == nil {
		t.Error("a name that is not listed must be an error when several hashes exist")
	}
}

func fakeProgram(t *testing.T, dir, name, output string) {
	t.Helper()
	os.MkdirAll(dir, 0o755)
	script := "#!/bin/sh\necho '" + output + "'\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestPathPrefersAppFolderThenSystem(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses small shell scripts as stand-in programs")
	}
	m := newManager(t, nil)
	sys := t.TempDir()
	t.Setenv("PATH", sys)

	if p, _ := m.Path(YtDlp); p != "" {
		t.Fatal("nothing installed yet")
	}
	fakeProgram(t, sys, "yt-dlp", "2020.01.01")
	if p, src := m.Path(YtDlp); src != "system" || p != filepath.Join(sys, "yt-dlp") {
		t.Fatalf("should fall back to PATH, got %q (%s)", p, src)
	}
	fakeProgram(t, m.Dir(), "yt-dlp", "2026.12.06")
	if _, src := m.Path(YtDlp); src != "app" {
		t.Fatalf("the app folder must win over PATH, got %s", src)
	}
}

func TestStatusReadsVersions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses small shell scripts as stand-in programs")
	}
	m := newManager(t, nil)
	fakeProgram(t, m.Dir(), "yt-dlp", "2026.12.06")
	fakeProgram(t, m.Dir(), "ffmpeg", "ffmpeg version 7.1.1-essentials Copyright (c) 2000-2025")
	fakeProgram(t, m.Dir(), "deno", "deno 2.5.0 (stable, release, x86_64)")

	got := map[Tool]Status{}
	for _, s := range m.Status(context.Background()) {
		got[s.Tool] = s
	}
	if got[YtDlp].Version != "2026.12.06" || got[FFmpeg].Version != "7.1.1-essentials" || got[Deno].Version != "2.5.0" {
		t.Fatalf("unexpected versions: %+v", got)
	}
	if !got[YtDlp].Required || !got[FFmpeg].Required || got[Deno].Required {
		t.Fatal("yt-dlp and ffmpeg are required, deno is only recommended")
	}
}

var mtime = time.Unix(0, 0)

func TestIsNewer(t *testing.T) {
	cases := []struct {
		latest, installed string
		want              bool
	}{
		{"2026.12.20", "2026.12.06", true},
		{"2026.12.06", "2026.12.06", false},
		{"2026.12.06", "2026.12.20", false},
		{"2027.01.02", "2026.12.31", true},
		{"2026.12.06.1", "2026.12.06", true}, // a second release on the same day
		{"2026.12.06", "2026.12.06.1", false},
		{"2026.3.1", "2026.12.1", false}, // numeric, not text, comparison
		{"v2.5.1", "2.5.0", true},
	}
	for _, c := range cases {
		if got := isNewer(c.latest, c.installed); got != c.want {
			t.Errorf("isNewer(%q, %q) = %v, want %v", c.latest, c.installed, got, c.want)
		}
	}
}

func TestCheckYtDlpReportsOutdatedOnlyForTheAppsOwnCopy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses small shell scripts as stand-in programs")
	}
	newest := "2026.12.20"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead {
			t.Errorf("the update check must only use HEAD, never download: %s", r.Method)
		}
		w.Header().Set("Location", "https://github.com/yt-dlp/yt-dlp/releases/tag/"+newest)
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()

	m := newManager(t, nil)
	m.latestURL = srv.URL

	// Not installed at all: nothing to remind about.
	if u, err := m.CheckYtDlp(context.Background()); err != nil || u.Managed || u.Outdated {
		t.Fatalf("no yt-dlp should mean no reminder: %+v %v", u, err)
	}
	// Installed by the user on their PATH: theirs to manage.
	sys := t.TempDir()
	t.Setenv("PATH", sys)
	fakeProgram(t, sys, "yt-dlp", "2020.01.01")
	if u, _ := m.CheckYtDlp(context.Background()); u.Managed || u.Outdated {
		t.Fatalf("a system copy must never be nagged about: %+v", u)
	}
	// Installed by Helix Tools and old: remind.
	fakeProgram(t, m.Dir(), "yt-dlp", "2026.12.06")
	u, err := m.CheckYtDlp(context.Background())
	if err != nil || !u.Managed || !u.Outdated || u.Installed != "2026.12.06" || u.Latest != newest {
		t.Fatalf("expected an outdated reminder, got %+v, %v", u, err)
	}
	// Up to date: stay quiet.
	newest = "2026.12.06"
	if u, _ := m.CheckYtDlp(context.Background()); u.Outdated {
		t.Fatalf("already current: %+v", u)
	}
}

func TestCheckYtDlpSurvivesBeingOffline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses small shell scripts as stand-in programs")
	}
	m := newManager(t, nil)
	m.latestURL = "http://127.0.0.1:1/latest" // nothing listens here
	fakeProgram(t, m.Dir(), "yt-dlp", "2026.12.06")
	u, err := m.CheckYtDlp(context.Background())
	if err == nil || u.Outdated {
		t.Fatalf("offline must be an error and never a false 'update available': %+v %v", u, err)
	}
}

func TestOldSingleFileYtDlpIsReplaced(t *testing.T) {
	_, specs := release(t, false)
	m := newManager(t, specs)
	fakeProgram(t, m.Dir(), "yt-dlp", "2026.12.06") // the old single-file kind
	if !m.OldYtDlp() {
		t.Fatal("the single-file yt-dlp should count as old")
	}
	if err := m.Install(context.Background(), []Tool{YtDlp}, nil); err != nil {
		t.Fatal(err)
	}
	if m.OldYtDlp() {
		t.Fatal("still old after installing")
	}
	if _, err := os.Stat(filepath.Join(m.Dir(), exe("yt-dlp"))); err == nil {
		t.Fatal("the old single file was left behind")
	}
}
