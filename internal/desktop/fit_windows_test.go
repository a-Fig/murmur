package desktop

import "testing"

func TestWithin(t *testing.T) {
	const w, h = 1280, 820
	at := func(x, y int32) rect { return rect{x, y, x + w, y + h} }
	for name, c := range map[string]struct{ win, work, want rect }{
		"fits":                       {at(78, 78), rect{0, 0, 1920, 1032}, at(78, 78)},
		"fits exactly":               {at(0, 0), rect{0, 0, w, h}, at(0, 0)},
		"screen too small":           {at(26, 26), rect{0, 0, 1024, 720}, rect{0, 0, 1024, 720}},
		"too short only":             {at(26, 26), rect{0, 0, 1366, 720}, rect{26, 0, 26 + w, 720}},
		"placed past the taskbar":    {at(52, 52), rect{0, 0, 1440, 852}, at(52, 32)},
		"taskbar on top":             {at(0, 0), rect{0, 48, 1024, 768}, rect{0, 48, 1024, 768}},
		"on a monitor to the left":   {at(-1000, 100), rect{-1920, 0, 0, 1032}, at(-1280, 100)},
		"small monitor to the right": {at(1946, 26), rect{1920, 0, 2944, 720}, rect{1920, 0, 2944, 720}},
	} {
		if got := within(c.win, c.work); got != c.want {
			t.Errorf("%s: %v in %v: %v, want %v", name, c.win, c.work, got, c.want)
		}
	}
}
