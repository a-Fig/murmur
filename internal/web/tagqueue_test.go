package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The harness runs the page's own tagsLine, its × and "+ Tag" field, the tag menu's tagSessions and
// the Hide button's setHidden against a stand-in fetch that holds each request until the harness lets
// it go, so what reaches the daemon, and in what order, can be read off. A request whose tags include
// "bad" is refused with the daemon's error.
const tagQueueHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
const tick = () => new Promise((r) => setTimeout(r, 20));
const el = (tag, props, ...kids) => ({ tag, props: props || {}, kids: kids.flat(Infinity) });
const find = (n, pred) => {
  if (!n || typeof n !== "object") return null;
  if (pred(n)) return n;
  for (const k of n.kids) { const f = find(k, pred); if (f) return f; }
  return null;
};
async function scenario(tags, run) {
  const log = [];
  const held = [];
  const session = { name: "a", addr: "laptop/a", tags };
  const ctx = {
    ui: { token: "t", state: { devices: [{ id: "laptop", sessions: [session] }] }, outbox: [], tagInput: null, rowErrors: {}, tagMenu: null, notice: "" },
    document: { hidden: false }, window: {},
    stateAskedAt: 0, h: el, render: () => {}, poll: () => {}, deny: () => {},
    fetch: (path, init) => {
      const body = JSON.parse(init.body);
      const what = (body.add.length ? "add " + body.add : "remove " + body.remove);
      log.push("sent " + what);
      return new Promise((resolve) => held.push(() => {
        log.push("done " + what);
        const bad = [...body.add, ...body.remove].includes("bad");
        resolve(bad ? { ok: false, status: 400, statusText: "Bad Request", json: async () => ({ error: "nope" }) } : { ok: true, status: 200, json: async () => ({}) });
      }));
    },
  };
  vm.createContext(ctx);
  vm.runInContext(src + "\nthis.tagSessions = tagSessions; this.tagsLine = tagsLine; this.tagsOf = tagsOf; this.setHidden = setHidden;", ctx);
  const key = "t-laptop/a";
  const line = () => ctx.tagsLine(session);
  const api = {
    log, session, ctx,
    cross: (name) => find(line(), (n) => n.props["data-key"] === key + "-rm-" + name).props.onclick(),
    plus: (text) => {
      ctx.ui.tagInput = key;
      find(line(), (n) => n.props["data-key"] === key + "-field").props.onkeydown({ key: "Enter", target: { value: text }, preventDefault() {} });
    },
    release: async () => { held.shift()(); await tick(); },
    shows: () => [...ctx.tagsOf(session).names].join(","),
    waiting: () => [...ctx.tagsOf(session).waiting].join(","),
    error: () => ctx.ui.rowErrors[key] || "",
    notice: () => ctx.ui.notice,
    held: () => held.length,
  };
  await run(api);
  while (held.length) await api.release();
  return log.join(", ");
}
(async () => {
  // A: the × is clicked, and before the device has taken the tag off it is added again with "+ Tag".
  console.log("A: " + await scenario([{ name: "reviewing", src: "human" }], async (s) => {
    s.cross("reviewing"); await tick();
    s.plus("reviewing"); await tick();
    s.log.push("in flight " + s.held() + ", shown " + s.shows());
    await s.release();
    s.log.push("shown " + s.shows() + " waiting " + s.waiting());
    s.cross("reviewing"); await tick(); // the page still has the chip: a second × is a request
  }));
  // B: another change is in flight when the × is clicked and the tag is added back.
  console.log("B: " + await scenario([{ name: "reviewing", src: "human" }], async (s) => {
    s.ctx.tagSessions([s.session], "x", true); await tick();
    s.cross("reviewing"); await tick();
    s.plus("reviewing"); await tick();
    s.log.push("in flight " + s.held());
  }));
  // C: "+ Tag" with several tags, some with a meaning of their own, behind a change in flight; one
  // request, as it always was.
  console.log("C: " + await scenario([], async (s) => {
    s.ctx.tagSessions([s.session], "x", true); await tick();
    s.plus("ui, model:opus-5.5 hidden review"); await tick();
    s.log.push("in flight " + s.held() + ", shown " + s.shows() + " waiting " + s.waiting());
  }));
  // D: the × on a tag with a meaning of its own waits behind a change in flight as well, and so does Hide.
  console.log("D: " + await scenario([{ name: "model:opus-5.5", src: "human" }], async (s) => {
    s.ctx.tagSessions([s.session], "x", true); await tick();
    s.cross("model:opus-5.5"); await tick();
    s.ctx.setHidden(s.session, true); await tick();
    s.log.push("in flight " + s.held());
  }));
  // E: a refused × and a refused "+ Tag" show the error in the row and not in the notice line, and
  // the wish for the tag is dropped.
  console.log("E: " + await scenario([{ name: "bad", src: "human" }], async (s) => {
    s.cross("bad"); await tick();
    await s.release();
    s.log.push("× error [" + s.error() + "] notice [" + s.notice() + "] shown " + s.shows());
    s.plus("bad other"); await tick();
    await s.release();
    s.log.push("+ error [" + s.error() + "] notice [" + s.notice() + "] shown " + s.shows());
  }));
  // F: "+ Tag" with capitals sends and shows the names in lower case, and Hidden isn't shown.
  console.log("F: " + await scenario([], async (s) => {
    s.plus("Urgent, Hidden Model:Opus-5.5 group:Launch"); await tick();
    s.log.push("shown " + s.shows() + " waiting " + s.waiting());
  }));
  // G: the × on ui, then UI with "+ Tag" before the device has applied either: one wish, for ui.
  console.log("G: " + await scenario([{ name: "ui", src: "human" }], async (s) => {
    s.cross("ui"); await tick();
    s.plus("UI"); await tick();
    s.log.push("shown " + s.shows() + " waiting " + s.waiting());
  }));
  // H: a refused change drops its own wish, and not a newer one for the same tag.
  console.log("H: " + await scenario([{ name: "bad", src: "human" }], async (s) => {
    s.cross("bad"); await tick();
    s.plus("bad"); await tick();
    await s.release();
    s.log.push("waiting [" + s.waiting() + "]");
    await s.release();
    s.log.push("waiting [" + s.waiting() + "]");
  }));
  // I: a wish goes once its request is done and a state asked for after that agrees.
  console.log("I: " + await scenario([], async (s) => {
    s.plus("ui"); await tick();
    await s.release();
    s.log.push("waiting [" + s.waiting() + "]");
    s.session.tags = [{ name: "ui", src: "human" }];
    s.ctx.stateAskedAt = Date.now() + 1000;
    s.log.push("waiting [" + s.waiting() + "] shown " + s.shows());
  }));
})().catch((e) => { console.error(e); process.exit(1); });
`

// What the row's × and "+ Tag" send goes through the session's queue, the tag menu's and the Hide
// button's, one request after another in the order the person made them, and each tag the lists show
// has one wish, the latest (#1378). So the last thing the person did is what the device ends up with,
// whichever control it was; a tag with a meaning of its own goes in the same order, in the one request
// "+ Tag" has always sent; and a refusal shows in the row.
func TestTagChangesFromTheRowKeepTheOrderTheyWereMade(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	dir := t.TempDir()
	write := func(path, text string) {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	src := filepath.Join(dir, "page.js")
	write(src, pageFunctions(t, "AuthError", "api", "pageHidden", "inApp", "HIDDEN", "OWN_MEANING", "sortsBy", "tagWanted", "TAG_WAIT_MS", "tagsOf",
		"hasTag", "isGroupTag", "tagQueues", "groupJoins", "groupMisses", "queueTagChange", "tagSessions", "TAG_SOURCES", "tagsLine", "tagField",
		"changeTags", "committing", "hideWanted", "setHidden"))
	harness := filepath.Join(dir, "harness.js")
	write(harness, tagQueueHarness)
	b, err := exec.Command(node, harness, src).CombinedOutput()
	if err != nil {
		t.Fatalf("the harness: %v\n%s", err, b)
	}
	got := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n")), "\n")
	want := []string{
		"A: sent remove reviewing, in flight 1, shown reviewing, done remove reviewing, sent add reviewing, shown reviewing waiting reviewing, done add reviewing, sent remove reviewing, done remove reviewing",
		"B: sent add x, in flight 1, done add x, sent remove reviewing, done remove reviewing, sent add reviewing, done add reviewing",
		"C: sent add x, in flight 1, shown review,ui,x waiting x,ui,review, done add x, sent add ui,model:opus-5.5,hidden,review, done add ui,model:opus-5.5,hidden,review",
		"D: sent add x, in flight 1, done add x, sent remove model:opus-5.5, done remove model:opus-5.5, sent add hidden, done add hidden",
		"E: sent remove bad, done remove bad, × error [nope] notice [] shown bad, sent add bad,other, done add bad,other, + error [nope] notice [] shown bad",
		"F: sent add urgent,hidden,model:opus-5.5,group:launch, shown group:launch,urgent waiting urgent,group:launch, done add urgent,hidden,model:opus-5.5,group:launch",
		"G: sent remove ui, shown ui waiting ui, done remove ui, sent add ui, done add ui",
		"H: sent remove bad, done remove bad, sent add bad, waiting [bad], done add bad, waiting []",
		"I: sent add ui, done add ui, waiting [ui], waiting [] shown ui",
	}
	if len(got) != len(want) {
		t.Fatalf("the harness printed\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d:\n got %s\nwant %s", i, got[i], want[i])
		}
	}
}
