package web

import "testing"

const visibleGroupHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
const ctx = {
  ui: {
    state: {
      account: { name: "tyler", addr: "laptop/human", groups: ["group:aged-out"] },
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
  msg("5", "quiet-otter", "laptop/aaaaaa", "group", "group:aged-out"),  // person's own post aged out; known via account.groups
];
const ids = () => ctx.visibleMessages().map((m) => m.id).join(",");

ctx.ui.filter = "laptop/aaaaaa"; // settled session who posted in group:wolf-pack and group:aged-out
console.log("settled: " + ids());
ctx.ui.filter = "laptop/bbbbbb"; // live session who left group:wolf-pack
console.log("left: " + ids());
ctx.ui.filter = "laptop/human"; // person who posted in group:wolf-pack and has group:aged-out in account.groups
console.log("person: " + ids());
`

// Filtering conversations to a settled session, a session that left a group, or a person still
// keeps every sender's messages in any group they posted in (including via account.groups once the
// person's own post ages out, #1266).
func TestVisibleMessagesIncludesPastGroupSenders(t *testing.T) {
	got := runPage(t, visibleGroupHarness,
		"HIDDEN", "OWN_MEANING", "TAG_WAIT_MS", "sortsBy", "tagsOf", "hasTag", "inGroup",
		"me", "myName", "nameOf", "findSession", "visibleMessages")
	wantLines(t, got, []string{
		"settled: 1,2,3,5",
		"left: 1,2,3",
		"person: 1,2,3,5",
	})
}

const trimGroupHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
const ctx = {
  ui: {
    state: { account: { name: "tyler", addr: "laptop/human", groups: ["group:aged-out"] } },
    messages: [],
    ids: new Set(),
  },
  MAX_MESSAGES: 2,
  MAX_OWN_MESSAGES: 2,
  MAX_GROUP_MESSAGES: 3,
};
vm.createContext(ctx);
vm.runInContext(src + "\nthis.trimMessages = trimMessages;", ctx);

const add = (id, fromAddr, toKind, to, toAddr = "") => {
  ctx.ui.messages.push({ id, fromAddr, toKind, to, toAddr });
  ctx.ui.ids.add(id);
};
add("dm1", "laptop/aaaaaa", "session", "tyler", "laptop/human"); // direct DM to person
add("g0", "laptop/aaaaaa", "group", "group:aged-out");           // group reply known only via account.groups
add("g1", "laptop/aaaaaa", "group", "group:wolf-pack");          // agent posted before person
add("g2", "laptop/human", "group", "group:wolf-pack");           // person posted (counts in own, not group)
add("g3", "laptop/bbbbbb", "group", "group:wolf-pack");          // agent replied
add("g4", "laptop/bbbbbb", "group", "group:wolf-pack");          // 4th group reply: evicts g0, NEVER dm1
add("n1", "laptop/aaaaaa", "all", "*");
add("n2", "laptop/aaaaaa", "all", "*");
add("n3", "laptop/aaaaaa", "all", "*");

ctx.trimMessages();
console.log("kept: " + ctx.ui.messages.map((m) => m.id).join(","));
`

// Browser-side trimming gives group replies their own MAX_GROUP_MESSAGES budget apart from
// MAX_OWN_MESSAGES, so busy group replies cannot evict DMs, and respects account.groups (#1266).
func TestTrimMessagesKeepsPersonsGroupHistory(t *testing.T) {
	got := runPage(t, trimGroupHarness, "me", "trimMessages")
	wantLines(t, got, []string{
		"kept: dm1,g1,g2,g3,g4,n2,n3",
	})
}

const accountGroupsOnlyYoursHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
const ctx = {
  ui: {
    state: {
      account: { name: "tyler", addr: "laptop/human", groups: ["group:wolf-pack"] },
      devices: [],
    },
    messages: [
      // Person's own post has aged out; only agents' replies remain in ui.messages.
      { id: "r1", from: "quiet-otter", fromAddr: "laptop/aaaaaa", toKind: "group", to: "group:wolf-pack" },
      { id: "r2", from: "calm-heron", fromAddr: "laptop/cccccc", toKind: "group", to: "group:other" },
    ],
    conversation: null,
    restored: null,
    draftTo: null,
    draftGroup: null,
    outbox: [],
    filter: null,
  },
  named: new Map(),
  personNames: new Set(["tyler"]),
  tagWanted: new Map(),
  stateAskedAt: 0,
  onlyMine: true,
};
vm.createContext(ctx);
vm.runInContext(src + "\nthis.onlyYours = onlyYours; this.groupMembers = groupMembers;", ctx);

const list = [
  { key: "tag:group:wolf-pack", kind: "group", title: "group:wolf-pack", messages: [ctx.ui.messages[0]] },
  { key: "tag:group:other", kind: "group", title: "group:other", messages: [ctx.ui.messages[1]] },
];
console.log("onlyMine: " + ctx.onlyYours(list).map((c) => c.key).join(" "));
console.log("members: " + ctx.groupMembers(list[0]).map((r) => r.name).join(" "));

ctx.ui.state.account.left = ["group:wolf-pack"];
console.log("after-leave: " + ctx.onlyYours(list).map((c) => c.key).join(" "));
console.log("members-after-leave: " + ctx.groupMembers(list[0]).map((r) => r.name).join(" "));
`

// Even after the person's own post in a group ages out of ui.messages, account.groups keeps the
// group in "Only conversations you're in" and the person in its members until they leave it (#1266).
func TestAccountGroupsSurvivePostEviction(t *testing.T) {
	got := runPage(t, accountGroupsOnlyYoursHarness,
		"HIDDEN", "OWN_MEANING", "TAG_WAIT_MS", "sortsBy", "tagsOf", "hasTag", "inGroup",
		"devices", "me", "myName", "hasLeft", "isPerson", "people", "findPerson", "nameOf", "fromName", "toName", "findSession",
		"conversationOf", "groupConversation", "dmKey", "draftConversation", "myMessages", "yourKeys", "onlyYours", "groupMembers")
	wantLines(t, got, []string{
		"onlyMine: tag:group:wolf-pack",
		"members: quiet-otter tyler",
		"after-leave: ",
		"members-after-leave: quiet-otter",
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
