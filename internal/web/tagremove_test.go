package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The harness runs the page's own tagsLine: the tag menu puts a tag on and the first request is
// still in flight when the person clicks the chip's ×. The stand-in fetch holds each request until
// the harness lets it go, and notes when it arrived and finished.
const tagRemoveHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
const tick = () => new Promise((r) => setTimeout(r, 20));
(async () => {
  const log = [];
  const held = [];
  const el = (tag, props, ...kids) => ({ tag, props: props || {}, kids: kids.flat(Infinity) });
  const find = (n, pred) => {
    if (!n || typeof n !== "object") return null;
    if (pred(n)) return n;
    for (const k of n.kids) { const f = find(k, pred); if (f) return f; }
    return null;
  };
  const session = { name: "a", addr: "laptop/a", tags: [{ name: "reviewing", src: "human" }, { name: "model:opus-5.5", src: "human" }] };
  const ctx = {
    ui: { token: "t", state: { devices: [{ id: "laptop", sessions: [session] }] }, outbox: [], tagging: new Set(), tagInput: null, rowErrors: {}, tagMenu: null, notice: "" },
    document: { hidden: false }, window: {},
    stateAskedAt: 0, h: el, render: () => {}, poll: () => {}, deny: () => {},
    fetch: (path, init) => {
      const body = JSON.parse(init.body);
      const what = (body.add.length ? "add " + body.add : "remove " + body.remove) + " on " + body.addr;
      log.push("sent " + what);
      return new Promise((resolve) => held.push(() => { log.push("done " + what); resolve({ ok: true, status: 200, json: async () => ({}) }); }));
    },
  };
  vm.createContext(ctx);
  vm.runInContext(src + "\nthis.tagSessions = tagSessions; this.tagsLine = tagsLine; this.tagsOf = tagsOf;", ctx);
  const chip = (name) => find(ctx.tagsLine(session), (n) => n.props["data-key"] === "t-laptop/a-rm-" + name);

  // The tag is added from the menu, its change is on its way, and the chip's × is clicked at once.
  session.tags = [{ name: "reviewing", src: "human" }];
  ctx.tagSessions([session], "waiting-on-me", true);
  session.tags.push({ name: "waiting-on-me", src: "human" }); // a poll has brought the add
  await tick();
  chip("waiting-on-me").props.onclick();
  await tick();
  log.push("in flight " + held.length);
  console.log("× right after an add: " + log.join(", ") + " | chip waiting " + ctx.tagsOf(session).waiting.has("waiting-on-me"));
  held.shift()();
  await tick();
  held.shift()();
  await tick();
  console.log("then: " + log.join(", ") + " | still wanted " + [...(ctx.tagsOf(session).names)]);

  // A tag with a meaning of its own isn't one tagSessions puts on or takes off: it goes straight.
  log.length = 0;
  session.tags = [{ name: "model:opus-5.5", src: "human" }];
  chip("model:opus-5.5").props.onclick();
  await tick();
  console.log("model: tag: " + log.join(", "));
})().catch((e) => { console.error(e); process.exit(1); });
`

// A tag taken off with its × goes through the queue the tag menu uses, a session's changes one after
// another, so the × clicked just after an add can't reach the daemon first and leave the tag on
// (#1378). A tag the menu doesn't handle (model:, hidden) is taken off as it always was.
func TestRemovingATagWithItsXWaitsForAnAddBeforeIt(t *testing.T) {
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
		"hasTag", "isGroupTag", "tagQueues", "groupJoins", "groupMisses", "queueTagChange", "tagSessions", "TAG_SOURCES", "tagsLine", "changeTags"))
	harness := filepath.Join(dir, "harness.js")
	write(harness, tagRemoveHarness)
	b, err := exec.Command(node, harness, src).CombinedOutput()
	if err != nil {
		t.Fatalf("the harness: %v\n%s", err, b)
	}
	got := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n")), "\n")
	want := []string{
		"× right after an add: sent add waiting-on-me on laptop/a, in flight 1 | chip waiting true",
		"then: sent add waiting-on-me on laptop/a, in flight 1, done add waiting-on-me on laptop/a, sent remove waiting-on-me on laptop/a, done remove waiting-on-me on laptop/a | still wanted reviewing",
		"model: tag: sent remove model:opus-5.5 on laptop/a",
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
