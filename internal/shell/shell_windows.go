//go:build windows

package shell

import (
	"os/exec"
	"syscall"
)

// Open opens a file with its default application.
func Open(path string) error {
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", path)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Start()
}

// Reveal opens Explorer with the file selected.
func Reveal(path string) error {
	// Explorer needs the path quoted exactly like this. Letting Go build the
	// command line would break names containing spaces or commas.
	cmd := exec.Command("explorer")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer /select,"` + path + `"`}
	return cmd.Start()
}
