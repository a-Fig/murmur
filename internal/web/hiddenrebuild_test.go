package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The harness runs the page's own showChange with stand-ins for what it calls, and prints what
// each case did.
const hiddenRebuildHarness = `
const vm = require("vm");
const fs = require("fs");
const run = (hidden) => {
  const ctx = { hidden, rebuilds: 0, titles: 0 };
  vm.createContext(ctx);
  vm.runInContext(
    "let last = 'old';\n" +
      "const pageHidden = () => hidden, render = () => { rebuilds++; }, tellTitle = () => { titles++; };\n" +
      fs.readFileSync(process.argv[2], "utf8") +
      "\nshowChange('new');",
    ctx,
  );
  return "rebuilds " + ctx.rebuilds + ", titles " + ctx.titles + ", last " + vm.runInContext("last", ctx);
};
console.log("shown: " + run(false));
console.log("hidden: " + run(true));
`

// A page nobody is looking at doesn't rebuild itself on every poll (#1405): each rebuild leaves its
// old elements for a collection that a hidden window may not run for days, which is how a window
// left open grew to over 3 GB. The title and the unread count still go out, and the signature the
// page last built stays, so the first poll after it is shown again rebuilds it.
func TestAHiddenPageDoesNotRebuildButStillTellsTheTitle(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	dir := t.TempDir()
	src, harness := filepath.Join(dir, "page.js"), filepath.Join(dir, "harness.js")
	for path, text := range map[string]string{
		src:     pageFunctions(t, "showChange"),
		harness: hiddenRebuildHarness,
	} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := exec.Command(node, harness, src).CombinedOutput()
	if err != nil {
		t.Fatalf("harness failed: %v\n%s", err, b)
	}
	// poll must go through it: a direct render() there is the rebuild every 15 s again.
	if poll := pageFunctions(t, "poll"); !strings.Contains(poll, "showChange(sig)") || strings.Contains(poll, "render()") {
		t.Errorf("poll must rebuild only through showChange, not call render itself:\n%s", poll)
	}
	got := string(b)
	for _, want := range []string{
		"shown: rebuilds 1, titles 0, last new",
		"hidden: rebuilds 0, titles 1, last old",
	} {
		if !strings.Contains(got, want+"\n") {
			t.Errorf("want %q in the harness output:\n%s", want, got)
		}
	}
}
