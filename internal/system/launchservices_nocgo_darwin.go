//go:build darwin && !cgo

package system

import "errors"

// A build without cgo (Wails' experimental "purego" mode) cannot call Launch
// Services; the option then reports that it is not available.

var errNoLaunchServices = errors.New("this build of Helix Tools cannot change which app opens magnet links")

func schemeHandler(string) string           { return "" }
func setSchemeHandler(string, string) error { return errNoLaunchServices }
func torrentHandler() string                { return "" }
func setTorrentHandler(string) error        { return errNoLaunchServices }
func registerApp(string)                    {}
