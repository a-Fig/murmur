package desktop

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"sync"
	"syscall"
	"unsafe"

	"github.com/crgimenes/glaze"
	"golang.org/x/sys/windows"
)

// hostWindow is the app's window on Windows, with the web view embedded in it. glaze's own window
// goes when its web view does; this one stays, so the web view, which is nearly all of the app's
// memory, can be let go while nobody can see the window and made again when someone can (sleep.go).
//
// Its methods are the WebView's, on the UI thread unless they say otherwise. With no web view,
// what is meant for the page goes nowhere.
type hostWindow struct {
	glaze.WebView // nil while asleep
	hwnd          windows.HWND
	opts          glaze.Options
	inits         []string
	binds         []binding
	native        *winNative
	activated     func()  // the window has come to the front
	colour        [3]byte // what the window shows where there is no page
	closing       bool
	held          bool    // disabled, by hold
	remaking      bool    // a web view is being made in a window that has been without one
	lid           uintptr // the window over a web view whose page isn't drawn yet; 0, none
	lidBrush      uintptr

	mu    sync.Mutex
	queue []func() // what Dispatch was given
}

type binding struct {
	name string
	f    any
}

type rect struct{ left, top, right, bottom int32 }

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")

	procGetModuleHandleW    = kernel32.NewProc("GetModuleHandleW")
	procCreateSolidBrush    = gdi32.NewProc("CreateSolidBrush")
	procDeleteObject        = gdi32.NewProc("DeleteObject")
	procFillRect            = user32.NewProc("FillRect")
	procGetClientRect       = user32.NewProc("GetClientRect")
	procLoadCursorW         = user32.NewProc("LoadCursorW")
	procRegisterClassExW    = user32.NewProc("RegisterClassExW")
	procCreateWindowExW     = user32.NewProc("CreateWindowExW")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procDefWindowProcW      = user32.NewProc("DefWindowProcW")
	procGetMessageW         = user32.NewProc("GetMessageW")
	procTranslateMessage    = user32.NewProc("TranslateMessage")
	procDispatchMessageW    = user32.NewProc("DispatchMessageW")
	procPostMessageW        = user32.NewProc("PostMessageW")
	procPostQuitMessage     = user32.NewProc("PostQuitMessage")
	procSetWindowTextW      = user32.NewProc("SetWindowTextW")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procEnableWindow        = user32.NewProc("EnableWindow")
	procRedrawWindow        = user32.NewProc("RedrawWindow")
	procUpdateWindow        = user32.NewProc("UpdateWindow")
	procSetWindowPos        = user32.NewProc("SetWindowPos")
)

const (
	wmActivate   = 0x0006
	wmClose      = 0x0010
	wmEraseBkgnd = 0x0014
	wmSetCursor  = 0x0020
	wmCtlColor   = 0x0138    // WM_CTLCOLORSTATIC
	runMsg       = wmApp + 2 // run what Dispatch was given; wmApp is glaze's, in a window it is embedded in
	quitMsg      = wmApp + 3

	wsOverlappedWindow = 0x00CF0000
	wsClipChildren     = 0x02000000
	cwUseDefault       = 0x80000000
	swHide             = 0
	idcArrow           = 32512
	htError            = 0xFFFE
	wmLButtonDown      = 0x0201
	rdwInvalidate      = 0x1
	rdwErase           = 0x4
	rdwEraseNow        = 0x200
)

// host is the process's one hostWindow, for hostProc.
var host *hostWindow

// newWebView makes the window, colour until there is a page in it, and its web view.
func newWebView(opts glaze.Options, colour [3]byte) (glaze.WebView, error) {
	runtime.LockOSThread() // a window belongs to the thread that made it
	h := &hostWindow{opts: opts, colour: colour}
	host = h
	class, _ := windows.UTF16PtrFromString("murmur_window")
	inst, _, _ := procGetModuleHandleW.Call(0)
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
	wc := struct {
		size, style                    uint32
		proc                           uintptr
		classExtra, windowExtra        int32
		inst, icon, cursor, background uintptr
		menu, class                    *uint16
		smallIcon                      uintptr
	}{proc: syscall.NewCallback(hostProc), inst: inst, cursor: cursor, class: class}
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return nil, fmt.Errorf("window class: %w", err)
	}
	hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class)), 0, wsOverlappedWindow|wsClipChildren,
		cwUseDefault, cwUseDefault, 1280, 820, 0, 0, inst, 0)
	if hwnd == 0 {
		return nil, fmt.Errorf("window: %w", err)
	}
	h.hwnd = windows.HWND(hwnd)
	if err := h.wake(); err != nil {
		h.Destroy()
		return nil, err
	}
	return h, nil
}

func hostProc(hwnd, msg, wp, lp uintptr) uintptr {
	h := host
	if h.hwnd != 0 && windows.HWND(hwnd) == h.hwnd {
		if h.native != nil && h.native.message(msg, lp) {
			return 0
		}
		switch msg {
		case runMsg:
			h.mu.Lock()
			var f func()
			if len(h.queue) > 0 {
				f, h.queue = h.queue[0], h.queue[1:]
			}
			h.mu.Unlock()
			if f != nil {
				f()
			}
			return 0
		case quitMsg:
			h.closing = true
			procPostQuitMessage.Call(0) // ends wake's message loop, if that is the one running
			return 0
		case wmClose:
			procShowWindow.Call(hwnd, swHide)
			h.opts.OnClose()
			return 0
		case wmActivate:
			if wp&0xffff == 0 && h.remaking {
				h.hold(true) // the person has gone to another window meanwhile
			} else if wp&0xffff != 0 {
				h.hold(false) // or the web view can't take the focus once it is made
				if h.activated != nil {
					h.Dispatch(h.activated)
				}
			}
		case wmSetCursor:
			if h.held && lp&0xffff == htError && lp>>16&0xffff == wmLButtonDown { // a click on a disabled window
				h.hold(false)
				h.Raise()
			}
		case wmEraseBkgnd:
			h.paint(wp)
			return 1
		case wmCtlColor:
			if lp == h.lid && h.lid != 0 {
				return h.lidBrush
			}
		}
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// paint fills the window with its colour, in the part Windows wants painted.
func (h *hostWindow) paint(dc uintptr) {
	var r rect
	procGetClientRect.Call(uintptr(h.hwnd), uintptr(unsafe.Pointer(&r)))
	brush := h.brush()
	procFillRect.Call(dc, uintptr(unsafe.Pointer(&r)), brush)
	procDeleteObject.Call(brush)
}

func (h *hostWindow) brush() uintptr {
	b, _, _ := procCreateSolidBrush.Call(uintptr(h.colour[0]) | uintptr(h.colour[1])<<8 | uintptr(h.colour[2])<<16)
	return b
}

// Dispatch runs f on the UI thread, after what it was given before. Any goroutine.
func (h *hostWindow) Dispatch(f func()) {
	h.mu.Lock()
	h.queue = append(h.queue, f)
	h.mu.Unlock()
	procPostMessageW.Call(uintptr(h.hwnd), runMsg, 0, 0)
}

// Terminate ends Run. Any goroutine.
func (h *hostWindow) Terminate() { procPostMessageW.Call(uintptr(h.hwnd), quitMsg, 0, 0) }

func (h *hostWindow) Run() {
	var m struct {
		hwnd    windows.HWND
		message uint32
		wp, lp  uintptr
		time    uint32
		x, y    int32
		private uint32
	}
	for !h.closing {
		if r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (h *hostWindow) Window() unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&h.hwnd)) }

func (h *hostWindow) Destroy() {
	h.sleep()
	procDestroyWindow.Call(uintptr(h.hwnd))
}

func (h *hostWindow) SetTitle(title string) {
	p, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return // a zero byte in it
	}
	procSetWindowTextW.Call(uintptr(h.hwnd), uintptr(unsafe.Pointer(p)))
}

// SetSize does nothing: the window is made at its size.
func (h *hostWindow) SetSize(int, int, glaze.Hint) {}

// Raise brings the window to the front. Windows flashes the taskbar button instead if the person is
// at work in another app.
func (h *hostWindow) Raise() {
	if iconic, _, _ := procIsIconic.Call(uintptr(h.hwnd)); iconic != 0 {
		procShowWindow.Call(uintptr(h.hwnd), swRestore)
	}
	procSetForegroundWindow.Call(uintptr(h.hwnd))
}

func (h *hostWindow) Navigate(page string) {
	if h.WebView != nil {
		h.WebView.Navigate(page)
	}
}

func (h *hostWindow) Eval(js string) {
	if h.WebView != nil {
		h.WebView.Eval(js)
	}
}

func (h *hostWindow) Init(js string) {
	h.inits = append(h.inits, js)
	h.WebView.Init(js)
}

func (h *hostWindow) Bind(name string, f any) error {
	h.binds = append(h.binds, binding{name, f})
	return h.WebView.Bind(name, f)
}

func (h *hostWindow) onActivate(f func()) { h.activated = f }
func (h *hostWindow) setColour(c [3]byte) { h.colour = c }

// sleep lets the web view go, and its processes with it. The window is its colour until there is one again.
func (h *hostWindow) sleep() {
	if h.WebView == nil {
		return
	}
	h.uncover()
	h.WebView.Destroy()
	h.WebView = nil
	debug.FreeOSMemory()
}

// hold disables the window, or enables it again. Windows gives a disabled window no focus.
func (h *hostWindow) hold(on bool) {
	if h.held == on {
		return
	}
	h.held = on
	var enable uintptr
	if !on {
		enable = 1
	}
	procEnableWindow.Call(uintptr(h.hwnd), enable)
}

// cover puts the window's colour over the web view: before a page's first paint the engine shows its
// own near black or white, whatever it is told. app takes it off once the page has loaded.
func (h *hostWindow) cover() {
	class, _ := windows.UTF16PtrFromString("Static")
	const child, visible, clipSiblings, larger = 0x40000000, 0x10000000, 0x04000000, 1 << 14 // than any window: it isn't resized with this one
	h.uncover()
	h.lidBrush = h.brush()
	h.lid, _, _ = procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class)), 0, child|visible|clipSiblings, 0, 0, larger, larger, uintptr(h.hwnd), 0, 0, 0)
	const top, noSize, noMove, noActivate = 0, 0x1, 0x2, 0x10
	procSetWindowPos.Call(h.lid, top, 0, 0, 0, 0, noSize|noMove|noActivate) // a new child goes under the others
	procUpdateWindow.Call(h.lid)
}

func (h *hostWindow) uncover() {
	if h.lid != 0 {
		procDestroyWindow.Call(h.lid)
	}
	if h.lidBrush != 0 {
		procDeleteObject.Call(h.lidBrush)
	}
	h.lid, h.lidBrush = 0, 0
}

// wake makes the web view again, with what the last one was given. Windows' messages, and what is
// dispatched, go on being handled meanwhile, so it can be called again before it returns: app.wake
// doesn't.
func (h *hostWindow) wake() error {
	defer beforeWindow()()
	// Now, not once the web view is made: a window just restored is white until it is painted.
	procRedrawWindow.Call(uintptr(h.hwnd), 0, 0, rdwInvalidate|rdwErase|rdwEraseNow)
	// The web view is this colour before its page has painted; it would be white.
	const env = "WEBVIEW2_DEFAULT_BACKGROUND_COLOR"
	if _, set := os.LookupEnv(env); !set {
		os.Setenv(env, fmt.Sprintf("FF%02X%02X%02X", h.colour[0], h.colour[1], h.colour[2]))
		defer os.Unsetenv(env)
	}
	// glaze moves the focus into each web view it makes, which would bring the window to the front of
	// one the person is typing in. A click on it meanwhile does bring it there (hostProc).
	if h.remaking = len(h.inits) > 0; h.remaking {
		front, _, _ := procGetForegroundWindow.Call()
		h.hold(windows.HWND(front) != h.hwnd)
		defer func() { h.remaking = false; h.hold(false) }()
	}
	opts := h.opts
	opts.Window = h.Window()
	w, err := glaze.NewWithOptions(opts)
	if err != nil {
		return err
	}
	if h.closing {
		w.Destroy()
		return errors.New("the window was closed")
	}
	for _, b := range h.binds {
		if err := w.Bind(b.name, b.f); err != nil {
			w.Destroy()
			return err
		}
	}
	for _, js := range h.inits {
		w.Init(js)
	}
	if h.remaking {
		h.cover()
	}
	h.WebView = w
	return nil
}
