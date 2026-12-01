package daemon

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// #1380: a state.json that doesn't parse is kept, byte for byte, as state.json.bad-<time> before
// anything saves over it, and the daemon starts fresh.

// stateDaemon is a Daemon with only what loadState needs, its log in the buffer.
func stateDaemon(t *testing.T) (*Daemon, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	return &Daemon{dir: t.TempDir(), log: log.New(&logs, "", 0)}, &logs
}

// badStates is the kept copies in dir, oldest first.
func badStates(t *testing.T, dir string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "state.json.bad-*"))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(paths)
	return paths
}

var damagedStates = map[string][]byte{
	// What a file renamed into place unflushed can hold after a power cut.
	"null bytes": make([]byte, 2522),
	"cut off":    []byte("{\n  \"processed\": {\n    \"refs/murmur/mesh/a\": \"0123\"\n  },\n  \"inbox\": {\n    \"s1\": [\n      {\"ev"),
	// From a later version that changed a field's type.
	"wrong type": []byte(`{"processed": "not a map", "nameKeys": {"k1": "kept-name"}}`),
}

func TestADamagedStateFileIsKept(t *testing.T) {
	for name, bad := range damagedStates {
		t.Run(name, func(t *testing.T) {
			d, logs := stateDaemon(t)
			path := d.statePath()
			if err := os.WriteFile(path, bad, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := d.loadState(); err != nil {
				t.Fatalf("the daemon didn't start: %v", err)
			}
			kept := badStates(t, d.dir)
			if len(kept) != 1 {
				t.Fatalf("kept %q, want one copy", kept)
			}
			if got, _ := os.ReadFile(kept[0]); !bytes.Equal(got, bad) {
				t.Errorf("the copy isn't the damaged file byte for byte: %q", got)
			}
			if fi, err := os.Stat(kept[0]); err != nil {
				t.Errorf("the copy: %v", err)
			} else if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
				t.Errorf("the copy's mode is %v, want 0600 as state.json's", fi.Mode())
			}
			if !strings.Contains(logs.String(), "kept as "+kept[0]) {
				t.Errorf("the log doesn't say where it went:\n%s", logs.String())
			}
			if len(d.st.Processed) != 0 || len(d.st.NameKeys) != 0 || d.st.Inbox == nil {
				t.Errorf("the daemon didn't start fresh: %+v", d.st)
			}
			// The first save writes over state.json; the copy stays as it was.
			d.mu.Lock()
			d.saveLocked()
			d.mu.Unlock()
			if got, _ := os.ReadFile(kept[0]); !bytes.Equal(got, bad) {
				t.Error("the save changed the copy")
			}
			if now, _ := os.ReadFile(path); bytes.Equal(now, bad) || !bytes.HasPrefix(now, []byte("{")) {
				t.Errorf("state.json after the save: %q", now)
			}
		})
	}
}

// Two files gone bad one after the other are both kept, each whole; the same one twice, as when a
// daemon stops before its first save, is kept once.
func TestTwoDamagedStateFilesInARow(t *testing.T) {
	d, _ := stateDaemon(t)
	first, second := damagedStates["cut off"], damagedStates["null bytes"]
	for _, b := range [][]byte{first, first, second} {
		if err := os.WriteFile(d.statePath(), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := d.loadState(); err != nil {
			t.Fatal(err)
		}
	}
	kept := badStates(t, d.dir)
	if len(kept) != 2 {
		t.Fatalf("kept %q, want two copies", kept)
	}
	for i, want := range [][]byte{first, second} {
		if got, _ := os.ReadFile(kept[i]); !bytes.Equal(got, want) {
			t.Errorf("copy %d is %q", i, got)
		}
	}
}

// Copies made in the same instant don't overwrite each other, and no more than maxBadStates are
// kept: the oldest go.
func TestDamagedStateCopiesHaveALimit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	at := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	for i := range maxBadStates + 2 {
		b := []byte(strings.Repeat("x", i+1))
		p, err := keepBadState(path, b, at) // the same time for each
		if err != nil {
			t.Fatal(err)
		}
		if read(t, p) != string(b) {
			t.Fatalf("copy %d at %s holds %q", i, p, read(t, p))
		}
	}
	kept := badStates(t, dir)
	var held []string
	for _, p := range kept {
		held = append(held, read(t, p))
	}
	slices.Sort(held)
	if want := []string{"xxx", "xxxx", "xxxxx"}; !slices.Equal(held, want) {
		t.Errorf("kept %q, want the %d newest, %q", held, maxBadStates, want)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A copy that can't be written stops the start, and state.json stays as it was.
func TestAStateFileThatCantBeKeptIsLeftAlone(t *testing.T) {
	d, _ := stateDaemon(t)
	bad := damagedStates["null bytes"]
	if err := os.WriteFile(d.statePath(), bad, 0o600); err != nil {
		t.Fatal(err)
	}
	was := writeBadState
	writeBadState = func(string, []byte) error { return errors.New("disk full") }
	defer func() { writeBadState = was }()
	err := d.loadState()
	if err == nil || !strings.Contains(err.Error(), "disk full") || !strings.Contains(err.Error(), "stopped before anything was written") {
		t.Fatalf("err %v, want a start that stops and says why", err)
	}
	if got, _ := os.ReadFile(d.statePath()); !bytes.Equal(got, bad) {
		t.Error("state.json changed")
	}
	if kept := badStates(t, d.dir); len(kept) != 0 {
		t.Errorf("kept %q", kept)
	}
}

// A missing, empty-but-valid or 0-byte state.json starts fresh with no copy, as before; one that
// can't be read at all stops the start, as before, and is left.
func TestStateFilesThatArentKept(t *testing.T) {
	for name, c := range map[string]struct {
		content *string
		dir     bool
		fails   bool
	}{
		"missing":      {},
		"valid, empty": {content: ptr("{}")},
		"0 bytes":      {content: ptr("")},
		"unreadable":   {dir: true, fails: true},
	} {
		t.Run(name, func(t *testing.T) {
			d, logs := stateDaemon(t)
			switch {
			case c.content != nil:
				if err := os.WriteFile(d.statePath(), []byte(*c.content), 0o600); err != nil {
					t.Fatal(err)
				}
			case c.dir: // reading it fails, as for one another program holds or a disk error
				if err := os.Mkdir(d.statePath(), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := d.loadState(); (err != nil) != c.fails {
				t.Fatalf("err %v, want failure %v", err, c.fails)
			}
			if kept := badStates(t, d.dir); len(kept) != 0 {
				t.Errorf("kept %q", kept)
			}
			if name == "0 bytes" && !strings.Contains(logs.String(), "state.json is empty, starting fresh") {
				t.Errorf("log:\n%s", logs.String())
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }
