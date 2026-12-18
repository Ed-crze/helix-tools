//go:build darwin && cgo

package system

/*
#cgo CFLAGS: -Wno-deprecated-declarations
#cgo LDFLAGS: -framework CoreServices -framework CoreFoundation
#include <CoreServices/CoreServices.h>
#include <stdlib.h>
#include <string.h>

// These Launch Services calls are marked deprecated since macOS 12 but still
// work, and they are the only ones that need no completion-handler blocks.

static CFStringRef hxString(const char *s) {
	return CFStringCreateWithCString(NULL, s, kCFStringEncodingUTF8);
}

// hxCopyC returns a malloc'd copy of s (or NULL); the caller frees it.
static char *hxCopyC(CFStringRef s) {
	if (s == NULL) return NULL;
	CFIndex size = CFStringGetMaximumSizeForEncoding(CFStringGetLength(s), kCFStringEncodingUTF8) + 1;
	char *buf = malloc((size_t)size);
	if (buf == NULL) return NULL;
	if (!CFStringGetCString(s, buf, size, kCFStringEncodingUTF8)) {
		free(buf);
		return NULL;
	}
	return buf;
}

static char *hxSchemeHandler(const char *scheme) {
	CFStringRef sc = hxString(scheme);
	if (sc == NULL) return NULL;
	CFStringRef h = LSCopyDefaultHandlerForURLScheme(sc);
	CFRelease(sc);
	char *out = hxCopyC(h);
	if (h != NULL) CFRelease(h);
	return out;
}

static int hxSetSchemeHandler(const char *scheme, const char *bundle) {
	CFStringRef sc = hxString(scheme);
	CFStringRef b = hxString(bundle);
	int status = -1;
	if (sc != NULL && b != NULL) status = (int)LSSetDefaultHandlerForURLScheme(sc, b);
	if (sc != NULL) CFRelease(sc);
	if (b != NULL) CFRelease(b);
	return status;
}

// The type macOS uses for .torrent files (org.bittorrent.torrent when a
// torrent app declared it, as Helix Tools' Info.plist does).
static CFStringRef hxTorrentType(void) {
	return UTTypeCreatePreferredIdentifierForTag(kUTTagClassFilenameExtension, CFSTR("torrent"), NULL);
}

static char *hxTorrentHandler(void) {
	CFStringRef t = hxTorrentType();
	if (t == NULL) return NULL;
	CFStringRef h = LSCopyDefaultRoleHandlerForContentType(t, kLSRolesAll);
	CFRelease(t);
	char *out = hxCopyC(h);
	if (h != NULL) CFRelease(h);
	return out;
}

static int hxSetTorrentHandler(const char *bundle) {
	CFStringRef t = hxTorrentType();
	CFStringRef b = hxString(bundle);
	int status = -1;
	if (t != NULL && b != NULL) status = (int)LSSetDefaultRoleHandlerForContentType(t, kLSRolesAll, b);
	if (t != NULL) CFRelease(t);
	if (b != NULL) CFRelease(b);
	return status;
}

static int hxRegister(const char *path) {
	CFURLRef u = CFURLCreateFromFileSystemRepresentation(NULL, (const UInt8 *)path, (CFIndex)strlen(path), true);
	if (u == NULL) return -1;
	int status = (int)LSRegisterURL(u, true);
	CFRelease(u);
	return status;
}
*/
import "C"

import (
	"fmt"
	"unsafe"
)

func takeString(p *C.char) string {
	if p == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p)
}

func schemeHandler(scheme string) string {
	cs := C.CString(scheme)
	defer C.free(unsafe.Pointer(cs))
	return takeString(C.hxSchemeHandler(cs))
}

func setSchemeHandler(scheme, bundle string) error {
	cs, cb := C.CString(scheme), C.CString(bundle)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(cb))
	if st := C.hxSetSchemeHandler(cs, cb); st != 0 {
		return fmt.Errorf("macOS would not change the app for %s links (error %d)", scheme, int(st))
	}
	return nil
}

func torrentHandler() string { return takeString(C.hxTorrentHandler()) }

func setTorrentHandler(bundle string) error {
	cb := C.CString(bundle)
	defer C.free(unsafe.Pointer(cb))
	if st := C.hxSetTorrentHandler(cb); st != 0 {
		return fmt.Errorf("macOS would not change the app for .torrent files (error %d)", int(st))
	}
	return nil
}

func registerApp(bundlePath string) {
	cp := C.CString(bundlePath)
	defer C.free(unsafe.Pointer(cp))
	C.hxRegister(cp)
}
