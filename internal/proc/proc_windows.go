//go:build windows

package proc

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

const createNoWindow = 0x08000000

// Prepare stops a console window from flashing up when a GUI app starts a
// command-line tool, and runs it in WorkDir.
func Prepare(cmd *exec.Cmd) {
	useWorkDir(cmd)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

// Kill stops the command AND everything it started. yt-dlp.exe starts a
// second copy of itself plus ffmpeg, and killing only the first would leave
// them running (still writing files after you pressed Pause).
// Use it as cmd.Cancel.
func Kill(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	k := exec.Command("taskkill", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F")
	k.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	_ = k.Run()
	if err := cmd.Process.Kill(); err != nil && err != os.ErrProcessDone {
		return err
	}
	return nil
}
