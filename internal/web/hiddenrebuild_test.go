package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The harness runs the page's own showChange, and pageHidden as the page has it, with stand-ins for
// what they call. Each case is a list of polls: "A" is a poll whose signature is A, with the page
// hidden (h) or shown (s) and, for the desktop app, in front (f) or behind other windows (b), and
// minimized (m) or not (n) as the app last said. "restore" is the app saying it was restored. It
// prints what the polls did: R for a rebuild, T for the title and the app's unread count passed on,
// M for markOpenRead, P for a poll started.
const hiddenRebuildHarness = `
const vm = require("vm");
const fs = require("fs");
const run = (polls) => {
  const ctx = { document: { hidden: false }, ui: { appFront: true, minimized: false, token: "t", conn: "ok" }, log: [] };
  vm.createContext(ctx);
  vm.runInContext(
    "let last = '', built = false;\n" +
      "const poll = () => log.push('P'), render = () => log.push('R'), tellTitle = () => log.push('T'), markOpenRead = () => log.push('M');\n" +
      fs.readFileSync(process.argv[2], "utf8") +
      "\nthis.poll = (sig, hidden, front, min) => { document.hidden = hidden; ui.appFront = front; if (min !== undefined) ui.minimized = min; showChange(sig); };\n" +
      "this.restore = () => appSaysMinimized(false);\n" +
      "this.restart = () => { last = ''; built = false; };",
    ctx,
  );
  for (const p of polls) {
    if (p === "restart") ctx.restart();
    else if (p === "restore") ctx.restore();
    else ctx.poll(p[0], p[1] === "h", p[2] !== "b", p[3] === "m" ? true : p[3] === "n" ? false : undefined);
  }
  const out = ctx.log.join("");
  ctx.log.length = 0;
  return out;
};
const cases = {
  "shown, a change": [["A", "s"], ["B", "s"], ["B", "s"]],
  "hidden after the first build": [["A", "s"], ["B", "h"], ["C", "h"]],
  "shown again, data as it was while hidden": [["A", "s"], ["B", "h"], ["B", "s"], ["B", "s"]],
  "loaded hidden": [["A", "h"], ["B", "h"], ["B", "s"]],
  "visible window behind others": [["A", "s", "b"], ["B", "s", "b"], ["C", "s", "b"]],
  "new token, hidden": [["A", "s"], ["B", "h"], "restart", ["C", "h"], ["D", "h"]],
  "minimized, document still visible": [["A", "s", "f", "n"], ["B", "s", "f", "m"], ["C", "s", "f", "m"]],
  "minimized and behind": [["A", "s", "f", "n"], ["B", "s", "b", "m"]],
  "restored": [["A", "s", "f", "n"], ["B", "s", "f", "m"], "restore", ["B", "s", "f", "n"]],
  "restored, data as it was": [["A", "s", "f", "n"], ["A", "s", "f", "m"], "restore", ["A", "s", "f", "n"]],
  "loaded minimized": [["A", "s", "f", "m"], ["B", "s", "f", "m"]],
  "never told": [["A", "s"], ["B", "s"], ["C", "s"]],
};
for (const [name, polls] of Object.entries(cases)) console.log(name + ": " + run(polls));
`

// A page nobody is looking at doesn't rebuild itself on every poll (#1410): each rebuild leaves its
// old elements to build up until the browser collects them. The title and the unread count still go
// out, and the signature the page last built stays, so the first poll after it is shown again
// rebuilds it. Only the browser's own word that the page is hidden, or the app's that its window is
// minimized, counts: a window that is visible but isn't in front still shows what it is given.
func TestAHiddenPageDoesNotRebuildButStillTellsTheTitle(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	dir := t.TempDir()
	src, harness := filepath.Join(dir, "page.js"), filepath.Join(dir, "harness.js")
	for path, text := range map[string]string{
		// pageHidden is the page's own, which says a window behind others is hidden: showChange
		// must not ask it.
		src:     pageFunctions(t, "pageHidden", "showChange", "appSaysMinimized"),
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
		"shown, a change: RR",
		// The first build, then two polls that have only the title and markOpenRead to do, as a
		// render's queued markOpenRead was.
		"hidden after the first build: RTMTM",
		"shown again, data as it was while hidden: RTMR",
		"loaded hidden: RTMR",
		"visible window behind others: RRR",
		"new token, hidden: RTMRTM",
		// Minimized with the document still visible: built once, then no rebuilds, in front or not.
		"minimized, document still visible: RTMTM",
		"minimized and behind: RTM",
		// Restored: the page forgets what it built and polls, and that poll rebuilds even with the
		// data as it was.
		"restored: RTMPR",
		"restored, data as it was: RPR",
		"loaded minimized: RTM",
		// Told nothing, it rebuilds as it always did.
		"never told: RRR",
	} {
		if !strings.Contains(got, want+"\n") {
			t.Errorf("want %q in the harness output:\n%s", want, got)
		}
	}
}
