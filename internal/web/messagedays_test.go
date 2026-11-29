package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The harness runs the page's own chatMessages and findSettled at a fixed noon, with messages sorted
// as conversations() sorts them: by sortAt, the sender's time capped at when it arrived (sync.js).
const messageDaysHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
const NOW = new Date(2026, 10, 29, 12, 10).getTime();
const at = (day, hour, min) => new Date(2026, 10, day, hour, min).toISOString();
class FakeDate extends Date {
  constructor(...a) { super(...(a.length ? a : [NOW])); }
  static now() { return NOW; }
}
const el = (tag, props, ...kids) => ({ tag, props: props || {}, kids: kids.flat(Infinity) });
const ctx = {
  Date: FakeDate, h: el, ui: { newMark: null, messages: [], state: { devices: [] } },
  dayLabel: (t) => "day " + new Date(t).toDateString(),
  fromName: (m) => m.from, toName: (m) => m.to, isPerson: () => false, nameOf: (addr, name) => name,
  chatMessage: (m, from, shown, head) => ({ msg: m.id, shown, head }),
  pendingIn: () => [], myName: () => "me", me: () => null,
};
vm.createContext(ctx);
vm.runInContext(src + "\nthis.chatMessages = chatMessages; this.findSettled = findSettled;", ctx);

// Today's messages, and one from a device whose clock is a day ahead that arrived between them.
const mk = (id, time, sortAt) => ({ id, from: "a", to: "b", toKind: "session", at: time, sortAt });
const messages = [
  mk("early", at(29, 10, 0), new Date(2026, 10, 29, 10, 0).getTime()),
  mk("late", at(29, 12, 5), new Date(2026, 10, 29, 12, 5).getTime()),
  mk("ahead", at(30, 11, 0), NOW), // tomorrow by its own clock, here at noon
];
const rows = ctx.chatMessages({ key: "k", messages });
const days = rows.filter((r) => r.props && r.props.class === "chat-day").map((r) => r.kids[0].kids[0]);
console.log("days: " + days.join(" | "));
console.log("heads: " + rows.filter((r) => r.msg).map((r) => r.msg + " " + r.head).join(", "));
console.log("shown: " + rows.filter((r) => r.msg).map((r) => r.msg + " " + new Date(r.shown).getDate()).join(", "));

// The same message alone, and a message from a session no longer running.
ctx.ui.messages = [messages[2]];
console.log("settled: " + ctx.findSettled().map((r) => r.name + " " + (r.last <= NOW ? "not ahead" : "AHEAD")).join(", "));
ctx.ui.messages = [messages[0]];
console.log("settled earlier: " + ctx.findSettled().map((r) => r.name + " " + (r.last === messages[0].sortAt)).join(", "));

// Several messages from clocks ahead that came together share a sortAt; the sender's time then says
// which is latest, whatever order they came in, and with that the same the one kept last wins.
const last = (list) => {
  ctx.ui.messages = list;
  const r = ctx.findSettled().find((r) => r.name === "a");
  return r.lastMsg.id + (r.last === NOW ? " at arrival" : " AT " + r.last);
};
const f1 = mk("f1", at(30, 11, 0), NOW), f2 = mk("f2", at(30, 12, 0), NOW), f3 = mk("f3", at(30, 9, 0), NOW);
console.log("ahead together: " + [last([f1, f2, f3]), last([f3, f2, f1]), last([f2, f1, f3])].join(", "));
const g1 = mk("g1", at(30, 11, 0), NOW), g2 = mk("g2", at(30, 11, 0), NOW);
console.log("same clock too: " + [last([g1, g2]), last([g2, g1])].join(", "));
`

// Day dividers and the grouping of a sender's run go by the time a message is placed at, as the
// order does, so a sender's clock a day ahead can't put tomorrow's divider among today's messages
// and today's again after it, nor show a settled session as stopped in the future. What a message
// shows of its own time stays the sender's (#1378).
func TestDayDividersFollowTheOrderNotTheSendersClock(t *testing.T) {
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
	write(src, pageFunctions(t, "when", "orderedAt", "RUN_MS", "chatMessages", "findSettled"))
	harness := filepath.Join(dir, "harness.js")
	write(harness, messageDaysHarness)
	b, err := exec.Command(node, harness, src).CombinedOutput()
	if err != nil {
		t.Fatalf("the harness: %v\n%s", err, b)
	}
	got := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n")), "\n")
	want := []string{
		"days: day Sun Nov 29 2026",
		"heads: early true, late true, ahead false",
		"shown: early 29, late 29, ahead 30",
		"settled: a not ahead, b not ahead",
		"settled earlier: a true, b true",
		"ahead together: f2 at arrival, f2 at arrival, f2 at arrival",
		"same clock too: g2 at arrival, g1 at arrival",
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
