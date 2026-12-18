package video

import (
	"errors"
	"strings"
	"testing"
)

func TestPermissionErrorIsExplained(t *testing.T) {
	err := explain(`ERROR: [Errno 13] Permission denied: 'C:\\Users\\HP\\Videos\\x.part'`, errors.New("exit status 1"), "")
	msg := err.Error()
	if !strings.Contains(msg, "Windows would not let Helix Tools write a file (C:\\Users\\HP\\Videos\\x.part)") || strings.Contains(msg, "Errno") {
		t.Fatalf("message: %q", msg)
	}
	// a browser sign-in that is locked is still explained as before
	err = explain(`ERROR: Could not copy Chrome cookie database. Permission denied`, errors.New("exit status 1"), "chrome")
	if !strings.Contains(err.Error(), "sign-in") {
		t.Fatalf("cookie message: %q", err.Error())
	}
}

func TestSafariNeedsFullDiskAccess(t *testing.T) {
	err := explain(`ERROR: [Errno 1] Operation not permitted: '/Users/e/Library/Containers/com.apple.Safari/Data/Library/Cookies/Cookies.binarycookies'`, errors.New("exit status 1"), "safari")
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeCookies || !strings.Contains(e.Msg, "Full Disk Access") {
		t.Fatalf("err = %#v", err)
	}
}
