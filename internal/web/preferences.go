package web

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
)

const PreferencesFile = "page-preferences.json"

// Preferences holds the page choices shared by the browser and the desktop app.
// An absent field can still be filled from a page's old localStorage.
type Preferences struct {
	Theme      string `json:"theme,omitempty"`
	OnlyMine   *bool  `json:"onlyMine,omitempty"`
	TagsFolded *bool  `json:"tagsFolded,omitempty"`
	HideStar   *bool  `json:"hideStar,omitempty"`
}

func (p Preferences) theme() string { return cmp.Or(p.Theme, "dim") }

// DarkFrame is the color scheme the desktop window uses before the page loads.
func DarkFrame(theme string) bool {
	return theme != "light" && theme != "sky" && theme != "day"
}

// ThemeGround is the theme's page background (style.css's --background), red, green and blue: what
// the desktop window shows where it has no page in that theme to show. false: a theme this build
// doesn't know.
func ThemeGround(theme string) ([3]byte, bool) {
	ground, ok := themeGrounds[cmp.Or(migrateTheme(theme), "dim")]
	return ground, ok
}

var themeGrounds = map[string][3]byte{
	"dark":  {0x00, 0x00, 0x00},
	"dim":   {0x2a, 0x2c, 0x32},
	"light": {252, 252, 252}, // oklch(99.2% 0 0)
	"sky":   {0xf4, 0xf8, 0xfd},
	"night": {0x0b, 0x13, 0x21},
	"day":   {0xff, 0xfc, 0xef},
}

func validTheme(theme string) bool {
	switch theme {
	case "", "dark", "dim", "light", "sky", "night", "day":
		return true
	}
	return false
}

// migrateTheme maps removed themes to their replacement; unknown themes stay unknown.
func migrateTheme(theme string) string {
	if theme == "murmur" {
		return "dim"
	}
	return theme
}

// ReadPreferences reads the clone's filters and any theme saved by an older build.
func ReadPreferences(dir string) (Preferences, error) {
	var p Preferences
	b, err := os.ReadFile(filepath.Join(dir, PreferencesFile))
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		// The next successful change replaces the unreadable file with valid preferences.
		return Preferences{}, err
	}
	p.Theme = migrateTheme(p.Theme)
	if !validTheme(p.Theme) {
		// Keep the other choices if a newer version saved a theme this build lacks.
		p.Theme = ""
	}
	return p, nil
}

// WithPreferences sets the initial preferences and their disk writer before serving the page.
// Without a writer, as on the devserver, changes last for the lifetime of the server.
func (s *Server) WithPreferences(p Preferences, themePath string, save func(Preferences) error) error {
	p.Theme = migrateTheme(p.Theme)
	s.preferences, s.savePreferences, s.themePath = p, save, themePath
	if themePath != "" && p.Theme != "" {
		_, err := saveTheme(themePath, p.Theme, true)
		if err == nil {
			s.preferences.Theme = ""
		}
		return err
	}
	return nil
}

func (s *Server) currentPreferences() Preferences {
	s.prefMu.Lock()
	defer s.prefMu.Unlock()
	p := s.preferences
	if s.themePath != "" {
		shared, _ := ReadTheme(s.themePath)
		p.Theme = cmp.Or(shared, p.Theme)
		p.HideStar = cmp.Or(readHideStar(s.themePath), p.HideStar)
	}
	return p
}

func (s *Server) getPreferences(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.currentPreferences())
}

// PATCH changes only the named choices. POST imports old local choices only where the daemon
// has none, so opening an older browser profile cannot undo a choice made in the app.
func (s *Server) updatePreferences(w http.ResponseWriter, r *http.Request) {
	var p Preferences
	if err := readJSON(w, r, &p); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	importing := r.Method == http.MethodPost
	if importing {
		p.Theme = migrateTheme(p.Theme)
	}
	if !validTheme(p.Theme) {
		writeError(w, http.StatusBadRequest, "unknown theme")
		return
	}
	s.prefMu.Lock()
	defer s.prefMu.Unlock()
	var shared string
	if s.themePath != "" {
		if p.Theme == "" {
			shared, _ = ReadTheme(s.themePath)
		} else {
			var err error
			shared, err = saveTheme(s.themePath, p.Theme, importing)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "couldn't save page preferences")
				return
			}
		}
	}
	var hideStar *bool
	if s.themePath != "" {
		// An import fills the shared choice only when no clone has made one, like the theme.
		if p.HideStar != nil && (!importing || readHideStar(s.themePath) == nil) {
			if err := saveHideStar(s.themePath, *p.HideStar); err != nil {
				writeError(w, http.StatusInternalServerError, "couldn't save page preferences")
				return
			}
		}
		hideStar = readHideStar(s.themePath)
		p.HideStar = nil // the shared file holds it, not the clone's preferences
	}
	was := s.preferences
	next := Preferences{cmp.Or(p.Theme, was.Theme), cmp.Or(p.OnlyMine, was.OnlyMine), cmp.Or(p.TagsFolded, was.TagsFolded), cmp.Or(p.HideStar, was.HideStar)}
	if importing {
		next = Preferences{cmp.Or(was.Theme, p.Theme), cmp.Or(was.OnlyMine, p.OnlyMine), cmp.Or(was.TagsFolded, p.TagsFolded), cmp.Or(was.HideStar, p.HideStar)}
	}
	if s.themePath != "" {
		// Keep an old clone theme on disk until the shared file can take it.
		next.Theme = was.Theme
		if shared != "" || p.Theme != "" {
			next.Theme = ""
		}
	}
	if next != was && s.savePreferences != nil {
		if err := s.savePreferences(next); err != nil {
			writeError(w, http.StatusInternalServerError, "couldn't save page preferences")
			return
		}
	}
	s.preferences = next
	next.Theme = cmp.Or(shared, next.Theme)
	next.HideStar = cmp.Or(hideStar, next.HideStar)
	writeJSON(w, next)
}
