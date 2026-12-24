package web

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The desktop app paints ThemeGround where it has no page (#1663), so it must be what the page's
// own background is in each theme.
func TestThemeGroundIsStyleCSS(t *testing.T) {
	css, err := static.ReadFile("static/assets/style.css")
	if err != nil {
		t.Fatal(err)
	}
	text := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(css), "")
	backgrounds := map[string]string{}
	for _, m := range regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`).FindAllStringSubmatch(text, -1) {
		selector, body := m[1], m[2]
		v := regexp.MustCompile(`--background:\s*([^;]+);`).FindStringSubmatch(body)
		if v == nil || !strings.Contains(selector, ":root") {
			continue
		}
		themes := regexp.MustCompile(`data-theme="(\w+)"`).FindAllStringSubmatch(selector, -1)
		if len(themes) == 0 { // the default, which Dark is
			backgrounds["dark"] = v[1]
		}
		for _, th := range themes {
			backgrounds[th[1]] = v[1] // a later rule wins, as in the browser
		}
	}
	for theme := range themeGrounds {
		if !validTheme(theme) {
			t.Errorf("ThemeGround has %q, which isn't a theme", theme)
		}
	}
	for _, theme := range []string{"dark", "dim", "light", "sky", "night", "day"} {
		css, ok := backgrounds[theme]
		if !ok {
			t.Errorf("no --background for %q in style.css", theme)
			continue
		}
		want, ok := cssColour(css)
		if !ok {
			t.Errorf("%s: can't read style.css's %q", theme, css)
			continue
		}
		if got, ok := ThemeGround(theme); !ok || got != want {
			t.Errorf("ThemeGround(%q) = %v, %v; style.css has %s = %v", theme, got, ok, css, want)
		}
	}
	if got, _ := ThemeGround(""); got != themeGrounds["dim"] {
		t.Errorf(`ThemeGround("") = %v, want Dim's, the default`, got)
	}
	if got, _ := ThemeGround("murmur"); got != themeGrounds["dim"] {
		t.Errorf(`ThemeGround("murmur") = %v, want Dim's, which replaced it`, got)
	}
	if _, ok := ThemeGround("neon"); ok {
		t.Error("a theme this build doesn't know has a ground")
	}
}

// cssColour reads #rgb, #rrggbb and a grey in oklch, the forms style.css uses for --background.
func cssColour(s string) ([3]byte, bool) {
	s = strings.TrimSpace(s)
	if hex, ok := strings.CutPrefix(s, "#"); ok {
		if len(hex) == 3 {
			hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
		}
		n, err := strconv.ParseUint(hex, 16, 32)
		if err != nil || len(hex) != 6 {
			return [3]byte{}, false
		}
		return [3]byte{byte(n >> 16), byte(n >> 8), byte(n)}, true
	}
	m := regexp.MustCompile(`^oklch\(([\d.]+)% 0 0\)$`).FindStringSubmatch(s)
	if m == nil {
		return [3]byte{}, false
	}
	l, _ := strconv.ParseFloat(m[1], 64)
	linear := math.Pow(l/100, 3) // a grey: OKLab's l, m and s are all L, cubed, and so is each of red, green and blue
	srgb := 1.055*math.Pow(linear, 1/2.4) - 0.055
	v := byte(math.Round(srgb * 255))
	return [3]byte{v, v, v}, true
}
