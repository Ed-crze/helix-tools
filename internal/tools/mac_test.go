package tools

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMacDownloadsMatchTheMacsChip(t *testing.T) {
	for chip, deno := range map[string]string{"arm64": "deno-aarch64-apple-darwin.zip", "amd64": "deno-x86_64-apple-darwin.zip"} {
		s := specsFor("darwin", chip)
		if !strings.HasSuffix(s[Deno].URL, "/"+deno) || s[Deno].ChecksumURL != s[Deno].URL+".sha256sum" {
			t.Errorf("%s: Deno %q", chip, s[Deno].URL)
		}
		if !strings.Contains(s[FFmpeg].URL, "/macos/"+chip+"/release/ffmpeg.zip") || !strings.Contains(s[FFmpeg].Also[0].URL, "/macos/"+chip+"/release/ffprobe.zip") {
			t.Errorf("%s: FFmpeg %q", chip, s[FFmpeg].URL)
		}
		if s[YtDlp].FileName != "yt-dlp_macos.zip" || s[YtDlp].Exe != "yt-dlp_macos" {
			t.Errorf("%s: yt-dlp %+v", chip, s[YtDlp])
		}
		if s[Aria2].Manual != "brew install aria2" || s[Aria2].URL != "" {
			t.Errorf("%s: aria2 %+v", chip, s[Aria2])
		}
	}
	if specsFor("darwin", "386") != nil || specsFor("linux", "amd64") != nil || specsFor("windows", "arm64") != nil {
		t.Error("downloads offered for a system they are not built for")
	}
	if specsFor("windows", "amd64")[YtDlp].FileName != "yt-dlp_win.zip" {
		t.Error("Windows downloads changed")
	}
}

// macRelease behaves like the real Mac sources: GitHub releases for yt-dlp
// and Deno, and Martin Riedl's server for FFmpeg, whose "latest" links
// redirect (and answer 404 to HEAD) and keep a .sha256 next to each file.
func macRelease(t *testing.T, build *atomic.Int32) map[Tool]Spec {
	t.Helper()
	ytdlp := makeZip(t, map[string]string{"yt-dlp_macos": "pretend yt-dlp", "_internal/Python": "x", "_internal/yt_dlp_ejs/a.js": "y"})
	denozip := makeZip(t, map[string]string{"deno": "pretend deno"})
	ffm := map[int32][]byte{1: makeZip(t, map[string]string{"ffmpeg": "ffmpeg 9.1"}), 2: makeZip(t, map[string]string{"ffmpeg": "ffmpeg 9.2"})}
	ffp := map[int32][]byte{1: makeZip(t, map[string]string{"ffprobe": "ffprobe 9.1"}), 2: makeZip(t, map[string]string{"ffprobe": "ffprobe 9.2"})}

	files := map[string][]byte{
		"/gh/yt-dlp_macos.zip":                        ytdlp,
		"/gh/SHA2-256SUMS":                            []byte(fmt.Sprintf("%s  yt-dlp_macos\n%s  yt-dlp_macos.zip\n", strings.Repeat("c", 64), sum(ytdlp))),
		"/gh/deno-aarch64-apple-darwin.zip":           denozip,
		"/gh/deno-aarch64-apple-darwin.zip.sha256sum": []byte(sum(denozip) + "  deno-aarch64-apple-darwin.zip\n"),
	}
	for b := int32(1); b <= 2; b++ {
		dir := fmt.Sprintf("/download/macos/arm64/17952%d_9.%d/", b, b)
		files[dir+"ffmpeg.zip"], files[dir+"ffmpeg.zip.sha256"] = ffm[b], []byte(sum(ffm[b])+"\n")
		files[dir+"ffprobe.zip"], files[dir+"ffprobe.zip.sha256"] = ffp[b], []byte(sum(ffp[b])+"\n")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/redirect/latest/macos/arm64/release/") {
			if r.Method == http.MethodHead {
				http.NotFound(w, r)
				return
			}
			b := build.Load()
			name := strings.TrimPrefix(r.URL.Path, "/redirect/latest/macos/arm64/release/")
			http.Redirect(w, r, fmt.Sprintf("/download/macos/arm64/17952%d_9.%d/%s", b, b, name), http.StatusTemporaryRedirect)
			// a new build appears right after the redirect: the checksum must still match the file
			build.Store(2)
			return
		}
		if body, ok := files[r.URL.Path]; ok {
			http.ServeContent(w, r, r.URL.Path, mtime, bytes.NewReader(body))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	specs := macSpecs("arm64")
	move := func(u string) string {
		u = strings.Replace(u, "https://ffmpeg.martin-riedl.de", srv.URL, 1)
		u = strings.Replace(u, ytdlpReleases, srv.URL+"/gh/", 1)
		return strings.Replace(u, denoReleases, srv.URL+"/gh/", 1)
	}
	for tool, s := range specs {
		s.URL, s.ChecksumURL = move(s.URL), move(s.ChecksumURL)
		for i := range s.Also {
			s.Also[i].URL = move(s.Also[i].URL)
		}
		specs[tool] = s
	}
	return specs
}

func TestMacInstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Mac downloads hold Mac program names (no .exe)")
	}
	var build atomic.Int32
	build.Store(1)
	m := newManager(t, macRelease(t, &build))
	extraDirs = nil
	t.Cleanup(func() { extraDirs = nil })

	err := m.Install(context.Background(), []Tool{YtDlp, FFmpeg, Deno}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p, src := m.Path(YtDlp); src != "app" || p != filepath.Join(m.Dir(), "ytdlp", "yt-dlp_macos") {
		t.Fatalf("yt-dlp at %q (%s)", p, src)
	}
	for name, want := range map[string]string{"ffmpeg": "ffmpeg 9.1", "ffprobe": "ffprobe 9.", "deno": "pretend deno"} {
		got, err := os.ReadFile(filepath.Join(m.Dir(), name))
		if err != nil || !strings.HasPrefix(string(got), want) {
			t.Errorf("%s: %q %v", name, got, err)
		}
		if st, _ := os.Stat(filepath.Join(m.Dir(), name)); st == nil || st.Mode()&0o111 == 0 {
			t.Errorf("%s cannot be run", name)
		}
	}
	if len(m.Missing()) != 0 {
		t.Fatalf("still missing: %v", m.Missing())
	}
}

func TestMacAria2ComesFromHomebrew(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Mac downloads hold Mac program names (no .exe)")
	}
	var build atomic.Int32
	build.Store(1)
	m := newManager(t, macRelease(t, &build))
	brew := t.TempDir()
	extraDirs = []string{brew}
	t.Cleanup(func() { extraDirs = nil })

	if m.CanInstall(Aria2) {
		t.Fatal("aria2 offered as a download")
	}
	err := m.Install(context.Background(), []Tool{Aria2}, nil)
	if err == nil || !strings.Contains(err.Error(), "brew install aria2") {
		t.Fatalf("err = %v", err)
	}
	st := m.Status(context.Background())
	for _, s := range st {
		if s.Tool == Aria2 && (s.Installed || s.Auto || s.Manual != "brew install aria2") {
			t.Fatalf("status %+v", s)
		}
	}

	// after "brew install aria2" it is found in Homebrew's folder, even with
	// the short PATH apps get when opened from the Finder
	os.WriteFile(filepath.Join(brew, "aria2c"), []byte("#!/bin/sh\n"), 0o755)
	if p, src := m.Path(Aria2); src != "system" || p != filepath.Join(brew, "aria2c") {
		t.Fatalf("aria2 at %q (%s)", p, src)
	}
	// a file that cannot be run does not count
	os.WriteFile(filepath.Join(brew, "deno"), []byte("x"), 0o644)
	if p, _ := m.Path(Deno); p != "" {
		t.Fatalf("a non-program counted: %q", p)
	}
}
