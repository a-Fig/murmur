package web

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// pageSource returns the page's scripts, every module under assets, as one text. No two modules
// declare the same top-level name, so a declaration is found in whichever one holds it.
func pageSource(t *testing.T) string {
	t.Helper()
	files, err := fs.Glob(static, "static/assets/*.js")
	if err != nil || len(files) == 0 {
		t.Fatalf("no page scripts: %v", err)
	}
	var all []string
	for _, f := range files {
		b, err := static.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, strings.ReplaceAll(string(b), "\r\n", "\n"))
	}
	return strings.Join(all, "\n")
}

// pageFunctions returns the source of these top-level declarations in the page's scripts: each
// starts a line ("function x(", "async function x(", "class x ", "const x =") and a function or
// class ends at the first line that is only "}".
func pageFunctions(t *testing.T, names ...string) string {
	t.Helper()
	src := pageSource(t)
	var out []string
	for _, n := range names {
		found := false
		for _, lead := range []string{"function " + n + "(", "async function " + n + "(", "class " + n + " ", "const " + n + " ="} {
			i := strings.Index(src, "\n"+lead)
			if i < 0 {
				continue
			}
			rest := src[i+1:]
			end := strings.Index(rest, "\n")
			if !strings.HasPrefix(lead, "const ") || strings.HasSuffix(rest[:end], "{") {
				end = strings.Index(rest, "\n}\n") + 2
			}
			out = append(out, rest[:end])
			found = true
			break
		}
		if !found {
			t.Fatalf("the page has no top-level %s", n)
		}
	}
	return strings.Join(out, "\n")
}

// runPage runs harness, a Node script, with the page's own declarations named as the file in
// process.argv[2], and returns the lines it printed. Without node the test is skipped. A harness
// that fails, or runs past 30 seconds (one that awaits a promise nothing settles), fails the test.
func runPage(t *testing.T, harness string, names ...string) []string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	dir := t.TempDir()
	src, script := filepath.Join(dir, "page.js"), filepath.Join(dir, "harness.js")
	for path, text := range map[string]string{src: pageFunctions(t, names...), script: harness} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, node, script, src).CombinedOutput()
	if err != nil {
		t.Fatalf("the harness: %v\n%s", err, b)
	}
	return strings.Split(strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n")), "\n")
}

// wantLines fails the test unless got is want, line for line.
func wantLines(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("the harness printed\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d:\n got %s\nwant %s", i, got[i], want[i])
		}
	}
}
