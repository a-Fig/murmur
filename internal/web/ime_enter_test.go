package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The harness builds the composer from the page's own code and sends its textarea keydowns.
// What stands in for the browser is a textarea that remembers its listeners and a media query.
const imeEnterHarness = `
const vm = require("vm");
const fs = require("fs");
const key = (extra) => Object.assign({ key: "Enter", shiftKey: false, isComposing: false, keyCode: 13, preventDefault() { this.prevented = true; } }, extra);
const run = (narrow, event) => {
  let sent = 0;
  const ctx = {
    NARROW: { matches: narrow },
    fit: () => {}, attach: () => {},
    document: { createElement: () => ({ style: {}, dataset: {}, addEventListener() {} }) },
  };
  vm.createContext(ctx);
  vm.runInContext("let composing = false;\n" + fs.readFileSync(process.argv[2], "utf8") + "\nthis.el = composerFor('k', () => { sent++; }, () => {});", Object.assign(ctx, { sent: 0 }));
  ctx.el.onkeydown(event);
  return (vm.runInContext("sent", ctx)) + (event.prevented ? " prevented" : " left alone");
};
const cases = {
  "plain Enter": [false, key()],
  "Shift+Enter": [false, key({ shiftKey: true })],
  "Enter while composing": [false, key({ isComposing: true, keyCode: 229 })],
  "Enter that accepted a suggestion (WebKit)": [false, key({ keyCode: 229 })],
  "plain Enter on a narrow screen": [true, key()],
};
for (const [name, [narrow, ev]] of Object.entries(cases)) console.log(name + ": " + run(narrow, ev));
`

// Pressing Enter to accept an input method's suggestion must not send the message (#1377). WebKit
// sends that keydown after the composition has ended, so isComposing is false and only keyCode
// 229 tells it from a real Enter.
func TestComposerEnterThatAcceptsAnInputMethodSuggestionSendsNothing(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	dir := t.TempDir()
	src, harness := filepath.Join(dir, "page.js"), filepath.Join(dir, "harness.js")
	for path, text := range map[string]string{
		src:     pageFunctions(t, "committing", "composers", "composerFor"),
		harness: imeEnterHarness,
	} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := exec.Command(node, harness, src).CombinedOutput()
	if err != nil {
		t.Fatalf("harness failed: %v\n%s", err, b)
	}
	got := string(b)
	for _, want := range []string{
		"plain Enter: 1 prevented",
		"Shift+Enter: 0 left alone",
		"Enter while composing: 0 left alone",
		"Enter that accepted a suggestion (WebKit): 0 left alone",
		"plain Enter on a narrow screen: 0 left alone",
	} {
		if !strings.Contains(got, want+"\n") {
			t.Errorf("want %q in the harness output:\n%s", want, got)
		}
	}
}
