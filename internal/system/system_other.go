//go:build !windows && !darwin

package system

import "errors"

var errUnsupported = errors.New("this option is only available on Windows and macOS")

func Get(exe string) Status                         { return Status{} }
func SetStartWithWindows(exe string, on bool) error { return errUnsupported }
func SetOpensTorrents(exe string, on bool) error    { return errUnsupported }
