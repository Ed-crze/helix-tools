package proc

import (
	"os"
	"os/exec"
	"path/filepath"
)

// WorkDir is the folder helper tools run in. yt-dlp, for one, writes small
// temporary files in the folder it is started in, and when Windows starts
// Helix Tools (with Windows, or to open a magnet link) that folder is
// C:\Windows\System32, where ordinary programs may not write ("[Errno 13]
// Permission denied"). Set by UseWorkDir.
var WorkDir string

// UseWorkDir makes dir (created if needed) the working folder of this program
// and of every tool it starts. It falls back to the system's temp folder.
func UseWorkDir(dir string) string {
	if dir == "" || os.MkdirAll(dir, 0o755) != nil || !writable(dir) {
		dir = os.TempDir()
	}
	WorkDir = dir
	_ = os.Chdir(dir)
	// Python tools put temporary files in TEMP/TMP; make sure there is one.
	if os.Getenv("TEMP") == "" && os.Getenv("TMP") == "" && os.Getenv("TMPDIR") == "" {
		_ = os.Setenv("TEMP", dir)
		_ = os.Setenv("TMP", dir)
	}
	return dir
}

func writable(dir string) bool {
	f, err := os.CreateTemp(dir, "check-*.tmp")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return true
}

func useWorkDir(cmd *exec.Cmd) {
	if cmd.Dir == "" && WorkDir != "" {
		cmd.Dir = WorkDir
	}
}

// Abs is filepath.Abs against base (the folder a path was given in) rather
// than this program's working folder.
func Abs(base, path string) string {
	if !filepath.IsAbs(path) && base != "" {
		path = filepath.Join(base, path)
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}
