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
    state: { account: { name: "tyler", addr: "laptop/human", groups: ["group:aged-out", "group:wolf-pack"] } },
    messages: [],
    ids: new Set(),
  },
  MAX_MESSAGES: 2,
  MAX_OWN_MESSAGES: 3,
  MAX_GROUP_MESSAGES: 3,
};
vm.createContext(ctx);
vm.runInContext(src + "\nthis.trimMessages = trimMessages;", ctx);

const add = (id, fromAddr, toKind, to, toAddr = "") => {
  ctx.ui.messages.push({ id, fromAddr, toKind, to, toAddr });
  ctx.ui.ids.add(id);
};
add("dm1", "laptop/aaaaaa", "session", "tyler", "laptop/human"); // direct DM to person
add("g0", "laptop/aaaaaa", "group", "group:aged-out");           // group reply known via account.groups
add("g1", "laptop/aaaaaa", "group", "group:wolf-pack");          // agent posted before person
add("g2", "laptop/human", "group", "group:wolf-pack");           // person posted (counts in own, not group)
add("g3", "laptop/bbbbbb", "group", "group:wolf-pack");          // agent replied
add("g4", "laptop/bbbbbb", "group", "group:wolf-pack");          // 4th group reply: evicts g0, NEVER dm1
add("dp", "laptop/human", "group", "group:dropped-from-100");    // person post in a group daemon dropped from 100-group list
add("dr", "laptop/aaaaaa", "group", "group:dropped-from-100");   // reply in dropped group counts in rest, not group
add("n1", "laptop/aaaaaa", "all", "*");
add("n2", "laptop/aaaaaa", "all", "*");

ctx.trimMessages();
console.log("kept: " + ctx.ui.messages.map((m) => m.id).join(","));
`

// Browser-side trimming gives group replies their own MAX_GROUP_MESSAGES budget apart from
// MAX_OWN_MESSAGES, so busy group replies cannot evict DMs, and follows account.groups (#1266).
func TestTrimMessagesKeepsPersonsGroupHistory(t *testing.T) {
	got := runPage(t, trimGroupHarness, "me", "trimMessages")
	wantLines(t, got, []string{
		"kept: dm1,g1,g2,g3,g4,dp,n1,n2",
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
      { id: "r1", from: "quiet-otter", fromAddr: "laptop/aaaaaa", toKind: "group", to: "group:wolf-pack", sortAt: 10 },
      { id: "r2", from: "calm-heron", fromAddr: "laptop/cccccc", toKind: "group", to: "group:other", sortAt: 20 },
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
vm.runInContext(src + "\nthis.onlyYours = onlyYours; this.groupMembers = groupMembers; this.conversations = conversations;", ctx);

const list = ctx.conversations();
console.log("all: " + list.map((c) => c.key + ":" + c.messages.length).join(" "));
console.log("onlyMine: " + ctx.onlyYours(list).map((c) => c.key).join(" "));
const wolf = list.find((c) => c.key === "tag:group:wolf-pack");
console.log("members: " + ctx.groupMembers(wolf).map((r) => r.name).join(" "));

ctx.ui.state.account.left = ["group:wolf-pack"];
console.log("after-leave-onlyMine: " + ctx.onlyYours(list).map((c) => c.key).join(" "));
console.log("after-leave-all: " + ctx.conversations().map((c) => c.key).join(" "));
console.log("members-after-leave: " + ctx.groupMembers(wolf).map((r) => r.name).join(" "));
`

// Even after everyone leaves a group and the person's own post ages out of ui.messages,
// account.groups keeps it in "Only conversations you're in" until they leave, and All
// conversations still keeps the emptied group reachable with all past messages (#1266).
func TestAccountGroupsSurvivePostEviction(t *testing.T) {
	got := runPage(t, accountGroupsOnlyYoursHarness,
		"HIDDEN", "OWN_MEANING", "TAG_WAIT_MS", "sortsBy", "tagsOf", "hasTag", "inGroup", "liveGroups", "isGroupTag",
		"devices", "me", "myName", "hasLeft", "isPerson", "people", "findPerson", "nameOf", "fromName", "toName", "findSession",
		"visibleMessages", "conversationOf", "groupConversation", "dmKey", "draftConversation", "conversations",
		"myMessages", "yourKeys", "onlyYours", "groupMembers")
	wantLines(t, got, []string{
		"all: tag:group:other:1 tag:group:wolf-pack:1",
		"onlyMine: tag:group:wolf-pack",
		"members: quiet-otter tyler",
		"after-leave-onlyMine: ",
		"after-leave-all: tag:group:other tag:group:wolf-pack",
		"members-after-leave: quiet-otter",
	})
}

const firstPollSnapshotHarness = `
const vm = require("vm");
const fs = require("fs");
const src = fs.readFileSync(process.argv[2], "utf8");
const ctx = {
  ui: {
    // /api/state returned before readHistory discovered group:wolf-pack (stale account.groups).
    state: { account: { name: "tyler", addr: "laptop/human", groups: [] } },
    messages: [],
    ids: new Set(),
    cursor: "",
  },
  MAX_MESSAGES: 2,
  MAX_OWN_MESSAGES: 2,
  MAX_GROUP_MESSAGES: 5,
  tokenEra: 1,
  arrivedAt: 0,
  personNames: new Set(),
  learn: () => {},
  when: () => 1000,
  api: async () => ({
    cursor: "run-5",
    groups: ["group:wolf-pack"], // /api/messages snapshot after readHistory
    messages: [
      { id: "r1", from: "quiet-otter", fromAddr: "laptop/aaaaaa", toKind: "group", to: "group:wolf-pack" },
      { id: "r2", from: "brisk-finch", fromAddr: "laptop/bbbbbb", toKind: "group", to: "group:wolf-pack" },
      { id: "n1", from: "quiet-otter", fromAddr: "laptop/aaaaaa", toKind: "all", to: "*" },
      { id: "n2", from: "quiet-otter", fromAddr: "laptop/aaaaaa", toKind: "all", to: "*" },
      { id: "n3", from: "quiet-otter", fromAddr: "laptop/aaaaaa", toKind: "all", to: "*" },
    ],
  }),
};
vm.createContext(ctx);
vm.runInContext(src + "\nthis.fetchMessages = fetchMessages; this.trimMessages = trimMessages;", ctx);
(async () => {
  const msgGroups = await ctx.fetchMessages(1);
  ctx.trimMessages(msgGroups);
  console.log("groups: " + msgGroups.join(","));
  console.log("kept: " + ctx.ui.messages.map((m) => m.id).join(","));
})();
`

// Even when /api/state finishes before readHistory and returns stale account.groups, trimming
// against the groups snapshot returned by /api/messages keeps recovered group replies (#1266).
func TestFirstPollTrimsAgainstMessagesGroupSnapshot(t *testing.T) {
	got := runPage(t, firstPollSnapshotHarness, "me", "fetchMessages", "trimMessages")
	wantLines(t, got, []string{
		"groups: group:wolf-pack",
		"kept: r1,r2,n2,n3",
	})
}
