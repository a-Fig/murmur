package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/bus"
)

// The tests of Opus's review of b80fd5ec (#1403) that use what the fixes added: keepDamagedState,
// and syncFile, which counts and fails flushes. The rest are in statefile_review_internal_test.go.

// Finding 1, a daemon's start: keepDamagedState runs before loadIdentity, and loadState then keeps
// no second copy of the file the identity rewrote.
func TestADamagedStateIsKeptOnceAtTheStart(t *testing.T) {
	t.Parallel()
	_, dir, damaged := lostKeysClone(t)
	d := &Daemon{dir: dir, log: log.New(io.Discard, "", 0)}
	kp, _, err := keepDamagedState(filepath.Join(dir, "state.json"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	d.keptState = kp
	if _, _, _, err := loadIdentity(dir, nil, nil); err != nil {
		t.Fatal(err)
	}
	if now := read(t, filepath.Join(dir, "state.json")); now == string(damaged) {
		t.Fatal("dropOldNames didn't run: the test shows nothing")
	}
	if err := d.loadState(); err != nil {
		t.Fatal(err)
	}
	if kept := badStates(t, dir); len(kept) != 1 || read(t, kept[0]) != string(damaged) {
		t.Errorf("kept %q, want one copy of the file as it was", kept)
	}
}

// Finding 2: pruning many stopped sessions at once saves the state once, not once for each.
func TestPruningManySessionsSavesOnce(t *testing.T) {
	d, _ := bracketDaemon(t)
	d.mu.Lock()
	for i := range 150 {
		id := fmt.Sprintf("s%06d", i)
		d.st.Stopped[id] = time.Now().Add(-2 * time.Hour) // the keep time is an hour
		d.st.Inbox[id] = []*inMsg{{}}
	}
	d.mu.Unlock()
	var syncs int
	was := syncFile
	syncFile = func(f *os.File) error { syncs++; return f.Sync() }
	defer func() { syncFile = was }()
	start := time.Now()
	d.pruneInboxes()
	t.Logf("pruning 150 sessions took %v", time.Since(start))
	if syncs != 1 {
		t.Errorf("saved %d times, want once", syncs)
	}
	d.mu.Lock()
	left := len(d.st.Stopped)
	d.mu.Unlock()
	if left != 0 {
		t.Errorf("%d stopped sessions left", left)
	}
	var st state
	if err := readState(d.statePath(), &st); err != nil || len(st.Stopped) != 0 {
		t.Errorf("the saved state has %d stopped (%v)", len(st.Stopped), err)
	}
}

func readState(path string, st *state) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, st)
}

// Finding 5: a flush that fails keeps the file that was there and takes the temporary one out, in
// both writers; and the flush runs at all.
func TestAFailedFlushKeepsTheFileThatWasThere(t *testing.T) {
	dir := t.TempDir()
	was := syncFile
	defer func() { syncFile = was }()
	var syncs int
	syncFile = func(f *os.File) error { syncs++; return f.Sync() }
	state := filepath.Join(dir, "state.json")
	keys := filepath.Join(dir, "keys")
	if err := writeJSON(state, map[string]int{"good": 1}); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(keys, []byte("good\n")); err != nil {
		t.Fatal(err)
	}
	if syncs != 2 {
		t.Errorf("flushed %d times for two writes, want 2", syncs)
	}
	good := read(t, state)
	syncFile = func(*os.File) error { return errors.New("flush failed") }
	if err := writeJSON(state, map[string]int{"bad": 1}); err == nil || !strings.Contains(err.Error(), "flush failed") {
		t.Errorf("writeJSON: %v, want the flush's error", err)
	}
	if err := writeFileAtomic(keys, []byte("bad\n")); err == nil || !strings.Contains(err.Error(), "flush failed") {
		t.Errorf("writeFileAtomic: %v, want the flush's error", err)
	}
	if read(t, state) != good || read(t, keys) != "good\n" {
		t.Error("a failed flush replaced the file that was there")
	}
	for _, p := range []string{state, keys} {
		if left, _ := filepath.Glob(p + ".tmp*"); len(left) > 0 {
			t.Errorf("%v is left", left)
		}
	}
}

// The daemon writes its state as it makes the JSON (#1580), and the file is what json.MarshalIndent
// makes, byte for byte, so older versions and people read it as they did.
func TestWriteJSONIsMarshalIndent(t *testing.T) {
	at := time.Date(2026, 12, 22, 21, 0, 0, 5, time.FixedZone("", -8*3600))
	body := strings.Repeat("<b>\"quoted\" & \\ line\n\t\u2028 \x01 \xff caf\u00e9 ", 4000) // over every buffer on the way
	inbox := map[string][]*inMsg{"empty": {}, "nil": nil, "s2": {{}}}
	for i := range 50 {
		m := &inMsg{Attempted: i%2 == 0}
		m.Event.Body, m.Event.Subject, m.Arrived = body[:i*1000], "s", at
		inbox["s1"] = append(inbox["s1"], m)
	}
	for name, v := range map[string]any{
		"zero state": state{},
		"state": state{Initialized: true, Processed: map[string]string{"z": "1", "a": "2"}, Inbox: inbox, LastSync: at,
			Unwritten: []bus.Event{{Body: body}}, Stopped: map[string]time.Time{"b": at, "a": {}}},
		"slice": []string{"a", "<"}, "nil slice": []string(nil), "empty map": map[string]int{},
		"raw": map[string]any{"r": json.RawMessage(`{"b":[1, 2,{}],"a":1e3}`), "f": 1e21, "n": nil},
	} {
		path := filepath.Join(t.TempDir(), "f")
		if err := writeJSON(path, v); err != nil {
			t.Fatal(name, err)
		}
		want, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatal(name, err)
		}
		if got := read(t, path); got != string(want) {
			t.Errorf("%s: the file differs from json.MarshalIndent's (%d bytes, want %d)", name, len(got), len(want))
		}
	}
}

// JSON that can't be made or written whole is an error, wherever it stops: writeJSON would otherwise
// put a cut-off state.json in place of a good one.
func TestEncodeJSONReportsEveryFailure(t *testing.T) {
	v := map[string]string{"a": strings.Repeat("x", 100<<10), "b": "y"}
	var whole bytes.Buffer
	if err := encodeJSON(&whole, v); err != nil {
		t.Fatal(err)
	}
	for _, room := range []int{0, 1, 40 << 10, whole.Len() - 1} {
		if err := encodeJSON(&fullDisk{room: room}, v); !errors.Is(err, errFull) {
			t.Errorf("room for %d of %d bytes: %v, want the write's error", room, whole.Len(), err)
		}
	}
	if err := encodeJSON(io.Discard, map[string]any{"a": 1, "b": json.RawMessage("{")}); err == nil {
		t.Error("JSON that can't be made is no error")
	}
}

var errFull = errors.New("disk full")

// fullDisk takes room bytes, then no more.
type fullDisk struct{ room int }

func (f *fullDisk) Write(b []byte) (int, error) {
	n := min(len(b), f.room)
	f.room -= n
	if n < len(b) {
		return n, errFull
	}
	return n, nil
}

// writeJSON's memory grows with the longest string and the number of keys, not with the whole.
func BenchmarkWriteJSON(b *testing.B) {
	inbox := map[string][]*inMsg{}
	for i := range 1000 {
		m := &inMsg{}
		m.Event.Body = strings.Repeat("the daemon keeps what a session has not read ", 45)
		inbox[string(rune('a'+i%5))] = append(inbox[string(rune('a'+i%5))], m)
	}
	path := filepath.Join(b.TempDir(), "state.json")
	b.ReportAllocs()
	for b.Loop() {
		if err := writeJSON(path, state{Inbox: inbox}); err != nil {
			b.Fatal(err)
		}
	}
}

// Point 2 of Opus's re-check of e645850e: a state.json that is there but can't be read stops
// open() before the identity, which could otherwise rewrite it before it was copied.
func TestOpenStopsWhenStateCantBeRead(t *testing.T) {
	opt, dir, _ := openClone(t, func(device string) string {
		return fmt.Sprintf(`{"processed": "not a map", "pins": {%q: {"sign": "aa", "box": "bb"}}, "nameKeys": {"k1": "old-name"}}`, device)
	})
	state, device := read(t, filepath.Join(dir, "state.json")), read(t, filepath.Join(dir, "device"))
	was := readStateFile
	readStateFile = func(string) ([]byte, error) { return nil, errors.New("input/output error") }
	defer func() { readStateFile = was }()
	if _, err := open(context.Background(), opt, dir); err == nil || !strings.Contains(err.Error(), "input/output error") {
		t.Fatalf("open: %v, want the read's failure", err)
	}
	unchanged(t, dir, state, device)
}
