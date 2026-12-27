package daemon_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/t3db"
	"github.com/a-Fig/murmur/internal/view"
)

// Senders told that a T3 thread was settled with their message unanswered (#1738), end to end.

// subjects reads session sess's inbox and adds each message's subject to got, a notice's with its body.
func (d *device) subjects(sess string, got *[]string) {
	d.t.Helper()
	r := d.do(proto.Request{Op: proto.OpInbox, Session: sess})
	for _, m := range r.Messages {
		*got = append(*got, m.Subject)
	}
	if len(r.Messages) > 0 {
		d.t.Logf("%s's inbox:\n%s", sess, view.Inbox(r))
	}
}

// Across devices: what the settled thread read and what it didn't are told apart, the sender it
// answered is told nothing, and neither daemon's restart repeats a notice.
func TestASenderOnAnotherDeviceIsToldOfASettledThread(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	exe, _ := useFakeT3(t)
	threads := &fakeThreads{st: map[string]t3db.State{"thread-bob": {Busy: true}}} // at work, so nothing is handed over
	a := newDevice(t, remote)
	b := newDeviceWith(t, remote, func(d *device) { d.threadState = threads.read; d.settleGrace = 500 * time.Millisecond })
	a.session("aaaaaa", "")
	carol, _ := a.session("cccccc", "")
	bob, _ := b.sessionRoute("bbbbbb", "claude-bob", proto.Route{T3CLI: exe, T3Thread: "thread-bob"})
	bobName := b.named(bob)
	a.nameIs(bob, bobName)
	eventually(t, "presence", func() bool { return a.seesSession(bob) && b.seesSession(carol) })

	a.send("aaaaaa", bobName, "the read one", "")
	a.send("cccccc", bobName, "the answered one", "")
	var bobs []string
	eventually(t, "bob to read both", func() bool { b.subjects("bbbbbb", &bobs); return len(bobs) == 2 })
	b.send("bbbbbb", carol, "the answer", "")
	a.send("aaaaaa", bobName, "the unread one", "")
	eventually(t, "the last message to reach b", func() bool { return logHas(b, "the unread one") })

	threads.set("thread-bob", t3db.State{Settled: true, LastRun: time.Now()})
	var alices, carols []string
	eventually(t, "both notices", func() bool { a.subjects("aaaaaa", &alices); return len(alices) == 2 })
	slices.Sort(alices)
	want := []string{
		fmt.Sprintf(`%s hasn't read "the unread one": its T3 thread is settled`, bobName),
		fmt.Sprintf(`%s read "the read one" and hasn't answered. Its T3 thread is settled now, so it won't unless someone opens the thread again.`, bobName),
	}
	if !slices.Equal(alices, want) {
		t.Errorf("alice was told %q, want %q", alices, want)
	}

	a.restart()
	a.helloAgain("aaaaaa", true)
	a.helloAgain("cccccc", true)
	b.restart()
	before := threads.reads()
	eventually(t, "b to read the thread again", func() bool { return threads.reads() > before+10 })
	holds(t, "no notice repeated", 3*time.Second, func() bool {
		a.subjects("aaaaaa", &alices)
		a.subjects("cccccc", &carols)
		return len(alices) == 2
	})
	if !slices.Equal(carols, []string{"the answer"}) {
		t.Errorf("carol, who was answered, has %q", carols)
	}
}

// On one device: a message handed over as a turn, then the thread settled. The notice comes
// through the hook, whole, and neither starts a turn nor keeps one going.
func TestASenderOnTheSameDeviceIsToldOfASettledThread(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	exe, calls := useFakeT3(t)
	threads := &fakeThreads{st: map[string]t3db.State{"thread-bob": {LastRun: time.Now()}, "thread-ann": {LastRun: time.Now()}}}
	b := newDeviceWith(t, remote, func(d *device) { d.threadState = threads.read; d.settleGrace = 500 * time.Millisecond })
	b.sessionRoute("aaaaaa", "claude-ann", proto.Route{T3CLI: exe, T3Thread: "thread-ann"})
	bob, _ := b.sessionRoute("bbbbbb", "claude-bob", proto.Route{T3CLI: exe, T3Thread: "thread-bob"})
	bobName := b.named(bob)
	b.finishedATurn("claude-ann")

	b.send("aaaaaa", bobName, "the failing page", "")
	eventually(t, "the handoff to bob", func() bool { return strings.Contains(b.tail.String(), "handed message ") })
	threads.set("thread-bob", t3db.State{Settled: true, LastRun: time.Now()})
	eventually(t, "the notice", func() bool { // looked for on disk, as asking the daemon would mark it read
		raw, err := os.ReadFile(filepath.Join(b.gitDir, brand.StateDir, "state.json"))
		return err == nil && strings.Contains(string(raw), "as a turn and hasn't answered.")
	})
	holds(t, "no turn started for the notice", 2*time.Second, func() bool { return len(calls()) == 1 })

	r := b.hookNotices("claude-ann") // her next prompt
	if len(r.Read) != 1 || !strings.HasPrefix(r.Read[0].Subject, bobName+` was handed "the failing page" as a turn and hasn't answered.`) {
		t.Fatalf("the hook gave %+v and told of %+v", r.Read, r.Messages)
	}
	t.Logf("through the hook:\n%s", view.Hook(r.Read, r.Messages, r.Unread))
	if end := b.do(proto.Request{Op: proto.OpTurnEnd, ClaudeSession: "claude-ann", Continues: true}); len(end.Read) != 0 {
		t.Errorf("the turn is kept going with %+v", end.Read)
	}
}
