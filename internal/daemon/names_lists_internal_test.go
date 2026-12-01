package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/names"
)

// staleRig is a daemon updated from one from before #1447 that had read the registry. That one
// passed over taken, a name another device's session has, and aside, one set aside there, and saved
// that it had read both. restart saves the state and loads it again, as a restart does.
func staleRig(t *testing.T, seed byte) (d *Daemon, remote, taken, aside string, restart func()) {
	t.Helper()
	d, remote = namedDaemon(t)
	fresh := freshNames(t, seed, 2)
	taken, aside = fresh[0], fresh[1]
	tip := writeName(t, remote, d.st.NamesTip, bus.NameRecord{Name: taken, Device: staleOther, Session: "s1"})
	writeName(t, remote, tip, bus.NameRecord{Name: aside, Device: staleOther})
	readNames(t, d)
	restart = func() {
		t.Helper()
		d.mu.Lock()
		defer d.mu.Unlock()
		d.saveLocked()
		d.namesChecked = false
		if err := d.loadState(); err != nil {
			t.Fatal(err)
		}
	}
	delete(d.st.Used, taken)
	delete(d.st.Used, aside)
	delete(d.st.Reserved, aside)
	d.st.NamesLists = ""
	restart()
	return d, remote, taken, aside, restart
}

const staleOther = "device-0000000a"

func wantName(id string) nameWork {
	return nameWork{wants: []wanted{{id: id, key: nameKey("", "", "", id)}}}
}

// claimRefused checks that d claims no name yet, whatever the remote has.
func claimRefused(t *testing.T, d *Daemon, when string) {
	t.Helper()
	if err := d.pushNames(context.Background(), wantName("bbbbbb")); !errors.Is(err, bus.ErrRejected) {
		t.Fatalf("a name claimed %s: %v, want it refused", when, err)
	}
}

// knowsSkipped checks that d has read the names that were passed over.
func knowsSkipped(t *testing.T, d *Daemon, taken, aside string) {
	t.Helper()
	if got := d.st.Used[taken]; got != bus.Addr(staleOther, "s1") {
		t.Errorf("%s is at %q, want %s", taken, got, bus.Addr(staleOther, "s1"))
	}
	if _, used := d.st.Used[aside]; !used || d.st.Reserved[aside] != staleOther {
		t.Errorf("%s: used %v, set aside for %q; want it set aside for %s", aside, used, d.st.Reserved[aside], staleOther)
	}
}

// A daemon from before a word was in the lists (#1447) passes over the registry's names made with
// it, and saves that it has read them. Once updated, it must not take such a name for free: it
// reads the registry again from its start, and claims no name before it has.
func TestNewWordListsReadTheRegistryAgain(t *testing.T) {
	t.Parallel()
	d, remote, taken, aside, restart := staleRig(t, 61)
	claimRefused(t, d, "before the registry was read again")
	restart() // a restart before the read doesn't lose that it is to be made
	claimRefused(t, d, "after a second restart")

	readNames(t, d)
	knowsSkipped(t, d, taken, aside)
	if d.st.NamesRepair || d.st.NamesRecheck {
		t.Errorf("after the read: repair %v, recheck %v; want neither", d.st.NamesRepair, d.st.NamesRecheck)
	}
	if err := d.pushNames(context.Background(), wantName("bbbbbb")); err != nil {
		t.Fatalf("a name claimed after the read: %v", err)
	}
	restart()
	if d.namesStaleLocked() {
		t.Error("restarted with the same lists, it is to read the registry again")
	}

	// An older daemon that repairs the registry leaves out the names it doesn't know. A reader that
	// knows them repairs that.
	writeName(t, remote, "", bus.NameRecord{Name: freshNames(t, 62, 1)[0], Device: staleOther, Session: "s2"})
	readNames(t, d)
	if !d.st.NamesRepair {
		t.Error("a registry rewritten without the names an older daemon doesn't know isn't repaired")
	}
}

// The registry can be damaged by the time the updated daemon looks at it. The names passed over are
// read from the history as it was last read here, which is still in the clone. No name is claimed
// before that, even with no registry to refuse it, and the repair puts those names back.
func TestNewWordListsReadWhatADamagedRegistryLost(t *testing.T) {
	t.Parallel()
	for kind, damage := range map[string]func(t *testing.T, d *Daemon, remote string){
		"deleted": func(t *testing.T, d *Daemon, remote string) {
			runGit(t, remote, "update-ref", "-d", brand.NamesRef)
		},
		"junk": func(t *testing.T, d *Daemon, remote string) {
			runGit(t, remote, "update-ref", "-d", brand.NamesRef)
			tree := d.st.NamesGood + "^{tree}"
			runGit(t, remote, "update-ref", brand.NamesRef, tree)
		},
		"rewound": func(t *testing.T, d *Daemon, remote string) {
			runGit(t, remote, "update-ref", brand.NamesRef, d.st.NamesGood+"~2")
		},
		"rewritten": func(t *testing.T, d *Daemon, remote string) {
			writeName(t, remote, "", bus.NameRecord{Name: freshNames(t, 72, 1)[0], Device: staleOther, Session: "s2"})
		},
	} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			d, remote, taken, aside, _ := staleRig(t, 71)
			damage(t, d, remote)
			claimRefused(t, d, "before the registry was read again")
			if kind == "deleted" {
				d.advMu.Lock()
				d.processNames(ctx, "")
				d.advMu.Unlock()
			} else {
				readNames(t, d)
			}
			knowsSkipped(t, d, taken, aside)
			if d.namesStaleLocked() || !d.st.NamesRepair {
				t.Fatalf("after the read: stale %v, repair %v; want only a repair", d.namesStaleLocked(), d.st.NamesRepair)
			}
			if err := d.pushNames(ctx, nameWork{repair: true}); err != nil {
				t.Fatalf("the repair: %v", err)
			}
			readNames(t, d)
			if d.st.NamesRepair {
				t.Error("the repaired registry is to be repaired again")
			}
			// A device that joins now learns them from the repair.
			opt := d.opt
			opt.GitDir = cloneOf(t, remote)
			n, err := open(ctx, opt, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			readNames(t, n)
			knowsSkipped(t, n, taken, aside)
		})
	}
}

// cloneOf is the git directory of a new clone of remote.
func cloneOf(t *testing.T, remote string) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	runGit(t, dir, "remote", "add", "origin", remote)
	return dir + "/.git"
}

// A daemon from before #1447 can't read a ghost's name in the registry, so one saved as used where
// it looks would seem lost at every read, and it would rewrite the registry each time, for good.
// Those names are saved in fields it doesn't know, and come back as they were.
func TestGhostNamesAreSavedApart(t *testing.T) {
	t.Parallel()
	st := state{
		Used:      map[string]string{"quiet-otter": "a/1", "quiet-mimi": "a/2", "bold-drum": ""},
		Reserved:  map[string]string{"bold-drum": "a", "bold-echo": "b"},
		NameBinds: map[string]string{"calm-hush": "cccccc"},
		NamePool:  []string{"keen-otter", "keen-pip", "keen-boo"},
		NameKeys:  map[string]string{"k": "quiet-mimi"},
		NamesGood: "abc",
	}
	before, _ := json.Marshal(plainState(st))
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	if after, _ := json.Marshal(plainState(st)); string(after) != string(before) {
		t.Errorf("saving the state changed it:\n%s\nwas\n%s", after, before)
	}

	var old plainState // as an older daemon reads it
	if err := json.Unmarshal(b, &old); err != nil {
		t.Fatal(err)
	}
	for name, m := range map[string]map[string]string{"used": old.Used, "reserved": old.Reserved, "binds": old.NameBinds} {
		for n := range m {
			if !names.EndsInNoun(n) {
				t.Errorf("an older daemon would load %s as %s", n, name)
			}
		}
	}
	if len(old.Used) != 2 || !reflect.DeepEqual(old.NamePool, []string{"keen-otter"}) || old.NamesGood != "abc" || old.NameKeys["k"] != "quiet-mimi" {
		t.Errorf("an older daemon would load %+v", old)
	}

	var back state
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if after, _ := json.Marshal(plainState(back)); string(after) != string(before) {
		t.Errorf("loaded again as\n%s\nwant\n%s", after, before)
	}
	if err := json.Unmarshal([]byte(`{"ghostUsedNames":["not a map"]}`), &back); err == nil {
		t.Error("a ghost field of the wrong type decodes, so the damaged file wouldn't be kept")
	}
}

// Every file a daemon saves its state to keeps ghosts' names apart.
func TestTheStateFileKeepsGhostNamesApart(t *testing.T) {
	t.Parallel()
	d, _ := namedDaemon(t) // which has given out a name
	b, err := os.ReadFile(d.statePath())
	if err != nil {
		t.Fatal(err)
	}
	var st map[string]json.RawMessage
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	if st["usedNames"] != nil || st["ghostUsedNames"] == nil {
		t.Errorf("usedNames %s, ghostUsedNames %s; want only the second", st["usedNames"], st["ghostUsedNames"])
	}
}

// A name with a word this build doesn't have, left in the state by a later one, isn't one the
// registry has lost. It would seem lost at every read.
func TestANameThisBuildCantReadIsNotLost(t *testing.T) {
	t.Parallel()
	d, _ := namedDaemon(t)
	d.st.Used["quiet-zzzzz"] = ""
	d.st.NamesRecheck = true
	readNames(t, d)
	if d.st.NamesRepair {
		t.Error("the registry is to be repaired for a name this build can't read there")
	}
	d.st.Used[freshNames(t, 81, 1)[0]] = ""
	d.st.NamesRecheck = true
	readNames(t, d)
	if !d.st.NamesRepair {
		t.Error("the registry isn't to be repaired for a name it lost")
	}
}
