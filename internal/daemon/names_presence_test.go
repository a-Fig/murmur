package daemon_test

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/names"
	"github.com/a-Fig/murmur/internal/proto"
)

// A presence is whatever its device wrote, and so is a registry record (session-names.md, "Which
// device a name is for"). These tests are of names another device has set aside, or holds, read
// with other records or presences: messages to them must not go to another device.

// savedNames is one of the name maps d's daemon has saved in state.json.
func savedNames(d *device, key string) map[string]string {
	var st map[string]json.RawMessage
	b, err := os.ReadFile(filepath.Join(d.gitDir, brand.StateDir, "state.json"))
	if err != nil || json.Unmarshal(b, &st) != nil {
		return nil
	}
	var m map[string]string
	json.Unmarshal(st[key], &m)
	return m
}

// showNames keeps a made-up device's sealed presence on the remote, with a session under each of
// names, written again every second as a heartbeat would; locked encrypts it for a team key no
// reader holds, so only its Names are readable. It returns what stops it.
func showNames(t *testing.T, remote, dev string, names []string, locked bool) func() {
	t.Helper()
	ref := brand.PresencePrefix + dev
	sign, box := bus.NewSignKey(), bus.NewBoxKey()
	team := bus.NewBoxKey()
	work := t.TempDir()
	git(t, work, "init", "-q")
	tree := git(t, work, "hash-object", "-t", "tree", "-w", "--stdin")
	write := func() error {
		now := time.Now().UTC()
		p := bus.Presence{V: bus.Version, Device: dev, Host: "elsewhere", At: now, BoxKey: bus.BoxPublic(box), Sessions: []bus.SessionInfo{}}
		for i, n := range names {
			p.Sessions = append(p.Sessions, bus.SessionInfo{ID: fmt.Sprintf("s%d", i), Name: n, Agent: "test", Started: now})
		}
		if locked {
			var err error
			if p, err = bus.EncryptPresence(p, map[string]string{bus.TeamID(bus.BoxPublic(team)): bus.BoxPublic(team)}); err != nil {
				return err
			}
		}
		msg, err := bus.EncodeSealed(p, bus.PresenceSubject, sign, dev, ref)
		if err != nil {
			return err
		}
		cmd := exec.Command("git", "-c", "user.name=t", "-c", "user.email=t@example.com", "commit-tree", tree, "-F", "-")
		cmd.Dir, cmd.Stdin = work, strings.NewReader(msg)
		out, err := cmd.Output()
		if err != nil {
			return err
		}
		push := exec.Command("git", "push", "-q", "--force", remote, strings.TrimSpace(string(out))+":"+ref)
		push.Dir = work
		return push.Run()
	}
	if err := write(); err != nil {
		t.Fatal(err)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Second):
				write()
			}
		}
	}()
	var once bool
	stopIt := func() {
		if !once {
			once = true
			close(stop)
			<-done
		}
	}
	t.Cleanup(stopIt)
	return stopIt
}

// setAside is the names the registry has set aside for dev.
func setAside(remote, dev string) []string {
	var aside []string
	for _, msg := range strings.Split(gitOK(remote, "log", "--format=%B%x1e", brand.NamesRef), "\x1e") {
		var rec bus.NameRecord
		if msg = strings.TrimSpace(msg); msg != "" && bus.Decode(msg, &rec) == nil {
			if n, d, ok := rec.Reservation(); ok && d == dev {
				aside = append(aside, n)
			}
		}
	}
	return aside
}

// awaitSetAside waits for three names set aside for a, as r knows them, and returns them.
func awaitSetAside(t *testing.T, remote string, a, r *device) []string {
	t.Helper()
	aDev := a.self()
	var aside []string
	eventually(t, "names set aside for a, as r knows them", func() bool {
		aside = setAside(remote, aDev)
		res := savedNames(r, "reservedNames")
		if len(aside) < 3 {
			return false
		}
		for _, n := range aside {
			if res[n] != aDev {
				return false
			}
		}
		return true
	})
	// r can have these names, and a's signing key from the team ref, before it reads a's presence,
	// which has a's encryption key. If r stops before that and a goes too, r can't send to a (#1443).
	eventually(t, "r has saved a's encryption key", func() bool {
		var st struct {
			Pins map[string]struct {
				Box string `json:"box"`
			} `json:"pins"`
		}
		b, err := os.ReadFile(filepath.Join(r.gitDir, brand.StateDir, "state.json"))
		return err == nil && json.Unmarshal(b, &st) == nil && st.Pins[aDev].Box != ""
	})
	return aside
}

// sendTo sends from r's session r1 to name, and says where the message went and what it was
// encrypted for.
func sendTo(t *testing.T, r *device, remote, name, subject string) (to, errText string, keys []string) {
	t.Helper()
	resp := r.do(proto.Request{Op: proto.OpSend, Session: "r1", To: name, Subject: subject, Body: "for " + name})
	if len(resp.Messages) > 0 {
		to = resp.Messages[0].To
	}
	if resp.Error == "" {
		if e := lastEventOn(t, remote, r.self()); e.Box != nil {
			keys = e.Box.Recipients()
		}
	}
	return to, resp.Error, keys
}

// A device lists, in its own presence, names another device has set aside. The reader keeps them
// set aside for that device, and once it gives one to a session the reader sends to that session,
// in Team mode and in Private, where nothing is encrypted for the device that listed them; across
// a restart of the reader too. The same holds for a presence the reader can't open, whose names
// are readable beside it.
func TestAPresenceTakesNoNameSetAsideForAnother(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		mode   string
		locked bool
	}{{"team", bus.EncryptionTeam, false}, {"private", bus.EncryptionPrivate, false}, {"a presence that doesn't open", bus.EncryptionTeam, true}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			remote := newRemote(t)
			a := newDeviceWith(t, remote, func(d *device) { d.pool = 3 })
			r := newDevice(t, remote)
			if c.mode != bus.EncryptionTeam {
				if resp := a.do(proto.Request{Op: proto.OpRepoMode, EncryptionMode: c.mode}); resp.Error != "" {
					t.Fatalf("mode: %+v", resp)
				}
				eventually(t, "r reads the mode", func() bool { return r.page().state().EncryptionMode == c.mode })
			}
			aside := awaitSetAside(t, remote, a, r)
			const b = "device-bbbbbbbb"
			showNames(t, remote, b, aside, c.locked)
			eventually(t, "r reads b's presence", func() bool { return r.fresh(b) })
			var used, reserved map[string]string
			eventually(t, "r's saved state, with every name set aside", func() bool {
				used, reserved = savedNames(r, "usedNames"), savedNames(r, "reservedNames")
				for _, n := range aside {
					if _, ok := used[n]; !ok {
						return false
					}
				}
				return used != nil && reserved != nil
			})
			for _, n := range aside {
				if strings.HasPrefix(used[n], b+"/") || reserved[n] != a.self() {
					t.Errorf("%s: r has usedNames %q, reservedNames %q; want it set aside for %s with no address", n, used[n], reserved[n], a.self())
				}
			}
			addr, _ := a.session("a1", "")
			name := a.named(addr)
			eventually(t, "r sees a's session by its name", func() bool { return r.nameOf(addr) == name })
			r.session("r1", "")
			for _, when := range []string{"", " after a restart"} {
				if when != "" {
					r.stop()
					r.noKey = true
					r.start()
					r.session("r1", "")
				}
				to, errText, keys := sendTo(t, r, remote, name, "meant for a"+when)
				if to != addr || errText != "" {
					t.Fatalf("send to %s%s: went to %q (error %q), want a's %s", name, when, to, errText, addr)
				}
				for _, k := range keys {
					if k == b {
						t.Errorf("the message%s is encrypted for %s, which listed the name", when, b)
					}
				}
				eventually(t, "a's session gets it"+when, func() bool {
					in, _ := a.unread("a1", "")
					return strings.Contains(strings.Join(in, "|"), "meant for a"+when)
				})
			}
		})
	}
}

// namesTipOf is the registry tip d's daemon last read.
func namesTipOf(d *device) string {
	var st struct {
		NamesTip string `json:"namesTip"`
	}
	b, _ := os.ReadFile(filepath.Join(d.gitDir, brand.StateDir, "state.json"))
	json.Unmarshal(b, &st)
	return st.NamesTip
}

// A registry snapshot, pushed over the registry as a new root, gives names a device has set aside
// to another device's addresses. A reader that had read them set aside keeps them so, and once the
// device that set them aside gives one to a session, with the real history put back, sends to it
// are addressed to that session, in Team mode and in Private, where nothing is encrypted for the
// other device: whether the reader had pinned that device's key, from a presence since gone, or not.
func TestASnapshotTakesNoNameSetAsideForAnother(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, mode string
		pinned     bool
	}{{"team", bus.EncryptionTeam, false}, {"team, the other device's key pinned", bus.EncryptionTeam, true},
		{"private", bus.EncryptionPrivate, false}, {"private, the other device's key pinned", bus.EncryptionPrivate, true}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			remote := newRemote(t)
			a := newDeviceWith(t, remote, func(d *device) { d.pool = 3 })
			r := newDevice(t, remote)
			if c.mode != bus.EncryptionTeam {
				if resp := a.do(proto.Request{Op: proto.OpRepoMode, EncryptionMode: c.mode}); resp.Error != "" {
					t.Fatalf("mode: %+v", resp)
				}
				eventually(t, "r reads the mode", func() bool { return r.page().state().EncryptionMode == c.mode })
			}
			aside := awaitSetAside(t, remote, a, r)
			const other = "device-bbbbbbbb"
			if c.pinned {
				stop := showNames(t, remote, other, nil, false)
				eventually(t, "r reads the other device's presence", func() bool { return r.fresh(other) })
				stop()
				git(t, remote, "update-ref", "-d", brand.PresencePrefix+other)
				eventually(t, "r drops the other device", func() bool { return !r.fresh(other) })
			}
			real := gitOK(remote, "rev-parse", brand.NamesRef)
			used := map[string]string{}
			for n, addr := range savedNames(r, "usedNames") {
				used[n] = addr
			}
			for i, n := range aside {
				used[n] = bus.Addr(other, fmt.Sprintf("s%d", i))
			}
			rec := bus.NameRecord{V: bus.Version, Used: used, At: time.Now().UTC()}
			msg, err := bus.Encode(rec, rec.Subject())
			if err != nil {
				t.Fatal(err)
			}
			work, tree := junkTree(t)
			forged := strings.TrimSpace(gitIn(t, work, msg, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit-tree", tree, "-F", "-"))
			git(t, work, "push", "-q", "--force", remote, forged+":"+brand.NamesRef)
			eventually(t, "r reads the snapshot", func() bool { return namesTipOf(r) == forged })
			git(t, remote, "update-ref", brand.NamesRef, real)
			eventually(t, "r reads the real history again", func() bool { return namesTipOf(r) == real })
			addr, _ := a.session("a1", "")
			name := a.named(addr)
			eventually(t, "r sees a's session by its name", func() bool { return r.nameOf(addr) == name })
			r.session("r1", "")
			to, errText, keys := sendTo(t, r, remote, name, "meant for a")
			if to != addr || errText != "" {
				t.Fatalf("send to %s: went to %q (error %q), want a's %s", name, to, errText, addr)
			}
			for _, k := range keys {
				if k == other {
					t.Errorf("the message is encrypted for %s", other)
				}
			}
		})
	}
}

// A registry snapshot, pushed over the registry as a new root while a reader is away, gives names a
// device has set aside to another device's addresses, and that device then gives one to a session,
// on top of the snapshot, and goes. The reader, back, reads both at once: sends to the name are
// addressed to that session, in Team mode and in Private, where nothing is encrypted for the other
// device, whether the reader had pinned that device's key or not.
func TestAnAssignmentReadWithASnapshotIsAddressed(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, mode string
		pinned     bool
	}{{"team", bus.EncryptionTeam, false}, {"team, the other device's key pinned", bus.EncryptionTeam, true},
		{"private", bus.EncryptionPrivate, false}, {"private, the other device's key pinned", bus.EncryptionPrivate, true}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			remote := newRemote(t)
			a := newDeviceWith(t, remote, func(d *device) { d.pool = 3 })
			r := newDevice(t, remote)
			if c.mode != bus.EncryptionTeam {
				if resp := a.do(proto.Request{Op: proto.OpRepoMode, EncryptionMode: c.mode}); resp.Error != "" {
					t.Fatalf("mode: %+v", resp)
				}
				eventually(t, "r reads the mode", func() bool { return r.page().state().EncryptionMode == c.mode })
			}
			aside := awaitSetAside(t, remote, a, r)
			const other = "device-bbbbbbbb"
			if c.pinned {
				stop := showNames(t, remote, other, nil, false)
				eventually(t, "r reads the other device's presence", func() bool { return r.fresh(other) })
				stop()
				git(t, remote, "update-ref", "-d", brand.PresencePrefix+other)
				eventually(t, "r drops the other device", func() bool { return !r.fresh(other) })
			}
			r.stop()
			used := map[string]string{}
			for n, addr := range savedNames(r, "usedNames") {
				used[n] = addr
			}
			for i, n := range aside {
				used[n] = bus.Addr(other, fmt.Sprintf("s%d", i))
			}
			rec := bus.NameRecord{V: bus.Version, Used: used, At: time.Now().UTC()}
			msg, err := bus.Encode(rec, rec.Subject())
			if err != nil {
				t.Fatal(err)
			}
			work, tree := junkTree(t)
			forged := strings.TrimSpace(gitIn(t, work, msg, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit-tree", tree, "-F", "-"))
			git(t, work, "push", "-q", "--force", remote, forged+":"+brand.NamesRef)
			eventually(t, "a reads the snapshot", func() bool { return namesTipOf(a) == forged })
			addr, _ := a.session("a1", "")
			name := a.named(addr)
			eventually(t, "a's assignment on the snapshot", func() bool {
				for _, msg := range strings.Split(gitOK(remote, "log", "--format=%B%x1e", brand.NamesRef), "\x1e") {
					var got bus.NameRecord
					if msg = strings.TrimSpace(msg); msg != "" && bus.Decode(msg, &got) == nil && got.Name == name && got.Session != "" {
						return true
					}
				}
				return false
			})
			a.stop()
			tip := gitOK(remote, "rev-parse", brand.NamesRef)
			r.noKey = true
			r.start()
			eventually(t, "r reads the registry", func() bool { return namesTipOf(r) == tip })
			r.session("r1", "")
			to, errText, keys := sendTo(t, r, remote, name, "meant for a")
			if to != addr || errText != "" {
				t.Fatalf("send to %s: went to %q (error %q), want a's %s", name, to, errText, addr)
			}
			for _, k := range keys {
				if k == other {
					t.Errorf("the message is encrypted for %s", other)
				}
			}
		})
	}
}

// A name its session has with its device away: a presence elsewhere showing it isn't sent its
// messages, which wait for the device, and reach the session when it is back.
func TestANameWaitsForItsDeviceWhileItIsAway(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	a := newDevice(t, remote)
	r := newDevice(t, remote)
	addr, _ := a.session("a1", "")
	name := a.named(addr)
	eventually(t, "r has the name from the registry", func() bool { return savedNames(r, "usedNames")[name] == addr })
	// As in awaitSetAside (#1443): r can have the name before a's encryption key, and without it r
	// can't send to a once a has gone.
	aDev := a.self()
	eventually(t, "r has saved a's encryption key", func() bool {
		var st struct {
			Pins map[string]struct {
				Box string `json:"box"`
			} `json:"pins"`
		}
		b, err := os.ReadFile(filepath.Join(r.gitDir, brand.StateDir, "state.json"))
		return err == nil && json.Unmarshal(b, &st) == nil && st.Pins[aDev].Box != ""
	})
	a.stop()
	const b = "device-cccccccc"
	showNames(t, remote, b, []string{name}, false)
	eventually(t, "r reads b's presence", func() bool { return r.fresh(b) })
	r.session("r1", "")
	if to, errText, _ := sendTo(t, r, remote, name, "while a is away"); to != addr || errText != "" {
		t.Fatalf("send to %s with a away: went to %q (error %q), want a's %s", name, to, errText, addr)
	}
	a.noKey = true
	a.start()
	a.session("a1", "")
	eventually(t, "a's session gets what was sent while it was away", func() bool {
		in, _ := a.unread("a1", "")
		return strings.Contains(strings.Join(in, "|"), "while a is away")
	})
}

// A name set aside on a device that is away, with a presence elsewhere showing it: no session has
// it, so the send fails and says which device set it aside.
func TestANameSetAsideOnADeviceAwayIsSentNowhere(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	a := newDeviceWith(t, remote, func(d *device) { d.pool = 3 })
	r := newDevice(t, remote)
	aside := awaitSetAside(t, remote, a, r)
	aDev := a.self()
	a.stop()
	const b = "device-dddddddd"
	showNames(t, remote, b, aside, false)
	eventually(t, "r reads b's presence", func() bool { return r.fresh(b) })
	r.session("r1", "")
	to, errText, _ := sendTo(t, r, remote, aside[0], "nowhere")
	if to != "" || !strings.Contains(errText, "set it aside") || !strings.Contains(errText, aDev) {
		t.Fatalf("send to %s, set aside on %s: went to %q, error %q", aside[0], aDev, to, errText)
	}
}

// A reader knows a name only from its device's presence, which no registry record has: the
// registry lost it while that device couldn't push. A device that lists the name later, with an ID
// that sorts first, isn't sent its messages while the real one is online. Once the real device has
// gone, a send to the name still goes to its address, across a restart of the reader too, and a
// device that joins later finds it there, from the reader's repair of the registry.
func TestANameKnownFromAPresenceKeepsItsAddress(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	r := newDevice(t, remote)
	addrR, _ := r.session("r0", "")
	r.named(addrR) // the registry is there to repair

	// Made-up devices; the later one sorts first.
	const real, fake = "device-ffffff01", "device-00000000"
	name := freshName(t, r)
	addr := real + "/s0"
	stopReal := showNames(t, remote, real, []string{name}, false)
	eventually(t, "r saves the name at the real device's session", func() bool { return savedNames(r, "usedNames")[name] == addr })
	stopFake := showNames(t, remote, fake, []string{name}, false)
	eventually(t, "r reads the later device's presence", func() bool { return r.fresh(fake) })
	r.session("r1", "")
	if to, errText, _ := sendTo(t, r, remote, name, "real is online"); to != addr || errText != "" {
		t.Fatalf("send to %s with the real device online: went to %q (error %q), want %s", name, to, errText, addr)
	}
	stopFake()
	stopReal()
	git(t, remote, "update-ref", "-d", brand.PresencePrefix+fake)
	git(t, remote, "update-ref", "-d", brand.PresencePrefix+real) // gone, as a daemon's goodbye takes it
	eventually(t, "r drops the real device", func() bool { return !r.fresh(real) })
	for _, when := range []string{"", " after a restart"} {
		if when != "" {
			r.stop()
			r.start()
			r.session("r1", "")
		}
		if to, errText, _ := sendTo(t, r, remote, name, "real has gone"+when); to != addr || errText != "" {
			t.Fatalf("send to %s with its device gone%s: went to %q (error %q), want %s", name, when, to, errText, addr)
		}
	}
	eventually(t, "r's repair has the name at the real device's session", func() bool {
		for _, msg := range strings.Split(gitOK(remote, "log", "--format=%B%x1e", brand.NamesRef), "\x1e") {
			var rec bus.NameRecord
			if msg = strings.TrimSpace(msg); msg != "" && bus.Decode(msg, &rec) == nil && rec.Claims()[name] == addr {
				return true
			}
		}
		return false
	})
	n := newDeviceWith(t, remote, func(d *device) { d.noKey = true })
	eventually(t, "a new device has the name at the real device's session", func() bool { return savedNames(n, "usedNames")[name] == addr })
}

// freshName is a session name nobody on d's remote has: the next d would give, taken by nobody.
func freshName(t *testing.T, d *device) string {
	t.Helper()
	used := savedNames(d, "usedNames")
	n, err := names.Unused(rand.Reader, 100, func(n string) bool { _, ok := used[n]; return ok })
	if err != nil || n == "" {
		t.Fatalf("no fresh name: %v", err)
	}
	return n
}

// An address a reader saved before, for a name set aside for another device, it keeps: nothing
// rewrites a name's saved holder (session-names.md). The rest of its state reads as it did.
func TestAnAddressSavedBeforeStays(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	a := newDeviceWith(t, remote, func(d *device) { d.pool = 3 })
	r := newDevice(t, remote)
	aside := awaitSetAside(t, remote, a, r)
	const b = "device-ffffffff"
	r.stop()
	// As v0.5.6 saved it after reading b's presence: the name used at b's session, and set aside
	// for nobody.
	path := filepath.Join(r.gitDir, brand.StateDir, "state.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var st map[string]any
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	used, _ := st["usedNames"].(map[string]any)
	reserved, _ := st["reservedNames"].(map[string]any)
	if used == nil || reserved == nil {
		t.Fatalf("no names saved: %s", raw)
	}
	used[aside[0]] = b + "/s0"
	delete(reserved, aside[0])
	if raw, err = json.Marshal(st); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	r.noKey = true
	r.start()
	showNames(t, remote, b, aside[:1], false)
	eventually(t, "r reads b's presence", func() bool { return r.fresh(b) })
	r.session("r1", "")
	if to, _, _ := sendTo(t, r, remote, aside[0], "kept as saved"); to != b+"/s0" {
		t.Errorf("send to %s, saved at %s/s0: went to %q", aside[0], b, to)
	}
	// The names saved right go where they did.
	if to, errText, _ := sendTo(t, r, remote, aside[1], "set aside"); to != "" || !strings.Contains(errText, "set it aside") {
		t.Errorf("send to %s, set aside for a: went to %q, error %q", aside[1], to, errText)
	}
}
