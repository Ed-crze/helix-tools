//go:build !windows

package shell

import (
	"os/exec"
	"path/filepath"
	"runtime"
)

func opener() string {
	if runtime.GOOS == "darwin" {
		return "open"
	}
	return "xdg-open"
}

// Open opens a file with its default application.
func Open(path string) error { return exec.Command(opener(), path).Start() }

// Reveal shows the file in the system file manager.
func Reveal(path string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", "-R", path).Start()
	}
	return exec.Command(opener(), filepath.Dir(path)).Start()
}
