//go:build !windows && !darwin

// Package power shuts the computer down after a scheduled run. Only Windows
// and macOS are supported; elsewhere it reports that.
package power

import "errors"

var errUnsupported = errors.New("shutting down is only supported on Windows and macOS")

func ScheduleShutdown(seconds int, reason string) error { return errUnsupported }
func CancelShutdown() error                             { return errUnsupported }
