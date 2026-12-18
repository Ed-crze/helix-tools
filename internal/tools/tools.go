// Package tools finds and installs the helper programs Helix Tools uses:
// yt-dlp (talks to video sites), FFmpeg (merges and converts), Deno (lets
// yt-dlp solve YouTube's JavaScript checks) and aria2 (torrents and magnet
// links).
//
// Programs live in the app's own folder (%AppData%\HelixTools\bin on Windows,
// ~/Library/Application Support/HelixTools/bin on macOS) so Helix Tools never
// touches system folders. Anything already on the user's PATH (and, on macOS,
// in Homebrew's folders) is used as a fallback.
package tools

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"changeme/internal/engine"
	"changeme/internal/proc"
)

type Tool string

const (
	YtDlp  Tool = "yt-dlp"
	FFmpeg Tool = "ffmpeg"
	Deno   Tool = "deno"
	Aria2  Tool = "aria2c"
)

// All lists the tools in the order they are shown and installed.
var All = []Tool{YtDlp, FFmpeg, Deno, Aria2}

func (t Tool) Label() string {
	switch t {
	case YtDlp:
		return "yt-dlp"
	case FFmpeg:
		return "FFmpeg"
	case Deno:
		return "Deno"
	case Aria2:
		return "aria2"
	}
	return string(t)
}

// Purpose is a one-line plain-language explanation for the settings screen.
func (t Tool) Purpose() string {
	switch t {
	case YtDlp:
		return "Finds the video and audio on YouTube and thousands of other sites"
	case FFmpeg:
		return "Joins video with audio and converts to MP3, M4A and more"
	case Deno:
		return "Lets yt-dlp pass YouTube's browser checks"
	case Aria2:
		return "Downloads torrents and magnet links"
	}
	return ""
}

func exeName(t Tool) string {
	if runtime.GOOS == "windows" {
		return string(t) + ".exe"
	}
	return string(t)
}

// Spec says where to download a tool and how to check and unpack it.
type Spec struct {
	URL         string
	FileName    string // name of the downloaded asset (also its name inside the checksum file)
	ChecksumURL string // file holding the SHA-256 of the download
	SHA256      string // the SHA-256 itself, for releases that publish no checksum file
	// Resolve: URL is a "latest" link that redirects to the real file, and
	// ChecksumNext is appended to the real file's address to find its
	// checksum (".sha256"). The redirect is followed once, so the file and its
	// checksum always belong to the same build.
	Resolve      bool
	ChecksumNext string
	// Folder unpacks the whole zip into its own folder (a program that needs
	// its files next to it); the program is <Folder>/<Exe>.
	Folder  string
	Exe     string   // the program's name inside Folder, when not the tool's own name
	Extract []string // for .zip downloads: file names to pull out of the archive
	Dest    string   // for single-file downloads: the file name to save as
	Also    []Spec   // more downloads installed with this one (ffprobe with FFmpeg on macOS)
	// Manual is how to install a tool that has no download Helix Tools can
	// install (aria2 on macOS: "brew install aria2").
	Manual string
}

var ErrUnsupported = errors.New("automatic install is only available on 64-bit Windows and on macOS; install the tool yourself and make sure it is on your PATH")

func defaultSpecs() map[Tool]Spec { return specsFor(runtime.GOOS, runtime.GOARCH) }

func specsFor(goos, goarch string) map[Tool]Spec {
	switch {
	case goos == "windows" && goarch == "amd64":
		return windowsSpecs()
	case goos == "darwin" && (goarch == "arm64" || goarch == "amd64"):
		return macSpecs(goarch)
	}
	return nil
}

const (
	ytdlpReleases = "https://github.com/yt-dlp/yt-dlp/releases/latest/download/"
	denoReleases  = "https://github.com/denoland/deno/releases/latest/download/"
)

// macSpecs: yt-dlp's unpacked universal build (starts fast), FFmpeg and
// ffprobe from Martin Riedl's build server (signed, for Apple Silicon or
// Intel), Deno for this Mac's chip. aria2 has no ready-made Mac build, so
// Homebrew's is used.
func macSpecs(goarch string) map[Tool]Spec {
	const riedl = "https://ffmpeg.martin-riedl.de/redirect/latest/macos/"
	denoChip := map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[goarch]
	denoZip := "deno-" + denoChip + "-apple-darwin.zip"
	return map[Tool]Spec{
		YtDlp: {
			URL: ytdlpReleases + "yt-dlp_macos.zip", FileName: "yt-dlp_macos.zip",
			ChecksumURL: ytdlpReleases + "SHA2-256SUMS", Folder: "ytdlp", Exe: "yt-dlp_macos",
		},
		FFmpeg: {
			URL: riedl + goarch + "/release/ffmpeg.zip", FileName: "ffmpeg.zip",
			Resolve: true, ChecksumNext: ".sha256", Extract: []string{"ffmpeg"},
			Also: []Spec{{
				URL: riedl + goarch + "/release/ffprobe.zip", FileName: "ffprobe.zip",
				Resolve: true, ChecksumNext: ".sha256", Extract: []string{"ffprobe"},
			}},
		},
		Deno: {
			URL: denoReleases + denoZip, FileName: denoZip,
			ChecksumURL: denoReleases + denoZip + ".sha256sum", Extract: []string{"deno"},
		},
		Aria2: {Manual: "brew install aria2"},
	}
}

func windowsSpecs() map[Tool]Spec {
	const ytdlp = ytdlpReleases
	const deno = denoReleases
	const ffm = "https://github.com/yt-dlp/FFmpeg-Builds/releases/latest/download/" // the FFmpeg builds yt-dlp recommends
	return map[Tool]Spec{
		// The unpacked build starts in well under a second. The single-file
		// yt-dlp.exe unpacks itself to a temporary folder on every run (and
		// antivirus checks it each time), which added seconds to every check.
		YtDlp: {
			URL: ytdlp + "yt-dlp_win.zip", FileName: "yt-dlp_win.zip",
			ChecksumURL: ytdlp + "SHA2-256SUMS", Folder: "ytdlp",
		},
		FFmpeg: {
			URL: ffm + "ffmpeg-master-latest-win64-gpl.zip", FileName: "ffmpeg-master-latest-win64-gpl.zip",
			ChecksumURL: ffm + "checksums.sha256", Extract: []string{"ffmpeg.exe", "ffprobe.exe"},
		},
		Deno: {
			URL: deno + "deno-x86_64-pc-windows-msvc.zip", FileName: "deno-x86_64-pc-windows-msvc.zip",
			ChecksumURL: deno + "deno-x86_64-pc-windows-msvc.zip.sha256sum", Extract: []string{"deno.exe"},
		},
		// aria2 publishes no checksum file; this is the SHA-256 of the official
		// 1.37.0 Windows build, so only that exact file is ever installed.
		Aria2: {
			URL:      "https://github.com/aria2/aria2/releases/download/release-1.37.0/aria2-1.37.0-win-64bit-build1.zip",
			FileName: "aria2-1.37.0-win-64bit-build1.zip",
			SHA256:   "67d015301eef0b612191212d564c5bb0a14b5b9c4796b76454276a4d28d9b288",
			Extract:  []string{"aria2c.exe"},
		},
	}
}

// Status describes one tool for the settings screen.
type Status struct {
	Tool      Tool   `json:"tool"`
	Label     string `json:"label"`
	Purpose   string `json:"purpose"`
	Installed bool   `json:"installed"`
	Version   string `json:"version"`
	Source    string `json:"source"` // "app" (installed by Helix Tools) or "system" (found on PATH)
	Path      string `json:"path"`
	Required  bool   `json:"required"` // video downloads cannot work without it
	Auto      bool   `json:"auto"`     // Helix Tools can download and install it
	Manual    string `json:"manual"`   // otherwise, the command that installs it ("brew install aria2")
}

// Progress is reported while installing.
type Progress struct {
	Tool       Tool
	Stage      string // checking | downloading | verifying | installing | done
	Downloaded int64
	Total      int64
}

type Manager struct {
	dir       string
	client    *http.Client
	specs     map[Tool]Spec
	latestURL string // where "the newest yt-dlp release" redirects to
}

// New returns a manager that keeps programs in dir (default: the app's bin
// folder inside the user's config directory).
func New(dir string) (*Manager, error) {
	if dir == "" {
		cfg, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(cfg, "HelixTools", "bin")
	}
	return &Manager{
		dir: dir, client: engine.NewClient(8), specs: defaultSpecs(),
		latestURL: "https://github.com/yt-dlp/yt-dlp/releases/latest",
	}, nil
}

func (m *Manager) Dir() string { return m.dir }

// Path finds a tool: the app's own folder first, then the system PATH.
func (m *Manager) Path(t Tool) (path string, source string) {
	if f := m.specs[t].Folder; f != "" {
		exe := exeName(t)
		if m.specs[t].Exe != "" {
			exe = m.specs[t].Exe
		}
		inFolder := filepath.Join(m.dir, f, exe)
		if st, err := os.Stat(inFolder); err == nil && !st.IsDir() {
			return inFolder, "app"
		}
	}
	own := filepath.Join(m.dir, exeName(t))
	if st, err := os.Stat(own); err == nil && !st.IsDir() {
		return own, "app"
	}
	if p := lookPath(string(t)); p != "" {
		return p, "system"
	}
	return "", ""
}

// extraDirs are searched after PATH. Apps opened from the Finder or the Dock
// get a short PATH without Homebrew's folders, where tools such as aria2 are.
var extraDirs = func() []string {
	if runtime.GOOS == "darwin" {
		return []string{"/opt/homebrew/bin", "/usr/local/bin", "/opt/local/bin"}
	}
	return nil
}()

func lookPath(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, d := range extraDirs {
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// CanInstall reports whether Helix Tools can download and install t itself.
func (m *Manager) CanInstall(t Tool) bool {
	s, ok := m.specs[t]
	return ok && s.Manual == "" && s.URL != ""
}

// OldYtDlp reports an older single-file yt-dlp.exe from before Helix Tools
// switched to the faster unpacked build; the app replaces it quietly.
func (m *Manager) OldYtDlp() bool {
	p, src := m.Path(YtDlp)
	return src == "app" && p == filepath.Join(m.dir, exeName(YtDlp)) && m.specs[YtDlp].Folder != ""
}

// Missing returns the tools the video downloader cannot work without.
func (m *Manager) Missing() []Tool {
	var out []Tool
	for _, t := range []Tool{YtDlp, FFmpeg} {
		if p, _ := m.Path(t); p == "" {
			out = append(out, t)
		}
	}
	return out
}

// Status reports every tool, including its version (asked from the program
// itself, with a short timeout).
func (m *Manager) Status(ctx context.Context) []Status {
	out := make([]Status, 0, len(All))
	for _, t := range All {
		p, src := m.Path(t)
		s := Status{
			Tool: t, Label: t.Label(), Purpose: t.Purpose(), Installed: p != "", Source: src, Path: p,
			Required: t == YtDlp || t == FFmpeg, Auto: m.CanInstall(t), Manual: m.specs[t].Manual,
		}
		if p != "" {
			s.Version = version(ctx, t, p)
		}
		out = append(out, s)
	}
	return out
}

func version(ctx context.Context, t Tool, exe string) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	arg := "--version"
	if t == FFmpeg {
		arg = "-version"
	}
	cmd := exec.CommandContext(ctx, exe, arg)
	proc.Prepare(cmd)
	raw, err := cmd.Output()
	if err != nil {
		return "unknown"
	}
	line := strings.TrimSpace(strings.SplitN(string(raw), "\n", 2)[0])
	f := strings.Fields(line)
	switch {
	case t == FFmpeg && len(f) >= 3:
		return f[2]
	case t == Deno && len(f) >= 2:
		return f[1]
	case len(f) >= 1:
		return f[0]
	}
	return "unknown"
}

// ---------------------------------------------------------------- install

// Install downloads, verifies and unpacks the given tools. Nothing is put in
// place unless the SHA-256 checksum matches, so a corrupted or tampered
// download can never end up being run.
func (m *Manager) Install(ctx context.Context, which []Tool, report func(Progress)) error {
	if report == nil {
		report = func(Progress) {}
	}
	if len(m.specs) == 0 {
		return ErrUnsupported
	}
	for _, t := range which {
		if err := m.installOne(ctx, t, report); err != nil {
			return fmt.Errorf("%s: %w", t.Label(), err)
		}
	}
	return nil
}

func (m *Manager) installOne(ctx context.Context, t Tool, report func(Progress)) error {
	spec, ok := m.specs[t]
	if !ok || !m.CanInstall(t) {
		if spec.Manual != "" {
			return fmt.Errorf("install it yourself with: %s", spec.Manual)
		}
		return ErrUnsupported
	}
	work := filepath.Join(m.dir, ".download")
	if err := os.MkdirAll(work, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(work)

	for _, part := range append([]Spec{spec}, spec.Also...) {
		if err := m.installPart(ctx, t, part, work, report); err != nil {
			return err
		}
	}
	report(Progress{Tool: t, Stage: "done"})
	return nil
}

func (m *Manager) installPart(ctx context.Context, t Tool, spec Spec, work string, report func(Progress)) error {
	report(Progress{Tool: t, Stage: "checking"})
	if spec.Resolve {
		real, err := m.resolve(ctx, spec.URL)
		if err != nil {
			return err
		}
		spec.URL = real
		if spec.ChecksumNext != "" {
			spec.ChecksumURL = real + spec.ChecksumNext
		}
	}
	want, err := m.expectedChecksum(ctx, spec)
	if err != nil {
		return err
	}

	opts := engine.Options{Client: m.client, Connections: 4}
	info, err := engine.Probe(ctx, spec.URL, opts)
	if err != nil {
		return err
	}
	file := filepath.Join(work, spec.FileName)
	opts.OnProgress = func(p engine.Progress) {
		report(Progress{Tool: t, Stage: "downloading", Downloaded: p.Downloaded, Total: p.Total})
	}
	if err := engine.Download(ctx, info, file, opts); err != nil {
		return err
	}

	report(Progress{Tool: t, Stage: "verifying"})
	got, err := sha256File(file)
	if err != nil {
		return err
	}
	if !strings.EqualFold(got, want) {
		return errors.New("the download did not match its published checksum, so it was discarded and nothing was installed")
	}

	report(Progress{Tool: t, Stage: "installing"})
	switch {
	case spec.Folder != "":
		exe := exeName(t)
		if spec.Exe != "" {
			exe = spec.Exe
		}
		err = installFolder(file, filepath.Join(m.dir, spec.Folder), exe)
		if err == nil {
			_ = os.Remove(filepath.Join(m.dir, exeName(t))) // an older single-file copy
		}
	case len(spec.Extract) > 0:
		err = extractZip(file, m.dir, spec.Extract)
	default:
		err = replaceFile(file, filepath.Join(m.dir, spec.Dest))
	}
	return err
}

// resolve follows a "latest" link once and returns where it points.
func (m *Manager) resolve(ctx context.Context, link string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return "", err
	}
	c := *m.client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("could not find the newest download: %w", err)
	}
	resp.Body.Close()
	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		to, err := resp.Request.URL.Parse(resp.Header.Get("Location"))
		if err != nil || to.String() == "" {
			return "", errors.New("could not find the newest download: the server's answer had no address")
		}
		return to.String(), nil
	case resp.StatusCode == http.StatusOK:
		return link, nil
	}
	return "", fmt.Errorf("could not find the newest download: server returned %s", resp.Status)
}

func (m *Manager) expectedChecksum(ctx context.Context, spec Spec) (string, error) {
	if spec.SHA256 != "" {
		return spec.SHA256, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spec.ChecksumURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("could not fetch the checksum: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("could not fetch the checksum: server returned %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	return parseChecksum(string(body), spec.FileName)
}

var hex64 = regexp.MustCompile(`(?i)\b[0-9a-f]{64}\b`)

// parseChecksum understands the two layouts GitHub releases use:
// lines of "hash  filename", and a file that holds just one hash.
func parseChecksum(text, name string) (string, error) {
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) < 2 {
			continue
		}
		file := path.Base(strings.TrimPrefix(f[len(f)-1], "*"))
		if file == name && hex64.MatchString(f[0]) {
			return f[0], nil
		}
	}
	if all := hex64.FindAllString(text, -1); len(all) == 1 {
		return all[0], nil
	}
	return "", fmt.Errorf("no checksum for %s was found in the published list", name)
}

func sha256File(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// replaceFile moves src to dst. A tool that is running right now cannot be
// replaced on Windows, which we report plainly.
// installFolder unpacks a whole zip into dir, replacing what was there only
// once everything is unpacked.
func installFolder(zipPath, dir, exe string) error {
	fresh := dir + ".new"
	old := dir + ".old"
	_ = os.RemoveAll(fresh)
	_ = os.RemoveAll(old)
	if err := extractAll(zipPath, fresh); err != nil {
		_ = os.RemoveAll(fresh)
		return err
	}
	if _, err := os.Stat(filepath.Join(fresh, exe)); err != nil {
		_ = os.RemoveAll(fresh)
		return fmt.Errorf("%s was not found inside the download", exe)
	}
	if _, err := os.Stat(dir); err == nil {
		if err := os.Rename(dir, old); err != nil {
			_ = os.RemoveAll(fresh)
			return fmt.Errorf("could not replace %s (is a download using it right now?): %w", filepath.Base(dir), err)
		}
	}
	if err := os.Rename(fresh, dir); err != nil {
		_ = os.Rename(old, dir)
		return err
	}
	_ = os.RemoveAll(old)
	return nil
}

// extractAll unpacks every file of a zip into dir, refusing names that would
// land outside it.
func extractAll(zipPath, dir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	root, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	for _, f := range zr.File {
		dst := filepath.Join(root, filepath.FromSlash(f.Name))
		if dst != root && !strings.HasPrefix(dst, root+string(filepath.Separator)) {
			return fmt.Errorf("the download contains an unsafe file name: %q", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := extractOne(f, dst); err != nil {
			return err
		}
	}
	return nil
}

func replaceFile(src, dst string) error {
	if err := os.Chmod(src, 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err != nil {
		return fmt.Errorf("could not replace %s (is a download using it right now?): %w", filepath.Base(dst), err)
	}
	return nil
}

// extractZip pulls only the wanted files out of the archive, by base name.
// Names inside the archive are never used as paths, so a crafted archive
// cannot write outside dir.
func extractZip(zipPath, dir string, want []string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()

	found := map[string]bool{}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		base := path.Base(f.Name)
		if !contains(want, base) || found[base] {
			continue
		}
		if err := extractOne(f, filepath.Join(dir, base)); err != nil {
			return err
		}
		found[base] = true
	}
	for _, w := range want {
		if !found[w] {
			return fmt.Errorf("%s was not found inside the download", w)
		}
	}
	return nil
}

func extractOne(f *zip.File, dst string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, rc); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("could not replace %s (is a download using it right now?): %w", filepath.Base(dst), err)
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ------------------------------------------------------------ update check

// UpdateInfo says whether the yt-dlp that Helix Tools manages is out of date.
type UpdateInfo struct {
	Managed   bool   `json:"managed"` // yt-dlp was installed by Helix Tools (not found on the user's PATH)
	Installed string `json:"installed"`
	Latest    string `json:"latest"`
	Outdated  bool   `json:"outdated"`
}

// CheckYtDlp compares the installed yt-dlp with the newest release. It only
// reads one HTTP redirect (no download), and is meant to be called rarely.
// A copy the user installed themselves is never reported as outdated: it is
// theirs to manage.
func (m *Manager) CheckYtDlp(ctx context.Context) (UpdateInfo, error) {
	p, src := m.Path(YtDlp)
	if p == "" || src != "app" {
		return UpdateInfo{}, nil
	}
	info := UpdateInfo{Managed: true, Installed: version(ctx, YtDlp, p)}
	latest, err := m.latestTag(ctx)
	if err != nil {
		return info, err
	}
	info.Latest = latest
	info.Outdated = info.Installed != "unknown" && isNewer(latest, info.Installed)
	return info, nil
}

// latestTag reads the release tag from the redirect of ".../releases/latest".
func (m *Manager) latestTag(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, m.latestURL, nil)
	if err != nil {
		return "", err
	}
	c := *m.client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	loc := resp.Header.Get("Location")
	if resp.StatusCode < 300 || resp.StatusCode > 399 || loc == "" {
		return "", fmt.Errorf("could not read the newest version (server returned %s)", resp.Status)
	}
	tag := loc[strings.LastIndex(loc, "/")+1:]
	if tag == "" || !strings.ContainsAny(tag, "0123456789") {
		return "", fmt.Errorf("unexpected release address %q", loc)
	}
	return tag, nil
}

// isNewer compares dotted version numbers such as 2026.12.20 and 2026.12.20.1.
func isNewer(latest, installed string) bool {
	a, b := versionParts(latest), versionParts(installed)
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func versionParts(v string) []int {
	var out []int
	for _, p := range strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".") {
		n := 0
		for _, r := range p {
			if r < '0' || r > '9' {
				break
			}
			n = n*10 + int(r-'0')
		}
		out = append(out, n)
	}
	return out
}
