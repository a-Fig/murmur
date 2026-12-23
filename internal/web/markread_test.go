package web

import "testing"

// The harness runs the page's markOpenRead with a stand-in fetch whose /api/read fails, and a
// render that, as the page's does, asks markOpenRead again in a microtask. Timers are held, not
// run, until the harness fires them.
const markReadHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
(async () => {
  let reads = 0, renders = 0, failing = true;
  const timers = [];
  const ctx = {
    ui: { token: "t", view: "messages", conversation: "c", reading: null, newMark: null,
      state: { account: { unread: ["m1", "m2"] } }, ids: new Set(["m1", "m2"]), readLocal: new Set(), readHeld: false,
      messages: [{ id: "m1", sortAt: 1, conv: "c" }, { id: "m2", sortAt: 2, conv: "d" }] },
    document: { hidden: false, hasFocus: () => true },
    inApp: () => false,
    conversationOf: (m) => ({ key: m.conv }),
    deny: () => {},
    setTimeout: (f, ms) => timers.push({ f, ms }),
    queueMicrotask,
    fetch: async (path) => {
      await new Promise((r) => setImmediate(r)); // as a network would, so a page that asks without end still lets the harness go on
      if (path === "/api/read") reads++;
      if (failing) return { ok: false, status: 502, statusText: "Bad Gateway", json: async () => ({ error: "the daemon is down" }) };
      return { ok: true, status: 204, json: async () => null };
    },
  };
  ctx.render = () => { renders++; queueMicrotask(ctx.markOpenRead); };
  vm.createContext(ctx);
  vm.runInContext(src + "\nthis.markOpenRead = markOpenRead;", ctx);
  const settle = async () => { for (let i = 0; i < 50; i++) await new Promise((r) => setImmediate(r)); };
  const show = (label) => {
    const unread = ["m1", "m2"].filter((id) => !ctx.ui.readLocal.has(id)).join(" ");
    const mark = ctx.ui.newMark ? ctx.ui.newMark.key + "/" + ctx.ui.newMark.id : "none";
    console.log(label + ": " + reads + " read, " + renders + " render, timers " + timers.map((t) => t.ms).join(" ") + ", unread " + unread + ", new " + mark);
    reads = 0; renders = 0;
  };
  ctx.ui.appFront = false; // the desktop app's window can be seen, and isn't in front
  ctx.markOpenRead();
  await settle();
  show("not in front");
  ctx.ui.appFront = true;
  ctx.markOpenRead();
  await settle();
  show("fails");
  timers.shift().f(); // the wait is over, and the daemon still fails
  await settle();
  show("fails again");
  ctx.ui.conversation = "d"; // opened while the mark is held: it shows as new, and waits its turn
  ctx.markOpenRead();
  await settle();
  show("another opened");
  failing = false;
  timers.shift().f();
  await settle();
  show("then works");
})().catch((e) => { console.error(e); process.exit(1); });
`

// A conversation open while /api/read fails (#652): the page marks it unread again, and asks once
// more only after a poll's wait, not at once from the render that shows it unread, which would ask
// and redraw again without pause. A conversation opened during the wait still marks where its
// unread messages start ("New"), and is read once the wait is over. In the desktop app, nothing is
// read while its window isn't the one in front.
func TestAFailedReadWaitsBeforeAskingAgain(t *testing.T) {
	wantLines(t, runPage(t, markReadHarness, "POLL_MS", "AuthError", "api", "pageHidden", "unreadIds", "markOpenRead"), []string{
		"not in front: 0 read, 0 render, timers , unread m1 m2, new none",
		"fails: 1 read, 2 render, timers 3000, unread m1 m2, new c/m1",
		"fails again: 1 read, 2 render, timers 3000, unread m1 m2, new c/m1",
		"another opened: 0 read, 1 render, timers 3000, unread m1 m2, new d/m2",
		"then works: 1 read, 1 render, timers , unread m1, new d/m2",
	})
}
