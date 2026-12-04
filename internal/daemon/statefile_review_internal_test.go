package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
)

// What Opus's review of b80fd5ec (#1403) found.

// lostKeysClone is a git clone whose state folder has a device that had keys (its state pins
// them), a keys file that is gone, and a state.json that is damaged only by a field of the wrong
// type, which dropOldNames still reads, along with the names it would take out. It returns the git
// dir, the state folder and the damaged bytes.
func lostKeysClone(t *testing.T) (gitDir, dir string, damaged []byte) {
	t.Helper()
	root := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	gitDir = filepath.Join(root, ".git")
	dir = filepath.Join(gitDir, brand.StateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	device, err := loadDevice(dir)
	if err != nil {
		t.Fatal(err)
	}
	damaged = []byte(fmt.Sprintf(`{"processed": "not a map", "pins": {%q: {"sign": "aa", "box": "bb"}}, "nameKeys": {"k1": "old-name"}, "sessionNames": {"s1": "old-name"}}`, device))
	if err := os.WriteFile(filepath.Join(dir, "state.json"), damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	return gitDir, dir, damaged
}

// Finding 1: InitialTeamRecord, which `mur init` runs, keeps the damaged file as it was, before the
// identity, giving the device a new ID, rewrites it. A daemon's start does the same
// (TestADamagedStateIsKeptOnceAtTheStart).
func TestADamagedStateIsKeptBeforeTheIdentityRewritesIt(t *testing.T) {
	t.Parallel()
	gitDir, dir, damaged := lostKeysClone(t)
	if _, err := InitialTeamRecord(context.Background(), gitDir, ""); err != nil {
		t.Fatal(err)
	}
	kept := badStates(t, dir)
	if len(kept) != 1 {
		t.Fatalf("kept %q, want one copy", kept)
	}
	if got, _ := os.ReadFile(kept[0]); !bytes.Equal(got, damaged) {
		t.Errorf("the copy isn't the file as it was before the identity changed:\n%s", got)
	}
	if now, _ := os.ReadFile(filepath.Join(dir, "state.json")); bytes.Equal(now, damaged) {
		t.Error("dropOldNames didn't run: the test shows nothing")
	}
}

// Finding 1: a copy that can't be kept stops InitialTeamRecord before the identity writes
// anything: state.json, the device ID and the keys are as they were.
func TestADamagedStateThatCantBeKeptStopsBeforeTheIdentity(t *testing.T) {
	gitDir, dir, damaged := lostKeysClone(t)
	device := read(t, filepath.Join(dir, "device"))
	was := writeBadState
	writeBadState = func(string, []byte) error { return errors.New("disk full") }
	defer func() { writeBadState = was }()
	if _, err := InitialTeamRecord(context.Background(), gitDir, ""); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("err %v, want the copy's failure", err)
	}
	if read(t, filepath.Join(dir, "state.json")) != string(damaged) || read(t, filepath.Join(dir, "device")) != device {
		t.Error("state.json or the device ID changed")
	}
	if _, err := os.Stat(filepath.Join(dir, "keys")); err == nil {
		t.Error("new keys were written")
	}
}

// Finding 3: only names keepBadState gives are counted, reused and deleted; a file of the person's
// own that starts the same stays, even the oldest.
func TestKeepBadStateLeavesOtherFilesAlone(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	mine := []string{"state.json.bad-mine", "state.json.bad-20261129T120000.000000000Z.txt", "state.json.bad-20261129T120000.000000000Z-x"}
	old := time.Now().Add(-48 * time.Hour)
	for _, name := range mine {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		os.Chtimes(filepath.Join(dir, name), old, old)
	}
	at := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	for i := range maxBadStates + 1 {
		if _, err := keepBadState(path, []byte(strings.Repeat("y", i+1)), at.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range mine {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s, the person's, went: %v", name, err)
		}
	}
	if kept := badStates(t, dir); len(kept)-len(mine) != maxBadStates {
		t.Errorf("%d of the daemon's copies kept, want %d: %q", len(kept)-len(mine), maxBadStates, kept)
	}
	// "x", the same bytes as the person's, isn't taken for a copy of the daemon's.
	if p, err := keepBadState(path, []byte("x"), at.Add(time.Minute)); err != nil || slices.Contains(mine, filepath.Base(p)) {
		t.Errorf("kept as %s (%v), want a copy of its own", p, err)
	}
}

// Finding 4: a copy reused for the same bytes counts as seen now, so the limit keeps it over older
// ones; and the copy just kept is never the one that goes.
func TestAReusedCopyCountsAsNewest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	start := time.Now().Add(-time.Hour)
	var first string
	for i := range maxBadStates {
		p, err := keepBadState(path, []byte(strings.Repeat("z", i+1)), start.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		at := start.Add(time.Duration(i) * time.Minute)
		os.Chtimes(p, at, at)
		if i == 0 {
			first = p
		}
	}
	// The first copy's bytes again, as from a daemon that stopped before its first save.
	if p, err := keepBadState(path, []byte("z"), time.Now()); err != nil || p != first {
		t.Fatalf("kept as %s (%v), want the first copy again", p, err)
	}
	if _, err := keepBadState(path, []byte("new"), time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first); err != nil {
		t.Errorf("the copy seen last went, not the oldest: %v", err)
	}
	if kept := badStates(t, dir); len(kept) != maxBadStates {
		t.Errorf("kept %q", kept)
	}
}
