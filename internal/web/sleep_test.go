package web

import "testing"

// The harness asks a page whether it can be let go, in one state after another, and prints what it
// answers; then it opens a page with that answer in its address, as the desktop app's window does.
const sleepHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
function page(hash, set = {}, app = true) {
  const said = [];
  const field = { value: "", defaultValue: "" };
  const content = { scrollTop: 40 };
  const side = { scrollTop: 7 };
  const ctx = {
    said, field, content, side,
    ui: {
      token: "tok", conn: "ok", state: { account: { unread: ["m1"] } }, muting: new Set(), readLocal: new Set(), outbox: [],
      ids: new Set(["m1"]), notes: new Map([["group:ui", { id: "m9", text: "Couldn't add x", warn: true }]]), rowErrors: {}, settingsError: "", preferenceError: "",
      conversation: "quiet-otter", filter: null, sq: "", takenAsked: true, newMark: { key: "quiet-otter", id: "m1" },
      openQuiet: new Set(["laptop"]), openSettled: new Set(),
    },
    fetched: new Map(), attached: new Map(), composers: new Map(), minuteEdits: new Map(), tagQueues: new Map(),
    location: { host: "127.0.0.1:9", hash, pathname: "/", search: "" },
    history: { replaceState: (a, b, url) => { ctx.location.hash = url.slice(1); } },
    setTimeout: () => {}, requestAnimationFrame: (f) => f(),
    PerformanceObserver: class { constructor(f) { this.f = f; } observe() { this.f(); } },
    root: { style: { visibility: "" }, querySelector: (q) => (q === ".content" ? content : side), querySelectorAll: () => [field] },
    document: { body: {}, documentElement: { dataset: { theme: "sky" } }, fonts: { ready: { then: (f) => f() } }, createElement: () => ({ getContext: () => ({ fillRect() {}, getImageData: () => ({ data: [16, 17, 18, 255] }) }) }) },
    getComputedStyle: () => ({ backgroundColor: "" }),
    readingPlace: () => ({ key: "quiet-otter", top: 120, atEnd: false, first: "m0" }),
    readFrom: (place) => { ctx.reading = place; },
    window: app ? { murmurApp() {}, murmurSleeps: (n) => { said.push(n); return Promise.resolve(); }, murmurDrawn: () => { ctx.drawn = (ctx.drawn || 0) + 1; } } : {},
  };
  vm.createContext(ctx);
  vm.runInContext("let loaded = true, settingsSaving = 0, pendingWrites = 0, allReposSaves = 0, kept = null;\n" + src +
    "\nthis.sleep = sleep; this.takeKept = takeKept; this.carryOn = carryOn; this.scrollBack = scrollBack; this.unveil = unveil; this.missed = missed; this.load = (l) => { loaded = l; }; this.write = (n) => { pendingWrites = n; }; this.save = (n) => { settingsSaving = n; };", ctx);
  Object.assign(ctx.ui, set);
  return ctx;
}
const at = page("#messages");
at.sleep();
console.log(JSON.stringify(at.said[0]));

const stays = {
  "words in a composer": (p) => p.composers.set("k", { value: "half a thought" }),
  "words in a field": (p) => { p.field.value = "ada"; },
  "a message on its way": (p) => p.ui.outbox.push({}),
  "a file attached": (p) => p.attached.set("k", [{}]),
  "a setting on its way": (p) => p.save(1),
  "a tag on its way": (p) => p.tagQueues.set("a", 1),
  "a daemon that is down": (p) => { p.ui.conn = "down"; },
  "no messages yet": (p) => p.load(false),
  "a setting that wasn't saved": (p) => { p.ui.settingsError = "no"; },
  "a preference that wasn't saved": (p) => { p.ui.preferenceError = "no"; },
  "a preference on its way": (p) => p.write(1),
  "a row that says why it failed": (p) => { p.ui.rowErrors.nick = "taken"; },
  "a file on its way": (p) => p.fetched.set("m1:0", { state: "loading" }),
  "a dialog open": (p) => { p.ui.picker = {}; },
  "a name half typed": (p) => { p.ui.accountDraft = ""; },
};
console.log(Object.entries(stays).filter(([, f]) => { const p = page("#messages"); f(p); p.sleep(); return p.said.length; }).map(([k]) => k).join(", ") || "none let go");
const browser = page("#messages", {}, false);
browser.sleep();

// A new page, whose own state is what a page starts with.
const fresh = { conversation: null, takenAsked: false, newMark: null, openQuiet: null, filter: null };
const wake = async (kept, app) => {
  const p = page("#token=tok&kept=" + kept, { ...fresh, notes: new Map() }, app);
  p.takeKept();
  p.location.hash = "#messages"; // takeToken's
  p.carryOn();
  p.ui.conversation = null; // drawn with no messages yet
  p.carryOn();
  p.content.scrollTop = p.side.scrollTop = 0;
  p.scrollBack();
  const veiled = p.root.style.visibility || "shown";
  p.unveil();
  p.unveil(); // each poll does
  await new Promise(setImmediate);
  return [veiled + p.root.style.visibility, "drawn " + (p.drawn || 0), p.location.hash, p.ui.conversation, p.ui.takenAsked, p.ui.newMark?.id, [...p.ui.notes.keys()].join(), [...(p.ui.openQuiet || [])].join(), JSON.stringify(p.reading), p.content.scrollTop, p.side.scrollTop].join(" ");
};
const goQuery = (s) => encodeURIComponent(s).replaceAll("%20", "+"); // as the app's url.QueryEscape writes it
const kept = at.said[0].kept;
const wakes = (async () => {
  for (const [k, app] of [[goQuery(kept)], [goQuery(kept), false], [""], ["%7Bbroken"], ["null"]]) console.log(await wake(k, app));
})();

const news = (hash, app) => {
  const p = page(hash, {}, app);
  p.takeKept();
  return p.missed(["m1", "m2", "m3"].map((id) => ({ id })), ["m1", "m2"]).map((m) => m.id).join() || "no news";
};
wakes.then(() => console.log(news("#token=tok&kept=&told=m1"), "|", news("#token=tok&kept=&told="), "|", news("#token=tok&kept="), "|", news("#token=tok&told=m1", false)));
`

// The desktop app lets its page go while nobody can see the window (docs/design/desktop.md): the
// page says where it is, unless something would be lost with it, and the next one starts from there.
func TestThePageIsLetGoAndCarriesOn(t *testing.T) {
	wantLines(t, runPage(t, sleepHarness, "KEPT", "KEPT_SETS", "busy", "ground", "sleep", "scrollers", "takeKept", "carryOn", "scrollBack", "unveil", "missed", "inApp", "unsettled", "hasUnsent", "unreadIds", "savingPreference"), []string{
		`{"host":"127.0.0.1:9","token":"tok","kept":"{\"hash\":\"#messages\",\"ui\":{\"conversation\":\"quiet-otter\",\"newMark\":{\"key\":\"quiet-otter\",\"id\":\"m1\"},\"sq\":\"\",\"takenAsked\":true},\"sets\":{\"openQuiet\":[\"laptop\"]},\"notes\":[[\"group:ui\",{\"id\":\"m9\",\"text\":\"Couldn't add x\",\"warn\":true}]],\"reading\":{\"key\":\"quiet-otter\",\"top\":120,\"atEnd\":false,\"first\":\"m0\"},\"scroll\":[40,7]}","unread":["m1"],"colour":[16,17,18],"theme":"sky"}`,
		"none let go",
		`hidden drawn 1 #messages quiet-otter true m1 group:ui laptop {"key":"quiet-otter","top":120,"atEnd":false,"first":"m0"} 40 7`,
		`shown drawn 0 #messages  false     0 0`, // in a browser
		`hidden drawn 1 #messages  false     0 0`,
		`hidden drawn 1 #messages  false     0 0`,
		`hidden drawn 1 #messages  false     0 0`,
		"m2 | m1,m2 | no news | no news", // the last in a browser
	})
}
