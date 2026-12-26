package web

import "testing"

// The harness executes the real page helper and setup functions inside Node with a lightweight
// virtual DOM Builder (h) and fake /api/account fetch, verifying what the person sees and sends
// when opening a new repo with or without cross-repo offers (#1277).
const setupPageHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");

function makeNode(tag, attrs, children) {
  return { tag, attrs: attrs || {}, children };
}
function flatten(items, out = []) {
  for (const x of items) {
    if (x == null || x === false) continue;
    if (Array.isArray(x)) flatten(x, out);
    else out.push(x);
  }
  return out;
}
function h(tag, attrs, ...rest) {
  return makeNode(tag, attrs, flatten(rest));
}
function textOf(node) {
  if (node == null || node === false) return "";
  if (typeof node === "string" || typeof node === "number") return String(node);
  let s = "";
  for (const c of node.children || []) {
    const t = textOf(c);
    if (!t) continue;
    if (s && typeof c === "object" && c.tag !== "span") s += " ";
    s += t;
  }
  return s;
}
function findAll(node, pred, out = []) {
  if (!node || typeof node !== "object") return out;
  if (pred(node)) out.push(node);
  for (const c of node.children || []) findAll(c, pred, out);
  return out;
}

async function runCase(label, accountState, fn) {
  const calls = [];
  let apiReply = (body) => ({ ok: true, json: { name: body.name, addr: "tyler-mbp-7a20/human", nick: body.nick || "" } });
  const ctx = {
    ui: { state: { account: accountState, devices: [{ id: "tyler-mbp-7a20", self: true }] }, setup: null, rowErrors: {}, accountDraft: null, nickDraft: null },
    h,
    dialog: (label, ...kids) => makeNode("div", { class: "dialog", "aria-label": label }, flatten(kids)),
    document: { activeElement: null },
    root: { querySelector: () => null },
    icon: (n) => "[icon:" + n + "]",
    faceOf: (n) => "[face:" + n + "]",
    me: () => (ctx.ui.state?.account?.name ? ctx.ui.state.account : null),
    myName: () => ctx.me()?.name || "",
    render: () => {},
    poll: () => { calls.push("poll"); },
    moveToName: (a, b) => { calls.push("move:" + a + "->" + b); },
    refocus: () => {},
    deny: () => {},
    AuthError: class AuthError extends Error {},
    api: async (path, opts) => {
      const body = opts?.body ? JSON.parse(opts.body) : null;
      calls.push(path + ":" + JSON.stringify(body));
      const res = apiReply(body);
      if (!res.ok) throw new Error(res.error);
      return res.json;
    },
    setApiReply: (handler) => { apiReply = handler; },
    calls,
  };
  vm.runInNewContext(src, ctx);
  await fn(ctx);
}

(async () => {
  // 1. No other repo yet: primaryOffer is null, setup opens plain single-field dialog.
  await runCase("no-offers", { suggested: "ada" }, async (c) => {
    if (c.primaryOffer() !== null) throw new Error("expected null offer");
    c.askForName(null);
    const tree = c.setupDialog();
    const txt = textOf(tree);
    if (!txt.includes("Choose your name") || !txt.includes("Agents see it, and send to it.")) {
      throw new Error("unexpected text: " + txt);
    }
    if (findAll(tree, (n) => n.attrs?.["data-key"] === "setup-nick").length !== 0) {
      throw new Error("did not expect setup-nick field with no offers");
    }
    await c.submitName();
    if (!c.calls.includes('/api/account:{"name":"ada"}')) {
      throw new Error("calls=" + JSON.stringify(c.calls));
    }
  });

  // 2. Usable offer: 1-click offer dialog states team visibility, puts Edit inside the offer card, and keeps 2 buttons in the footer.
  await runCase("usable-offer", {
    suggested: "tyler",
    offers: [{ name: "tyler", nick: "tyler-laptop", repo: "a-Fig/murmur" }],
  }, async (c) => {
    c.askForName(null);
    const tree = c.setupDialog();
    const txt = textOf(tree);
    if (!txt.includes("Use your name from a-Fig/murmur?")) throw new Error("missing offer title: " + txt);
    if (!txt.includes("Accept to share your name with this repo's team.")) throw new Error("missing sharing notice: " + txt);
    const card = findAll(tree, (n) => n.attrs?.class === "setup-offer")[0];
    if (!card || findAll(card, (n) => n.attrs?.["data-key"] === "setup-edit").length !== 1) {
      throw new Error("expected setup-edit button inside .setup-offer card");
    }
    const actions = findAll(tree, (n) => n.attrs?.class === "dialog-actions")[0];
    const footerBtns = findAll(actions, (n) => n.tag === "button");
    if (footerBtns.length !== 2 || findAll(actions, (n) => n.attrs?.["data-key"] === "setup-edit").length !== 0) {
      throw new Error("expected only 2 footer buttons without Edit, got " + footerBtns.length);
    }
    await c.submitName();
    if (!c.calls.includes('/api/account:{"name":"tyler","nick":"tyler-laptop"}')) {
      throw new Error("calls=" + JSON.stringify(c.calls));
    }
    if (c.ui.setup !== null) throw new Error("setup did not close");
  });

  // 3. Usable offer with blank nick: leaves nick omitted so device uses person's name by default.
  await runCase("offer-default-nick", {
    suggested: "tyler",
    offers: [{ name: "tyler", repo: "a-Fig/murmur" }],
  }, async (c) => {
    c.askForName(null);
    const tree = c.setupDialog();
    const txt = textOf(tree);
    if (!txt.includes("Use your name from a-Fig/murmur?") || !txt.includes("tyler (default)")) {
      throw new Error("unexpected default-nick offer text: " + txt);
    }
    await c.submitName();
    if (!c.calls.includes('/api/account:{"name":"tyler"}')) {
      throw new Error("calls=" + JSON.stringify(c.calls));
    }
  });

  // 4. Raced accept in Offer mode: switches to edit mode, keeps error and polls.
  await runCase("raced-offer", {
    suggested: "tyler-fig",
    offers: [{ name: "tyler", nick: "tyler-laptop", repo: "a-Fig/murmur" }],
  }, async (c) => {
    c.askForName(null);
    c.setApiReply(() => ({ ok: false, error: "tyler is taken, by the person on maya-mbp." }));
    await c.submitName();
    if (c.ui.setup?.mode !== "edit" || !String(c.ui.setup.error).includes("taken")) {
      throw new Error("expected edit mode with error, got " + JSON.stringify(c.ui.setup));
    }
    if (c.ui.setup.name !== "tyler-fig" || c.ui.setup.nick !== "tyler-laptop") {
      throw new Error("expected suggested fallback + preserved nick, got " + JSON.stringify(c.ui.setup));
    }
  });

  // 5. Taken offer upfront: no 1-click primaryOffer, opens edit mode with suggested + other repo's free nick.
  await runCase("taken-offer-upfront", {
    suggested: "tyler-fig",
    offers: [{ name: "tyler", nick: "tyler-laptop", repo: "a-Fig/murmur", taken: "maya-mbp-91c0" }],
  }, async (c) => {
    if (c.primaryOffer() !== null) throw new Error("taken offer must not be primaryOffer");
    if (c.offeredNick() !== "tyler-laptop") throw new Error("expected free nick fallback");
    c.askForName(null);
    const tree = c.setupDialog();
    const txt = textOf(tree);
    if (!txt.includes("Someone on maya-mbp-91c0 already uses tyler here, so we can't reuse it from a-Fig/murmur.")) {
      throw new Error("missing upfront taken warning: " + txt);
    }
    if (findAll(tree, (n) => n.attrs?.["data-key"] === "setup-accept").length !== 0) {
      throw new Error("taken offer must not render setup-accept button");
    }
    const nameInput = findAll(tree, (n) => n.attrs?.["data-key"] === "setup-name")[0];
    const nickInput = findAll(tree, (n) => n.attrs?.["data-key"] === "setup-nick")[0];
    if (nameInput?.attrs?.value !== "tyler-fig" || nickInput?.attrs?.value !== "tyler-laptop") {
      throw new Error("unexpected fallback inputs: name=" + nameInput?.attrs?.value + " nick=" + nickInput?.attrs?.value);
    }
  });

  // 6. Settings acceptOffer & saveAccount nick-collision fallback routes error to nick row.
  await runCase("settings-accept", {
    suggested: "tyler-fig",
    offers: [{ name: "tyler", nick: "tyler-laptop", repo: "a-Fig/murmur" }],
  }, async (c) => {
    await c.acceptOffer(c.ui.state.account.offers[0]);
    if (!c.calls.includes('/api/account:{"name":"tyler","nick":"tyler-laptop"}')) {
      throw new Error("settings acceptOffer calls=" + JSON.stringify(c.calls));
    }
  });

  await runCase("settings-nick-collision-after-claim", {
    suggested: "tyler-fig",
    offers: [{ name: "tyler", nick: "shared-nick", repo: "a-Fig/murmur" }],
  }, async (c) => {
    c.setApiReply(() => ({ ok: false, error: "claimed tyler, but shared-nick is the name of the person on peer-1." }));
    await c.acceptOffer(c.ui.state.account.offers[0]);
    if (!String(c.ui.rowErrors.nick || "").includes("shared-nick")) {
      throw new Error("expected nick row error, got " + JSON.stringify(c.ui.rowErrors));
    }
  });

  console.log("setupPageHarness: ok");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

func TestSetupOfferPageLogic(t *testing.T) {
	got := runPage(t, setupPageHarness,
		"accountOffers", "usableOffers", "primaryOffer", "offeredNick",
		"takenOfferNotice", "askForName", "submitName", "closeDialog", "setupDialog",
		"acceptOffer", "saveAccount", "putAccount",
	)
	wantLines(t, got, []string{"setupPageHarness: ok"})
}

const moveToNameHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
const ctx = { JSON, ui: { outbox: [], restored: {} }, composers: new Map(), attached: new Map() };
vm.runInNewContext(src, ctx);
const was = ctx.dmKey("maya", "quiet-otter");
ctx.composers.set(was, { dataset: {} });
ctx.attached.set(was, ["shot.png"]);
ctx.attached.set("group:ui", ["notes.txt"]);
ctx.ui.fileNote = { key: was, text: "big.bin is empty." };
ctx.ui.outbox.push({ key: was, conversation: {} });
ctx.moveToName("maya", "priya");
console.log("draft: " + [...ctx.composers.keys()]);
for (const [key, files] of ctx.attached) console.log(key + " files: " + files);
console.log("note: " + ctx.ui.fileNote.key);
console.log("unsent: " + ctx.ui.outbox[0].key);

// Another page gave the name back to maya, and more was written under it before this one did.
ctx.composers.get(ctx.dmKey("priya", "quiet-otter")).value = "first";
ctx.composers.set(was, { dataset: {}, value: "second" });
ctx.attached.set(was, ["new.txt"]);
ctx.moveToName("priya", "maya");
console.log("both drafts: " + JSON.stringify([...ctx.composers.values()].map((el) => el.value)));
console.log("both files: " + ctx.attached.get(was));
`

// A conversation's key has the person's name in it, so all that is unsent in it moves with a new one.
func TestANewNameTakesWhatIsUnsentWithIt(t *testing.T) {
	const key = `dm:["priya","quiet-otter"]`
	wantLines(t, runPage(t, moveToNameHarness, "dmKey", "moveToName"), []string{
		"draft: " + key,
		"group:ui files: notes.txt",
		key + " files: shot.png",
		"note: " + key,
		"unsent: " + key,
		`both drafts: ["first\nsecond"]`,
		"both files: shot.png,new.txt",
	})
}
