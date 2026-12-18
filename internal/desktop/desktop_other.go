//go:build !windows

// Package desktop asks the operating system two small questions the link
// grabber needs. Outside Windows both answers are "unknown".
package desktop

// ClipboardSeq returns 0: there is no cheap change counter, so the clipboard
// text itself is compared.
func ClipboardSeq() uint64 { return 0 }

// ForegroundFullscreen is not detected outside Windows.
func ForegroundFullscreen() bool { return false }
