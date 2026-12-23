package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/crgimenes/glaze"
)

// lowMemory reads a field glaze doesn't export, and would only log it if an upgrade moved the
// field, so the pinned glaze is checked here.
func TestGlazeStillKeepsItsWebViewWhereLowMemoryLooks(t *testing.T) {
	dir, err := exec.Command("go", "list", "-f", "{{.Dir}}", "github.com/crgimenes/glaze").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	files, _ := filepath.Glob(filepath.Join(strings.TrimSpace(string(dir)), "*_windows.go"))
	field := regexp.MustCompile(`(?s)\ntype webview struct \{\r?\n[^}]*\n\t` + glazeField + `\s+uintptr\b`)
	for _, f := range files {
		if src, err := os.ReadFile(f); err == nil && field.Match(src) {
			return
		}
	}
	t.Fatalf("no webview struct with %s uintptr in %q", glazeField, files)
}

func TestLowMemoryRefusesAWebViewItCannotRead(t *testing.T) {
	type moved struct{ glaze.WebView }
	type closed struct {
		glaze.WebView
		webview2 uintptr
	}
	for _, w := range []glaze.WebView{nil, &moved{}, moved{}, &closed{}} {
		if _, err := coreWebView2(w); err == nil {
			t.Errorf("%T was read", w)
		}
	}
	n := &winNative{w: &moved{}}
	n.lowMemory(true)
	if !n.noLow {
		t.Error("it would be tried, and logged, again")
	}
}
