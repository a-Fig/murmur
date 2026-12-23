package desktop

import (
	"errors"
	"fmt"
	"log"
	"reflect"
	"syscall"
	"unsafe"

	"github.com/crgimenes/glaze"
	"golang.org/x/sys/windows"
)

// lowMemory sets WebView2's memory target. At low, its processes hand the memory they aren't using
// back to Windows, and the page goes on running, polling and notifying. A runtime too old to have
// the target only goes on holding the memory.
func (n *winNative) lowMemory(low bool) {
	if n.noLow {
		return
	}
	if err := setLowMemory(n.w, low); err != nil {
		log.Printf("memory target: %v", err)
		n.noLow = true
	}
}

func setLowMemory(w glaze.WebView, low bool) error {
	view, err := coreWebView2(w)
	if err != nil {
		return err
	}
	const (
		queryInterface            = 0
		release                   = 2
		putMemoryUsageTargetLevel = 120
	)
	iid, _ := windows.GUIDFromString("{6921F954-79B0-437F-A997-C85811897C68}") // ICoreWebView2_19
	var view19 unsafe.Pointer
	if hr, _, _ := syscall.SyscallN((*(**[3]uintptr)(view))[queryInterface], uintptr(view), uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&view19))); int32(hr) < 0 || view19 == nil {
		return fmt.Errorf("this WebView2 runtime has none: HRESULT 0x%08X", uint32(hr))
	}
	vtbl := *(**[putMemoryUsageTargetLevel + 1]uintptr)(view19)
	defer syscall.SyscallN(vtbl[release], uintptr(view19))
	var level uintptr // COREWEBVIEW2_MEMORY_USAGE_TARGET_LEVEL: 0 is normal, 1 is low
	if low {
		level = 1
	}
	if hr, _, _ := syscall.SyscallN(vtbl[putMemoryUsageTargetLevel], uintptr(view19), level); int32(hr) < 0 {
		return fmt.Errorf("HRESULT 0x%08X", uint32(hr))
	}
	return nil
}

// coreWebView2 is the window's ICoreWebView2, which glaze keeps in a field of its own and gives no
// way to ask for. A glaze that has moved it gets an error here, not a wild pointer.
func coreWebView2(w glaze.WebView) (unsafe.Pointer, error) {
	if h, ok := w.(*hostWindow); ok {
		w = h.WebView
	}
	v := reflect.ValueOf(w)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return nil, fmt.Errorf("glaze's web view is a %T", w)
	}
	f := v.Elem().FieldByName(glazeField)
	if !f.IsValid() || f.Kind() != reflect.Uintptr {
		return nil, fmt.Errorf("glaze's web view has no %s", glazeField)
	}
	p := uintptr(f.Uint())
	if p == 0 {
		return nil, errors.New("the web view is closed")
	}
	return *(*unsafe.Pointer)(unsafe.Pointer(&p)), nil
}

const glazeField = "webview2"

// destroy destroys w and releases the reference to its ICoreWebView2 that glaze forgets: glaze has
// two, one from GetCoreWebView2 and one it adds, and releases one. What that kept was two handles or
// so for each web view the app let go (2026-12-23).
func destroy(w glaze.WebView) {
	view, err := coreWebView2(w)
	w.Destroy()
	if err == nil {
		release(view)
	}
}
