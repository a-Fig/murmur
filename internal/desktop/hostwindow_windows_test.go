package desktop

import (
	"testing"
	"unsafe"
)

// Win+D gives no warning before it minimizes the window, so the picture is taken as Windows moves it
// to where minimized windows are kept (#1664), and at no other move.
func TestToMinimizedIsTheMoveOffTheScreen(t *testing.T) {
	for _, c := range []struct {
		x, y  int32
		flags uint32
		want  bool
	}{
		{-32000, -32000, 0x8170, true}, // as logged on a GitHub runner, for Win+D and the minimize button alike
		{0, 0, 0x3, false},             // restored: no move or size
		{-32000, -32000, 0x3, false},   // already minimized, and only its place in the order changes
		{120, 80, 0, false},
		{-32000, 80, 0, false},
	} {
		pos := windowPos{x: c.x, y: c.y, cx: 884, cy: 601, flags: c.flags}
		if got := toMinimized(uintptr(unsafe.Pointer(&pos))); got != c.want {
			t.Errorf("toMinimized(%d, %d, %#x) = %t, want %t", c.x, c.y, c.flags, got, c.want)
		}
	}
	if toMinimized(0) {
		t.Error("no WINDOWPOS taken for a minimize")
	}
}
