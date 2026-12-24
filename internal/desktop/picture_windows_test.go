package desktop

import (
	"bytes"
	"testing"
)

// What a picture's brush paints is the picture, packed or not, and only in a window of its size.
func TestThePictureIsPaintedAsItWasTaken(t *testing.T) {
	const w, h = 37, 11
	p := &picture{w: w, h: h, pixels: make([]byte, w*h*4)}
	for i := range p.pixels {
		if i%4 != 3 { // the fourth byte of each is unused
			p.pixels[i] = byte(i * 7)
		}
	}
	want := bytes.Clone(p.pixels)
	for range 2 {
		brush := p.brush(w, h)
		if brush == 0 {
			t.Fatalf("no brush, packed %t", p.packed)
		}
		bitmap, got := newBitmap(w, h)
		dc, _, _ := procCreateCompatibleDC.Call(0)
		old, _, _ := procSelectObject.Call(dc, bitmap)
		fill(dc, rect{0, 0, w, h}, brush)
		procGdiFlush.Call()
		for i := 3; i < len(got); i += 4 {
			got[i] = 0
		}
		if !bytes.Equal(got, want) {
			t.Errorf("painted otherwise, packed %t", p.packed)
		}
		procSelectObject.Call(dc, old)
		procDeleteDC.Call(dc)
		procDeleteObject.Call(bitmap)
		procDeleteObject.Call(brush)
		p.pack()
	}
	if p.brush(w+1, h) != 0 || (*picture)(nil).brush(w, h) != 0 {
		t.Error("a brush for a window of another size, or for no picture")
	}
	(*picture)(nil).pack()
}
