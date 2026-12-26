package web

import "testing"

// The harness clicks a message's copy button with a clipboard that takes the text, one that
// refuses, and none, and prints what the button shows and what a screen reader is told. Then it
// prints the times a session's full profile shows, with their classes.
const copyHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
(async () => {
  for (const [label, clipboard] of [
    ["copied", { writeText: async () => {} }],
    ["refused", { writeText: async () => { throw new Error("not focused"); } }],
    ["no clipboard", undefined],
  ]) {
    const said = [], timers = [], classes = new Set();
    const ctx = {
      navigator: { clipboard }, announce: (s) => said.push(s), icon: (n) => n, setTimeout: (f) => timers.push(f),
      h: (tag, attrs, ...kids) => ({ attrs, kids, replaceChildren(...k) { this.kids = k; },
        classList: { add: (c) => classes.add(c), remove: (c) => classes.delete(c), toggle: (c, on) => (on ? classes.add(c) : classes.delete(c)) } }),
    };
    vm.createContext(ctx);
    vm.runInContext(src + "\nthis.copyButton = copyButton;", ctx);
    const b = ctx.copyButton("hello");
    const show = () => b.kids.join() + (classes.size ? " " + [...classes].join(" ") : "");
    b.attrs.onclick({ currentTarget: b });
    for (let i = 0; i < 10; i++) await new Promise((r) => setImmediate(r));
    const now = show();
    timers.forEach((f) => f());
    console.log(label + ": " + now + ", then " + show() + "; says " + said.join(" "));
  }
  const ctx = { when: (t) => t, ago: (t) => t + " ago", stamp: (t) => "at " + t, h: (tag, attrs, ...kids) => ({ tag, attrs, kids }),
    deviceLabel: () => "", host: () => "" };
  vm.createContext(ctx);
  vm.runInContext(src + "\nthis.facts = facts;", ctx);
  const walk = (x) => Array.isArray(x) ? x.forEach(walk) : x && x.kids && (x.attrs?.["data-ago"] && console.log("time " + x.kids + ", class " + x.attrs.class + ", title " + x.attrs.title), walk(x.kids));
  walk(ctx.facts({ self: true, id: "d" }, { started: 5, lastActive: 2 }));
})();
`

// A copy button shows a tick only once the clipboard has the text, and a cross when it doesn't.
func TestTheCopyButtonTicksOnlyWhatWasCopied(t *testing.T) {
	wantLines(t, runPage(t, copyHarness, "copyText", "copyButton", "agoEl", "facts"), []string{
		"copied: check copied, then copy; says Copied.",
		"refused: x, then copy; says Couldn't copy.",
		"no clipboard: x, then copy; says Couldn't copy.",
		"time 5 ago, class null, title at 5",
		"time 2 ago, class null, title at 2",
	})
}
