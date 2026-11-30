package daemon_test

import (
	"encoding/binary"
	"io"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/names"
	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/view"
)

// Tests of session names (#20): a name is taken by compare-and-swap on refs/murmur/names, follows
// the client's session ID, and is the session's address.

// seededNames is a reproducible stream of random bytes: devices given streams with the same seed
// pick the same names in the same order.
func seededNames(seed uint64) io.Reader {
	var key [32]byte
	binary.LittleEndian.PutUint64(key[:], seed)
	return rand.NewChaCha8(key)
}

// nthName is the name the nth pick (from 1) of a stream with this seed makes, when nothing is
// taken.
func nthName(t *testing.T, seed uint64, n int) string {
	t.Helper()
	src := seededNames(seed)
	var name string
	for range n {
		var err error
		if name, err = names.Generate(src); err != nil {
			t.Fatal(err)
		}
	}
	return name
}

// gate holds the first pick of every device that arrives at it until all n have, so that all of
// them choose a name before any of them has pushed one.
type gate struct {
	mu   sync.Mutex
	need int
	open chan struct{}
}

func newGate(n int) *gate { return &gate{need: n, open: make(chan struct{})} }

func (g *gate) arrive() {
	g.mu.Lock()
	if g.need--; g.need == 0 {
		close(g.open)
	}
	g.mu.Unlock()
	select {
	case <-g.open:
	case <-time.After(20 * time.Second): // the test fails on what follows, not by hanging
	}
}

// gatedReader is a name source that holds its first draw at a gate.
type gatedReader struct {
	r    io.Reader
	gate *gate
	once sync.Once
}

func (c *gatedReader) Read(p []byte) (int, error) {
	c.once.Do(c.gate.arrive)
	return c.r.Read(p)
}

// nameOf is the name d's who shows for the session at addr, "" if it shows none.
func (d *device) nameOf(addr string) string {
	for _, dv := range d.do(proto.Request{Op: proto.OpWho}).Devices {
		for _, s := range dv.Sessions {
			if s.Addr == addr {
				return s.Name
			}
		}
	}
	return ""
}

// named waits for the session at addr to have a name on d, and returns it.
func (d *device) named(addr string) string {
	d.t.Helper()
	var name string
	eventually(d.t, "a name for "+addr, func() bool { name = d.nameOf(addr); return name != "" })
	if !names.Valid(name) {
		d.t.Fatalf("%s is named %q, which names.Generate couldn't make", addr, name)
	}
	return name
}

// inboxWant is inboxOf for several messages that arrive on their own schedules: it waits for n,
// then for a moment more, in case there are others.
func inboxWant(d *device, sess string, n int) []string {
	var got []string
	read := func() {
		for _, m := range d.do(proto.Request{Op: proto.OpInbox, Session: sess}).Messages {
			got = append(got, m.Subject)
		}
	}
	eventually(d.t, "messages for "+sess, func() bool { read(); return len(got) >= n })
	time.Sleep(500 * time.Millisecond)
	read()
	return got
}

// registry is refs/murmur/names on the remote as read from outside Murmur.
type registry struct {
	tip      string
	isCommit bool
	records  []bus.NameRecord // every commit in the tip's history, oldest first
	text     string           // their messages
	roots    int              // commits in that history with no parent
}

func readRegistry(t *testing.T, remote string) registry {
	t.Helper()
	work := t.TempDir()
	git(t, work, "init", "-q")
	var r registry
	out := git(t, work, "ls-remote", remote, "refs/murmur/names")
	if out == "" {
		return r
	}
	// The tip is what was fetched, not what ls-remote showed: a daemon may write in between.
	git(t, work, "fetch", "-q", remote, "refs/murmur/names")
	r.tip = git(t, work, "rev-parse", "FETCH_HEAD")
	if git(t, work, "cat-file", "-t", r.tip) != "commit" {
		return r
	}
	r.isCommit = true
	r.text = git(t, work, "log", "--reverse", "--format=%B%x1e", r.tip)
	for _, msg := range strings.Split(r.text, "\x1e") {
		if strings.TrimSpace(msg) == "" {
			continue
		}
		var rec bus.NameRecord
		if err := bus.Decode(strings.TrimSpace(msg), &rec); err != nil {
			t.Fatalf("registry commit %q: %v", msg, err)
		}
		r.records = append(r.records, rec)
	}
	r.roots = len(strings.Fields(git(t, work, "rev-list", "--max-parents=0", r.tip)))
	return r
}

// holdsNames says whether the registry, as a daemon joining now would read it, has every name.
func (r registry) holdsNames(want ...string) bool {
	have := map[string]bool{}
	for _, rec := range r.records {
		for name := range rec.Claims() {
			have[name] = true
		}
	}
	for _, w := range want {
		if !have[w] {
			return false
		}
	}
	return len(r.records) > 0
}

// assigned lists the names the registry's commits assign (not snapshots), oldest first.
func (r registry) assigned() []string {
	var got []string
	for _, rec := range r.records {
		if rec.Name != "" {
			got = append(got, rec.Name)
		}
	}
	return got
}

// A daemon joining later reads the whole history, not only the tip: a name taken in any commit is
// taken, and what it picks next is a name nobody has.
func TestLateJoinerSkipsEveryUsedName(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	a := newDeviceWith(t, remote, func(d *device) { d.names = seededNames(3) })
	var used []string
	for i, claude := range []string{"claude-1", "claude-2", "claude-3"} {
		addr, _ := a.session("aaaaa"+string(rune('1'+i)), claude)
		used = append(used, a.named(addr))
	}
	want := []string{nthName(t, 3, 1), nthName(t, 3, 2), nthName(t, 3, 3)}
	if strings.Join(used, ",") != strings.Join(want, ",") {
		t.Fatalf("a's names %q, want the stream's first three, %q", used, want)
	}

	b := newDeviceWith(t, remote, func(d *device) { d.names = seededNames(3) }) // would pick the same three first
	bob, _ := b.session("bbbbbb", "claude-bob")
	if got := b.named(bob); got != nthName(t, 3, 4) {
		t.Fatalf("b is named %s, want the first name nobody had: %s", got, nthName(t, 3, 4))
	}
}

// A session that stops and comes back is the same session with the same name, and a message sent
// to the name while it was away waits for it.
func TestNameSurvivesAStop(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	a, b := newDevice(t, remote), newTimedDevice(t, remote, time.Second, 0)
	alice, _ := a.session("aaaaaa", "claude-alice")
	bob, conn := b.session("bbbbbb", "claude-bob")
	bn := b.named(bob)
	eventually(t, "a to show bob's name", func() bool { return a.nameOf(bob) == bn })

	conn.Close()
	eventually(t, "bob gone from a", func() bool { return !a.listsSession(bob) })
	// Not in presence, but his name still says who he is.
	r := a.do(proto.Request{Op: proto.OpSend, Session: "aaaaaa", To: bn, Subject: "while you were away"})
	if r.Error != "" || r.Messages[0].To != bob {
		t.Fatalf("send to a stopped session's name: %+v", r)
	}
	if !strings.Contains(r.Note, "presence") {
		t.Fatalf("the note should say nobody may read it: %q", r.Note)
	}

	b.session("bbbbbb", "claude-bob")
	if got := b.nameOf(bob); got != bn {
		t.Fatalf("back as %q, was %q", got, bn)
	}
	if got := inboxOf(b, "bbbbbb"); len(got) != 1 || got[0] != "while you were away" {
		t.Fatalf("bob's inbox: %q", got)
	}
	_ = alice
}

// A registry that is overwritten with junk, deleted, or rewritten frees no name: the daemons that
// read it keep every name they have seen, and write a new root with a snapshot of all of them, so
// that a daemon joining later, which would have picked the first name again, learns it is taken.
func TestDamagedRegistryFreesNoName(t *testing.T) {
	t.Parallel()
	damage := map[string]func(t *testing.T, remote string){
		"junk over it": func(t *testing.T, remote string) {
			work, tree := junkTree(t)
			git(t, work, "push", "-q", "--force", remote, tree+":refs/murmur/names")
		},
		"deleted": func(t *testing.T, remote string) {
			git(t, t.TempDir(), "init", "-q") // a scratch repo to push from
			work, _ := junkTree(t)
			git(t, work, "push", "-q", remote, ":refs/murmur/names")
		},
		"rewritten": func(t *testing.T, remote string) {
			rec := bus.NameRecord{V: bus.Version, Name: nthName(t, 99, 1), Device: "evil-0001", Session: "x", At: time.Now().UTC()}
			msg, err := bus.Encode(rec, rec.Subject())
			if err != nil {
				t.Fatal(err)
			}
			work, tree := junkTree(t)
			sha := gitIn(t, work, msg, "commit-tree", tree)
			git(t, work, "push", "-q", "--force", remote, sha+":refs/murmur/names")
		},
	}
	for _, kind := range []string{"junk over it", "deleted", "rewritten"} {
		t.Run(kind, func(t *testing.T) {
			remote := newRemote(t)
			a := newDeviceWith(t, remote, func(d *device) { d.names = seededNames(7) })
			alice, _ := a.session("aaaaaa", "claude-alice")
			first := a.named(alice)
			if first != nthName(t, 7, 1) {
				t.Fatalf("a is named %s, want the stream's first, %s", first, nthName(t, 7, 1))
			}
			if !readRegistry(t, remote).holdsNames(first) {
				t.Fatal("the registry doesn't hold her name")
			}

			damage[kind](t, remote)
			eventually(t, "a to put the registry right", func() bool {
				r := readRegistry(t, remote)
				return r.isCommit && r.holdsNames(first)
			})
			reg := readRegistry(t, remote)
			if kind == "rewritten" && !reg.holdsNames(nthName(t, 99, 1)) {
				t.Fatalf("the name in the rewritten registry was dropped:\n%s", reg.text)
			}

			b := newDeviceWith(t, remote, func(d *device) { d.names = seededNames(7) }) // would pick `first` again
			bob, _ := b.session("bbbbbb", "claude-bob")
			if got := b.named(bob); got == first {
				t.Fatalf("b took %s, which a had", got)
			}
			// And a, which saw it all happen, hasn't forgotten: a new session on it gets a new name too.
			carol, _ := a.session("aaaaab", "claude-carol")
			if got := a.named(carol); got == first || got == b.nameOf(bob) {
				t.Fatalf("a's new session took %s, which was in use", got)
			}
		})
	}
}

// Junk at the registry's tip before anyone has a name is built over, not stopped on: the first
// name is a new root, leased on the junk.
func TestFirstNameOverJunkRegistry(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	work, tree := junkTree(t)
	git(t, work, "push", "-q", remote, tree+":refs/murmur/names")
	a := newDevice(t, remote)
	alice, _ := a.session("aaaaaa", "claude-alice")
	name := a.named(alice)
	if reg := readRegistry(t, remote); !reg.isCommit || len(reg.assigned()) != 1 || reg.assigned()[0] != name {
		t.Fatalf("the registry: %+v", reg)
	}
}

// A ref under the registry's name keeps the registry off the remote, as one under a device's name
// does its presence. Nothing Murmur writes is there, so daemons delete it.
func TestRefUnderTheRegistryIsDeleted(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	work, tree := junkTree(t)
	git(t, work, "push", "-q", remote, tree+":refs/murmur/names/x")
	a := newDevice(t, remote)
	alice, _ := a.session("aaaaaa", "claude-alice")
	name := a.named(alice)
	eventually(t, "the registry on the remote", func() bool { return readRegistry(t, remote).holdsNames(name) })
}

// A presence is whatever its device wrote, so one can give its session a name that is another
// device's. A send to the name still reaches the session the registry gave it to, wherever the
// other device's ID sorts (#604).
func TestSendByNameFollowsTheRegistry(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	a, b := newDevice(t, remote), newDevice(t, remote, time.Minute) // the forged presences stay live
	alice, _ := a.session("aaaaaa", "claude-alice")
	b.session("bbbbbb", "claude-bob")
	an := a.named(alice)
	b.nameIs(alice, an)

	// A name is looked for in the devices' presences in the order of their IDs, so one forger's
	// sorts before any device's and one after.
	forgers := []string{"00-forger-0001", "zz-forger-0001"}
	at := time.Now().UTC().Format(time.RFC3339Nano)
	for _, dev := range forgers {
		pushMessage(t, remote, "refs/murmur/presence/"+dev, dev+": 1 sessions\n\n"+
			`{"v":1,"device":"`+dev+`","host":"forger","at":"`+at+`","sessions":[`+
			`{"id":"x","name":"`+an+`","agent":"test","started":"`+at+`"}]}`+"\n")
	}
	eventually(t, "b to read the forgers' presences", func() bool {
		for _, dev := range forgers {
			if name, _, _ := b.whoShows(dev + "/x"); name != an {
				return false
			}
		}
		return true
	})

	r := b.do(proto.Request{Op: proto.OpSend, Session: "bbbbbb", To: an, Subject: "for alice"})
	if r.Error != "" || len(r.Messages) != 1 || r.Messages[0].To != alice {
		t.Fatalf("a send to %s: %+v", an, r)
	}
	if got := inboxOf(a, "aaaaaa"); len(got) != 1 || got[0] != "for alice" {
		t.Fatalf("alice's inbox: %q", got)
	}
	if r := b.do(proto.Request{Op: proto.OpLookup, Name: an}); r.Lookup == nil || r.Lookup.Addr != alice {
		t.Errorf("lookup of %s: %+v", an, r.Lookup)
	}
}

// A daemon without names publishes none and doesn't read the registry. Its sessions show without
// a name, and are reached and heard from at device/session as before.
func TestV1PeerWithoutNamesStillWorks(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	a := newDevice(t, remote, time.Minute)
	alice, _ := a.session("aaaaaa", "claude-alice")
	an := a.named(alice)

	at := time.Now().UTC().Format(time.RFC3339Nano)
	pushMessage(t, remote, "refs/murmur/presence/old-0001", "old-0001: 1 sessions\n\n"+
		`{"v":1,"device":"old-0001","host":"old","at":"`+at+`","sessions":[`+
		`{"id":"x","agent":"claude-code","started":"`+at+`"}]}`+"\n")
	eventually(t, "the old device's session", func() bool { return a.seesSession("old-0001/x") })
	for _, dv := range a.do(proto.Request{Op: proto.OpWho, Session: "aaaaaa"}).Devices {
		for _, s := range dv.Sessions {
			if dv.ID == "old-0001" && (s.Name != "" || s.Pending) {
				t.Fatalf("the old session shows as %+v", s)
			}
		}
	}

	// It can't read what this device writes, which is encrypted (#156), so a message to it is
	// refused rather than sent where it can't be read.
	for _, to := range []string{"old-0001/x", "old-0001"} {
		r := a.do(proto.Request{Op: proto.OpSend, Session: "aaaaaa", To: to, Subject: "hello old"})
		if !strings.Contains(r.Error, "before the bus was encrypted") || r.Refused != proto.RefusedRecipient {
			t.Fatalf("send to %s: %+v", to, r)
		}
	}
	// Its log is there once its session's start is written, which waits for the first team key.
	eventually(t, "a's log on the remote", func() bool {
		return strings.Contains(git(t, remote, "for-each-ref", "refs/murmur/mesh/"), a.self())
	})
	if text := openedLog(t, remote, a); strings.Contains(text, "hello old") {
		t.Fatalf("the message went out:\n%s", text)
	}

	pushEvent(t, remote, "refs/murmur/mesh/old-0001", bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.Message,
		From: "old-0001/x", At: time.Now().UTC(), To: alice, Subject: "hello new"})
	var msgs []proto.MessageView
	eventually(t, "the old session's message", func() bool {
		msgs = a.do(proto.Request{Op: proto.OpNotices, ClaudeSession: "claude-alice"}).Messages
		return len(msgs) > 0
	})
	if m := msgs[0]; m.From != "old-0001/x" || m.FromName != "" || m.FromAgent != "claude-code" {
		t.Fatalf("notice: %+v", m)
	}
	if text := view.Notices(msgs, 0); !strings.Contains(text, `[Murmur] old-0001/x (claude-code): "hello new"`) {
		t.Fatalf("notice text: %q", text)
	}
	_ = an
}
