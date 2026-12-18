//go:build darwin

// Package power shuts the computer down after a scheduled run, the way IDM
// does. On macOS Helix Tools counts down itself (the app shows the countdown
// and a Cancel button), then asks macOS to shut down normally, so other apps
// can still ask to save their work.
package power

import (
	"errors"
	"os/exec"
	"sync"
	"time"

	"changeme/internal/proc"
)

var (
	mu      sync.Mutex
	pending *time.Timer
)

// ScheduleShutdown shuts the Mac down in seconds unless CancelShutdown is called.
func ScheduleShutdown(seconds int, reason string) error {
	mu.Lock()
	defer mu.Unlock()
	if pending != nil {
		pending.Stop()
	}
	pending = time.AfterFunc(time.Duration(seconds)*time.Second, func() {
		mu.Lock()
		pending = nil
		mu.Unlock()
		_ = shutDown()
	})
	return nil
}

// CancelShutdown cancels a shutdown that has not happened yet.
func CancelShutdown() error {
	mu.Lock()
	defer mu.Unlock()
	if pending == nil {
		return errors.New("no shutdown is waiting")
	}
	pending.Stop()
	pending = nil
	return nil
}

// shutDown asks macOS to shut down the way the Apple menu does. The first
// time, macOS asks whether Helix Tools may control "System Events".
func shutDown() error {
	cmd := exec.Command("/usr/bin/osascript", "-e", `tell application "System Events" to shut down`)
	proc.Prepare(cmd)
	return cmd.Run()
}
