package web

import "testing"

// The harness writes in one page's composers, lets it go as a reload does, and looks at what a page
// made in the same tab has. The tab is the sessionStorage they share.
const draftsHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
const tab = () => {
  const kept = new Map();
  return { getItem: (k) => kept.get(k) ?? null, setItem: (k, v) => kept.set(k, String(v)), removeItem: (k) => kept.delete(k), size: () => kept.size };
};
const page = (sessionStorage, token = "tok") => {
  const ctx = {
    NAME: "murmur", sessionStorage, NARROW: { matches: true },
    ui: { token, conversation: null, draftTo: null, draftGroup: null, restored: null, armed: null, outbox: [], notes: new Map() },
    attached: new Map(), render() {}, scrollToEnd() {}, deliver() {}, focusComposer() {},
    document: { createElement: () => ({ value: "", dataset: {}, addEventListener() {} }), hasFocus: () => true },
    conversationOf: (m) => ({ key: m.conv }),
    list: [], conversations: () => ctx.list, onlyYours: (l) => l, conversationList() {}, conversationPane() {}, startPane() {}, h() {}, me() {}, primaryOffer() {}, starRow() {}, emptyState() {},
    allSent: async () => true, api: async () => ({ url: "http://127.0.0.1:2/" }), closeRepoMenu() {}, AuthError: class extends Error {},
    location: { assign: () => console.log("stored as it leaves: " + sessionStorage.size()) },
  };
  vm.createContext(ctx);
  vm.runInContext("let composing = false, reopening = null, chatMoved = false;\n" + src +
    "\nObject.assign(this, { newComposer, keepDrafts, takeDrafts, reopened, conversationsPage, markOpenRead, openRepo, sendFrom, editFailed, moveToName, dmKey, composers });", ctx);
  ctx.takeDrafts();
  ctx.has = () => JSON.stringify(Object.fromEntries([...ctx.composers].filter(([, el]) => el.value).map(([k, el]) => [k, el.value])));
  // What is open once the page is drawn, on a wide screen, with these conversations.
  ctx.draw = (...keys) => {
    ctx.list = keys.map((key) => ({ key, messages: [] }));
    ctx.NARROW.matches = false;
    ctx.conversationsPage();
    ctx.NARROW.matches = true;
    return ctx.ui.conversation;
  };
  return ctx;
};
const reload = (p, token) => { p.keepDrafts(); return page(p.sessionStorage, token); };

let p = page(tab());
const dm = p.dmKey("maya", "quiet-otter");
p.newComposer(dm).value = "half a\nthought";
p.newComposer("tag:group:ui").value = "for the group";
p.newComposer("all").value = "  ";
Object.assign(p.ui, { conversation: dm, draftTo: "quiet-otter" });
p = reload(p);
console.log("after a reload: " + p.has());
p = reload(p); // before it is back there
console.log("loading: " + p.draw() + " " + p.ui.draftTo + ", with others: " + p.draw("all", "tag:group:ui"));
p.reopened();
console.log("loaded: " + p.draw("all", dm) + ", if it has gone: " + p.draw("all"));
p.ui.conversation = dm;
p = reload(p);
p.draw("all", "tag:group:ui");
p.ui.conversation = "tag:group:ui"; // a click, before it has loaded
p.draw("all", "tag:group:ui");
p.reopened();
console.log("another opened while loading: " + p.draw("all", "tag:group:ui", dm) + ", drafts: " + p.has());
p.ui.conversation = "all";
p = reload(p);
console.log("again, from one with no draft: " + p.has() + ", open: " + p.draw());

p.moveToName("maya", "priya");
p = reload(p);
console.log("after a new name: " + p.has());

const send = (key) => p.sendFrom({ key, messages: [] }, { to: "x" }, p.composers.get(key), false);
send("tag:group:ui");
console.log("sent, and gone without a word: " + page(p.sessionStorage).has());
p.keepDrafts();
p.editFailed(p.ui.outbox[0]);
p = reload(p);
console.log("put back to edit: " + p.has());
for (const el of p.composers.values()) el.value = "";
p = reload(p);
console.log("cleared: " + p.has() + ", stored: " + p.sessionStorage.size());

p.newComposer("all").value = "for this repo";
p = reload(p, "another repo's");
console.log("another repo at the address: " + p.has());
p = reload(p);
console.log("and back: " + p.has());

p.newComposer("all").value = "words";
p.keepDrafts();
const early = page(tab(), null);
early.sessionStorage.setItem("murmur:drafts", "kept");
early.keepDrafts();
console.log("gone before it has a token: " + early.sessionStorage.getItem("murmur:drafts"));
p.sessionStorage.setItem("murmur:drafts", "{broken");
console.log("broken: " + page(p.sessionStorage).has());
const full = { getItem: () => null, removeItem() {}, setItem() { throw new Error("full"); } };
p = page(full);
p.newComposer("all").value = "words";
p.keepDrafts();
console.log("no room: " + p.has());

p = page(tab());
p.newComposer(dm).value = "words";
p.ui.conversation = dm;
p = reload(p);
Object.assign(p.ui, { view: "messages", messages: [], ids: new Set(), readLocal: new Set() });
p.markOpenRead(); // as the first draw does, with no messages yet
Object.assign(p.ui, { messages: [{ id: "m1", sortAt: 1, conv: dm }], ids: new Set(["m1"]), state: { account: { unread: ["m1"] } } });
p.reopened();
p.markOpenRead();
console.log("a reply during the reload: new from " + p.ui.newMark?.id + ", read: " + [...p.ui.readLocal]);

p = page(tab());
p.newComposer("all").value = "words";
p.ui.repoMenu = {};
p.openRepo({ id: "1" });
`

// A reload keeps what is being written (#1675): in its own conversation and repo, until it is sent.
func TestDraftsOutlastAReload(t *testing.T) {
	const both = `{"dm:[\"maya\",\"quiet-otter\"]":"half a\nthought","tag:group:ui":"for the group"}`
	wantLines(t, runPage(t, draftsHarness, "composers", "newComposer", "DRAFTS_KEY", "keepDrafts", "takeDrafts", "reopened", "conversationsPage", "unreadIds", "markOpenRead", "openRepo", "sendFrom", "editFailed", "moveToName", "dmKey"), []string{
		"after a reload: " + both,
		`loading: dm:["maya","quiet-otter"] quiet-otter, with others: dm:["maya","quiet-otter"]`,
		`loaded: dm:["maya","quiet-otter"], if it has gone: all`,
		"another opened while loading: tag:group:ui, drafts: " + both,
		"again, from one with no draft: " + both + ", open: null",
		`after a new name: {"tag:group:ui":"for the group","dm:[\"priya\",\"quiet-otter\"]":"half a\nthought"}`,
		`sent, and gone without a word: {"dm:[\"priya\",\"quiet-otter\"]":"half a\nthought"}`,
		`put back to edit: {"tag:group:ui":"for the group","dm:[\"priya\",\"quiet-otter\"]":"half a\nthought"}`,
		"cleared: {}, stored: 0",
		"another repo at the address: {}",
		"and back: {}",
		"gone before it has a token: kept",
		"broken: {}",
		`no room: {"all":"words"}`,
		"a reply during the reload: new from m1, read: m1",
		"stored as it leaves: 1",
	})
}
