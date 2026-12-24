package desktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/a-Fig/murmur/internal/web"
)

// A window that comes back after the theme was changed elsewhere shows the new theme's colour, not a
// picture of the old one (#1663). What it shows is of the page's theme as it was let go, which can
// already be behind the file: a page out of sight doesn't take a new theme.
func TestTheWindowComesBackInTheNewTheme(t *testing.T) {
	file := "dim"
	was := themeNow
	themeNow = func() string { return file }
	t.Cleanup(func() { themeNow = was })
	dim, _ := web.ThemeGround("dim")
	light, _ := web.ThemeGround("light")

	asleep := func(page string) *hostWindow {
		h := &hostWindow{shownTheme: noTheme, last: &picture{}}
		h.setColour(dim, page)
		return h
	}

	file = "dim"
	h := asleep("dim")
	if h.checkTheme() || h.last == nil || h.colour != dim {
		t.Errorf("the theme is the same, and the picture went or the colour changed: %v %v", h.last, h.colour)
	}

	h = asleep("dim")
	file = "light"
	if !h.checkTheme() || h.last != nil || h.colour != light {
		t.Errorf("changed to Light while asleep: picture %v, colour %v, want none and %v", h.last, h.colour, light)
	}
	if h.checkTheme() {
		t.Error("the same change was seen twice")
	}

	// Changed while the window was behind, before the page was let go: the page still had Dim.
	file = "light"
	h = asleep("dim")
	if !h.checkTheme() || h.last != nil || h.colour != light {
		t.Errorf("changed before the page was let go: picture %v, colour %v", h.last, h.colour)
	}

	h = asleep("dim")
	file = noTheme
	if h.checkTheme() || h.last == nil {
		t.Error("a theme file that can't be read was taken for a change")
	}

	file = "light"
	h = asleep("") // a page that didn't say, from before #1663
	if h.checkTheme() || h.last == nil {
		t.Error("a page that didn't say its theme lost its picture")
	}

	h = asleep("dim")
	h.WebView = &fakeView{} // awake: what it shows is the page
	file = "light"
	h.retheme()
	if h.last == nil {
		t.Error("retheme acted on a window with its page")
	}
}

func TestThemeNowReadsTheSharedFile(t *testing.T) {
	was := themeFile
	t.Cleanup(func() { themeFile = was })
	dir := t.TempDir()
	themeFile = filepath.Join(dir, "theme")
	for content, want := range map[string]string{
		"light\r\n": "light",
		"murmur\n":  "murmur", // an old name for Dim, which ThemeGround knows
		"":          noTheme,  // the page's theme is then the clone's own, or the default
		"neon\n":    noTheme,  // a newer build's, which this one's page doesn't show
	} {
		if err := os.WriteFile(themeFile, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := themeNow(); got != want {
			t.Errorf("%q: got %q, want %q", content, got, want)
		}
	}
	os.Remove(themeFile)
	if got := themeNow(); got != noTheme {
		t.Errorf("no file: %q, want noTheme", got)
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
