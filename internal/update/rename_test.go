package update

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Windows refuses a rename over a file another process has open, as each daemon's watch has the
// binary for a moment every few seconds: the install's rename is tried again until it is let go.
func TestARenameOverAnOpenBinaryIsTriedAgain(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows refuses a rename over an open file")
	}
	path := filepath.Join(t.TempDir(), "mur.exe")
	if err := os.WriteFile(path, []byte("running"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".new", []byte("another clone's install"), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path) // another daemon's look
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err == nil || !busy(err) {
		f.Close()
		t.Fatalf("a rename over the open file: %v, want it refused, or this tests nothing", err)
	}
	time.AfterFunc(300*time.Millisecond, func() { f.Close() })
	if err := renameRetried(path+".new", path); err != nil {
		t.Fatalf("the rename wasn't tried until the file was let go: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "another clone's install" {
		t.Errorf("in place: %q", b)
	}
}

// A rename Windows keeps refusing past renameTries is errRenameBusy, not os.ErrPermission, which Run
// would take for a folder it can't write and stop updating for (#1375).
func TestARenameThatStaysRefusedIsBusy(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows refuses a rename over an open file")
	}
	path := filepath.Join(t.TempDir(), "mur.exe")
	if err := os.WriteFile(path, []byte("running"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".new", []byte("the update"), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path) // antivirus, holding it past renameTries
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	err = renameRetried(path+".new", path)
	if !errors.Is(err, errRenameBusy) || errors.Is(err, os.ErrPermission) {
		t.Errorf("a rename refused throughout: %v, want errRenameBusy and not os.ErrPermission", err)
	}
}

// A rename over a mur.exe marked read-only gets the same refusal from Windows, but no wait ends it:
// it is os.ErrPermission at once, which Run stops on, not errRenameBusy, which it would try again
// every hour, downloading the release each time (#1545).
func TestARenameOverAReadOnlyBinaryStops(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows refuses a rename over a read-only file")
	}
	path := filepath.Join(t.TempDir(), "mur.exe")
	if err := os.WriteFile(path, []byte("running"), 0o444); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path, 0o644)
	if err := os.WriteFile(path+".new", []byte("the update"), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	err := renameRetried(path+".new", path)
	if !errors.Is(err, os.ErrPermission) || errors.Is(err, errRenameBusy) {
		t.Errorf("a rename over a read-only file: %v, want os.ErrPermission and not errRenameBusy", err)
	}
	if took := time.Since(start); took >= renameTries {
		t.Errorf("took %v, want no wait for a file nothing will let go", took)
	}
	if b, _ := os.ReadFile(path); string(b) != "running" {
		t.Errorf("in place: %q", b)
	}
}
