package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The real open() with a damaged state.json (Opus's re-check of e645850e, #1403).

// openClone is a clone of a bare remote with a state folder whose device had keys (its state pins
// them) and has no keys file, so open() gives it a new ID; state.json is what body makes of the
// device's ID. It returns open's options, the state folder and the log.
func openClone(t *testing.T, body func(device string) string) (opt Options, dir string, logs *bytes.Buffer) {
	t.Helper()
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	runGit(t, root, "init", "-q", "--bare", remote)
	clone := filepath.Join(root, "clone")
	runGit(t, root, "clone", "-q", "--no-local", remote, clone)
	logs = &bytes.Buffer{}
	opt = Options{GitDir: filepath.Join(clone, ".git"), Log: log.New(logs, "", 0), NamePool: -1}
	opt.defaults()
	dir = t.TempDir()
	device, err := loadDevice(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(body(device)), 0o600); err != nil {
		t.Fatal(err)
	}
	return opt, dir, logs
}

// unchanged checks that state.json and the device ID are as before and no keys were written.
func unchanged(t *testing.T, dir, state, device string) {
	t.Helper()
	if read(t, filepath.Join(dir, "state.json")) != state || read(t, filepath.Join(dir, "device")) != device {
		t.Error("state.json or the device ID changed")
	}
	if _, err := os.Stat(filepath.Join(dir, "keys")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("keys were written (%v)", err)
	}
}

// Point 3: a copy that can't be kept stops open() before the identity writes anything.
func TestOpenStopsWhenTheCopyFails(t *testing.T) {
	opt, dir, _ := openClone(t, func(device string) string {
		return fmt.Sprintf(`{"processed": "not a map", "pins": {%q: {"sign": "aa", "box": "bb"}}, "nameKeys": {"k1": "old-name"}}`, device)
	})
	state, device := read(t, filepath.Join(dir, "state.json")), read(t, filepath.Join(dir, "device"))
	was := writeBadState
	writeBadState = func(string, []byte) error { return errors.New("disk full") }
	defer func() { writeBadState = was }()
	if _, err := open(context.Background(), opt, dir); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("open: %v, want the copy's failure", err)
	}
	unchanged(t, dir, state, device)
}

// Point 1: a file the identity mends (the one wrong field is one dropOldNames takes out) still
// has its copy said in the log, once, and the rest of the state loads.
func TestOpenSaysWhereTheCopyIsWhenTheIdentityMendsTheFile(t *testing.T) {
	opt, dir, logs := openClone(t, func(device string) string {
		return fmt.Sprintf(`{"processed": {"refs/murmur/mesh/x": "abc"}, "pins": {%q: {"sign": "aa", "box": "bb"}}, "nameKeys": "not a map"}`, device)
	})
	damaged := read(t, filepath.Join(dir, "state.json"))
	d, err := open(context.Background(), opt, dir)
	if err != nil {
		t.Fatal(err)
	}
	kept := badStates(t, dir)
	if len(kept) != 1 || read(t, kept[0]) != damaged {
		t.Fatalf("kept %q, want one copy of the file as it was", kept)
	}
	if n := strings.Count(logs.String(), "kept as "+kept[0]); n != 1 {
		t.Errorf("the log names the copy as kept %d times, want once:\n%s", n, logs.String())
	}
	if d.st.Processed["refs/murmur/mesh/x"] != "abc" {
		t.Errorf("the rest of the state didn't load: %v", d.st.Processed)
	}
}
