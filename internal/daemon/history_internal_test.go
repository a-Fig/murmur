package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/web"
)

func TestGroupHistorySurvivesOlderStateSave(t *testing.T) {
	d := historyDaemon(t, 2)
	post := sentAt("0000000000000001", 1)
	post.From, post.To = d.personAddr(), "group:wolf-pack"
	reply := sentAt("0000000000000002", 2)
	reply.To = post.To
	d.recordMessageLocked(post)
	d.recordMessageLocked(reply)
	if err := os.Remove(d.personLogPath()); err != nil {
		t.Fatal(err)
	}
	// Simulate the older writer dropping the membership after the person's post aged out.
	b, err := os.ReadFile(d.statePath())
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]json.RawMessage
	if err := json.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}
	delete(saved, "groups")
	if err := writeJSON(d.statePath(), saved); err != nil {
		t.Fatal(err)
	}
	unknown := sentAt("0000000000000003", 3)
	unknown.To = "group:previous"
	if !d.appendMsgLog(d.groupLogPath(), unknown, "test") {
		t.Fatal("failed writing the previously retained reply")
	}

	fresh := historyDaemon(t, 2)
	fresh.dir = d.dir
	if err := fresh.loadState(); err != nil {
		t.Fatal(err)
	}
	fresh.loadPersonLog()
	fresh.loadGroupLog()
	if !slices.Equal(fresh.st.Groups, []string{post.To}) || !fresh.msgKeys[msgKey(reply)] {
		t.Errorf("the person's group and reply should survive the older daemon's save, groups %q", fresh.st.Groups)
	}
	if !fresh.rewriteGroupLogLocked() {
		t.Fatal("could not rewrite the group log")
	}
	events, _, _ := fresh.readMsgLog(fresh.groupLogPath(), maxGroupLog, "group messages", nil)
	if len(events) != 2 || events[0].ID != reply.ID || events[1].ID != unknown.ID {
		t.Errorf("rewriting the group log should keep both retained replies, got %+v", events)
	}
}

func TestGroupMembershipUsesNewerSuccessfulSave(t *testing.T) {
	for _, sideNewer := range []bool{false, true} {
		d := historyDaemon(t, 2)
		stateGroups, sideGroups := []string{"group:state"}, []string{"group:side"}
		if err := writeJSON(d.statePath(), state{Groups: stateGroups}); err != nil {
			t.Fatal(err)
		}
		if err := writeJSON(d.personGroupsPath(), sideGroups); err != nil {
			t.Fatal(err)
		}
		older, want := d.personGroupsPath(), stateGroups
		if sideNewer {
			older, want = d.statePath(), sideGroups
		}
		then := time.Now().Add(-time.Minute)
		if err := os.Chtimes(older, then, then); err != nil {
			t.Fatal(err)
		}
		if err := d.loadState(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(d.st.Groups, want) {
			t.Errorf("loaded membership %q, want %q from the newer file", d.st.Groups, want)
		}
	}
}

func historyDaemon(t *testing.T, pageMessages int) *Daemon {
	t.Helper()
	return &Daemon{opt: Options{PageMessages: pageMessages}, dir: t.TempDir(), log: log.New(io.Discard, "", 0), device: "here-0001",
		started: time.Now(), msgIDs: map[string]bool{}, actIDs: map[string]bool{}}
}

var historyBase = time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC)

// sentAt is a message with id as its ID and subject, sent min minutes into the test's morning.
func sentAt(id string, min int) bus.Event {
	return bus.Event{V: bus.Version, ID: id, Type: bus.Message, From: "there-0002/aaaaaa", To: "*", Subject: id,
		At: historyBase.Add(time.Duration(min) * time.Minute)}
}

func (d *Daemon) pageSubjects() (subjects []string, seqs []uint64) {
	for _, m := range d.msgs {
		subjects, seqs = append(subjects, m.e.Subject), append(seqs, m.seq)
	}
	return subjects, seqs
}

// What is read back goes among the page's messages by when it was sent, each once, and the page's
// limit keeps the newest. A page that asked before is given them all again, as their numbers are
// new; it knows the ones it has by their IDs.
func TestHistoryMergesByTimeAndRenumbers(t *testing.T) {
	d := historyDaemon(t, 4)
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, e := range []bus.Event{sentAt("m3", 3), sentAt("m5", 5)} {
		d.keepMessageLocked(e)
	}
	before := d.msgSeq

	d.mergeMessagesLocked([]bus.Event{sentAt("m1", 1), sentAt("m2", 2), sentAt("m3", 3), sentAt("m4", 4), sentAt("m4", 4)})
	got, seqs := d.pageSubjects()
	if !slices.Equal(got, []string{"m2", "m3", "m4", "m5"}) {
		t.Fatalf("the page holds %q, want the newest four in the order sent", got)
	}
	for i, seq := range seqs {
		if seq <= before || i > 0 && seq <= seqs[i-1] {
			t.Fatalf("numbers %v: each must pass %d and the one before, or a cursor from before misses it", seqs, before)
		}
	}
	if len(d.msgIDs) != 4 || d.msgIDs["m1"] || !d.msgIDs["m4"] {
		t.Errorf("the IDs known are %v", d.msgIDs)
	}
}

// With nothing new to keep, the page's messages are left as they were, numbers and all: a page isn't
// given again what it has each time the logs are read back. That holds when what was read is all
// older than a full page's messages, as when a message was dropped while the read was under way.
func TestHistoryWithNothingToAddChangesNothing(t *testing.T) {
	d := historyDaemon(t, 3)
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, e := range []bus.Event{sentAt("m3", 3), sentAt("m4", 4), sentAt("m5", 5)} {
		d.keepMessageLocked(e)
	}
	_, was := d.pageSubjects()
	for _, read := range [][]bus.Event{
		nil,
		{sentAt("m3", 3), sentAt("m5", 5)},
		{sentAt("m1", 1), sentAt("m2", 2), sentAt("m4", 4)},
	} {
		d.mergeMessagesLocked(read)
		got, seqs := d.pageSubjects()
		if !slices.Equal(got, []string{"m3", "m4", "m5"}) || !slices.Equal(seqs, was) || d.msgSeq != was[2] {
			t.Fatalf("after reading back %d: %q numbered %v up to %d, want them as they were, %v", len(read), got, seqs, d.msgSeq, was)
		}
		if len(d.msgIDs) != 3 || d.msgIDs["m1"] {
			t.Fatalf("the IDs known are %v", d.msgIDs)
		}
	}
}

// A page that holds a cursor when earlier messages are read back is given every message again, in
// order, the ones it has among them: it passes over those by their IDs. Its next call brings
// nothing more. A read that adds nothing leaves the cursor it holds good.
func TestHistoryIsGivenToAPageThatHoldsACursor(t *testing.T) {
	d := historyDaemon(t, 4)
	src := pageSource{d}
	ctx := context.Background()
	call := func(cursor string) ([]string, string) {
		t.Helper()
		msgs, next, _, err := src.Messages(ctx, cursor)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, m := range msgs {
			got = append(got, m.Subject)
		}
		return got, next
	}
	merge := func(events ...bus.Event) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.mergeMessagesLocked(events)
	}

	d.mu.Lock()
	d.keepMessageLocked(sentAt("m3", 3))
	d.keepMessageLocked(sentAt("m5", 5))
	d.mu.Unlock()
	got, held := call("")
	if !slices.Equal(got, []string{"m3", "m5"}) {
		t.Fatalf("the page's first call: %q", got)
	}

	merge(sentAt("m3", 3), sentAt("m5", 5))
	if got, next := call(held); len(got) != 0 || next != held {
		t.Fatalf("after a read that added nothing, the cursor brought %q and became %q, from %q", got, next, held)
	}

	merge(sentAt("m1", 1), sentAt("m4", 4))
	got, next := call(held)
	if !slices.Equal(got, []string{"m1", "m3", "m4", "m5"}) {
		t.Fatalf("after earlier messages were read back, the cursor the page held brought %q, want all four in order", got)
	}
	if got, again := call(next); len(got) != 0 || again != next {
		t.Errorf("the call after that brought %q", got)
	}
	if got, _ := call(""); !slices.Equal(got, []string{"m1", "m3", "m4", "m5"}) {
		t.Errorf("a page that starts now is given %q", got)
	}
}

// A read of the logs that doesn't come, as with a git that hangs, costs the page one wait: the call
// that waited it out says so, and no call after it waits.
func TestAReadThatDoesNotComeIsWaitedForOnce(t *testing.T) {
	d := historyDaemon(t, 4)
	d.historyRead, d.historyWant, d.bgCtx = make(chan struct{}), make(chan struct{}), context.Background()
	began := time.Now()
	d.awaitHistory(context.Background())
	if took := time.Since(began); took < historyWait {
		t.Errorf("the first call waited %s, want the whole %s", took, historyWait)
	}
	select {
	case <-d.historyWant:
	default:
		t.Error("the call didn't ask for the logs to be read back")
	}
	began = time.Now()
	d.awaitHistory(context.Background())
	if took := time.Since(began); took > historyWait/2 {
		t.Errorf("a second call waited %s for a read the first had waited out", took)
	}
}

// A person's own messages are counted apart from the rest when history is merged, as when they
// are read.
func TestHistoryCountsAPersonsMessagesApart(t *testing.T) {
	d := historyDaemon(t, 2)
	d.mu.Lock()
	defer d.mu.Unlock()
	own := sentAt("mine", 1)
	own.To = d.personAddr()
	d.mergeMessagesLocked([]bus.Event{own, sentAt("m2", 2), sentAt("m3", 3), sentAt("m4", 4)})
	if got, _ := d.pageSubjects(); !slices.Equal(got, []string{"mine", "m3", "m4"}) || d.ownMsgs != 1 {
		t.Errorf("the page holds %q with %d of the person's, want theirs and the newest two", got, d.ownMsgs)
	}
}

// Other senders' messages in a group the person has posted in stay in their own groupMsgs budget
// instead of being evicted by PageMessages — both when sent after the person's post and when sent
// before it (#1266).
func TestHistoryKeepsOtherSendersInPersonsGroup(t *testing.T) {
	d := historyDaemon(t, 2)
	d.mu.Lock()
	defer d.mu.Unlock()

	agentBefore := sentAt("agent-before", 1)
	agentBefore.To = "group:wolf-pack"
	personPost := sentAt("person-post", 2)
	personPost.From, personPost.To = d.personAddr(), "group:wolf-pack"
	agentAfter := sentAt("agent-after", 3)
	agentAfter.To = "group:wolf-pack"
	otherGroup := sentAt("other-group", 4)
	otherGroup.To = "group:unrelated"

	// Live arrival: agent posts first, person posts second, agent replies third, then busy traffic.
	for _, e := range []bus.Event{agentBefore, personPost, agentAfter, otherGroup, sentAt("noise1", 5), sentAt("noise2", 6)} {
		d.recordMessageLocked(e)
	}
	want := []string{"agent-before", "person-post", "agent-after", "noise1", "noise2"}
	if got, _ := d.pageSubjects(); !slices.Equal(got, want) || d.ownMsgs != 1 || d.groupMsgs != 2 {
		t.Fatalf("live: page holds %q with ownMsgs=%d groupMsgs=%d, want %q with 1/2", got, d.ownMsgs, d.groupMsgs, want)
	}
	if !slices.Equal(d.st.Groups, []string{"group:wolf-pack"}) {
		t.Fatalf("state.Groups = %q, want [group:wolf-pack]", d.st.Groups)
	}

	// Merge from history in chronological order: all three group:wolf-pack messages survive past PageMessages=2.
	fresh := historyDaemon(t, 2)
	fresh.mu.Lock()
	defer fresh.mu.Unlock()
	fresh.mergeMessagesLocked([]bus.Event{agentBefore, personPost, agentAfter, otherGroup, sentAt("noise1", 5), sentAt("noise2", 6)})
	if got, _ := fresh.pageSubjects(); !slices.Equal(got, want) || fresh.ownMsgs != 1 || fresh.groupMsgs != 2 {
		t.Fatalf("merge: page holds %q with ownMsgs=%d groupMsgs=%d, want %q with 1/2", got, fresh.ownMsgs, fresh.groupMsgs, want)
	}
}

// Group replies have their own budget apart from the person's DMs (in memory and on disk), so a
// busy group cannot evict older DMs; and both JSONL logs cut themselves back at runtime (#1266).
func TestGroupRepliesDoNotEvictDirectMessagesAndLogsTrimAtRuntime(t *testing.T) {
	d := historyDaemon(t, 2)
	d.mu.Lock()
	defer d.mu.Unlock()

	dm := sentAt("important-dm", 1)
	dm.To = d.personAddr()
	post := sentAt("person-post", 2)
	post.From, post.To = d.personAddr(), "group:busy"
	d.recordMessageLocked(dm)
	d.recordMessageLocked(post)

	// Send more than 2*maxGroupLog group replies to trigger both memory cap and runtime log cutback.
	const totalReplies = 2*maxGroupLog + 5
	for i := range totalReplies {
		r := sentAt(fmt.Sprintf("r-%04d", i), 3+i)
		r.To = "group:busy"
		d.recordMessageLocked(r)
	}
	if d.ownMsgs != 2 || d.groupMsgs != maxGroupLog {
		t.Fatalf("counts: ownMsgs=%d groupMsgs=%d, want 2 and %d", d.ownMsgs, d.groupMsgs, maxGroupLog)
	}
	if !d.msgKeys[msgKey(dm)] || !d.msgKeys[msgKey(post)] {
		t.Fatal("busy group replies evicted the person's DM or own group post")
	}
	raw, err := os.ReadFile(d.groupLogPath())
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(raw), "\n"); n > maxGroupLog+10 {
		t.Fatalf("group-messages.jsonl wasn't trimmed at runtime: %d lines", n)
	}
	// person-messages.jsonl holds only direct messages (the DM + person's post), not group replies.
	praw, err := os.ReadFile(d.personLogPath())
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(praw), "\n"); n != 2 {
		t.Fatalf("person-messages.jsonl has %d lines, want 2 (DM + person post only)", n)
	}

	// Direct person log also trims at runtime past 2*maxPersonLog, and state.Groups survives even
	// after the person's original group post has been evicted from person-messages.jsonl.
	d.personLogLines = 2 * maxPersonLog
	for i := range maxPersonLog + 2 {
		m := sentAt(fmt.Sprintf("dm-%04d", i), 10000+i)
		m.To = d.personAddr()
		d.recordMessageLocked(m)
	}
	praw, err = os.ReadFile(d.personLogPath())
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(praw), "\n"); n > maxPersonLog+10 {
		t.Fatalf("person-messages.jsonl wasn't trimmed at runtime: %d lines", n)
	}
	if d.msgKeys[msgKey(post)] {
		t.Fatal("expected original group post to age out after maxPersonLog+2 newer DMs")
	}
	if !slices.Contains(d.st.Groups, "group:busy") {
		t.Fatalf("state.Groups lost group:busy after original post aged out: %q", d.st.Groups)
	}
}

// state.Groups is bounded at runtime to maxPersonGroups most recently posted groups, and evicting
// an old group keeps message bucket counters accurate (#1266).
func TestPersonGroupsBoundedAtRuntime(t *testing.T) {
	d := historyDaemon(t, 2)
	d.mu.Lock()
	defer d.mu.Unlock()

	for i := range maxPersonGroups + 10 {
		g := fmt.Sprintf("group:g%03d", i)
		p := sentAt(fmt.Sprintf("p-%03d", i), i*2)
		p.From, p.To = d.personAddr(), g
		r := sentAt(fmt.Sprintf("r-%03d", i), i*2+1)
		r.To = g
		d.recordMessageLocked(p)
		d.recordMessageLocked(r)
	}
	if len(d.st.Groups) != maxPersonGroups {
		t.Fatalf("len(state.Groups) = %d, want %d", len(d.st.Groups), maxPersonGroups)
	}
	if slices.Contains(d.st.Groups, "group:g000") || !slices.Contains(d.st.Groups, fmt.Sprintf("group:g%03d", maxPersonGroups+9)) {
		t.Fatalf("state.Groups didn't keep the newest %d groups: first=%q last=%q", maxPersonGroups, d.st.Groups[0], d.st.Groups[len(d.st.Groups)-1])
	}
	if d.groupMsgs != maxPersonGroups {
		t.Fatalf("groupMsgs = %d, want %d", d.groupMsgs, maxPersonGroups)
	}
	if other := len(d.msgs) - d.ownMsgs - d.groupMsgs; other > d.opt.PageMessages {
		t.Fatalf("other messages = %d, exceeds PageMessages=%d", other, d.opt.PageMessages)
	}
}

// On a cold upgrade whose person-messages.jsonl already exceeds maxPersonLog, loadPersonLog still
// seeds state.Groups from group posts older than the newest maxPersonLog lines (#1266).
func TestColdUpgradeSeedsGroupFromOverflowedPersonLog(t *testing.T) {
	d := historyDaemon(t, 4)
	d.st.Inbox = map[string][]*inMsg{}
	d.mu.Lock()
	defer d.mu.Unlock()

	oldPost := sentAt("0000000000000001", 1)
	oldPost.From, oldPost.To, oldPost.Subject = d.personAddr(), "group:ancient", "old-group-post"
	if !d.appendMsgLog(d.personLogPath(), oldPost, "test") {
		t.Fatal("failed writing old post")
	}
	var lastID string
	for i := range maxPersonLog + 5 {
		lastID = fmt.Sprintf("%016x", i+2)
		m := sentAt(lastID, 2+i)
		m.To, m.Subject = d.personAddr(), fmt.Sprintf("dm-%04d", i)
		if !d.appendMsgLog(d.personLogPath(), m, "test") {
			t.Fatal("failed writing dm")
		}
	}
	d.st.PersonLogged = lastID

	d.loadPersonLog()
	if !slices.Contains(d.st.Groups, "group:ancient") {
		t.Fatalf("state.Groups = %q, want group:ancient seeded past maxPersonLog", d.st.Groups)
	}
	if d.msgKeys[msgKey(oldPost)] {
		t.Fatal("expected old-group-post itself to be trimmed from the 2000-line direct window")
	}
}

// Backfilling older group replies and promoting replies already in memory rewrites
// group-messages.jsonl once in chronological order with no duplicates (#1266).
func TestSyncGroupLogWritesChronologicalPromotedAndBackfilledReplies(t *testing.T) {
	d := historyDaemon(t, 10)
	d.mu.Lock()
	defer d.mu.Unlock()

	// reply1 arrives live before the group is known (lands in bucketOther, not on disk).
	reply1 := sentAt("00000000000000a1", 1)
	reply1.To, reply1.Subject = "group:wolf-pack", "reply-1"
	d.recordMessageLocked(reply1)

	// Group becomes known via addPersonGroupLocked (e.g. readHistory saw an aged-out post),
	// reply3 arrives live and appends, then an older reply2 is backfilled by mergeMessagesLocked.
	d.addPersonGroupLocked("group:wolf-pack")
	reply3 := sentAt("00000000000000a3", 30)
	reply3.To, reply3.Subject = "group:wolf-pack", "reply-3"
	d.recordMessageLocked(reply3)

	reply2 := sentAt("00000000000000a2", 15)
	reply2.To, reply2.Subject = "group:wolf-pack", "reply-2"
	d.mergeMessagesLocked([]bus.Event{reply2})
	synced := 0
	wasSync := syncFile
	syncFile = func(f *os.File) error {
		synced++
		return wasSync(f)
	}
	defer func() { syncFile = wasSync }()
	d.syncGroupLogLocked()
	if synced == 0 {
		t.Fatal("rewriteMsgLog didn't flush via writeSynced")
	}

	// Reload on a fresh daemon and verify order and completeness on disk.
	raw, err := os.ReadFile(d.groupLogPath())
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 3 {
		t.Fatalf("group-messages.jsonl has %d lines, want 3:\n%s", len(lines), raw)
	}
	fresh := historyDaemon(t, 10)
	fresh.dir = d.dir
	fresh.st.Groups = []string{"group:wolf-pack"}
	fresh.mu.Lock()
	defer fresh.mu.Unlock()
	fresh.loadGroupLog()
	if got, _ := fresh.pageSubjects(); !slices.Equal(got, []string{"reply-1", "reply-2", "reply-3"}) {
		t.Fatalf("reloaded group-messages.jsonl has %q, want chronological [reply-1 reply-2 reply-3]", got)
	}
}

// The Recent view's activity merges the same way.
func TestHistoryMergesActivity(t *testing.T) {
	d := historyDaemon(t, 3)
	d.mu.Lock()
	defer d.mu.Unlock()
	act := func(id string, min int) web.Activity {
		return web.Activity{ID: id, Kind: web.ActStarted, Addr: "there-0002/aaaaaa", At: historyBase.Add(time.Duration(min) * time.Minute)}
	}
	d.recordActLocked(act("a2", 2))
	d.recordActLocked(web.Activity{Kind: web.ActStatus, Addr: "there-0002/aaaaaa", Doing: "now", At: historyBase.Add(4 * time.Minute)})
	before := d.actSeq

	d.mergeActsLocked([]web.Activity{act("a2", 2)})
	if d.actSeq != before || len(d.acts) != 2 {
		t.Fatalf("reading back what it has changed the activity: %d kept, numbered to %d", len(d.acts), d.actSeq)
	}
	d.mergeActsLocked([]web.Activity{act("a1", 1), act("a3", 3), act("a2", 2)})
	var kinds []string
	for i, p := range d.acts {
		kinds = append(kinds, p.a.Kind+" "+p.a.At.Sub(historyBase).String())
		if p.seq <= before || i > 0 && p.seq <= d.acts[i-1].seq {
			t.Fatalf("activity %d is numbered %d, after %d", i, p.seq, before)
		}
	}
	if !slices.Equal(kinds, []string{web.ActStarted + " 1m0s", web.ActStarted + " 2m0s", web.ActStarted + " 3m0s", web.ActStatus + " 4m0s"}) {
		t.Errorf("the activity is %q, want the three starts and then the status", kinds)
	}
}

// Two messages with one ID are two messages (#603): another device's, a copy of the ID with an
// earlier time, and the sender's own later one. Each is on the page, under an ID of its own. The
// same event read again is still kept once, and what the limit drops is forgotten whole.
func TestAReusedMessageIDHidesNothing(t *testing.T) {
	d := historyDaemon(t, 10)
	d.mu.Lock()
	defer d.mu.Unlock()
	first := sentAt("m1", 5)
	first.Subject = "the first"
	forged := sentAt("m1", 1)
	forged.From, forged.Subject = "other-0003/bbbbbb", "a copy of the ID, dated before"
	again := sentAt("m1", 9)
	again.Subject = "the sender's own, later"
	for _, e := range []bus.Event{first, forged, again, first, forged} {
		d.recordMessageLocked(e)
	}
	ids := map[string]string{}
	for _, m := range d.msgs {
		ids[m.id] = m.e.Subject
	}
	if len(d.msgs) != 3 || len(ids) != 3 || ids["m1"] != "the first" || len(d.msgIDs) != 3 || len(d.msgKeys) != 3 {
		t.Fatalf("the page holds %v, want the three messages, each under an ID of its own, the first under m1", ids)
	}

	// A restart reads them back in the order of the senders' clocks: all three still, and the same
	// event read twice still once.
	fresh := historyDaemon(t, 10)
	fresh.mu.Lock()
	defer fresh.mu.Unlock()
	fresh.mergeMessagesLocked([]bus.Event{first, forged, again, again})
	got, _ := fresh.pageSubjects()
	if !slices.Equal(got, []string{"a copy of the ID, dated before", "the first", "the sender's own, later"}) {
		t.Errorf("read back, the page holds %q", got)
	}
	if !fresh.msgKeys[msgKey(first)] || len(fresh.msgIDs) != 3 {
		t.Errorf("read back, the IDs known are %v", fresh.msgIDs)
	}

	// Past the limit the oldest goes, and its ID stays its own: a page that loaded earlier still
	// holds it, and would pass over another message given that ID.
	small := historyDaemon(t, 2)
	small.mu.Lock()
	defer small.mu.Unlock()
	for _, e := range []bus.Event{first, forged, again} {
		small.recordMessageLocked(e)
	}
	if len(small.msgs) != 2 || len(small.msgIDs) != 2 || len(small.msgKeys) != 2 || small.msgKeys[msgKey(first)] || small.msgIDs["m1"] {
		t.Errorf("past the limit: %d messages, IDs %v, %d keys", len(small.msgs), small.msgIDs, len(small.msgKeys))
	}
	// A merge sorts the list again, and each message keeps its ID.
	was := map[string]string{}
	for _, m := range small.msgs {
		was[m.e.Subject] = m.id
	}
	late := sentAt("m9", 20)
	small.mergeMessagesLocked([]bus.Event{late})
	for _, m := range small.msgs {
		if id, held := was[m.e.Subject]; held && id != m.id {
			t.Errorf("%q was %s to the page and is %s after a merge", m.e.Subject, id, m.id)
		}
	}
	// Read again, the first is itself again, under its own ID.
	big := historyDaemon(t, 10)
	big.mu.Lock()
	defer big.mu.Unlock()
	big.idOwner, big.idGone = small.idOwner, small.idGone
	big.recordMessageLocked(again)
	big.recordMessageLocked(first)
	for _, m := range big.msgs {
		if (m.id == "m1") != (m.e.Subject == "the first") {
			t.Errorf("%q is %s to the page", m.e.Subject, m.id)
		}
	}
	// Until enough has been dropped since that no page can still hold it.
	for i := 0; i <= idKeep; i++ {
		small.recordMessageLocked(sentAt("x"+strconv.Itoa(i), 30+i))
	}
	if _, owned := small.idOwner["m1"]; owned || len(small.idGone) > idKeep || len(small.idOwner) > idKeep+2 {
		t.Errorf("after %d more messages m1 is still spoken for, or the IDs kept grew: %d gone, %d owned", idKeep, len(small.idGone), len(small.idOwner))
	}

	// The person's unread goes by the ID the page knows a message by.
	d.st.Person = "ada-lovelace"
	d.st.Inbox = map[string][]*inMsg{bus.PersonSession: {{Event: forged}, {Event: first}}}
	if got := d.accountLocked().Unread; len(got) != 2 || got[0] == got[1] || got[1] != "m1" {
		t.Errorf("unread, with two messages of one ID: %v", got)
	}
}

// Replies kept from a group that has aged out of the person's groups don't use up the window a
// restart reads: a tracked group's older replies are still taken, behind them in the log (#1458).
func TestGroupLogWindowSkipsAgedOutGroups(t *testing.T) {
	d := historyDaemon(t, 2)
	d.st.Groups = []string{"group:tracked"}
	tracked := sentAt("0000000000000001", 1)
	tracked.To = "group:tracked"
	// The same reply twice is one reply.
	for range 2 {
		if !d.appendMsgLog(d.groupLogPath(), tracked, "test") {
			t.Fatal("failed writing the tracked reply")
		}
	}
	for i := range maxGroupLog {
		old := sentAt(fmt.Sprintf("%016x", 2+i), 2)
		old.To = "group:aged-out"
		if !d.appendMsgLog(d.groupLogPath(), old, "test") {
			t.Fatal("failed writing an aged-out reply")
		}
	}
	d.loadGroupLog()
	if !d.msgKeys[msgKey(tracked)] || d.groupMsgs != 1 {
		t.Errorf("after a restart the tracked group's reply is kept %v, %d group replies, want true and 1", d.msgKeys[msgKey(tracked)], d.groupMsgs)
	}
	if d.groupLogLines != maxGroupLog+2 {
		t.Errorf("groupLogLines = %d, want every line, %d", d.groupLogLines, maxGroupLog+2)
	}
}
