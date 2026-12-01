package daemon

import (
	"context"
	"errors"
	"testing"

	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/names"
)

// A daemon from before a word was in the lists (#1447) passes over the registry's names made with
// it, and saves that it has read them. Once updated, it must not take such a name for free: it
// reads the registry again from its start, and claims no name before it has.
func TestNewWordListsReadTheRegistryAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, remote := namedDaemon(t)
	fresh := freshNames(t, 61, 3)
	taken, aside, next := fresh[0], fresh[1], fresh[2]
	const other = "device-0000000a"
	tip := writeName(t, remote, d.st.NamesTip, bus.NameRecord{Name: taken, Device: other, Session: "s1"})
	writeName(t, remote, tip, bus.NameRecord{Name: aside, Device: other})
	readNames(t, d)

	// As an older daemon saves it: past both records, knowing neither name, and with no NamesLists.
	restart := func() {
		t.Helper()
		d.mu.Lock()
		defer d.mu.Unlock()
		d.saveLocked()
		d.st = state{}
		if err := d.loadState(); err != nil {
			t.Fatal(err)
		}
	}
	delete(d.st.Used, taken)
	delete(d.st.Used, aside)
	delete(d.st.Reserved, aside)
	d.st.NamesLists = ""
	restart()
	if d.st.NamesLists != names.Lists() || !d.st.NamesRecheck {
		t.Fatalf("after the update: lists %q, recheck %v; want %q, true", d.st.NamesLists, d.st.NamesRecheck, names.Lists())
	}

	want := nameWork{wants: []wanted{{id: "bbbbbb", key: nameKey("", "", "", "bbbbbb")}}}
	if err := d.pushNames(ctx, want); !errors.Is(err, bus.ErrRejected) {
		t.Fatalf("a name claimed before the registry was read again: %v, want it refused", err)
	}
	restart() // a restart before the read doesn't lose that it is to be made
	if err := d.pushNames(ctx, want); !errors.Is(err, bus.ErrRejected) {
		t.Fatalf("a name claimed after a second restart: %v, want it refused", err)
	}

	readNames(t, d)
	if got := d.st.Used[taken]; got != bus.Addr(other, "s1") {
		t.Errorf("%s is at %q, want %s", taken, got, bus.Addr(other, "s1"))
	}
	if _, used := d.st.Used[aside]; !used || d.st.Reserved[aside] != other {
		t.Errorf("%s: used %v, set aside for %q; want it set aside for %s", aside, used, d.st.Reserved[aside], other)
	}
	if d.st.NamesRepair || d.st.NamesRecheck {
		t.Errorf("after the read: repair %v, recheck %v; want neither", d.st.NamesRepair, d.st.NamesRecheck)
	}
	if err := d.pushNames(ctx, want); err != nil {
		t.Fatalf("a name claimed after the read: %v", err)
	}

	// With the same lists, a restart reads nothing again.
	before := d.st.NamesTip
	restart()
	if d.st.NamesRecheck || d.st.NamesTip != before {
		t.Errorf("restarted with the same lists: recheck %v, tip %q; want none, %q", d.st.NamesRecheck, d.st.NamesTip, before)
	}

	// An older daemon that repairs the registry leaves out the names it doesn't know. A reader that
	// knows them has that to repair.
	writeName(t, remote, "", bus.NameRecord{Name: next, Device: other, Session: "s2"})
	readNames(t, d)
	if !d.st.NamesRepair {
		t.Error("a registry rewritten without the names an older daemon doesn't know isn't repaired")
	}
}
