package web

import "testing"

const emptiedGroupChromeHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
function h(tag, attrs, ...kids) {
  return { tag, attrs: attrs || {}, kids: kids.flat(Infinity).filter((k) => k != null && k !== false) };
}
const ctx = {
  h,
  icon: (name) => ({ icon: name }),
  avatar: (name) => ({ avatar: name }),
  when: () => 0,
  ui: {
    state: {
      account: { name: "tyler", addr: "laptop/human", left: ["group:wolf-pack"], groups: ["group:wolf-pack", "group:worker-bees"] },
      devices: [
        {
          id: "laptop",
          self: true,
          reachable: true,
          sessions: [
            { name: "brisk-finch", addr: "laptop/bbbbbb", tags: [] }, // still running, left group:wolf-pack
          ],
        },
      ],
    },
    messages: [
      { id: "m1", from: "tyler", fromAddr: "laptop/human", toKind: "group", to: "group:wolf-pack", sortAt: 10 },
      { id: "m2", from: "brisk-finch", fromAddr: "laptop/bbbbbb", toKind: "group", to: "group:wolf-pack", sortAt: 20 },
      { id: "m3", from: "quiet-otter", fromAddr: "laptop/aaaaaa", toKind: "group", to: "group:wolf-pack", sortAt: 30 },
    ],
    filter: null,
    outbox: [],
    notes: new Map(),
    draftGroup: null,
    draftTo: null,
    restored: null,
    conversation: null,
  },
  named: new Map(),
  personNames: new Set(["tyler"]),
  tagWanted: new Map(),
  stateAskedAt: 0,
  NAME: "Murmur",
  sessionState: () => "on",
  personOnline: () => false,
  pendingIn: () => [],
  groupName: (c) => c.title,
  sessionCount: () => 1,
};
vm.createContext(ctx);
vm.runInContext(
  src +
    "\nthis.groupMembers = groupMembers; this.groupIcon = groupIcon; this.targetOf = targetOf; this.waitLine = waitLine;",
  ctx,
);

const wolf = { key: "tag:group:wolf-pack", kind: "group", title: "group:wolf-pack", messages: ctx.ui.messages };
const members = ctx.groupMembers(wolf);
console.log("members: " + members.map((r) => r.name + (r.left ? ":left" : ":stopped")).join(" "));

const solo = { key: "tag:group:wolf-pack", kind: "group", title: "group:wolf-pack", messages: [ctx.ui.messages[0]] };
const ico = ctx.groupIcon(solo);
console.log("empty-icon: " + ico.attrs.class + " kids=" + ico.kids.map((k) => k.icon || k.avatar).join(","));

const note = ctx.waitLine(wolf);
console.log("wait: " + (note ? note.kids.join("") : "none"));

// A group the person posted in (in account.groups, not left) with 0 live sessions still counts 0
// recipient sessions and shows the empty-group note above the composer (#1266).
const bees = { key: "tag:group:worker-bees", kind: "group", title: "group:worker-bees", messages: [] };
console.log("bees-count: " + ctx.targetOf(bees).count);
const beesNote = ctx.waitLine(bees);
console.log("bees-wait: " + (beesNote ? beesNote.kids.join("") : "none"));
`

// Emptied-group chrome: distinguish a running session that left from one that stopped, render a
// fallback icon when 0 members remain, and note above the composer when nobody is in the group
// (part of #1266).
func TestEmptiedGroupChrome(t *testing.T) {
	got := runPage(t, emptiedGroupChromeHarness,
		"HIDDEN", "OWN_MEANING", "TAG_WAIT_MS", "sortsBy", "tagsOf", "hasTag", "inGroup",
		"devices", "me", "myName", "hasLeft", "isPerson", "people", "findPerson", "nameOf", "fromName", "toName", "findSession",
		"groupMembers", "groupSummary", "groupIcon", "targetOf", "waitLine")
	wantLines(t, got, []string{
		"members: brisk-finch:left quiet-otter:stopped",
		"empty-icon: g-grid g-grid-0 kids=tag",
		"wait: No sessions are in group:wolf-pack right now, so nobody will get new messages.",
		"bees-count: 0",
		"bees-wait: No sessions are in group:worker-bees right now, so nobody will get new messages.",
	})
}
