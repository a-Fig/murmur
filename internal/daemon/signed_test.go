package daemon_test

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/web"
)

// Sealed events (#1430, encryption.md "Sealed events"): a reader that pinned a device takes from its
// log only what the device sealed there, and unsealed events only up to where its presence says its
// sealing began. These tests run whole daemons on real git, and write the rest by hand, as anyone
// who can push could.

// stateKey reads one field of d's state.json, or nil.
func stateKey(d *device, key string) json.RawMessage {
	var st map[string]json.RawMessage
	b, err := os.ReadFile(filepath.Join(d.gitDir, brand.StateDir, "state.json"))
	if err != nil || json.Unmarshal(b, &st) != nil {
		return nil
	}
	return st[key]
}

// pinnedSigns is where r has it that dev's sealing began, and whether it has it at all.
func pinnedSigns(r *device, dev string) (string, bool) {
	var pins map[string]struct {
		SignsAfter *string `json:"signsAfter"`
	}
	if json.Unmarshal(stateKey(r, "pins"), &pins) != nil || pins[dev].SignsAfter == nil {
		return "", false
	}
	return *pins[dev].SignsAfter, true
}

// presentedSigns is what dev's presence on the remote says of where its sealing began.
func presentedSigns(remote, dev string) (string, bool) {
	var p bus.Presence
	if bus.Decode(gitOK(remote, "log", "-1", "--format=%B", brand.PresencePrefix+dev), &p) != nil || p.SignsAfter == nil {
		return "", false
	}
	return *p.SignsAfter, true
}

// onLog writes msg on dev's log on the remote, as a commit on its tip, and returns the commit. The
// device may write to its log at the same moment, so a push that loses to it is made again.
func onLog(t *testing.T, remote, dev, msg string) string {
	t.Helper()
	ref := brand.MeshPrefix + dev
	work, tree := junkTree(t)
	for try := 0; ; try++ {
		args := []string{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit-tree", tree, "-F", "-"}
		if tip := gitOK(remote, "rev-parse", "--verify", "-q", ref); tip != "" {
			git(t, work, "fetch", "-q", remote, ref)
			args = append(args, "-p", tip)
		}
		sha := strings.TrimSpace(gitIn(t, work, msg, args...))
		push := exec.Command("git", "push", "-q", remote, sha+":"+ref)
		push.Dir = work
		out, err := push.CombinedOutput()
		if err == nil {
			return sha
		}
		if try == 20 {
			t.Fatalf("pushing onto %s: %v\n%s", ref, err, out)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// fakeFrom is a message from session s of dev to "to", in the clear, unsealed.
func fakeFrom(t *testing.T, dev, s, to, subject string) string {
	t.Helper()
	msg, err := bus.Encode(bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.Message, From: bus.Addr(dev, s), At: time.Now().UTC(),
		To: to, Subject: subject, Body: "body of " + subject}, bus.EventSubject)
	if err != nil {
		t.Fatal(err)
	}
	return msg
}

// devKeys is a device's signing key and public box key, from its keys file.
type devKeys struct {
	sign ed25519.PrivateKey
	box  string
}

func keysOf(t *testing.T, d *device) devKeys {
	t.Helper()
	var kf struct{ Sign, Box string }
	b, err := os.ReadFile(filepath.Join(d.gitDir, brand.StateDir, "keys"))
	if err != nil || json.Unmarshal(b, &kf) != nil {
		t.Fatalf("reading the keys: %v", err)
	}
	seed, _ := hex.DecodeString(kf.Sign)
	raw, _ := hex.DecodeString(kf.Box)
	box, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	return devKeys{ed25519.NewKeyFromSeed(seed), bus.BoxPublic(box)}
}

// olderPresence writes dev's presence as a version from before sealed events does: sealed with its
// key, saying nothing of where sealing began, and newer than any before it.
func olderPresence(t *testing.T, remote, dev string, k devKeys, sessions ...string) {
	t.Helper()
	presenceAt(t, remote, dev, k, time.Now().UTC().Add(time.Second), nil, sessions...)
}

// presenceAt is olderPresence, signed at at, saying after as where sealing began.
func presenceAt(t *testing.T, remote, dev string, k devKeys, at time.Time, after *string, sessions ...string) {
	t.Helper()
	sign := k.sign
	p := bus.Presence{V: bus.Version, Device: dev, Host: "older", At: at, BoxKey: k.box, Sessions: []bus.SessionInfo{}, Seals: after != nil, SignsAfter: after}
	for _, s := range sessions {
		p.Sessions = append(p.Sessions, bus.SessionInfo{ID: s, Agent: "test", Started: time.Now().UTC()})
	}
	msg, err := bus.EncodeSealed(p, bus.PresenceSubject, sign, dev, brand.PresencePrefix+dev)
	if err != nil {
		t.Fatal(err)
	}
	work, tree := junkTree(t)
	sha := strings.TrimSpace(gitIn(t, work, msg, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit-tree", tree, "-F", "-"))
	git(t, work, "push", "-q", "--force", remote, sha+":"+brand.PresencePrefix+dev)
}

// dropState takes key out of d's state.json, as a version that doesn't know it saves the file.
func dropState(t *testing.T, d *device, key string) {
	t.Helper()
	path := filepath.Join(d.gitDir, brand.StateDir, "state.json")
	var st map[string]json.RawMessage
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &st) != nil {
		t.Fatalf("reading state.json: %v", err)
	}
	delete(st, key)
	if b, err = json.Marshal(st); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// inbox gathers the subjects of what a session is given.
type inbox struct {
	d    *device
	sess string
	got  []string
}

func (in *inbox) has(subject string) bool {
	for _, m := range in.d.do(proto.Request{Op: proto.OpInbox, Session: in.sess}).Messages {
		in.got = append(in.got, m.Subject)
	}
	return slices.Contains(in.got, subject)
}

// pageShows says whether d's page lists a message with subject.
func pageShows(d *device, subject string) bool {
	msgs, _ := d.page().messages("")
	return slices.ContainsFunc(msgs, func(m web.Message) bool { return m.Subject == subject })
}

// refusedOn says d's log says it refused commit sha.
func refusedOn(d *device, sha string) bool {
	return strings.Contains(d.tail.String(), "ignoring "+sha[:12])
}

// signedRig is a device a whose session aaaaaa has sent r's session rrrrrr a message, in mode, with r
// holding where a's sealing began.
func signedRig(t *testing.T, mode string) (remote string, a, r *device, rAddr string) {
	t.Helper()
	remote = newRemote(t)
	a, r = newDevice(t, remote), newDevice(t, remote)
	a.session("aaaaaa", "")
	rAddr, _ = r.session("rrrrrr", "")
	eventually(t, "a sees r", func() bool { return a.seesSession(rAddr) })
	if mode != bus.EncryptionTeam {
		if resp := a.do(proto.Request{Op: proto.OpRepoMode, EncryptionMode: mode, AllowPlaintext: mode == bus.EncryptionOff}); resp.Error != "" {
			t.Fatalf("mode: %+v", resp)
		}
		eventually(t, "r reads the mode", func() bool { return r.page().state().EncryptionMode == mode })
	}
	send(t, a, rAddr, "first")
	in := &inbox{d: r, sess: "rrrrrr"}
	eventually(t, "r reads the first", func() bool { return in.has("first") })
	eventually(t, "r has where a's sealing began", func() bool { _, ok := pinnedSigns(r, a.self()); return ok })
	return remote, a, r, rAddr
}

func send(t *testing.T, a *device, to, subject string) {
	t.Helper()
	if resp := a.do(proto.Request{Op: proto.OpSend, Session: "aaaaaa", To: to, Subject: subject, Body: "body of " + subject}); resp.Error != "" {
		t.Fatalf("send %s: %+v", subject, resp)
	}
}

// An event on a device's log that it didn't seal there is refused, in every mode, encrypted or not:
// in the clear and unsealed, sealed with another key, the device's own event put back on its log,
// and one copied from another device's log. The device's real messages after it still arrive, and
// the page doesn't show it, read back from the logs after a restart either.
func TestAnEventItsDeviceDidntSealIsRefused(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, mode, kind string }{
		{"in the clear, team", bus.EncryptionTeam, "clear"},
		{"in the clear, private", bus.EncryptionPrivate, "clear"},
		{"in the clear, off", bus.EncryptionOff, "clear"},
		{"another key", bus.EncryptionTeam, "key"},
		{"put back", bus.EncryptionTeam, "again"},
		{"put back, off", bus.EncryptionOff, "again"},
		{"from another log", bus.EncryptionTeam, "copy"},
		{"after an older presence is put back", bus.EncryptionTeam, "older"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			remote, a, r, rAddr := signedRig(t, c.mode)
			dev := a.self()
			ref := brand.MeshPrefix + dev
			var fake string
			switch c.kind {
			case "clear":
				fake = onLog(t, remote, dev, fakeFrom(t, dev, "aaaaaa", rAddr, "fake"))
			case "key":
				tip := gitOK(remote, "rev-parse", ref)
				msg, err := bus.EncodeSealedEvent(bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.Message, From: dev + "/aaaaaa",
					At: time.Now().UTC(), To: rAddr, Subject: "fake"}, bus.EventSubject, bus.NewSignKey(), dev, ref, tip)
				if err != nil {
					t.Fatal(err)
				}
				fake = onLog(t, remote, dev, msg)
			case "again":
				fake = onLog(t, remote, dev, gitOK(remote, "log", "-1", "--format=%B", ref))
			case "older":
				// A presence of a's signed an hour ago, that says nothing of sealing, put back on its
				// ref while a is away: r keeps where a's sealing began.
				k := keysOf(t, a)
				a.stop()
				presenceAt(t, remote, dev, k, time.Now().UTC().Add(-time.Hour), nil, "aaaaaa")
				time.Sleep(time.Second) // a few of r's syncs
				fake = onLog(t, remote, dev, fakeFrom(t, dev, "aaaaaa", rAddr, "fake"))
				eventually(t, "r refuses the fake", func() bool { return refusedOn(r, fake) })
				a.start()
				a.session("aaaaaa", "")
			case "copy":
				b := newDevice(t, remote)
				b.session("bbbbbb", "")
				eventually(t, "r sees b", func() bool { return r.fresh(b.self()) })
				eventually(t, "r has where b's sealing began", func() bool { _, ok := pinnedSigns(r, b.self()); return ok })
				if resp := b.do(proto.Request{Op: proto.OpSend, Session: "bbbbbb", To: rAddr, Subject: "b's", Body: "x"}); resp.Error != "" {
					t.Fatalf("b's send: %+v", resp)
				}
				// a's own sealed event, on b's log
				fake = onLog(t, remote, b.self(), gitOK(remote, "log", "-1", "--format=%B", ref))
			}
			send(t, a, rAddr, "after")
			in := &inbox{d: r, sess: "rrrrrr"}
			eventually(t, "r reads what a sent after", func() bool { return in.has("after") })
			eventually(t, "r refuses the fake", func() bool { return refusedOn(r, fake) })
			if in.has("fake") || pageShows(r, "fake") {
				t.Fatalf("r took the fake: inbox %v", in.got)
			}
			r.stop()
			r.start()
			eventually(t, "r's page, read back, has what a sent after", func() bool { return pageShows(r, "after") })
			if pageShows(r, "fake") {
				t.Fatal("r's page, read back from the logs, shows the fake")
			}
		})
	}
}

// Unsealed events from a device that doesn't seal, as one on a version from before this writes,
// are taken as they always were: its presence says nothing of where sealing began.
func TestADeviceThatDoesntSealIsReadAsBefore(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	r := newDevice(t, remote)
	rAddr, _ := r.session("rrrrrr", "")
	const old = "older-0001"
	stop := showNames(t, remote, old, nil, false)
	defer stop()
	eventually(t, "r sees the older device", func() bool { return r.fresh(old) })
	onLog(t, remote, old, fakeFrom(t, old, "s0", rAddr, "from an older version"))
	in := &inbox{d: r, sess: "rrrrrr"}
	eventually(t, "r reads it", func() bool { return in.has("from an older version") })
}

// A device that goes back to a version from before sealed events, and then updates again. Its older
// version saves state.json without where its sealing began, writes unsealed events, and a presence
// that doesn't say it seals. Updated, it begins its sealing again after the remote's tip of its log,
// which its own clone doesn't have yet. A reader online throughout and one away for the whole of it
// each take them.
func TestADeviceBackFromAnOlderVersion(t *testing.T) {
	t.Parallel()
	remote, a, on, onAddr := signedRig(t, bus.EncryptionTeam)
	dev := a.self()
	away := newDevice(t, remote)
	awayAddr, _ := away.session("wwwwww", "")
	eventually(t, "the reader away has where a's sealing began", func() bool { _, ok := pinnedSigns(away, dev); return ok })
	first, _ := presentedSigns(remote, dev)
	away.stop()

	a.stop()
	sign := keysOf(t, a)
	dropState(t, a, "signsAfter")
	olderPresence(t, remote, dev, sign, "aaaaaa")
	onLog(t, remote, dev, fakeFrom(t, dev, "aaaaaa", onAddr, "older, to on"))
	tip := onLog(t, remote, dev, fakeFrom(t, dev, "aaaaaa", awayAddr, "older, to away"))
	in := &inbox{d: on, sess: "rrrrrr"}
	eventually(t, "the reader online reads the older version's", func() bool { return in.has("older, to on") })

	a.start()
	a.session("aaaaaa", "")
	eventually(t, "a's presence says its sealing begins after the remote's tip", func() bool {
		s, ok := presentedSigns(remote, dev)
		return ok && s == tip
	})
	if s, _ := presentedSigns(remote, dev); s == first {
		t.Fatalf("a's sealing begins where it did before, %s", first)
	}
	send(t, a, awayAddr, "after")

	away.start()
	away.session("wwwwww", "")
	eventually(t, "the reader away reads the older version's", func() bool { return pageShows(away, "older, to away") && pageShows(away, "after") })
}

// Where a device's sealing began doesn't move when state.json says it, nor when state.json is gone,
// whatever the remote holds, and when it is gone, not after a start that couldn't reach the remote
// either: an unsealed event pushed onto its log meanwhile is refused by a reader that was away.
func TestWhereSealingBeganStays(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name          string
		gone, offline bool
	}{{"state.json kept", false, false}, {"state.json gone", true, false}, {"state.json gone, a start offline first", true, true}} {
		gone := c.gone
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			remote, a, _, _ := signedRig(t, bus.EncryptionTeam)
			dev := a.self()
			away := newDevice(t, remote)
			awayAddr, _ := away.session("wwwwww", "")
			eventually(t, "the reader has where a's sealing began", func() bool { _, ok := pinnedSigns(away, dev); return ok })
			began, _ := presentedSigns(remote, dev)
			away.stop()
			a.stop()
			sign := keysOf(t, a)
			if gone {
				if err := os.Remove(filepath.Join(a.gitDir, brand.StateDir, "state.json")); err != nil {
					t.Fatal(err)
				}
			} else {
				olderPresence(t, remote, dev, sign, "aaaaaa") // the remote's presence says nothing of sealing
			}
			fake := onLog(t, remote, dev, fakeFrom(t, dev, "aaaaaa", awayAddr, "fake"))
			if c.offline {
				// A start that can't reach the remote saves state.json all the same.
				clone := filepath.Dir(a.gitDir)
				git(t, clone, "config", "remote.origin.url", filepath.Join(t.TempDir(), "gone.git"))
				a.noKey = true
				a.start()
				eventually(t, "a saves its state offline", func() bool { return stateKey(a, "pins") != nil })
				a.stop()
				git(t, clone, "config", "remote.origin.url", remote)
				a.noKey = false
			}
			a.start()
			a.session("aaaaaa", "")
			eventually(t, "a's presence is new", func() bool {
				var p bus.Presence
				return bus.Decode(gitOK(remote, "log", "-1", "--format=%B", brand.PresencePrefix+dev), &p) == nil && p.Host != "older" && p.SignsAfter != nil
			})
			if s, _ := presentedSigns(remote, dev); s != began {
				t.Fatalf("a's sealing begins after %s, want %s as before", s, began)
			}
			send(t, a, awayAddr, "after")
			away.start()
			eventually(t, "the reader away reads what a sent after", func() bool { return pageShows(away, "after") })
			eventually(t, "the reader away refuses the fake", func() bool { return refusedOn(away, fake) })
			if pageShows(away, "fake") {
				t.Fatal("the reader away took the fake")
			}
		})
	}
}

// A reader on a version from before sealed events read a device's presence, which says where its
// sealing began, and kept its time; then it updates while the device is away, its presence still on
// the remote. Read again, the same presence, no newer than the one it took, gives the reader where
// the sealing began, and a fake pushed meanwhile is refused.
func TestAPresenceReadBeforeAnUpdateIsTakenAgain(t *testing.T) {
	t.Parallel()
	remote, a, r, rAddr := signedRig(t, bus.EncryptionTeam)
	dev := a.self()
	k := keysOf(t, a)
	began, _ := pinnedSigns(r, dev)
	a.stop()
	// The device asleep, its last presence left on the remote.
	at := time.Now().UTC().Add(time.Second)
	presenceAt(t, remote, dev, k, at, &began, "aaaaaa")
	p := bus.Presence{At: at}
	pinAt := func() time.Time {
		var pins map[string]struct {
			At time.Time `json:"at"`
		}
		json.Unmarshal(stateKey(r, "pins"), &pins)
		return pins[dev].At
	}
	eventually(t, "r has read that presence", func() bool { return pinAt().Equal(p.At) })
	r.stop()
	// As the older version saves it: the pin without where the sealing began.
	var pins map[string]map[string]json.RawMessage
	if err := json.Unmarshal(stateKey(r, "pins"), &pins); err != nil {
		t.Fatal(err)
	}
	delete(pins[dev], "signsAfter")
	b, err := json.Marshal(pins)
	if err != nil {
		t.Fatal(err)
	}
	setStateKey(t, r, "pins", b)
	if _, ok := pinnedSigns(r, dev); ok {
		t.Fatal("the pin still says where the sealing began")
	}
	fake := onLog(t, remote, dev, fakeFrom(t, dev, "aaaaaa", rAddr, "fake"))
	r.start()
	eventually(t, "r has where a's sealing began again", func() bool { _, ok := pinnedSigns(r, dev); return ok })
	eventually(t, "r refuses the fake", func() bool { return refusedOn(r, fake) })
	if pageShows(r, "fake") {
		t.Fatal("r took the fake")
	}
}

// setStateKey sets one field of d's state.json.
func setStateKey(t *testing.T, d *device, key string, v json.RawMessage) {
	t.Helper()
	path := filepath.Join(d.gitDir, brand.StateDir, "state.json")
	var st map[string]json.RawMessage
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &st) != nil {
		t.Fatalf("reading state.json: %v", err)
	}
	st[key] = v
	if b, err = json.Marshal(st); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// lockRef keeps git from writing ref in d's clone, so fetches of it fail, until the returned func.
func lockRef(t *testing.T, d *device, ref string) func() {
	t.Helper()
	lock := filepath.Join(d.gitDir, filepath.FromSlash(ref)+".lock")
	if err := os.MkdirAll(filepath.Dir(lock), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return func() { os.Remove(lock) }
}

// An unsealed event on a device's log, read in a sync that couldn't read the device's newer
// presence, holds the log there: neither taken nor refused, until a sync reads that presence, here
// one from a version from before this, which turns the check off, and the event is taken.
func TestAnUnreadPresenceHoldsTheLog(t *testing.T) {
	t.Parallel()
	remote, a, r, rAddr := signedRig(t, bus.EncryptionTeam)
	dev := a.self()
	unlock := lockRef(t, r, brand.PresencePrefix+dev)
	a.stop()
	olderPresence(t, remote, dev, keysOf(t, a), "aaaaaa")
	older := onLog(t, remote, dev, fakeFrom(t, dev, "aaaaaa", rAddr, "older"))
	in := &inbox{d: r, sess: "rrrrrr"}
	time.Sleep(2 * time.Second) // many of r's syncs
	if in.has("older") || refusedOn(r, older) {
		t.Fatalf("with the presence unread, the event was taken or refused: inbox %v", in.got)
	}
	unlock()
	// A ref whose fetch failed is fetched again at most once a minute, unless it moves.
	for end := time.Now().Add(3 * time.Minute); !in.has("older"); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("r didn't read the event once it could read the presence")
		}
	}
}

// A device that can't read its own log, with no state.json to go by, still publishes its presence,
// which says it seals but not yet where that began: a reader keeps what it had, and refuses an
// unsealed event on the log. Once the device can read it, it chooses, and its sends go out.
func TestADeviceThatHasntChosenKeepsCheckingOn(t *testing.T) {
	t.Parallel()
	remote, a, r, rAddr := signedRig(t, bus.EncryptionTeam)
	dev := a.self()
	began, _ := pinnedSigns(r, dev)
	a.stop()
	if err := os.Remove(filepath.Join(a.gitDir, brand.StateDir, "state.json")); err != nil {
		t.Fatal(err)
	}
	unlock := lockRef(t, a, brand.MeshPrefix+dev)
	fake := onLog(t, remote, dev, fakeFrom(t, dev, "aaaaaa", rAddr, "fake"))
	a.start()
	eventually(t, "a's presence says it seals, and not where", func() bool {
		var p bus.Presence
		return bus.Decode(gitOK(remote, "log", "-1", "--format=%B", brand.PresencePrefix+dev), &p) == nil && p.Seals && p.SignsAfter == nil
	})
	eventually(t, "r refuses the fake", func() bool { return refusedOn(r, fake) })
	if s, ok := pinnedSigns(r, dev); !ok || s != began {
		t.Fatalf("r has where a's sealing began as %q (%v), want %q", s, ok, began)
	}
	unlock()
	a.session("aaaaaa", "")
	eventually(t, "a chooses where it began, as before", func() bool { s, ok := presentedSigns(remote, dev); return ok && s == began })
	send(t, a, rAddr, "after")
	in := &inbox{d: r, sess: "rrrrrr"}
	eventually(t, "r reads what a sent after", func() bool { return in.has("after") })
	if in.has("fake") {
		t.Fatal("r took the fake")
	}
}

// A device back from an older version, whose clone holds what that version wrote, while the remote's
// log is gone, rewound, or not a commit: its sealing begins after its own clone's tip, which its next
// write puts back on the remote, and a reader away throughout takes the older version's events.
func TestSealingBeginsAfterWhatThisCloneWrote(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"gone", "rewound", "not a commit"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			remote, a, _, _ := signedRig(t, bus.EncryptionTeam)
			dev := a.self()
			ref := brand.MeshPrefix + dev
			away := newDevice(t, remote)
			awayAddr, _ := away.session("wwwwww", "")
			eventually(t, "the reader away has where a's sealing began", func() bool { _, ok := pinnedSigns(away, dev); return ok })
			away.stop()
			a.stop()
			dropState(t, a, "signsAfter")
			before := gitOK(remote, "rev-parse", ref)
			older := onLog(t, remote, dev, fakeFrom(t, dev, "aaaaaa", awayAddr, "older"))
			git(t, filepath.Dir(a.gitDir), "fetch", "-q", remote, "+"+ref+":"+ref) // what the older version wrote, in its clone
			switch how {
			case "gone":
				git(t, remote, "update-ref", "-d", ref)
			case "rewound":
				git(t, remote, "update-ref", ref, before)
			case "not a commit":
				blob := gitIn(t, remote, "junk", "hash-object", "-w", "--stdin")
				git(t, remote, "update-ref", ref, strings.TrimSpace(blob))
			}
			a.start()
			a.session("aaaaaa", "")
			eventually(t, "a's sealing begins after its clone's tip", func() bool { s, ok := presentedSigns(remote, dev); return ok && s == older })
			send(t, a, awayAddr, "after")
			away.start()
			eventually(t, "the reader away reads the older version's, and what came after", func() bool {
				return pageShows(away, "older") && pageShows(away, "after")
			})
		})
	}
}

// A log held for its device's presence stays in the backlog it was read in: what comes after the
// held event is read as the backlog it is once the hold ends, so a session that started since isn't
// given an hour-old broadcast as news.
func TestAHeldLogStaysInTheBacklog(t *testing.T) {
	t.Parallel()
	remote, a, r, rAddr := signedRig(t, bus.EncryptionTeam)
	dev := a.self()
	ref := brand.MeshPrefix + dev
	k := keysOf(t, a)
	r.stop()
	a.stop()
	onLog(t, remote, dev, fakeFrom(t, dev, "aaaaaa", rAddr, "unsealed"))
	msg, err := bus.EncodeSealedEvent(bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.Message, From: bus.Addr(dev, "aaaaaa"),
		At: time.Now().UTC().Add(-time.Hour), To: "*", Subject: "hour-old", Body: "b"}, bus.EventSubject, k.sign, dev, ref, gitOK(remote, "rev-parse", ref))
	if err != nil {
		t.Fatal(err)
	}
	onLog(t, remote, dev, msg)
	olderPresence(t, remote, dev, k, "aaaaaa")
	unlock := lockRef(t, r, brand.PresencePrefix+dev)
	b, _ := json.Marshal(time.Now().Add(-2 * time.Hour))
	setStateKey(t, r, "lastSync", b)
	r.start()
	r.session("nnnnnn", "")
	in := &inbox{d: r, sess: "nnnnnn"}
	time.Sleep(3 * time.Second) // held
	unlock()
	for end := time.Now().Add(3 * time.Minute); ; time.Sleep(200 * time.Millisecond) {
		if _, ok := pinnedSigns(r, dev); !ok {
			break // the presence is read: the check is off, and the log read on
		}
		if time.Now().After(end) {
			t.Fatal("r didn't read the presence")
		}
	}
	time.Sleep(3 * time.Second)
	if in.has("hour-old") {
		t.Fatalf("a session that started since was given the hour-old broadcast: %v", in.got)
	}
}
