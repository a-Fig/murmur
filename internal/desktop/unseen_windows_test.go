package desktop

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestCovered(t *testing.T) {
	r := rect{100, 100, 200, 200}
	for name, c := range map[string]struct {
		by   []rect
		want bool
	}{
		"nothing":               {nil, false},
		"the same place":        {[]rect{r}, true},
		"a bigger one":          {[]rect{{0, 0, 300, 300}}, true},
		"beside":                {[]rect{{200, 100, 300, 200}}, false},
		"a line short":          {[]rect{{100, 100, 200, 199}}, false},
		"inside":                {[]rect{{120, 120, 180, 180}}, false},
		"two halves":            {[]rect{{0, 0, 150, 300}, {150, 0, 300, 300}}, true},
		"halves with a gap":     {[]rect{{0, 0, 149, 300}, {150, 0, 300, 300}}, false},
		"four corners, no more": {[]rect{{90, 90, 149, 149}, {151, 90, 210, 149}, {90, 151, 149, 210}, {151, 151, 210, 210}}, false},
		"a hole filled":         {[]rect{{0, 0, 300, 120}, {0, 180, 300, 300}, {0, 0, 120, 300}, {180, 0, 300, 300}, {110, 110, 190, 190}}, true},
	} {
		if got := covered(r, c.by); got != c.want {
			t.Errorf("%s: %t, want %t", name, got, c.want)
		}
	}
}

// A window something may show through doesn't hide the app's.
func TestOpaque(t *testing.T) {
	const popup, visible, caption, noActivate = 0x80000000, 0x10000000, 0xC00000, 0x08000000
	class, _ := windows.UTF16PtrFromString("Static")
	for name, c := range map[string]struct {
		style, ex uintptr
		want      bool
	}{
		"an ordinary window":           {popup | visible | caption, 0, true},
		"one with no title bar":        {popup | visible, 0, true},
		"a hidden one":                 {popup | caption, 0, false},
		"a layered one":                {popup | visible, 0x80000, false},
		"one clicks go through":        {popup | visible, 0x20, false},
		"a tool's overlay":             {popup | visible, 0x80, false},
		"a composed overlay":           {popup | visible, 0x200000, false},
		"a composed window, titled":    {popup | visible | caption, 0x200000, true},
		"a composed and layered title": {popup | visible | caption, 0x280000, false},
	} {
		w, _, err := procCreateWindowExW.Call(c.ex|noActivate, uintptr(unsafe.Pointer(class)), 0, c.style, 0, 0, 1, 1, 0, 0, 0, 0)
		if w == 0 {
			t.Fatal(err)
		}
		if got := opaque(w); got != c.want {
			t.Errorf("%s: %t, want %t", name, got, c.want)
		}
		procDestroyWindow.Call(w)
	}
}
