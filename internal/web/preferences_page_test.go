package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The harness loads the page's preferences in a browser that still has a theme and a filter from
// before #942, against a daemon whose import (the POST) is refused, with read (the GET) working or
// not, or isn't answered at all.
const preferencesHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
async function load(getWorks, answers = true) {
  const store = new Map([["Murmur:theme", "sky"], ["Murmur:only-mine", "0"]]);
  const calls = [];
  const ctx = {
    NAME: "Murmur",
    THEMES: [["dim"], ["sky"], ["light"]],
    legacyKeys: { theme: ":theme", onlyMine: ":only-mine", tagsFolded: ":tags-folded" },
    localStorage: { getItem: (k) => store.get(k) ?? null, removeItem: (k) => store.delete(k) },
    document: { documentElement: { dataset: { theme: "sky" } } },
    AbortSignal,
    AuthError: class extends Error {},
    deny: () => calls.push("deny"),
    tokenEra: 1,
    initialTheme: "dim",
    theme: "sky",
    onlyMine: false,
    tagsFolded: false,
    api: async (path, init = {}) => {
      const method = init.method || "GET";
      calls.push(method);
      if (!answers) throw new Error("The operation timed out.");
      if (method === "POST" || !getWorks) throw Object.assign(new Error("couldn't save page preferences"), { status: 500 });
      return { theme: "light", onlyMine: true };
    },
  };
  vm.createContext(ctx);
  vm.runInContext(src + "\nthis.loadPreferences = loadPreferences;", ctx);
  await ctx.loadPreferences(1);
  return [calls.join(","), "onlyMine=" + ctx.onlyMine, "tagsFolded=" + ctx.tagsFolded, "theme=" + ctx.theme + "/" + ctx.document.documentElement.dataset.theme,
    "kept=" + [...store.keys()].join(",")].join(" ");
}
(async () => {
  console.log("the read works: " + (await load(true)));
  console.log("the read fails: " + (await load(false)));
  console.log("no answer: " + (await load(true, false)));
  const migrated = {
    NAME: "Murmur",
    THEMES: [["dark"], ["dim"], ["light"], ["sky"], ["night"], ["day"]],
    legacyKeys: { theme: ":theme", onlyMine: ":only-mine", tagsFolded: ":tags-folded" },
    localStorage: { getItem: (k) => (k === "Murmur:theme" ? "murmur" : null) },
  };
  vm.createContext(migrated);
  vm.runInContext(src + "\nthis.legacyPreferences = legacyPreferences;", migrated);
  console.log("legacy murmur: " + JSON.stringify(migrated.legacyPreferences()));
})();
`

// When the import of a browser's old choices fails, the page still reads what the clone has saved,
// so a stale filter in the browser doesn't hide it for that load, and it keeps the old keys, the
// theme's with them, for the next load to import (#999). If the read fails too, the browser's old
// choices stand in, as before. A daemon that didn't answer the import isn't asked a second time.
func TestAFailedImportStillReadsTheSavedPreferences(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	src := write("page.js", pageFunctions(t, "legacyPreferences", "loadPreferences"))
	b, err := exec.Command(node, write("harness.js", preferencesHarness), src).CombinedOutput()
	if err != nil {
		t.Fatalf("the harness: %v\n%s", err, b)
	}
	got := strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))
	want := "the read works: POST,GET onlyMine=true tagsFolded=false theme=light/light kept=Murmur:theme,Murmur:only-mine\n" +
		"the read fails: POST,GET onlyMine=false tagsFolded=false theme=sky/sky kept=Murmur:theme,Murmur:only-mine\n" +
		"no answer: POST onlyMine=false tagsFolded=false theme=sky/sky kept=Murmur:theme,Murmur:only-mine\n" +
		`legacy murmur: {"theme":"dim"}`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// The theme preview (#1131) is a frame that loads the page's own stylesheet under the page's content
// policy, so its markup can't carry what the policy blocks, and the frame can't run script.
func TestThemePeekFrameStaysInsidePolicy(t *testing.T) {
	b, err := static.ReadFile("static/assets/themepeek.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, bad := range []string{" style=", "<style", "<script", "allow-scripts", "innerHTML"} {
		if strings.Contains(src, bad) {
			t.Errorf("themepeek.js contains %q, which the frame's policy or its purpose rules out", bad)
		}
	}
	if !strings.Contains(src, `"sandbox", "allow-same-origin"`) {
		t.Error("the preview frame should be sandboxed with allow-same-origin only")
	}
	prefs, err := static.ReadFile("static/assets/preferences.js")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(prefs), "showTheme") {
		t.Error("pointing at a theme must not change the page's own theme")
	}
}
