package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/t3"
	"github.com/a-Fig/murmur/internal/t3db"
)

// What a settled T3 thread leaves unanswered is listed for its sender (#1738). In these tests
// SettleGrace is zero unless one sets it, so a settled thread counts at once.

// settledRig is a daemon with session aaaaaa in a T3 thread, whose state each refresh reads from
// the returned pointer.
func settledRig(t *testing.T) (*Daemon, *t3db.State) {
	d := threadsDaemon(t)
	d.caughtUp = map[string]bool{}
	d.st.Inbox = map[string][]*inMsg{}
	inT3(d, "aaaaaa", 0)
	st := &t3db.State{LastRun: time.Now()}
	d.opt.ThreadState = func(context.Context, string, string, string) (t3db.State, error) { return *st, nil }
	d.refreshThreads(context.Background())
	return d, st
}

func direct(to string) bus.Event {
	return bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.Message, From: "other/xxxxxx", To: to, Subject: "the failing page", At: time.Now()}
}

// listed is the state presence gives message e, "" if it doesn't list it.
func listed(d *Daemon, e bus.Event) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, u := range append(d.unansweredLocked(false), d.unansweredLocked(true)...) {
		if u.ID == e.ID {
			return u.State
		}
	}
	return ""
}

func TestSettledThreadListsWhatItLeftUnanswered(t *testing.T) {
	t.Parallel()
	reply := func(to string) func(*Daemon, bus.Event) {
		return func(d *Daemon, _ bus.Event) {
			d.answeredLocked("aaaaaa", bus.Event{ID: bus.NewID(), Type: bus.Message, From: "dev/aaaaaa", To: to})
		}
	}
	mark := func(states ...string) func(*Daemon, bus.Event) {
		return func(d *Daemon, e bus.Event) {
			for _, s := range states {
				d.markLocked("aaaaaa", e, s)
			}
		}
	}
	for _, tc := range []struct {
		name, to string
		from     string
		then     func(*Daemon, bus.Event)
		want     string
	}{
		{name: "never read", want: bus.UnansweredUnread},
		{name: "told of and not read", then: mark(bus.MarkDelivered), want: bus.UnansweredUnread},
		{name: "handed over", then: mark(bus.MarkHanded), want: bus.UnansweredHanded},
		{name: "told of, then handed over", then: mark(bus.MarkDelivered, bus.MarkHanded), want: bus.UnansweredHanded},
		{name: "read", then: mark(bus.MarkRead), want: bus.UnansweredRead},
		{name: "answered", then: reply("other/xxxxxx")},
		{name: "answered to everyone", then: reply("*")},
		{name: "answered to the sender's device", then: reply("other")},
		{name: "a message to someone else", then: reply("other/yyyyyy"), want: bus.UnansweredUnread},
		{name: "a group's message", to: "group:ui"},
		{name: "a message for everyone", to: "*"},
		{name: "a message to the device", to: "dev"},
		{name: "a person's message", from: "other/" + bus.PersonSession},
		{name: "from the command line", from: "other/" + proto.CLISession},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, st := settledRig(t)
			e := direct("dev/aaaaaa")
			if tc.to != "" {
				e.To = tc.to
			}
			if tc.from != "" {
				e.From = tc.from
			}
			d.mu.Lock()
			d.addInboxLocked("aaaaaa", e)
			if tc.then != nil {
				tc.then(d, e)
			}
			d.mu.Unlock()
			if got := listed(d, e); got != "" {
				t.Fatalf("listed as %q before the thread is settled", got)
			}
			st.Settled = true
			d.refreshThreads(context.Background())
			if got := listed(d, e); got != tc.want {
				t.Errorf("listed as %q, want %q", got, tc.want)
			}
		})
	}
}

// A thread settled and opened again within the grace, one with a run still going, and a subagent
// kept off the mesh leave nobody told.
func TestUnansweredWaitsForTheThreadToStaySettled(t *testing.T) {
	t.Parallel()
	d, st := settledRig(t)
	d.opt.SettleGrace = time.Hour
	e := direct("dev/aaaaaa")
	d.mu.Lock()
	d.addInboxLocked("aaaaaa", e)
	d.mu.Unlock()
	check := func(when, want string) {
		t.Helper()
		d.refreshThreads(context.Background())
		if got := listed(d, e); got != want {
			t.Errorf("%s: listed as %q, want %q", when, got, want)
		}
	}
	long := func() { // the grace passes
		d.mu.Lock()
		defer d.mu.Unlock()
		for k := range d.settledSince {
			d.settledSince[k] = time.Now().Add(-2 * time.Hour)
		}
	}
	st.Settled = true
	check("just settled", "")
	st.Settled = false
	check("opened again", "")
	long()
	st.Settled = true
	check("settled anew", "")
	long()
	check("settled for long", bus.UnansweredUnread)
	st.Busy = true
	check("a run going", "")
	st.Busy = false
	check("the run over", "")
	long()
	check("settled for long again", bus.UnansweredUnread)
	st.Parent = "thread-boss"
	check("a subagent kept off the mesh", "")
}

// A message that comes for a settled thread is dropped, and its sender is told even if the thread
// is opened again: the session never gets it. One for everyone, history, and one for a subagent
// kept off the mesh are dropped with nobody told.
func TestAMessageDroppedForASettledThreadIsListed(t *testing.T) {
	t.Parallel()
	d, st := settledRig(t)
	st.Settled = true
	d.refreshThreads(context.Background())
	e, all, old := direct("dev/aaaaaa"), direct("*"), direct("dev/aaaaaa")
	d.mu.Lock()
	d.queueLocked(e, modeNormal)
	d.queueLocked(all, modeNormal)
	d.queueLocked(old, modeSkip)
	d.mu.Unlock()
	if got := listed(d, e); got != bus.UnansweredDropped {
		t.Errorf("the message is listed as %q", got)
	}
	if listed(d, all) != "" || listed(d, old) != "" {
		t.Error("a message for everyone or from history is listed")
	}
	st.Settled = false
	d.refreshThreads(context.Background())
	if got := listed(d, e); got != bus.UnansweredDropped {
		t.Errorf("once opened again, the message is listed as %q", got)
	}

	st.Parent = "thread-boss"
	d.refreshThreads(context.Background())
	kid := direct("dev/aaaaaa")
	d.mu.Lock()
	d.queueLocked(kid, modeNormal)
	d.mu.Unlock()
	if got := listed(d, kid); got != "" {
		t.Errorf("a subagent's message is listed as %q", got)
	}
}

// Just after a daemon starts, what it dropped for a settled thread is held too, for a session that
// reconnects: if the thread is opened meanwhile the session gets it, and its sender isn't told.
func TestADropAReconnectMakesGoodIsNotListed(t *testing.T) {
	t.Parallel()
	d, st := settledRig(t)
	d.started = time.Now()
	st.Settled = true
	d.refreshThreads(context.Background())
	e := direct("dev/aaaaaa")
	d.mu.Lock()
	d.queueLocked(e, modeNormal)
	d.mu.Unlock()
	if got := listed(d, e); got != "" {
		t.Errorf("listed as %q while it may still be given", got)
	}
	st.Settled = false
	d.refreshThreads(context.Background())
	d.mu.Lock()
	d.catchUpLocked("aaaaaa")
	if len(d.st.Inbox["aaaaaa"]) != 1 {
		t.Errorf("the session's inbox: %v", d.st.Inbox)
	}
	d.mu.Unlock()
	if got := listed(d, e); got != "" {
		t.Errorf("listed as %q though the session got it", got)
	}
}

// The same-device sender is told once, over a restart too, and nothing is told of a message from
// before the daemon remembered them.
func TestARestartRepeatsNoSettledNotice(t *testing.T) {
	t.Parallel()
	d, st := settledRig(t)
	d.sessions["bbbbbb"] = &session{id: "bbbbbb", name: "brisk-finch", started: time.Now()}
	e, before := direct("dev/aaaaaa"), direct("dev/aaaaaa")
	e.From, before.From = "dev/bbbbbb", "dev/bbbbbb"
	d.mu.Lock()
	d.outgoingLocked(before.From, "quiet-otter", before, nil)
	d.outgoingLocked(e.From, "quiet-otter", e, nil)
	d.addInboxLocked("aaaaaa", e)
	d.mu.Unlock()
	st.Settled = true
	d.refreshThreads(context.Background())
	d.refreshThreads(context.Background())
	if n := len(d.st.Inbox["bbbbbb"]); n != 1 {
		t.Fatalf("the sender has %d notices, want 1", n)
	}

	saved, err := json.Marshal(d.st)
	if err != nil {
		t.Fatal(err)
	}
	next, nextSt := settledRig(t)
	next.sessions["bbbbbb"] = &session{id: "bbbbbb", name: "brisk-finch", started: time.Now()}
	if err := json.Unmarshal(saved, &next.st); err != nil {
		t.Fatal(err)
	}
	nextSt.Settled = true
	next.refreshThreads(context.Background())
	if listed(next, e) != bus.UnansweredUnread {
		t.Error("the message is no longer listed after the restart")
	}
	if n := len(next.st.Inbox["bbbbbb"]); n != 1 {
		t.Errorf("after the restart the sender has %d notices, want 1", n)
	}
}

// A handoff that may have got through, its outcome unknown, isn't told as unread: one that timed
// out, and one a restart cut short. One that never started is.
func TestAnUnsureHandoffIsNotListedAsUnread(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		err     error
		restart bool
		want    string
	}{
		"timed out":        {err: errors.New("signal: killed"), want: bus.UnansweredHanded},
		"cut by a restart": {restart: true, want: bus.UnansweredHanded},
		"never started":    {err: t3.ErrNotStarted, want: bus.UnansweredUnread},
	} {
		t.Run(name, func(t *testing.T) {
			d, st := settledRig(t)
			d.pushWarned = map[string]bool{}
			e := direct("dev/aaaaaa")
			d.mu.Lock()
			d.addInboxLocked("aaaaaa", e)
			m, route := d.st.Inbox["aaaaaa"][0], d.sessions["aaaaaa"].route
			m.Pushing = true
			d.mu.Unlock()
			err := d.attempt([]*inMsg{m}, func() error {
				if tc.restart { // what is on disk while the send runs is what the next daemon reads
					raw, err := os.ReadFile(d.statePath())
					if err != nil {
						t.Fatal(err)
					}
					d, st = settledRig(t)
					if err := json.Unmarshal(raw, &d.st); err != nil {
						t.Fatal(err)
					}
				}
				return tc.err
			})
			if !tc.restart {
				d.finishPush(&pushJob{id: "aaaaaa", addr: "dev/aaaaaa", via: viaT3, route: route, msgs: []*inMsg{m}}, err)
			}
			st.Settled = true
			d.refreshThreads(context.Background())
			if got := listed(d, e); got != tc.want {
				t.Errorf("listed as %q, want %q", got, tc.want)
			}
		})
	}
}

// Messages between two sessions here stay out of presence, where they would crowd out another
// device's and cost a push, and one sender's many are told of in one notice for each state.
func TestSameDeviceMessagesStayOutOfPresence(t *testing.T) {
	t.Parallel()
	d, st := settledRig(t)
	d.sessions["bbbbbb"] = &session{id: "bbbbbb", name: "brisk-finch", started: time.Now()}
	remote := direct("dev/aaaaaa")
	const n = bus.MaxUnanswered + 5
	d.mu.Lock()
	d.addInboxLocked("aaaaaa", remote)
	for i := range n {
		e := direct("dev/aaaaaa")
		e.From, e.Subject = "dev/bbbbbb", fmt.Sprint("page ", i+1)
		d.outgoingLocked(e.From, "quiet-otter", e, nil)
		d.addInboxLocked("aaaaaa", e)
		if i > 1 {
			d.markLocked("aaaaaa", e, bus.MarkRead)
		}
	}
	d.mu.Unlock()
	st.Settled = true
	d.refreshThreads(context.Background())
	d.mu.Lock()
	defer d.mu.Unlock()
	if want := []bus.Unanswered{{ID: remote.ID, State: bus.UnansweredUnread}}; !slices.Equal(d.unansweredLocked(false), want) || !slices.Equal(d.unanswered, want) {
		t.Errorf("presence lists %v, last found %v, want %v", d.unansweredLocked(false), d.unanswered, want)
	}
	var got []string
	for _, m := range d.st.Inbox["bbbbbb"] {
		got = append(got, m.Event.Subject)
	}
	want := []string{`quiet-otter hasn't read 2 of your messages, the last "page 2": its T3 thread is settled`,
		fmt.Sprintf(`quiet-otter read %d of your messages, the last "page %d", and hasn't answered. Its T3 thread is settled now, so it won't unless someone opens the thread again.`, n-2, n)}
	if !slices.Equal(got, want) {
		t.Errorf("the sender is told %q, want %q", got, want)
	}
}

// An answer sent to the sender's name counts though the name wasn't known when its message came.
func TestAnAnswerByANameLearnedLaterCounts(t *testing.T) {
	t.Parallel()
	d, st := settledRig(t)
	e := direct("dev/aaaaaa")
	d.mu.Lock()
	d.addInboxLocked("aaaaaa", e)
	d.peers["other"] = &peer{pres: bus.Presence{Device: "other", Sessions: []bus.SessionInfo{{ID: "xxxxxx", Name: "brisk-finch"}}}, lastChange: time.Now()}
	// The registry has the name down for the sender's earlier session ID.
	d.answeredLocked("aaaaaa", bus.Event{ID: bus.NewID(), Type: bus.Message, From: "dev/aaaaaa", To: "other/before", ToName: "brisk-finch"})
	d.mu.Unlock()
	st.Settled = true
	d.refreshThreads(context.Background())
	if got := listed(d, e); got != "" {
		t.Errorf("listed as %q though it was answered", got)
	}
}

// What each notice says, and who gets one: the sender of a direct message to that device, once.
func TestASenderIsToldItsMessagesThreadIsSettled(t *testing.T) {
	t.Parallel()
	d, st := settledRig(t)
	d.sessions["bbbbbb"] = &session{id: "bbbbbb", name: "brisk-finch", started: time.Now()}
	send := func(from, to string) bus.Event {
		e := direct(to)
		e.From = from
		d.outgoingLocked(from, "quiet-otter", e, nil)
		return e
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for state, want := range map[string][2]string{
		bus.UnansweredRead:    {`quiet-otter read "the failing page" and hasn't answered. Its T3 thread is settled now, so it won't unless someone opens the thread again.`, ""},
		bus.UnansweredHanded:  {`quiet-otter was sent "the failing page" as a turn and hasn't answered. Its T3 thread is settled now, so it won't unless someone opens the thread again.`, ""},
		bus.UnansweredUnread:  {`quiet-otter hasn't read "the failing page": its T3 thread is settled`, "It won't read or answer your message unless someone opens the thread again."},
		bus.UnansweredDropped: {`quiet-otter didn't get "the failing page": its T3 thread is settled`, "Your message was dropped when it arrived. If someone opens the thread again and it still matters, send it again."},
	} {
		d.st.Inbox = map[string][]*inMsg{}
		list := []bus.Unanswered{{ID: send("dev/bbbbbb", "peer/cccccc").ID, State: state}}
		d.settledThereLocked("other", list) // not the device it was sent to
		if len(d.st.Inbox) != 0 {
			t.Fatalf("a device the message wasn't sent to is believed: %v", d.st.Inbox)
		}
		d.settledThereLocked("peer", list)
		d.settledThereLocked("peer", list) // a presence read again
		box := d.st.Inbox["bbbbbb"]
		if len(box) != 1 || !d.isTellNotice(box[0].Event) || box[0].Event.Subject != want[0] || box[0].Event.Body != want[1] {
			t.Errorf("%s: the sender's inbox: %+v", state, box)
			continue
		}
		// Only the notices with more to say may keep a turn going, as a mute's does.
		d.sessions["bbbbbb"].stopContinues = true
		if held := d.holdableLocked("bbbbbb", box[0], wakeWithin(5), time.Now().Add(-time.Minute)); held != (want[1] != "") {
			t.Errorf("%s: may be held for the turn's end: %v", state, held)
		}
	}
	d.st.Inbox = map[string][]*inMsg{}
	d.settledThereLocked("peer", []bus.Unanswered{
		{ID: send("dev/bbbbbb", "*").ID, State: bus.UnansweredRead},
		{ID: send("dev/bbbbbb", "group:ui").ID, State: bus.UnansweredRead},
		{ID: send("dev/bbbbbb", "peer").ID, State: bus.UnansweredRead},
		{ID: bus.NewID(), State: bus.UnansweredRead},
	})
	if len(d.st.Inbox) != 0 {
		t.Errorf("told of a message that wasn't direct: %v", d.st.Inbox)
	}
	// A sender settled itself waits until it is opened again.
	st.Settled = true
	d.threads[threadKey{"", "thread-aaaaaa"}] = *st
	list := []bus.Unanswered{{ID: send("dev/aaaaaa", "peer/cccccc").ID, State: bus.UnansweredRead}}
	d.settledThereLocked("peer", list)
	if len(d.st.Inbox) != 0 {
		t.Errorf("a settled sender is told: %v", d.st.Inbox)
	}
	d.threads[threadKey{"", "thread-aaaaaa"}] = t3db.State{}
	d.settledThereLocked("peer", list)
	if len(d.st.Inbox["aaaaaa"]) != 1 {
		t.Errorf("a sender opened again isn't told: %v", d.st.Inbox)
	}
}

// An older device lists its settled sessions as offline and nothing more, which is no word on a
// message: its sender is told only once the device lists the message.
func TestAnOlderDevicesOfflineSessionTellsNobody(t *testing.T) {
	t.Parallel()
	d, peer, _ := rateRig(t, Options{Poll: 50 * time.Millisecond}, true)
	e := bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.Message, From: bus.Addr(d.device, "bbbbbb"), To: "peer-0001/aaaaaa", Subject: "the failing page"}
	d.mu.Lock()
	d.outgoingLocked(e.From, "quiet-otter", e, nil)
	d.mu.Unlock()
	publish := func(list []bus.Unanswered) {
		t.Helper()
		ctx := context.Background()
		msg, err := bus.Encode(bus.Presence{V: bus.Version, Device: "peer-0001", Host: "peer", At: time.Now().UTC(),
			Sessions: []bus.SessionInfo{}, Offline: []string{"aaaaaa"}, Unanswered: list}, "peer-0001: 0 sessions")
		if err != nil {
			t.Fatal(err)
		}
		if list == nil && strings.Contains(msg, "unanswered") {
			t.Fatalf("not an older device's presence: %s", msg)
		}
		sha, err := peer.NewCommit(ctx, "", msg)
		if err != nil {
			t.Fatal(err)
		}
		if err := peer.Push(ctx, sha, brand.PresencePrefix+"peer-0001", bus.Force, ""); err != nil {
			t.Fatal(err)
		}
	}
	inbox := func() int {
		d.mu.Lock()
		defer d.mu.Unlock()
		return len(d.st.Inbox["bbbbbb"])
	}
	publish(nil)
	within(t, "the peer's session to be offline", time.Minute, func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		p := d.peers["peer-0001"]
		return p != nil && slices.Contains(p.pres.Offline, "aaaaaa")
	})
	if n := inbox(); n != 0 {
		t.Errorf("the sender has %d notices from an older device's presence", n)
	}
	publish([]bus.Unanswered{{ID: e.ID, State: bus.UnansweredRead}})
	within(t, "the sender to be told", time.Minute, func() bool { return inbox() == 1 })
}
