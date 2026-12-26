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

	"github.com/a-Fig/murmur/internal/web"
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
	shownTheme    string  // the page's theme as it was let go, which last and colour show; noTheme, not known
	closing       bool
	held          bool    // disabled, by hold
	minimizing    bool    // SC_MINIMIZE is being carried out, which took its own picture
	remaking      bool    // a web view is being made in a window that has been without one
	lid           uintptr // the window over a web view whose page isn't drawn yet; 0, none
	last          *picture
	ground        uintptr // the brush that paints last, or colour, for a window of groundSize; 0, not made
	groundSize    rect
	inSight       func() // the window may be in sight again
	unwatch       func()

	mu    sync.Mutex
	queue []func() // what Dispatch was given
}

type binding struct {
	name string
	f    any
}

type rect struct{ left, top, right, bottom int32 }

// windowPos is a WINDOWPOS: where a window is about to be.
type windowPos struct {
	hwnd, after  uintptr
	x, y, cx, cy int32
	flags        uint32
}

// toMinimized says whether pos, a WM_WINDOWPOSCHANGING's, moves the window to where Windows keeps
// minimized ones.
func toMinimized(pos *windowPos) bool {
	const minimizedAt, swpNoMove = -32000, 0x2
	return pos != nil && pos.x == minimizedAt && pos.y == minimizedAt && pos.flags&swpNoMove == 0
}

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
	procSetCursor           = user32.NewProc("SetCursor")
)

const (
	wmActivate    = 0x0006
	wmPosChanging = 0x0046
	wmClose       = 0x0010
	wmEraseBkgnd  = 0x0014
	wmSetCursor   = 0x0020
	wmSysCommand  = 0x0112
	wmCtlColor    = 0x0138    // WM_CTLCOLORSTATIC
	runMsg        = wmApp + 2 // run what Dispatch was given; wmApp is glaze's, in a window it is embedded in
	quitMsg       = wmApp + 3

	wsOverlappedWindow = 0x00CF0000
	wsClipChildren     = 0x02000000
	cwUseDefault       = 0x80000000
	swHide             = 0
	swShow             = 5
	scMinimize         = 0xF020
	scKeyMenu          = 0xF100
	idcArrow           = 32512
	idcAppStarting     = 32650
	htClient           = 1
	htError            = 0xFFFE
	wmLButtonDown      = 0x0201
	rdwInvalidate      = 0x1
	rdwErase           = 0x4
	rdwEraseNow        = 0x200
	rdwAllChildren     = 0x80 // the cover too
)

// host is the process's one hostWindow, for hostProc.
var host *hostWindow

const windowClass = "murmur_window"

// newWebView makes the window, colour until there is a page in it, and its web view.
func newWebView(opts glaze.Options, colour [3]byte) (glaze.WebView, error) {
	runtime.LockOSThread() // a window belongs to the thread that made it
	h := &hostWindow{opts: opts, colour: colour, shownTheme: noTheme}
	host = h
	class, _ := windows.UTF16PtrFromString(windowClass)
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
	fitScreen(hwnd)
	h.hwnd = windows.HWND(hwnd)
	if err := h.wake(); err != nil {
		h.Destroy()
		return nil, err
	}
	// The web view showed the window. But the first time a process shows one, Windows does what the
	// process was started with instead, so one started hidden still is (#1672). One started
	// minimized or maximized is left so.
	if !isVisible(hwnd) {
		procShowWindow.Call(hwnd, swShow)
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
			if wp&0xffff == 0 {
				h.remember()
				if h.remaking {
					h.hold(true) // the person has gone to another window meanwhile
				}
			} else {
				if h.WebView != nil && h.lid == 0 {
					h.show(nil) // the page is about to change
				}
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
			if h.inSight != nil && (h.WebView == nil || h.lid != 0) {
				if h.WebView == nil {
					h.Dispatch(h.inSight)
				}
				if lp&0xffff == htClient { // what it shows is a picture, which takes no clicks
					busy, _, _ := procLoadCursorW.Call(0, idcAppStarting)
					procSetCursor.Call(busy)
					return 1
				}
			}
		case wmSysCommand:
			if wp&0xfff0 == scMinimize { // the button, the taskbar and the keyboard all come here first
				h.remember()
				// A second picture as Windows minimizes it (below) would be no newer, and after a window
				// maximized and minimized at once it is of a page not yet drawn at the new size.
				h.minimizing = true
				r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
				h.minimizing = false
				return r
			}
			// Alt alone opens the window's menu, which would hold up the page being made until Escape.
			if wp&0xfff0 == scKeyMenu && lp == 0 && (h.WebView == nil || h.lid != 0) {
				return 0
			}
		case wmPosChanging:
			// When Win+D minimizes the window, Windows sends no command first (#1664), and the window
			// hears it has lost the front only once it is minimized, with nothing left to take a
			// picture of. This is the moment between: it counts as minimized, but is still on the
			// screen at its size.
			if toMinimized(*(**windowPos)(unsafe.Pointer(&lp))) && !h.minimizing {
				h.take()
			}
		case wmEraseBkgnd:
			h.paint(wp)
			return 1
		case wmCtlColor:
			if lp == h.lid && h.lid != 0 {
				return h.brush()
			}
		}
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// paint fills the window with what it last showed, or its colour, in the part Windows wants painted.
func (h *hostWindow) paint(dc uintptr) {
	if h.WebView == nil {
		h.checkTheme()
	}
	var r rect
	procGetClientRect.Call(uintptr(h.hwnd), uintptr(unsafe.Pointer(&r)))
	fill(dc, r, h.brush())
}

func fill(dc uintptr, r rect, brush uintptr) {
	procFillRect.Call(dc, uintptr(unsafe.Pointer(&r)), brush)
}

func (h *hostWindow) brush() uintptr {
	var r rect
	procGetClientRect.Call(uintptr(h.hwnd), uintptr(unsafe.Pointer(&r)))
	if h.ground == 0 || h.groundSize != r {
		h.dropBrush()
		h.groundSize = r
		if h.ground = h.last.brush(r.right, r.bottom); h.ground == 0 {
			h.ground, _, _ = procCreateSolidBrush.Call(uintptr(h.colour[0]) | uintptr(h.colour[1])<<8 | uintptr(h.colour[2])<<16)
		}
	}
	return h.ground
}

// show has the window show p from now on, or its colour. It isn't painted again for it.
func (h *hostWindow) show(p *picture) {
	h.last = p
	h.dropBrush()
}

func (h *hostWindow) dropBrush() {
	if h.ground != 0 {
		procDeleteObject.Call(h.ground)
		h.ground = 0
	}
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
func (h *hostWindow) onSight(f func())    { h.inSight = f }

// setColour is given the page's ground and theme as it is let go. Its picture, if it has one, is
// nearly always of that theme too: sleep takes a new one unless the window is minimized, and the
// page takes another theme only once it is seen again, as coming to the front drops the picture
// (hostProc). A window seen again without coming to the front, then minimized with no warning
// (#1664), keeps a picture of the theme before.
func (h *hostWindow) setColour(c [3]byte, theme string) {
	h.colour, h.shownTheme = c, theme
	if theme == "" { // a page from before #1663
		h.shownTheme = noTheme
	}
}

// checkTheme has the window show the theme of the page it is about to have, if the theme was changed
// elsewhere, as in the browser, since the page was let go (#1663). The picture goes, and the colour
// is the new theme's. It says whether anything changed.
func (h *hostWindow) checkTheme() bool {
	if h.shownTheme == noTheme {
		return false
	}
	now := themeNow()
	if sameTheme(h.shownTheme, now) {
		return false
	}
	h.show(nil)
	if c, ok := web.ThemeGround(now); ok {
		h.colour = c
	}
	h.shownTheme = now
	return true
}

// retheme is checkTheme once each check while the window has no page. A window coming out from under
// others isn't painted again (the system keeps what it last drew), so it is painted at once, unseen.
func (h *hostWindow) retheme() {
	if h.WebView == nil && h.checkTheme() {
		h.redraw()
	}
}

// sleep lets the web view go, and its processes with it. The window shows what it last did until
// there is one again.
func (h *hostWindow) sleep() {
	if h.WebView == nil {
		return
	}
	if !h.closing {
		h.remember()
	}
	last := h.last
	h.uncover()
	destroy(h.WebView)
	h.WebView = nil
	last.pack()
	h.show(last)
	h.unwatch = watchOthers()
	debug.FreeOSMemory()
}

// remember keeps a picture of the page, for when the window is minimized: there is none to take
// then. It is called as the window is about to be minimized, as it goes to sleep, and as the person
// goes to another window.
func (h *hostWindow) remember() {
	if iconic, _, _ := procIsIconic.Call(uintptr(h.hwnd)); iconic == 0 {
		h.take()
	}
}

// take keeps a picture of the page, if it is showing one.
func (h *hostWindow) take() {
	if h.WebView != nil && h.lid == 0 {
		p := takePicture(h.hwnd)
		if p != nil {
			h.last = p
		}
	}
}

// plain has the window show its colour in place of the picture.
func (h *hostWindow) plain() {
	h.show(nil)
	h.redraw()
}

// pack is for a window that stays behind: its picture is 4 MB at the window's first size, and 33 MB
// on a whole 4K screen.
func (h *hostWindow) pack() {
	h.last.pack()
	h.dropBrush()
	debug.FreeOSMemory()
}

func (h *hostWindow) redraw() {
	procRedrawWindow.Call(uintptr(h.hwnd), 0, 0, rdwInvalidate|rdwErase|rdwEraseNow|rdwAllChildren)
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

// cover puts what the window shows over the web view about to be made, which goes under it as a new
// child does, until app says the page is drawn: before a page's first paint the engine shows its own
// near black or white, whatever it is told.
func (h *hostWindow) cover() {
	class, _ := windows.UTF16PtrFromString("Static")
	const child, visible, clipSiblings, larger = 0x40000000, 0x10000000, 0x04000000, 1 << 14 // than any window: it isn't resized with this one
	const notify = 0x100                                                                     // it takes the clicks, which go to the page under it otherwise
	h.lid, _, _ = procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class)), 0, child|visible|clipSiblings|notify, 0, 0, larger, larger, uintptr(h.hwnd), 0, 0, 0)
	procUpdateWindow.Call(h.lid)
}

func (h *hostWindow) uncover() {
	if h.lid != 0 {
		h.dropLid()
		h.show(nil)
	}
}

func (h *hostWindow) dropLid() {
	procDestroyWindow.Call(h.lid)
	h.lid = 0
}

// wake makes the web view again, with what the last one was given. Windows' messages, and what is
// dispatched, go on being handled meanwhile, so it can be called again before it returns: app.wake
// doesn't.
func (h *hostWindow) wake() error {
	defer beforeWindow()()
	// Now, not once the web view is made: a window just restored is white until it is painted.
	h.redraw()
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
		h.cover()
		defer func() {
			h.remaking = false
			h.hold(false)
			if h.WebView == nil {
				h.dropLid()
			}
		}()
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
	h.WebView = w
	if h.unwatch != nil {
		h.unwatch()
		h.unwatch = nil
	}
	return nil
}
