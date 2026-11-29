package proc

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Clients take the clone's lock shared and a daemon takes it exclusively, so a client can tell a
// daemon's lock from another client's: shared locks sit together, and each kind refuses the other.
func TestSharedAndExclusiveLocks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.lock")
	a, err := LockShared(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LockShared(path)
	if err != nil {
		t.Fatalf("a second shared lock: %v", err)
	}
	if l, err := Lock(path); !errors.Is(err, ErrLocked) {
		if l != nil {
			l.Close()
		}
		t.Fatalf("the exclusive lock beside shared ones: %v, want ErrLocked", err)
	}
	a.Close()
	b.Close()
	ex, err := Lock(path)
	if err != nil {
		t.Fatalf("the exclusive lock once the shared ones are gone: %v", err)
	}
	defer ex.Close()
	if l, err := LockShared(path); !errors.Is(err, ErrLocked) {
		if l != nil {
			l.Close()
		}
		t.Fatalf("a shared lock beside the exclusive one: %v, want ErrLocked", err)
	}
}

// A lock counts only while its file is the one at the path, as another process can lock one made in
// its place. Windows doesn't delete a lock's file while a process has it open, which `mur uninstall`
// goes by (internal/join).
func TestStillAt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.lock")
	l, err := Lock(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.StillAt(path); err != nil {
		t.Errorf("the file it locked: %v", err)
	}
	other, err := Lock(filepath.Join(dir, "b.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := l.StillAt(filepath.Join(dir, "b.lock")); !errors.Is(err, ErrLocked) {
		t.Errorf("another file: %v, want ErrLocked", err)
	}
	if err := l.StillAt(filepath.Join(dir, "none.lock")); !errors.Is(err, ErrLocked) {
		t.Errorf("no file: %v, want ErrLocked", err)
	}
	if err := l.StillAt(filepath.Join(path, "x")); err == nil {
		t.Error("a path inside a file: no error")
	}

	err = os.Remove(path)
	if runtime.GOOS == "windows" {
		if err == nil {
			t.Error("Windows deleted a lock's file while it was open")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := l.StillAt(path); !errors.Is(err, ErrLocked) {
		t.Errorf("once deleted: %v, want ErrLocked", err)
	}
	next, err := Lock(path)
	if err != nil {
		t.Fatalf("the file made in its place: %v", err)
	}
	defer next.Close()
	if err := l.StillAt(path); !errors.Is(err, ErrLocked) {
		t.Errorf("once replaced: %v, want ErrLocked", err)
	}
	if err := next.StillAt(path); err != nil {
		t.Errorf("the one that replaced it: %v", err)
	}
}
