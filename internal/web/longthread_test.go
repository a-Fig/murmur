package web

import "testing"

// The harness opens a conversation of 120 messages in a stand-in thread, where every row is 10
// pixels tall and the window shows 200, and scrolls it.
const longThreadHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
const el = (tag, props, ...kids) => ({ tag, props: props || {}, kids: kids.flat(Infinity), dataset: { id: props?.["data-id"] } });
const thread = {
  rows: [], clientHeight: 200, top: 0, dataset: { conversation: "k" },
  get scrollHeight() { return this.rows.length * 10; },
  get scrollTop() { return Math.max(0, Math.min(this.top, this.scrollHeight - this.clientHeight)); },
  set scrollTop(to) { this.top = to; },
  get firstChild() { return this.rows[0]; },
  querySelector() { return this.rows.find((r) => r.dataset.id); },
  prepend(...rows) { this.put(0, 0, rows); },
  put(at, n, rows) {
    for (const r of rows) {
      r.remove = () => thread.rows.splice(thread.rows.indexOf(r), 1);
      r.replaceWith = (...by) => thread.put(thread.rows.indexOf(r), 1, by);
      r.contains = (o) => o === r;
    }
    this.rows.splice(at, n, ...rows);
  },
};
const built = [];
let drawn = true;
const document = { activeElement: null, getSelection: () => null };
const ctx = {
  document, h: el, when: (t) => t, orderedAt: (m) => m.at, dayLabel: (t) => "day " + new Date(t).getUTCDate(),
  ui: { newMark: null }, fromName: (m) => m.from, myName: () => "me", me: () => null,
  chatMessage: (m, from, at, head) => { built.push(m.id); return el("article", { "data-id": m.id, head }); },
  pendingIn: () => [{ status: "sending" }], pendingMessage: () => el("article", { pending: true }),
  root: { querySelector: (sel) => (sel === ".chat-thread" && drawn ? thread : null) },
};
vm.createContext(ctx);
vm.runInContext(src + "\nlet chatMoved = false, toEnd = false, threadOf = null, threadTop = null, threadAtEnd = true, readAt = null; this.fresh = () => { threadOf = threadTop = readAt = null; threadAtEnd = true; }; this.readingPlace = readingPlace; this.readFrom = readFrom; this.chatMessages = chatMessages; this.threadStart = threadStart; this.drawEarlier = drawEarlier; this.chatScroll = chatScroll; this.restoreChatScroll = restoreChatScroll;", ctx);

const T = Date.UTC(2026, 10, 29, 12);
const c = { key: "k", messages: [] };
const kept = c;
let made = 0;
const add = (n) => { for (let i = 0; i < n; i++, made++) c.messages.push({ id: "m" + made, from: "a", at: T + made * 1000 }); };
const render = (c = kept) => {
  const was = ctx.chatScroll();
  drawn = true;
  thread.dataset.conversation = c.key;
  thread.rows = [];
  thread.put(0, 0, ctx.chatMessages(c, ctx.threadStart(c)));
  ctx.restoreChatScroll(was);
};
const show = (what) => {
  const ids = thread.rows.map((r) => r.dataset.id).filter(Boolean);
  const count = (f) => thread.rows.filter(f).length;
  console.log(what + ": " + ids[0] + " to " + ids[ids.length - 1] + ", " + ids.length + " of " + new Set(ids).size + ", days " + count((r) => r.tag === "div") + ", heads " + count((r) => r.props.head) + ", sending " + count((r) => r.props.pending) + ", at the top " + (thread.rows[thread.scrollTop / 10]?.dataset.id || "a day"));
};
add(120);
render();
show("opened");
add(1);
render();
show("one arrives");
thread.scrollTop = 300;
console.log("far from the top draws: " + ctx.drawEarlier());
thread.scrollTop = 200;
console.log("near it draws: " + ctx.drawEarlier());
show("scrolled up");
add(1);
render();
show("one arrives below");
thread.scrollTop = 0;
document.activeElement = thread.rows.find((r) => r.dataset.id);
built.length = 0;
ctx.drawEarlier();
show("with the focus on the earliest");
console.log("the focused one is still there: " + thread.rows.includes(document.activeElement) + ", built again: " + built.includes("m21"));
thread.scrollTop = 0;
console.log("at the start draws: " + ctx.drawEarlier());
render();
show("rendered");
c.messages.shift();
add(1);
thread.scrollTop = 300;
render();
show("the first is let go of");
thread.scrollTop = thread.scrollHeight;
render();
show("back at the end");
thread.clientHeight = 900;
thread.scrollTop = thread.scrollHeight;
render();
show("in a tall window");
thread.clientHeight = 200;
thread.scrollTop = 300;
render();
show("further up");
const place = ctx.readingPlace();
// A page made again draws the conversation before it has messages, or another one with some.
for (const [first, before] of [["nothing", { key: "k", messages: [] }], ["another", { key: "o", messages: c.messages.slice(0, 60) }]]) {
  ctx.fresh();
  drawn = false;
  ctx.readFrom(place);
  render(before);
  render(before);
  ctx.readFrom(place);
  render();
  show("made again over " + first);
  render();
  show("and rendered again");
}
`

// A long conversation draws its newest messages, and the ones before them as someone scrolls up,
// without moving what they are reading. At its end again, it is back to its newest.
func TestLongConversationDrawsEarlierMessagesAsItIsScrolled(t *testing.T) {
	out := runPage(t, longThreadHarness, "RUN_MS", "chatMessages", "THREAD_STEP", "threadStart", "drawEarlier", "readingPlace", "readFrom", "chatScroll", "restoreChatScroll")
	wantLines(t, out, []string{
		"opened: m70 to m119, 50 of 50, days 1, heads 1, sending 1, at the top m101",
		"one arrives: m71 to m120, 50 of 50, days 1, heads 1, sending 1, at the top m102",
		"far from the top draws: false",
		"near it draws: true",
		"scrolled up: m21 to m120, 100 of 100, days 1, heads 1, sending 1, at the top m90",
		"one arrives below: m21 to m121, 101 of 101, days 1, heads 1, sending 1, at the top m90",
		"with the focus on the earliest: m0 to m121, 122 of 122, days 2, heads 2, sending 1, at the top a day",
		"the focused one is still there: true, built again: false",
		"at the start draws: false",
		"rendered: m0 to m121, 122 of 122, days 1, heads 1, sending 1, at the top a day",
		"the first is let go of: m1 to m122, 122 of 122, days 1, heads 1, sending 1, at the top m30",
		"back at the end: m73 to m122, 50 of 50, days 1, heads 1, sending 1, at the top m104",
		"in a tall window: m1 to m122, 122 of 122, days 1, heads 1, sending 1, at the top m34",
		"further up: m1 to m122, 122 of 122, days 1, heads 1, sending 1, at the top m30",
		"made again over nothing: m1 to m122, 122 of 122, days 1, heads 1, sending 1, at the top m30",
		"and rendered again: m1 to m122, 122 of 122, days 1, heads 1, sending 1, at the top m30",
		"made again over another: m1 to m122, 122 of 122, days 1, heads 1, sending 1, at the top m30",
		"and rendered again: m1 to m122, 122 of 122, days 1, heads 1, sending 1, at the top m30",
	})
}
