package desktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/a-Fig/murmur/internal/web"
)

// A window that comes back after the theme was changed elsewhere shows the new theme's colour, not a
// picture of the old one (#1663).
func TestTheWindowComesBackInTheNewTheme(t *testing.T) {
	theme := "dim"
	was := themeNow
	themeNow = func() string { return theme }
	t.Cleanup(func() { themeNow = was })
	dim, _ := web.ThemeGround("dim")
	light, _ := web.ThemeGround("light")

	asleep := func() *hostWindow {
		h := &hostWindow{colourTheme: noTheme}
		h.setColour(dim)
		h.last = &picture{theme: themeNow()}
		return h
	}

	theme = "dim"
	h := asleep()
	h.checkTheme()
	if h.last == nil || h.colour != dim {
		t.Errorf("the theme is the same, and the picture went or the colour changed: %v %v", h.last, h.colour)
	}
	theme = "" // the default, which is Dim
	h.checkTheme()
	if h.last == nil || h.colour != dim {
		t.Error("no theme file is Dim, and was taken for a change")
	}

	theme = "dim"
	h = asleep()
	theme = "light"
	h.checkTheme()
	if h.last != nil || h.colour != light {
		t.Errorf("changed to Light: picture %v, colour %v, want none and %v", h.last, h.colour, light)
	}

	// A picture from before the change, as of a window minimized before it, while the page took it
	// before it slept.
	theme = "dim"
	h = asleep()
	theme = "light"
	h.setColour(light)
	h.checkTheme()
	if h.last != nil || h.colour != light {
		t.Errorf("a picture older than the change: picture %v, colour %v", h.last, h.colour)
	}

	theme = "dim"
	h = asleep()
	theme = noTheme
	h.checkTheme()
	if h.last == nil || h.colour != dim {
		t.Error("a theme file that can't be read was taken for a change")
	}

	theme = "dim"
	h = asleep()
	theme = "neon" // a newer build's
	h.checkTheme()
	if h.last != nil || h.colour != dim {
		t.Errorf("a theme this build doesn't know: the picture should go and the colour stay, got %v %v", h.last, h.colour)
	}
}

func TestThemeNowReadsTheSharedFile(t *testing.T) {
	was := themeFile
	t.Cleanup(func() { themeFile = was })
	dir := t.TempDir()
	themeFile = filepath.Join(dir, "theme")
	if got := themeNow(); got != "" {
		t.Errorf("no file: %q, want the default", got)
	}
	if err := os.WriteFile(themeFile, []byte("light\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := themeNow(); got != "light" {
		t.Errorf("got %q, want light", got)
	}
	themeFile = dir // can't be read as a file
	if got := themeNow(); got != noTheme {
		t.Errorf("a directory: %q, want noTheme", got)
	}
	themeFile = ""
	if got := themeNow(); got != noTheme {
		t.Errorf("no config directory: %q, want noTheme", got)
	}
}
