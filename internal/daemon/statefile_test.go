package daemon_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a-Fig/murmur/internal/brand"
)

// #1380: state.json is left full of null bytes, as a power cut can leave a file that was renamed
// into place unflushed, and the daemon starts again. It starts fresh, and the damaged file is still
// on disk, byte for byte, under another name. What was in it (the unread message here) isn't
// recovered: it stays in that copy for a person to read.
func TestAnUnreadableStateFileIsKeptAside(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	a := newDevice(t, remote)
	b := newDevice(t, remote)
	addr, conn := a.session("a1", "")
	name := a.named(addr)
	eventually(t, "b to see a's session", func() bool { return b.nameOf(addr) == name })
	b.session("b1", "")
	b.send("b1", addr, "kept-message", "body")
	path := filepath.Join(a.gitDir, brand.StateDir, "state.json")
	eventually(t, "the message in a's saved inbox", func() bool {
		s, _ := os.ReadFile(path)
		return bytes.Contains(s, []byte("kept-message"))
	})
	conn.Close()
	a.stop()
	orig, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	damaged := make([]byte, len(orig))
	if err := os.WriteFile(path, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	a.start()
	a.session("a1", "")
	eventually(t, "a's state saved again", func() bool {
		s, _ := os.ReadFile(path)
		return bytes.HasPrefix(s, []byte("{"))
	})
	kept, _ := filepath.Glob(path + ".bad-*")
	if len(kept) != 1 {
		t.Fatalf("copies kept: %q", kept)
	}
	if got, _ := os.ReadFile(kept[0]); !bytes.Equal(got, damaged) {
		t.Errorf("the copy isn't the damaged file byte for byte (%d bytes)", len(got))
	}
	if log := a.tail.String(); !strings.Contains(log, "kept as "+kept[0]) {
		t.Errorf("the log doesn't say where the file went:\n%s", log)
	}
}

// Opus's review of b80fd5ec, finding 1, on a running daemon: its keys are gone, so its start gives
// it a new ID, and dropOldNames rewrites a state.json damaged only by a field of the wrong type. The
// copy kept is the file as it was before that, and there is one.
func TestADamagedStateIsKeptBeforeANewDeviceID(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	a := newDevice(t, remote)
	a.stop()
	dir := filepath.Join(a.gitDir, brand.StateDir)
	device, err := os.ReadFile(filepath.Join(dir, "device"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "keys")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "state.json")
	damaged := []byte(`{"processed": "not a map", "pins": {"` + strings.TrimSpace(string(device)) + `": {"sign": "aa", "box": "bb"}}, "nameKeys": {"k1": "old-name"}}`)
	if err := os.WriteFile(path, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	a.noKey = true // a new ID holds no team key until the owner grants it one
	a.start()
	if now, _ := os.ReadFile(filepath.Join(dir, "device")); bytes.Equal(now, device) {
		t.Fatal("the device kept its ID: the test shows nothing")
	}
	kept, _ := filepath.Glob(path + ".bad-*")
	if len(kept) != 1 {
		t.Fatalf("copies kept: %q, want one", kept)
	}
	if got, _ := os.ReadFile(kept[0]); !bytes.Equal(got, damaged) {
		t.Errorf("the copy isn't the file as it was before the new ID:\n%s", got)
	}
}
