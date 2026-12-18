//go:build !windows

package proc

import (
	"os"
	"os/exec"
	"syscall"
)

// Prepare puts the command in its own process group so Kill can stop it
// together with everything it started, and runs it in WorkDir.
func Prepare(cmd *exec.Cmd) {
	useWorkDir(cmd)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// Kill stops the command and its children. Use it as cmd.Cancel.
func Kill(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		if err := cmd.Process.Kill(); err != nil && err != os.ErrProcessDone {
			return err
		}
	}
	return nil
}
