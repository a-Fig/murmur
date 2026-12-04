package daemon_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/tags"
	"github.com/a-Fig/murmur/internal/web"
)

// Tests of the page's messages from before its daemon started (#138): they are read back from the
// logs the clone holds, so a conversation is whole whenever the daemon last ran.

// pageHas says pg's messages are those with these subjects, in this order.
func pageHas(pg *page, want ...string) func() bool {
	return func() bool {
		msgs, _ := pg.messages("")
		return reflect.DeepEqual(subjects(msgs), want)
	}
}

// A daemon that restarts shows the conversation it had read before: on the page, in lookup, and
// the sessions' starts in the Recent view. What comes next follows it, and nothing is shown twice.
func TestPageKeepsAConversationAcrossARestart(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	a, b := newDevice(t, remote), newDevice(t, remote)
	alice, _ := a.session("aaaaaa", "")
	bob, _ := b.session("bbbbbb", "")
	eventually(t, "presence", func() bool { return a.seesSession(bob) && b.seesSession(alice) })
	aliceName := b.named(alice)

	pb := b.page()
	a.send("aaaaaa", bob, "first", "how far along is the parser?")
	eventually(t, "the first message on b's page", pageHas(pb, "first"))
	b.send("bbbbbb", alice, "second", "done but for the errors")
	eventually(t, "the answer on b's page", pageHas(pb, "first", "second"))
	eventually(t, "alice's start on b's page", func() bool {
		acts, _ := pb.activity("")
		return hasAct(acts, web.ActStarted, alice, nil)
	})

	b.restart()
	pb = b.page()
	eventually(t, "the conversation on the page of the daemon that started", pageHas(pb, "first", "second"))
	msgs, _ := pb.messages("")
	if m := msgs[0]; m.Body != "how far along is the parser?" || m.FromAddr != alice || m.ToAddr != bob || m.From != aliceName {
		t.Errorf("the first message came back as %+v", m)
	}
	eventually(t, "alice's start in the Recent view again", func() bool {
		acts, _ := pb.activity("")
		return hasAct(acts, web.ActStarted, alice, func(x web.Activity) bool { return x.Who == aliceName })
	})
	var looked []string
	for _, m := range b.do(proto.Request{Op: proto.OpLookup, Name: aliceName, Limit: 10}).Lookup.Messages {
		looked = append(looked, m.Subject)
	}
	if !reflect.DeepEqual(looked, []string{"first", "second"}) {
		t.Errorf("lookup shows %q of alice's messages, want both", looked)
	}

	a.send("aaaaaa", "*", "third", "")
	eventually(t, "what was sent after the restart, after the rest", pageHas(pb, "first", "second", "third"))
	// A second restart reads the same commits back again, and the page still has each once.
	b.restart()
	eventually(t, "all three after another restart", pageHas(b.page(), "first", "second", "third"))
}

// A device that joins later is granted the team's keys, and its page then shows the conversation
// from before it joined, which every device may read. Its sessions are given none of it.
func TestPageOfADeviceThatJoinsLaterShowsEarlierConversations(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	a, b := newDevice(t, remote), newDevice(t, remote)
	alice, _ := a.session("aaaaaa", "")
	bob, _ := b.session("bbbbbb", "")
	eventually(t, "presence", func() bool { return a.seesSession(bob) && b.seesSession(alice) })
	a.send("aaaaaa", bob, "before c joined", "")
	eventually(t, "the first message on b's page", pageHas(b.page(), "before c joined"))
	b.send("bbbbbb", alice, "an answer, before c joined", "")
	eventually(t, "the answer on a's page", pageHas(a.page(), "before c joined", "an answer, before c joined"))

	// Not waiting for its key: the page is open, and has asked, before the grant comes, where that
	// is how the timing falls. Nothing holds the grant back until then.
	c := newDeviceWith(t, remote, func(d *device) { d.noKey = true })
	c.session("cccccc", "")
	// As the page asks: each call carries the cursor the one before gave, and a message it has is
	// known by its ID. What is read back after its first call must still reach it.
	pc := c.page()
	cursor, got := "", map[string]string{}
	eventually(t, "the earlier conversation to reach a page that holds a cursor", func() bool {
		msgs, next := pc.messages(cursor)
		cursor = next
		for _, m := range msgs {
			got[m.ID] = m.Subject
		}
		return len(got) >= 2
	})
	if len(got) != 2 {
		t.Errorf("the page was given %v", got)
	}
	eventually(t, "the earlier conversation on c's page, in order", pageHas(pc, "before c joined", "an answer, before c joined"))
	if got := c.do(proto.Request{Op: proto.OpInbox, Session: "cccccc"}).Messages; len(got) != 0 {
		t.Errorf("a session on the device that joined was given %+v", got)
	}
}

// A daemon away for longer than it catches up on passes over what was sent meanwhile: nobody is
// given it. The page shows it all the same, after what the daemon had read before it went.
func TestPageShowsWhatWasSentWhileItsDaemonWasAway(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	a, b := newDevice(t, remote), newDevice(t, remote)
	a.session("aaaaaa", "")
	eventually(t, "presence", func() bool { return a.seesDevices(2) && b.seesDevices(2) })
	a.send("aaaaaa", "*", "before b went", "")
	eventually(t, "the first message on b's page", pageHas(b.page(), "before b went"))

	b.stop()
	ageLastSync(t, b, time.Hour)
	a.send("aaaaaa", "*", "while b was away", "")
	b.start()
	b.session("cccccc", "")

	eventually(t, "both messages on b's page", pageHas(b.page(), "before b went", "while b was away"))
	// The pass that read them back ran after the sync that passed over them, so what that sync
	// queued is all there will be.
	if got := b.do(proto.Request{Op: proto.OpInbox, Session: "cccccc"}).Messages; len(got) != 0 {
		t.Errorf("a session started after the outage was given %+v", got)
	}
}

// A person's group chat keeps every sender's messages past PageMessages and across restarts —
// including when everyone has left the group, and when an older person-messages.jsonl only saved
// the person's own posts and readHistory has to recover agents' replies from the bus log (#1266).
func TestPersonsGroupHistorySurvivesRestartAndBusyTraffic(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	a := newDeviceWith(t, remote, func(d *device) { d.pageMsgs = 4 })
	b := newDevice(t, remote)
	bob, _ := b.session("bbbbbb", "")
	pa := a.page()
	pa.choose("ada")
	eventually(t, "both sides see each other", func() bool {
		return a.seesSession(bob) && b.seesDevices(2)
	})
	b.do(proto.Request{Op: proto.OpTags, Session: "bbbbbb", Add: []string{"group:wolf-pack"}})
	eventually(t, "bob's group tag", func() bool {
		e, ok := a.whoEntry(bob)
		return ok && tags.Has(e.Tags, "group:wolf-pack")
	})

	pa.sendText("group:wolf-pack", "ada starts wolf-pack")
	b.send("bbbbbb", "group:wolf-pack", "bob replies in wolf-pack", "here with the update")
	eventually(t, "both group messages on a's page", func() bool {
		_, ok1 := pa.messageWith("ada starts wolf-pack")
		_, ok2 := pa.messageWith("bob replies in wolf-pack")
		return ok1 && ok2
	})

	// Bob leaves the group, and more than PageMessages unrelated messages arrive.
	b.do(proto.Request{Op: proto.OpTags, Session: "bbbbbb", Remove: []string{"group:wolf-pack"}})
	for i := range 6 {
		b.send("bbbbbb", "*", fmt.Sprintf("chatter %d", i), "")
	}
	eventually(t, "chatter reached a's page", func() bool {
		_, ok := pa.messageWith("chatter 5")
		return ok
	})
	if _, ok := pa.messageWith("bob replies in wolf-pack"); !ok {
		msgs, _ := pa.messages("")
		t.Fatalf("live: bob's reply in group:wolf-pack was evicted; page has %q", subjects(msgs))
	}

	// After a restart, both ada's and bob's messages in group:wolf-pack are still on the page.
	a.restart()
	pa = a.page()
	eventually(t, "wolf-pack messages after restart", func() bool {
		_, ok1 := pa.messageWith("ada starts wolf-pack")
		_, ok2 := pa.messageWith("bob replies in wolf-pack")
		return ok1 && ok2
	})

	// Upgrade path: an older daemon only logged ada's own posts to person-messages.jsonl, with no
	// group-messages.jsonl. Delete group-messages.jsonl, keep only ada's own lines in
	// person-messages.jsonl, restart, and verify readHistory recovers bob's reply from the fetched
	// bus logs AND persists it to group-messages.jsonl so it survives a second restart even after
	// unrelated commits age it completely past historyDepth*PageMessages.
	self := a.self()
	a.stop()
	path := filepath.Join(a.gitDir, brand.StateDir, "person-messages.jsonl")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var e bus.Event
		if json.Unmarshal([]byte(line), &e) == nil && e.From == self+"/"+bus.PersonSession {
			kept = append(kept, line)
		}
	}
	if err := os.WriteFile(path, []byte(strings.Join(kept, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(a.gitDir, brand.StateDir, "group-messages.jsonl"))
	_ = os.Remove(filepath.Join(a.gitDir, brand.StateDir, "person-groups.json"))
	// Also strip "groups" from state.json to simulate upgrading from a daemon before state.Groups existed.
	statePath := filepath.Join(a.gitDir, brand.StateDir, "state.json")
	if stRaw, err := os.ReadFile(statePath); err == nil {
		var stMap map[string]any
		if json.Unmarshal(stRaw, &stMap) == nil {
			delete(stMap, "groups")
			if out, err := json.Marshal(stMap); err == nil {
				_ = os.WriteFile(statePath, out, 0o600)
			}
		}
	}
	a.start()
	pa = a.page()
	eventually(t, "readHistory recovers bob's reply past PageMessages", func() bool {
		_, ok1 := pa.messageWith("ada starts wolf-pack")
		_, ok2 := pa.messageWith("bob replies in wolf-pack")
		return ok1 && ok2
	})

	// Push more than historyDepth*PageMessages (8*4 = 32) unrelated messages so bob's reply is
	// completely outside readHistory's commit scan, then restart a second time.
	for i := range 36 {
		b.send("bbbbbb", "*", fmt.Sprintf("later chatter %d", i), "")
	}
	eventually(t, "later chatter reached a's page", func() bool {
		_, ok := pa.messageWith("later chatter 35")
		return ok
	})
	a.restart()
	pa = a.page()
	eventually(t, "persisted group reply survives second restart past readHistory window", func() bool {
		_, ok1 := pa.messageWith("ada starts wolf-pack")
		_, ok2 := pa.messageWith("bob replies in wolf-pack")
		return ok1 && ok2
	})
	if got := pa.state().Account.Groups; !reflect.DeepEqual(got, []string{"group:wolf-pack"}) {
		t.Errorf("account.Groups = %q, want [group:wolf-pack]", got)
	}
}
