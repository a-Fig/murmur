package web

import "testing"

const visibleGroupHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
const ctx = {
  ui: {
    state: {
      account: { name: "tyler", addr: "laptop/human" },
      devices: [
        {
          id: "laptop",
          self: true,
          reachable: true,
          sessions: [
            { name: "brisk-finch", addr: "laptop/bbbbbb", tags: [] }, // still running, left group:wolf-pack
            { name: "calm-heron", addr: "laptop/cccccc", tags: [{ name: "group:active", src: "" }] },
          ],
        },
      ],
    },
    messages: [],
    filter: null,
  },
  named: new Map([
    ["laptop/human", "tyler"],
    ["laptop/aaaaaa", "quiet-otter"],
    ["laptop/bbbbbb", "brisk-finch"],
    ["laptop/cccccc", "calm-heron"],
  ]),
  tagWanted: new Map(),
  stateAskedAt: 0,
};
vm.createContext(ctx);
vm.runInContext(src + "\nthis.visibleMessages = visibleMessages;", ctx);

const msg = (id, from, fromAddr, toKind, to, toAddr = "") => ({ id, from, fromAddr, toKind, to, toAddr });
ctx.ui.messages = [
  msg("1", "tyler", "laptop/human", "group", "group:wolf-pack"),
  msg("2", "quiet-otter", "laptop/aaaaaa", "group", "group:wolf-pack"), // settled session
  msg("3", "brisk-finch", "laptop/bbbbbb", "group", "group:wolf-pack"), // running, left group
  msg("4", "calm-heron", "laptop/cccccc", "group", "group:other"),      // unrelated group
];
const ids = () => ctx.visibleMessages().map((m) => m.id).join(",");

ctx.ui.filter = "laptop/aaaaaa"; // settled session who posted in group:wolf-pack
console.log("settled: " + ids());
ctx.ui.filter = "laptop/bbbbbb"; // live session who left group:wolf-pack
console.log("left: " + ids());
ctx.ui.filter = "laptop/human"; // person who posted in group:wolf-pack
console.log("person: " + ids());
`

// Filtering conversations to a settled session, a session that left a group, or a person still
// keeps every sender's messages in any group they posted in (#1266).
func TestVisibleMessagesIncludesPastGroupSenders(t *testing.T) {
	got := runPage(t, visibleGroupHarness,
		"HIDDEN", "OWN_MEANING", "TAG_WAIT_MS", "sortsBy", "tagsOf", "hasTag", "inGroup",
		"nameOf", "findSession", "visibleMessages")
	wantLines(t, got, []string{
		"settled: 1,2,3",
		"left: 1,2,3",
		"person: 1,2,3",
	})
}

const trimGroupHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
const ctx = {
  ui: {
    state: { account: { name: "tyler", addr: "laptop/human" } },
    messages: [],
    ids: new Set(),
  },
  MAX_MESSAGES: 2,
  MAX_OWN_MESSAGES: 10,
};
vm.createContext(ctx);
vm.runInContext(src + "\nthis.trimMessages = trimMessages;", ctx);

const add = (id, fromAddr, toKind, to, toAddr = "") => {
  ctx.ui.messages.push({ id, fromAddr, toKind, to, toAddr });
  ctx.ui.ids.add(id);
};
add("g1", "laptop/aaaaaa", "group", "group:wolf-pack"); // agent posted before person
add("g2", "laptop/human", "group", "group:wolf-pack");  // person posted
add("g3", "laptop/bbbbbb", "group", "group:wolf-pack"); // agent replied
add("n1", "laptop/aaaaaa", "all", "*");
add("n2", "laptop/aaaaaa", "all", "*");
add("n3", "laptop/aaaaaa", "all", "*");
add("n4", "laptop/aaaaaa", "all", "*");

ctx.trimMessages();
console.log("kept: " + ctx.ui.messages.map((m) => m.id).join(","));
`

// Browser-side trimming protects other senders' messages in groups the person posted in, matching
// the daemon's own-message accounting (#1266).
func TestTrimMessagesKeepsPersonsGroupHistory(t *testing.T) {
	got := runPage(t, trimGroupHarness, "me", "trimMessages")
	wantLines(t, got, []string{
		"kept: g1,g2,g3,n3,n4",
	})
}

const emptiedGroupHarness = `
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
      account: { name: "tyler", addr: "laptop/human", left: ["group:wolf-pack"] },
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
    "\nthis.conversations = conversations; this.groupMembers = groupMembers; this.groupIcon = groupIcon; this.waitLine = waitLine;",
  ctx,
);

const list = ctx.conversations();
console.log("convs: " + list.map((c) => c.key + ":" + c.messages.length).join(" "));
const wolf = list.find((c) => c.key === "tag:group:wolf-pack");
const members = ctx.groupMembers(wolf);
console.log("members: " + members.map((r) => r.name + (r.left ? ":left" : ":stopped")).join(" "));

// A group with only the person's own messages after they leave has 0 members and needs a fallback icon.
const solo = { key: "tag:group:wolf-pack", kind: "group", title: "group:wolf-pack", messages: [ctx.ui.messages[0]] };
const ico = ctx.groupIcon(solo);
console.log("empty-icon: " + ico.attrs.class + " kids=" + ico.kids.map((k) => k.icon || k.avatar).join(","));

const note = ctx.waitLine(wolf);
console.log("wait: " + (note ? note.kids.join("") : "none"));
`

// An emptied group with history stays in conversations() with all messages, distinguishes a live
// session that left from one that stopped, renders a fallback icon when 0 members remain, and
// notes above the composer that nobody is in the group (#1266).
func TestEmptiedGroupHistoryAndChrome(t *testing.T) {
	got := runPage(t, emptiedGroupHarness,
		"HIDDEN", "OWN_MEANING", "TAG_WAIT_MS", "sortsBy", "tagsOf", "hasTag", "inGroup", "liveGroups", "isGroupTag",
		"devices", "me", "myName", "hasLeft", "isPerson", "people", "findPerson", "nameOf", "fromName", "toName", "findSession",
		"visibleMessages", "conversationOf", "groupConversation", "dmKey", "draftConversation", "conversations",
		"groupMembers", "groupSummary", "groupIcon", "targetOf", "waitLine")
	wantLines(t, got, []string{
		"convs: tag:group:wolf-pack:3",
		"members: brisk-finch:left quiet-otter:stopped",
		"empty-icon: g-grid g-grid-0 kids=tag",
		"wait: No sessions are in group:wolf-pack right now, so nobody will get new messages.",
	})
}
