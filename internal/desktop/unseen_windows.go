package desktop

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procIsWindowEnabled       = user32.NewProc("IsWindowEnabled")
	procIsWindowVisible       = user32.NewProc("IsWindowVisible")
	procGetWindow             = user32.NewProc("GetWindow")
	procGetWindowLongW        = user32.NewProc("GetWindowLongW")
	procGetWindowRgnBox       = user32.NewProc("GetWindowRgnBox")
	procDwmGetWindowAttribute = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmGetWindowAttribute")
)

// unseen says whether no part of the window can be seen: it is minimized, on another virtual
// desktop, or under other windows. When it can't tell, the window counts as seen. On the UI thread.
func (n *winNative) unseen() bool {
	if on, _, _ := procIsWindowEnabled.Call(uintptr(n.hwnd)); on == 0 {
		return false // a dialog of its own is open, such as where to save a file
	}
	if iconic, _, _ := procIsIconic.Call(uintptr(n.hwnd)); iconic != 0 {
		return true
	}
	if n.inFront(true) {
		return false
	}
	if cloaked(uintptr(n.hwnd)) {
		return true
	}
	own, ok := shownRect(uintptr(n.hwnd))
	if !ok {
		return false
	}
	const gwHwndPrev = 3
	var above []rect
	w := uintptr(n.hwnd)
	for range 2000 { // the order can change on the way, so it could go round
		if w, _, _ = procGetWindow.Call(w, gwHwndPrev); w == 0 {
			return covered(own, above)
		}
		if r, ok := shownRect(w); ok && opaque(w) {
			above = append(above, r)
		}
	}
	return false
}

// isVisible says whether a window is shown, wherever it is: minimized and covered ones are too.
func isVisible(w uintptr) bool {
	r, _, _ := procIsWindowVisible.Call(w)
	return r != 0
}

// opaque says whether nothing shows through a window that is on the screen.
func opaque(w uintptr) bool {
	const (
		style                   = ^uintptr(15) // GWL_STYLE, -16
		exStyle                 = ^uintptr(19) // GWL_EXSTYLE, -20
		wsCaption               = 0xC00000
		wsExTransparent         = 0x20
		wsExToolWindow          = 0x80
		wsExLayered             = 0x80000
		wsExNoRedirectionBitmap = 0x200000
	)
	if !isVisible(w) {
		return false
	}
	if iconic, _, _ := procIsIconic.Call(w); iconic != 0 {
		return false
	}
	// An overlay can be larger than what it draws. One without a redirection bitmap can be clear
	// anywhere, but so is Windows Terminal made, which an ordinary window's title bar tells apart.
	ex, _, _ := procGetWindowLongW.Call(w, exStyle)
	if ex&(wsExTransparent|wsExLayered|wsExToolWindow) != 0 {
		return false
	}
	if st, _, _ := procGetWindowLongW.Call(w, style); ex&wsExNoRedirectionBitmap != 0 && st&wsCaption != wsCaption {
		return false
	}
	var box rect
	if shaped, _, _ := procGetWindowRgnBox.Call(w, uintptr(unsafe.Pointer(&box))); shaped != 0 {
		return false
	}
	return !cloaked(w)
}

// cloaked says whether Windows is keeping the window off the screen, as it does one on another
// virtual desktop.
func cloaked(w uintptr) bool {
	const dwmwaCloaked = 14
	var why uint32
	procDwmGetWindowAttribute.Call(w, dwmwaCloaked, uintptr(unsafe.Pointer(&why)), unsafe.Sizeof(why))
	return why != 0
}

// shownRect is where the window is drawn, without the invisible border GetWindowRect counts.
func shownRect(w uintptr) (rect, bool) {
	const dwmwaExtendedFrameBounds = 9
	var r rect
	hr, _, _ := procDwmGetWindowAttribute.Call(w, dwmwaExtendedFrameBounds, uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r))
	return r, int32(hr) >= 0 && r.right > r.left && r.bottom > r.top
}

// covered says whether the rectangles in by hide all of r.
func covered(r rect, by []rect) bool {
	left := []rect{r}
	for _, b := range by {
		var next []rect
		for _, p := range left {
			next = append(next, minus(p, b)...)
		}
		if left = next; len(left) == 0 {
			return true
		}
	}
	return false
}

// minus is what is left of p outside b.
func minus(p, b rect) []rect {
	if b.left >= p.right || b.right <= p.left || b.top >= p.bottom || b.bottom <= p.top {
		return []rect{p}
	}
	var out []rect
	if b.top > p.top {
		out = append(out, rect{p.left, p.top, p.right, b.top})
	}
	if b.bottom < p.bottom {
		out = append(out, rect{p.left, b.bottom, p.right, p.bottom})
	}
	top, bottom := max(p.top, b.top), min(p.bottom, b.bottom)
	if b.left > p.left {
		out = append(out, rect{p.left, top, b.left, bottom})
	}
	if b.right < p.right {
		out = append(out, rect{b.right, top, p.right, bottom})
	}
	return out
}
