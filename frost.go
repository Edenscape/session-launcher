//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Frosted glass: Windows 11 (22H2 and later) can blur the desktop behind a
// window. The page is then drawn on a clear background over that blur. Older
// Windows keeps the page's own solid background, which has the same colours.

const wsExNoRedirectionBitmap = 0x00200000

var pDwmExtendFrame = dwm.NewProc("DwmExtendFrameIntoClientArea")

func canFrost() bool { return windows.RtlGetVersion().BuildNumber >= 22621 }

// windowStyle is the extra style a frosted window must be created with.
func windowStyle() uintptr {
	if canFrost() {
		return wsExNoRedirectionBitmap
	}
	return 0
}

// frost asks Windows for the blur and says whether it agreed.
func frost(h uintptr) bool {
	if !canFrost() || pDwmExtendFrame.Find() != nil || pDwmSetWindowAttribute.Find() != nil {
		return false
	}
	margins := [4]int32{-1, -1, -1, -1} // the whole window, not just its frame
	if hr, _, _ := pDwmExtendFrame.Call(h, uintptr(unsafe.Pointer(&margins))); int32(hr) < 0 {
		return false
	}
	acrylic := int32(3) // DWMSBT_TRANSIENTWINDOW, set through DWMWA_SYSTEMBACKDROP_TYPE
	hr, _, _ := pDwmSetWindowAttribute.Call(h, 38, uintptr(unsafe.Pointer(&acrylic)), 4)
	return int32(hr) >= 0
}
