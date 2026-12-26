package desktop

import "unsafe"

var (
	procGetWindowRect     = user32.NewProc("GetWindowRect")
	procSetWindowPos      = user32.NewProc("SetWindowPos")
	procMonitorFromWindow = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW   = user32.NewProc("GetMonitorInfoW")
)

// fitScreen brings a window that isn't shown yet inside its monitor's work area, which leaves out
// the taskbar (#1680). One already inside isn't touched. Windows gives this process every one of
// these numbers in the same scaled pixels, whatever the display's scale.
func fitScreen(hwnd uintptr) {
	const swpNoZOrder, swpNoActivate = 0x4, 0x10
	win, work, ok := placed(hwnd)
	if to := within(win, work); ok && to != win {
		procSetWindowPos.Call(hwnd, 0, uintptr(to.left), uintptr(to.top), uintptr(to.right-to.left), uintptr(to.bottom-to.top), swpNoZOrder|swpNoActivate)
	}
}

// placed is where the window is, and the work area of the monitor it is on, or nearest to.
func placed(hwnd uintptr) (win, work rect, ok bool) {
	const nearest = 2 // MONITOR_DEFAULTTONEAREST
	if r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&win))); r == 0 {
		return win, work, false
	}
	info := struct {
		size          uint32
		monitor, work rect
		flags         uint32
	}{}
	info.size = uint32(unsafe.Sizeof(info))
	monitor, _, _ := procMonitorFromWindow.Call(hwnd, nearest)
	r, _, _ := procGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info)))
	return win, info.work, r != 0 && info.work.right > info.work.left && info.work.bottom > info.work.top
}

// within is win, no larger than work and moved no further than it takes to be inside it.
func within(win, work rect) rect {
	w, h := min(win.right-win.left, work.right-work.left), min(win.bottom-win.top, work.bottom-work.top)
	left := max(work.left, min(win.left, work.right-w))
	top := max(work.top, min(win.top, work.bottom-h))
	return rect{left, top, left + w, top + h}
}
