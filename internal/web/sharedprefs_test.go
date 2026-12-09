package web

import "testing"

// The harness runs the page's preference code against a daemon whose shared choices another clone's
// page changes, and counts renders.
const sharedPrefsHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
function page(answer) {
  const ctx = {
    document: { documentElement: { dataset: { theme: "dim" } } },
    AbortSignal,
    AuthError: class extends Error {},
    deny: () => {},
    tokenEra: 1,
    ui: { preferenceError: "" },
    theme: "dim",
    starHidden: false,
    pendingWrites: 0,
    savesStarted: 0,
    preferenceWrites: Promise.resolve(),
    renders: 0,
    gets: 0,
    render: () => ctx.renders++,
    api: async (path, init = {}) => {
      if ((init.method || "GET") === "GET") ctx.gets++;
      return answer(init);
    },
  };
  vm.createContext(ctx);
  vm.runInContext(src, ctx);
  return ctx;
}
const show = (c) => "theme=" + c.theme + "/" + c.document.documentElement.dataset.theme + " hideStar=" + c.starHidden + " renders=" + c.renders + " gets=" + c.gets;
(async () => {
  let c = page(() => ({ theme: "light", hideStar: true }));
  await c.refreshPreferences();
  console.log("back in view: " + show(c));
  await c.refreshPreferences();
  console.log("again, nothing new: " + show(c));
  c = page(() => ({ theme: "light" }));
  c.pendingWrites = 1;
  await c.refreshPreferences();
  console.log("while saving: " + show(c));
  c = page(() => ({ theme: "dark" }));
  c.savePreference("theme", "sky");
  await c.preferenceWrites;
  console.log("another daemon's save won: " + show(c));
  const answers = ["sky", "light"];
  c = page(() => ({ theme: answers.shift() }));
  c.savePreference("theme", "sky");
  c.savePreference("theme", "light");
  c.theme = c.document.documentElement.dataset.theme = "light"; // as setTheme leaves it
  await c.preferenceWrites;
  console.log("two saves: " + show(c) + " pending=" + c.pendingWrites);
  // A read that began before a save, and is answered after it has finished, is dropped.
  let release;
  c = page((init) => ((init.method || "GET") === "GET" ? new Promise((r) => (release = () => r({ theme: "dim" }))) : { theme: "sky" }));
  const reading = c.refreshPreferences();
  c.theme = c.document.documentElement.dataset.theme = "sky";
  c.savePreference("theme", "sky");
  await c.preferenceWrites;
  release();
  await reading;
  console.log("a read older than a save: " + show(c));
})();
`

// A page shows the shared choices (theme, Star button) another clone's page changed, when it comes
// back into view and in the answer to its own save, but doesn't undo a choice of its own that is
// still being saved (#1487).
func TestThePageFollowsSharedPreferences(t *testing.T) {
	wantLines(t, runPage(t, sharedPrefsHarness, "applyShared", "refreshPreferences", "savePreference"), []string{
		"back in view: theme=light/light hideStar=true renders=1 gets=1",
		"again, nothing new: theme=light/light hideStar=true renders=1 gets=2",
		"while saving: theme=dim/dim hideStar=false renders=0 gets=0",
		"another daemon's save won: theme=dark/dark hideStar=false renders=1 gets=0",
		"two saves: theme=light/light hideStar=false renders=0 gets=0 pending=0",
		"a read older than a save: theme=sky/sky hideStar=false renders=0 gets=1",
	})
}
