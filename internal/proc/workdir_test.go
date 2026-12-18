package proc

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// When run with HELIX_PROC_HELPER=1 this test binary acts like yt-dlp: it
// writes a temporary file in the folder it was started in.
func TestMain(m *testing.M) {
	if os.Getenv("HELIX_PROC_HELPER") == "1" {
		if err := os.WriteFile("tmpto4666in.tmp", []byte("x"), 0o644); err != nil {
			os.Stderr.WriteString(err.Error())
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestToolsRunInTheAppsOwnFolder(t *testing.T) {
	startedIn := t.TempDir() // stands for C:\Windows\System32
	own := filepath.Join(t.TempDir(), "HelixTools", "work")
	was, _ := os.Getwd()
	t.Cleanup(func() { os.Chdir(was); WorkDir = "" })
	if err := os.Chdir(startedIn); err != nil {
		t.Fatal(err)
	}

	if got := UseWorkDir(own); got != own {
		t.Fatalf("UseWorkDir = %q, want %q", got, own)
	}
	if wd, _ := os.Getwd(); !sameFolder(wd, own) {
		t.Fatalf("the app still runs in %q, not %q", wd, own)
	}

	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "HELIX_PROC_HELPER=1")
	Prepare(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("helper failed: %v %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(own, "tmpto4666in.tmp")); err != nil {
		t.Fatal("the tool's temporary file is not in the app's folder")
	}
	if _, err := os.Stat(filepath.Join(startedIn, "tmpto4666in.tmp")); err == nil {
		t.Fatal("the tool wrote into the folder Windows started the app in")
	}

	// A folder a command asks for itself is kept.
	other := exec.Command(os.Args[0])
	other.Dir = startedIn
	Prepare(other)
	if other.Dir != startedIn {
		t.Fatal("Prepare replaced a folder the caller chose")
	}
}

func TestUnusableFolderFallsBackToTemp(t *testing.T) {
	was, _ := os.Getwd()
	t.Cleanup(func() { os.Chdir(was); WorkDir = "" })
	file := filepath.Join(t.TempDir(), "not-a-folder")
	os.WriteFile(file, nil, 0o644)
	if got := UseWorkDir(filepath.Join(file, "work")); got != os.TempDir() {
		t.Fatalf("UseWorkDir = %q, want the temp folder", got)
	}
}

func TestAbs(t *testing.T) {
	base := t.TempDir()
	if got := Abs(base, "a.torrent"); got != filepath.Join(base, "a.torrent") {
		t.Fatalf("Abs = %q", got)
	}
}

// sameFolder compares folders by where they really are: on macOS the temp
// folder /var/... is a link to /private/var/..., and the working folder is
// reported by its real path.
func sameFolder(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}
