//go:build windows

// Package desktop asks Windows two small questions the link grabber needs:
// has the clipboard changed, and is a game or video playing full screen.
package desktop

import (
	"syscall"
	"unsafe"
)

var (
	user32                     = syscall.NewLazyDLL("user32.dll")
	procClipboardSeq           = user32.NewProc("GetClipboardSequenceNumber")
	procGetForegroundWindow    = user32.NewProc("GetForegroundWindow")
	procGetWindowRect          = user32.NewProc("GetWindowRect")
	procMonitorFromWindow      = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW        = user32.NewProc("GetMonitorInfoW")
	procGetWindowLongW         = user32.NewProc("GetWindowLongW")
	procGetClassNameW          = user32.NewProc("GetClassNameW")
	procGetWindowThreadProcess = user32.NewProc("GetWindowThreadProcessId")
)

const (
	monitorDefaultToNearest = 2
	gwlStyle                = -16
	wsCaption               = 0x00C00000
)

type rect struct{ Left, Top, Right, Bottom int32 }

type monitorInfo struct {
	CbSize    uint32
	RcMonitor rect
	RcWork    rect
	DwFlags   uint32
}

// ClipboardSeq changes every time anything is copied. Reading it is far
// cheaper than reading the clipboard itself.
func ClipboardSeq() uint64 {
	n, _, _ := procClipboardSeq.Call()
	return uint64(n)
}

// ForegroundFullscreen reports whether the window in front covers its whole
// monitor without a title bar: a game, a full-screen video or a slideshow.
// A maximised browser keeps its title bar and does not count. The desktop and
// Helix Tools' own windows never count.
func ForegroundFullscreen() bool {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return false
	}
	var pid uint32
	procGetWindowThreadProcess.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == uint32(syscall.Getpid()) {
		return false
	}
	switch className(hwnd) {
	case "Progman", "WorkerW", "Shell_TrayWnd", "Shell_SecondaryTrayWnd":
		return false // the desktop and the taskbar
	}
	style, _, _ := procGetWindowLongW.Call(hwnd, uintptr(int32ToUintptr(gwlStyle)))
	if uint32(style)&wsCaption == wsCaption {
		return false
	}
	var wr rect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr))); ok == 0 {
		return false
	}
	mon, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultToNearest)
	if mon == 0 {
		return false
	}
	mi := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); ok == 0 {
		return false
	}
	m := mi.RcMonitor
	return wr.Left <= m.Left && wr.Top <= m.Top && wr.Right >= m.Right && wr.Bottom >= m.Bottom
}

func className(hwnd uintptr) string {
	buf := make([]uint16, 64)
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:n])
}

// int32ToUintptr passes a negative index (GWL_STYLE is -16) the way Win32 expects.
func int32ToUintptr(v int32) uintptr { return uintptr(uint32(v)) }
