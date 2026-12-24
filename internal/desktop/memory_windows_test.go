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
	field := regexp.MustCompile(`(?s)\ntype webview struct \{\r?\n[^}]*\n\t` + glazeField + `\s+uintptr\b`)
	if !field.MatchString(glazeSource(t)) {
		t.Fatalf("no webview struct with %s uintptr", glazeField)
	}
}

// destroy releases a reference glaze forgets. Once glaze releases it, that would be one too many,
// and could crash the app: destroy goes then.
func TestGlazeStillForgetsAReference(t *testing.T) {
	src := glazeSource(t)
	for what, want := range map[string]int{
		"GetCoreWebView2(&":              1, // gives a reference
		"cw.AddRef()":                    1, // adds one
		"asWebView2(w.webview2).Release": 1, // Destroy's
		"asWebView2(wv).Release":         0,
		"cw.Release":                     0,
	} {
		if got := strings.Count(src, what); got != want {
			t.Errorf("glaze has %q %d times, want %d: see whether it still forgets one", what, got, want)
		}
	}
}

// glazeSource is the pinned glaze's Windows code.
func glazeSource(t *testing.T) string {
	t.Helper()
	dir, err := exec.Command("go", "list", "-f", "{{.Dir}}", "github.com/crgimenes/glaze").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	files, _ := filepath.Glob(filepath.Join(strings.TrimSpace(string(dir)), "*_windows.go"))
	var all strings.Builder
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all.Write(src)
	}
	return all.String()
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
