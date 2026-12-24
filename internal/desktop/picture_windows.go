package desktop

import (
	"bytes"
	"compress/flate"
	"io"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/a-Fig/murmur/internal/web"
)

// picture is what the window last showed. The window shows it again from the moment it is back in
// sight until its new page is drawn, about half a second later. It is only ever in memory.
type picture struct {
	w, h   int32
	pixels []byte // four bytes each, from the top left; deflated once packed
	packed bool
}

// themeFile is the theme every page on this machine shows (web.ThemePath). It can be changed in
// another page while the window has none, so what the window shows of the last one is checked
// against it (#1663).
var themeFile, _ = web.ThemePath()

// noTheme is a theme that can't be told: no change, as far as anyone can tell.
const noTheme = "\x00"

// themeNow is the theme the file names. It reads it once, without waiting as the daemons do for
// one being replaced: it is on the UI thread, and a theme it can't read now it reads at the next
// check. A file with no theme this build knows, or none at all, as on the devserver, is noTheme
// too: the page then shows the clone's own theme or the default (web.Server.currentPreferences).
var themeNow = func() string {
	if themeFile == "" {
		return noTheme
	}
	b, err := os.ReadFile(themeFile)
	theme := strings.TrimSpace(string(b))
	if _, known := web.ThemeGround(theme); err != nil || theme == "" || !known {
		return noTheme
	}
	return theme
}

// sameTheme says whether a and b look the same, as far as anyone can tell.
func sameTheme(a, b string) bool {
	if a == noTheme || b == noTheme {
		return true
	}
	groundA, okA := web.ThemeGround(a)
	groundB, okB := web.ThemeGround(b)
	if okA && okB {
		return groundA == groundB // the default and "dim" are the same
	}
	return a == b
}

var (
	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC           = gdi32.NewProc("DeleteDC")
	procCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	procSelectObject       = gdi32.NewProc("SelectObject")
	procGdiFlush           = gdi32.NewProc("GdiFlush")
	procCreatePatternBrush = gdi32.NewProc("CreatePatternBrush")
	procPrintWindow        = user32.NewProc("PrintWindow")
	procSetWinEventHook    = user32.NewProc("SetWinEventHook")
	procUnhookWinEvent     = user32.NewProc("UnhookWinEvent")
)

// newBitmap makes a bitmap of w by h, and gives its pixels, which go when it is deleted.
func newBitmap(w, h int32) (bitmap uintptr, pixels []byte) {
	info := struct {
		size         uint32
		w, h         int32
		planes, bits uint16
		rest         [6]uint32
		_            uint32
	}{size: 40, w: w, h: -h, planes: 1, bits: 32} // -h: the first row is the top one
	var at unsafe.Pointer
	bitmap, _, _ = procCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&at)), 0, 0)
	if bitmap == 0 || at == nil {
		return 0, nil
	}
	return bitmap, unsafe.Slice((*byte)(at), int(w)*int(h)*4)
}

// takePicture is what the window shows inside its frame, other windows over it or not. nil: it can't
// be had, as when the window is minimized.
func takePicture(hwnd windows.HWND) *picture {
	var r rect
	procGetClientRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&r)))
	if r.right <= 0 || r.bottom <= 0 {
		return nil
	}
	bitmap, pixels := newBitmap(r.right, r.bottom)
	if bitmap == 0 {
		return nil
	}
	defer procDeleteObject.Call(bitmap)
	dc, _, _ := procCreateCompatibleDC.Call(0)
	defer procDeleteDC.Call(dc)
	old, _, _ := procSelectObject.Call(dc, bitmap)
	const clientOnly, fullContent = 1, 2 // fullContent: what a web view draws is left out without it
	ok, _, _ := procPrintWindow.Call(uintptr(hwnd), dc, clientOnly|fullContent)
	procGdiFlush.Call()
	procSelectObject.Call(dc, old)
	if ok == 0 || bytes.Equal(pixels[4:], pixels[:len(pixels)-4]) {
		return nil // one colour all over: Windows had nothing to give
	}
	return &picture{w: r.right, h: r.bottom, pixels: bytes.Clone(pixels)}
}

// pack makes the picture about a quarter of its size.
func (p *picture) pack() {
	if p == nil || p.packed {
		return
	}
	var b bytes.Buffer
	z, _ := flate.NewWriter(&b, flate.BestSpeed)
	z.Write(p.pixels)
	z.Close()
	p.pixels, p.packed = bytes.Clone(b.Bytes()), true
}

// brush paints the picture from the top left of a window that is w by h inside. 0: it is another size.
func (p *picture) brush(w, h int32) uintptr {
	if p == nil || p.w != w || p.h != h {
		return 0
	}
	bitmap, pixels := newBitmap(w, h)
	if bitmap == 0 {
		return 0
	}
	defer procDeleteObject.Call(bitmap)
	if !p.packed {
		copy(pixels, p.pixels)
	} else if _, err := io.ReadFull(flate.NewReader(bytes.NewReader(p.pixels)), pixels); err != nil {
		return 0
	}
	b, _, _ := procCreatePatternBrush.Call(bitmap)
	return b
}

// othersMoved is called on the UI thread when another window has come to the front, been moved or is
// being minimized, any of which can leave the app's in sight.
var othersMoved = syscall.NewCallback(func(_, event, _, _, _, _, _ uintptr) uintptr {
	const foreground, moved, minimizing = 0x3, 0xB, 0x16
	if h := host; h.inSight != nil && (event == foreground || event == moved || event == minimizing) {
		h.Dispatch(h.inSight)
	}
	return 0
})

// watchOthers has othersMoved called until what it returns is.
func watchOthers() (stop func()) {
	const first, last = 0x3, 0x16
	hook, _, _ := procSetWinEventHook.Call(first, last, 0, othersMoved, 0, 0, 0)
	return func() { procUnhookWinEvent.Call(hook) }
}
