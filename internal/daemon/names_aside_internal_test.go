package daemon

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/bus"
)

// writeName writes a name record onto the remote's registry, on parent, or as a new root if parent
// is "", setting the ref there whatever it was at; it returns the commit.
func writeName(t *testing.T, remote, parent string, r bus.NameRecord) string {
	t.Helper()
	r.V, r.At = bus.Version, time.Now().UTC()
	msg, err := bus.Encode(r, r.Subject())
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	run := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", work, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("", "init", "-q")
	args := []string{"commit-tree", run("", "hash-object", "-t", "tree", "-w", "--stdin")}
	if parent != "" {
		run("", "fetch", "-q", remote, parent)
		args = append(args, "-p", parent)
	}
	sha := run(msg, append(args, "-F", "-")...)
	run("", "push", "-q", "--force", remote, sha+":"+brand.NamesRef)
	return sha
}

// readNames has d read the remote's registry, as a sync does.
func readNames(t *testing.T, d *Daemon) {
	t.Helper()
	ctx := context.Background()
	tips, err := d.repo.Fetch(ctx, []string{brand.NamesRef})
	if err != nil {
		t.Fatal(err)
	}
	d.advMu.Lock()
	d.processNames(ctx, tips[brand.NamesRef])
	d.advMu.Unlock()
}

// snapshotOf is every name d's registry has, as a repair's snapshot would list them, with over laid
// on top.
func snapshotOf(d *Daemon, over map[string]string) map[string]string {
	used := map[string]string{}
	for n, a := range d.st.Used {
		used[n] = a
	}
	for n, a := range over {
		used[n] = a
	}
	return used
}

// resolveIn is where d sends to name.
func resolveIn(d *Daemon, name string) (string, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.resolveNameLocked(name)
}

// asideRig is a daemon with a registry that sets a fresh name aside for real, or for the daemon's own
// device if mine, read; it returns the daemon, its remote, the name, the device, and the registry tip.
func asideRig(t *testing.T, mine bool, seed byte) (d *Daemon, remote, name, real, tip string) {
	t.Helper()
	d, remote = namedDaemon(t)
	real = "device-0000000a"
	if mine {
		real = d.device
	}
	name = freshNames(t, seed, 1)[0]
	tip = writeName(t, remote, d.st.NamesTip, bus.NameRecord{Name: name, Device: real})
	readNames(t, d)
	if d.st.Reserved[name] != real {
		t.Fatalf("the name isn't set aside for %s: %q", real, d.st.Reserved[name])
	}
	return d, remote, name, real, tip
}

// A registry snapshot can't give a name set aside for one device to another: a reader that read the
// name set aside keeps it so, gives it to the device it was set aside for when that device's own
// assignment comes, on the snapshot or on the history put back, and has nothing to repair meanwhile.
// That holds for a name set aside for this device too, as for any other.
func TestASnapshotGivesNoAddressToANameSetAsideForAnother(t *testing.T) {
	t.Parallel()
	for _, mine := range []bool{false, true} {
		for _, back := range []bool{false, true} {
			d, remote, name, real, tip := asideRig(t, mine, 41)
			root := writeName(t, remote, "", bus.NameRecord{Used: snapshotOf(d, map[string]string{name: bus.Addr("device-0000000f", "s0")})})
			readNames(t, d)
			if got := d.st.Used[name]; got != "" || d.st.Reserved[name] != real {
				t.Fatalf("mine %v: after the snapshot, %s is at %q, set aside for %q; want no address, set aside for %s", mine, name, got, d.st.Reserved[name], real)
			}
			if d.st.NamesRepair {
				t.Errorf("mine %v: a registry that holds every name is to be repaired", mine)
			}
			base := root
			if back {
				base = tip
			}
			writeName(t, remote, base, bus.NameRecord{Name: name, Device: real, Session: "s1"})
			readNames(t, d)
			if got, ok := resolveIn(d, name); !ok || got != bus.Addr(real, "s1") {
				t.Fatalf("mine %v, history put back %v: a send to %s goes to %q, want %s", mine, back, name, got, bus.Addr(real, "s1"))
			}
		}
	}
}

// A registry snapshot that gives a name set aside for one device to another, and that device's own
// assignment on top of it, read together: in one read, or in a read from the start, as follows a
// presence showing a name not seen before. The assignment gives the name its address, and the name
// keeps it once the history is put back without that assignment.
func TestAnAssignmentReadWithASnapshotGivesTheAddress(t *testing.T) {
	t.Parallel()
	for _, mine := range []bool{false, true} {
		for _, reread := range []bool{false, true} {
			d, remote, name, real, tip := asideRig(t, mine, 47)
			root := writeName(t, remote, "", bus.NameRecord{Used: snapshotOf(d, map[string]string{name: bus.Addr("device-0000000f", "s0")})})
			if reread {
				readNames(t, d)
				d.st.NamesRecheck = true // as a presence showing a name not seen before sets it
			}
			writeName(t, remote, root, bus.NameRecord{Name: name, Device: real, Session: "s1"})
			readNames(t, d)
			want := bus.Addr(real, "s1")
			if got, ok := resolveIn(d, name); !ok || got != want {
				t.Fatalf("mine %v, reread %v: a send to %s goes to %q (%v), want %s", mine, reread, name, got, ok, want)
			}
			runGit(t, remote, "update-ref", brand.NamesRef, tip) // the history before the snapshot, without the assignment
			readNames(t, d)
			if got, ok := resolveIn(d, name); !ok || got != want {
				t.Fatalf("mine %v, reread %v: with the history put back, a send to %s goes to %q (%v), want %s", mine, reread, name, got, ok, want)
			}
		}
	}
}

// A name set aside for a device takes that device's own address from its presence, before the
// registry's record of the assignment is read, and keeps it once the device has gone.
func TestANameSetAsideTakesItsOwnDevicesAddress(t *testing.T) {
	t.Parallel()
	d, _ := keyRig(t)
	const name, real = "quiet-otter", "device-0000000a"
	d.st.Used = map[string]string{name: ""}
	d.st.Reserved = map[string]string{name: real}
	d.mu.Lock()
	d.notePresenceNameLocked(name, bus.Addr(real, "s1"))
	d.mu.Unlock()
	if got, ok := resolveIn(d, name); !ok || got != bus.Addr(real, "s1") {
		t.Fatalf("a name set aside for %s, shown by its presence, with the device gone: %q, %v; want %s", real, got, ok, bus.Addr(real, "s1"))
	}
}

// The first address saved for a name stands, as session-names.md says: once its device has gone,
// and for one saved before, while another device's presence shows the name.
func TestTheFirstSavedAddressStands(t *testing.T) {
	t.Parallel()
	const name, first, later = "quiet-otter", "device-0000000f", "device-0000000a"
	now := time.Now()
	shows := func(id string) *peer {
		return &peer{pres: bus.Presence{Sessions: []bus.SessionInfo{{ID: id, Name: name}}}, lastChange: now}
	}
	rig := func() *Daemon {
		return &Daemon{device: "here-0001", opt: Options{StaleAfter: 6 * time.Minute}, lastPollOK: now, peers: map[string]*peer{},
			st: state{Used: map[string]string{}, Reserved: map[string]string{}}}
	}

	d := rig()
	d.mu.Lock()
	d.notePresenceNameLocked(name, bus.Addr(first, "s0"))
	d.peers[later] = shows("a1")
	d.notePresenceNameLocked(name, bus.Addr(later, "a1"))
	d.mu.Unlock()
	if got, _ := resolveIn(d, name); got != bus.Addr(first, "s0") {
		t.Errorf("first seen in a presence: a send went to %q, want the first address", got)
	}

	d = rig()
	d.st.Used[name] = bus.Addr(first, "s0")
	d.peers[later] = shows("a1")
	if got, _ := resolveIn(d, name); got != bus.Addr(first, "s0") {
		t.Errorf("saved before: a send went to %q, want the saved address", got)
	}
}

// A reservation or an address saved for a name stands against a repair that writes another device's
// address, and against that device's presence showing the name, as session-names.md says.
func TestASavedRecordOutlastsARepair(t *testing.T) {
	t.Parallel()
	const first = "device-0000000f"
	for _, claim := range []bool{false, true} {
		d, remote := namedDaemon(t)
		name := freshNames(t, 43, 1)[0]
		saved := bus.NameRecord{Name: name, Device: first}
		if claim {
			saved.Session = "z"
		}
		writeName(t, remote, d.st.NamesTip, saved)
		readNames(t, d)
		other := bus.Addr("device-0000000a", "a1")
		writeName(t, remote, "", bus.NameRecord{Used: snapshotOf(d, map[string]string{name: other})})
		readNames(t, d)
		d.mu.Lock()
		d.peers["device-0000000a"] = &peer{pres: bus.Presence{Sessions: []bus.SessionInfo{{ID: "a1", Name: name}}}, lastChange: time.Now()}
		d.notePresenceNameLocked(name, other)
		d.mu.Unlock()
		got, ok := resolveIn(d, name)
		if want := map[bool]string{false: "", true: bus.Addr(first, "z")}[claim]; got != want || ok != claim {
			t.Errorf("claim %v: a send to %s went to %q (%v), want %q", claim, name, got, ok, want)
		}
	}
}

// A presence read as a sync reads one, twice, showing a name set aside for another device, under its
// sessions or among the names readable beside its box: the name keeps no address, and stays set aside.
func TestAPresenceReadGivesNoAddressToANameSetAsideForAnother(t *testing.T) {
	t.Parallel()
	for _, beside := range []bool{false, true} {
		d, _, name, real, _ := asideRig(t, false, 81)
		const other = "device-0000000f"
		for i := range 2 {
			at := time.Now().UTC().Add(time.Duration(i) * time.Second)
			p := bus.Presence{V: bus.Version, Device: other, Host: "far", At: at}
			if beside {
				p.Names = map[string]string{name: "s0"}
			} else {
				p.Sessions = []bus.SessionInfo{{ID: "s0", Name: name, Agent: "claude", Started: at}}
			}
			msg, err := bus.Encode(p, "presence")
			if err != nil {
				t.Fatal(err)
			}
			sha, err := d.repo.NewCommit(context.Background(), "", msg)
			if err != nil {
				t.Fatal(err)
			}
			d.advMu.Lock()
			d.updatePeer(context.Background(), brand.PresencePrefix+other, sha)
			d.advMu.Unlock()
			if d.peers[other] == nil {
				t.Fatal("the presence wasn't read")
			}
			if got := d.st.Used[name]; got != "" || d.st.Reserved[name] != real {
				t.Fatalf("beside %v, presence %d: %s is at %q, set aside for %q; want no address, set aside for %s", beside, i+1, name, got, d.st.Reserved[name], real)
			}
		}
	}
}

// A name set aside for one device, then set aside again for another, and the first device's
// assignment, read together: the first reservation stands, and the assignment gives the address.
func TestAnAssignmentFollowsTheFirstReservation(t *testing.T) {
	t.Parallel()
	d, remote, name, real, tip := asideRig(t, false, 82)
	tip = writeName(t, remote, tip, bus.NameRecord{Name: name, Device: "device-0000000f"})
	writeName(t, remote, tip, bus.NameRecord{Name: name, Device: real, Session: "s1"})
	readNames(t, d)
	if got, ok := resolveIn(d, name); !ok || got != bus.Addr(real, "s1") {
		t.Fatalf("a send to %s goes to %q (%v), want %s", name, got, ok, bus.Addr(real, "s1"))
	}
}

// Two assignments of a name nobody set aside, read together: the first stands.
func TestTheFirstAssignmentReadStands(t *testing.T) {
	t.Parallel()
	d, remote := namedDaemon(t)
	name := freshNames(t, 83, 1)[0]
	tip := writeName(t, remote, d.st.NamesTip, bus.NameRecord{Name: name, Device: "device-0000000a", Session: "s1"})
	writeName(t, remote, tip, bus.NameRecord{Name: name, Device: "device-0000000f", Session: "s2"})
	readNames(t, d)
	if got, ok := resolveIn(d, name); !ok || got != "device-0000000a/s1" {
		t.Fatalf("a send to %s goes to %q (%v), want the first", name, got, ok)
	}
}
