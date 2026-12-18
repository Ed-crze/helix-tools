//go:build windows

// Package power shuts the computer down after a scheduled run, the way IDM
// does, using Windows' own shutdown command so Windows shows its notice and
// the user can still cancel.
package power

import (
	"os/exec"
	"strconv"

	"changeme/internal/proc"
)

// ScheduleShutdown asks Windows to shut down in seconds.
func ScheduleShutdown(seconds int, reason string) error {
	cmd := exec.Command("shutdown", "/s", "/t", strconv.Itoa(seconds), "/c", reason)
	proc.Prepare(cmd)
	return cmd.Run()
}

// CancelShutdown cancels a shutdown that has not happened yet.
func CancelShutdown() error {
	cmd := exec.Command("shutdown", "/a")
	proc.Prepare(cmd)
	return cmd.Run()
}
