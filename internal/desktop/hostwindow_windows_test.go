package desktop

import (
	"testing"
	"unsafe"
)

// Win+D gives no warning before it minimizes the window, so the picture is taken as Windows moves it
// to where minimized windows are kept (#1664), and at no other move.
func TestMinimizingIsTheMoveOffTheScreen(t *testing.T) {
	for _, c := range []struct {
		x, y  int32
		flags uint32
		want  bool
	}{
		{-32000, -32000, 0x8170, true}, // as logged on a GitHub runner, for Win+D and the minimize button alike
		{0, 0, 0x3, false},             // restored: no move or size
		{120, 80, 0, false},
		{-32000, 80, 0, false},
	} {
		pos := windowPos{x: c.x, y: c.y, cx: 884, cy: 601, flags: c.flags}
		if got := minimizing(uintptr(unsafe.Pointer(&pos))); got != c.want {
			t.Errorf("minimizing(%d, %d) = %t, want %t", c.x, c.y, got, c.want)
		}
	}
}
