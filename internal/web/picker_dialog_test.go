package web

import "testing"

// The harness runs the page's own Escape handler and the foot of its new-group dialog, over a page
// that is only what they read.
const pickerDialogHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
const calls = [];
const ctx = {
  ui: { setup: null, picker: null, viewer: null, tagMenu: null, repoMenu: null, profile: null },
  render: () => {},
  refocus: (key) => calls.push("focus " + key),
  root: { querySelector: (q) => ({ focus: () => calls.push("focus " + q) }) },
  CSS: { escape: (s) => s },
  closeViewer: () => calls.push("viewer"),
  closeTagMenu: () => calls.push("tag menu"),
  closeRepoMenu: () => calls.push("repo menu"),
  closeProfile: () => calls.push("profile"),
  h: (tag, props, ...kids) => ({ tag, props: props || {}, kids: kids.flat() }),
  plural: (n, w) => n + " " + w + (n === 1 ? "" : "s"),
  running: [],
  liveGroups: () => ["group:ui"],
  groupOf: () => null,
  newGroupTag: (names) => "group:" + names.join("-"),
};
ctx.reachable = () => [{ name: "priya", p: {} }, ...ctx.running.map((s) => ({ name: s.name, s }))]; // a person is always here
ctx.sessionByAddr = (a) => ctx.running.find((s) => s.addr === a);
vm.createContext(ctx);
vm.runInContext(src + "\nthis.closeOnEscape = closeOnEscape; this.groupFoot = groupFoot;", ctx);

// The key as the page's body gets it, after a click that took no focus.
const press = (key, prevented) => {
  const e = { key, defaultPrevented: !!prevented, preventDefault() { this.defaultPrevented = true; } };
  ctx.closeOnEscape(e);
  return (e.defaultPrevented ? "taken" : "left") + (calls.length ? ", " + calls.splice(0).join(", ") : "");
};
ctx.ui.picker = { from: "new-group" };
console.log("another key: " + press("a") + ", open " + !!ctx.ui.picker);
console.log("already used: " + press("Escape", true) + ", open " + !!ctx.ui.picker);
console.log("picker: " + press("Escape") + ", open " + !!ctx.ui.picker);
ctx.ui.setup = { from: "foot-name" };
console.log("name: " + press("Escape") + ", open " + !!ctx.ui.setup);
ctx.ui.profile = {};
console.log("profile: " + press("Escape"));
ctx.ui.profile = null;
console.log("nothing open: " + press("Escape"));

const foot = (g) => {
  const f = ctx.groupFoot({ picked: [], name: "", named: false, err: "", ...g });
  const all = (n) => [n, ...(n?.kids || []).flatMap(all)];
  const nodes = all(f).filter((n) => n?.tag);
  const note = nodes.find((n) => n.tag === "p");
  const make = nodes.find((n) => n.props["data-key"] === "pick-make");
  return (make.props.disabled ? "off" : "on") + ", " + (note ? note.kids.join("") : "no note");
};
console.log("no agents: " + foot({}));
ctx.running = [{ name: "quiet-otter", addr: "laptop/1" }];
console.log("none picked: " + foot({}));
console.log("none picked, a group's name: " + foot({ named: true, name: "ui" }));
console.log("one picked: " + foot({ picked: ["laptop/1"] }));
console.log("the one picked has gone: " + foot({ picked: ["laptop/2"] }));
`

func TestPickerDialog(t *testing.T) {
	wantLines(t, runPage(t, pickerDialogHarness, "closeOnEscape", "closeDialog", "needsSession", "groupFoot"), []string{
		"another key: left, open true",
		"already used: taken, open true",
		`picker: taken, focus [data-key="new-group"], open false`,
		"name: taken, focus foot-name, open false",
		"profile: taken, profile",
		"nothing open: left",
		"no agents: off, A group chat needs a running session.",
		"none picked: off, Pick at least one session.",
		"none picked, a group's name: off, Pick at least one session.",
		"one picked: on, no note",
		"the one picked has gone: off, Pick at least one session.",
	})
}
