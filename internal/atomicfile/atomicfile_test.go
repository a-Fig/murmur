package atomicfile

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
)

// A write replaces the file whole; one that fails leaves the file that was there, and no temporary
// file either way.
func TestWriteIsWholeOrNothing(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "state.json")
	if err := Write(path, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	failed := errors.New("flush failed")
	if err := WriteWith(path, []byte("three"), 0o600, Options{Sync: func(*os.File) error { return failed }}); !errors.Is(err, failed) {
		t.Errorf("a failed flush: %v, want its error", err)
	}
	if err := WriteFunc(path, func(w io.Writer) error {
		io.WriteString(w, "fo")
		return failed
	}, 0o600, Options{}); !errors.Is(err, failed) {
		t.Errorf("a write that stopped halfway: %v, want its error", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "two" {
		t.Errorf("the file holds %q, want the last whole write", b)
	}
	if left, _ := filepath.Glob(path + ".tmp*"); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

// KeepMode keeps the mode a file has; without it, the file gets the mode given.
func TestWriteKeepsTheModeOnlyWhenAsked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps no Unix modes")
	}
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config")
	if err := Write(path, []byte("a"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := WriteWith(path, []byte("b"), 0o600, Options{KeepMode: true}); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o640 {
		t.Errorf("with KeepMode the mode is %v, want 0640", fi.Mode().Perm())
	}
	if err := Write(path, []byte("c"), 0o600); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("without KeepMode the mode is %v, want 0600", fi.Mode().Perm())
	}
}

// A write over a folder, or over a read-only file on Windows, can't succeed, and fails at once
// rather than after the wait for a file that is open: the daemon makes its saves under a lock that
// every hook waits on.
func TestAWriteThatCantReplaceThePathFailsAtOnce(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	folder := filepath.Join(dir, "state.json")
	if err := os.MkdirAll(filepath.Join(folder, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := WriteWith(folder, []byte("a"), 0o600, Options{RenameFor: 5 * time.Second}); err == nil {
		t.Error("a write over a folder worked")
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("a write over a folder took %v", took)
	}

	readOnly := filepath.Join(dir, "keys")
	if err := Write(readOnly, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(readOnly, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(readOnly, 0o600) })
	start = time.Now()
	err := WriteWith(readOnly, []byte("new"), 0o600, Options{RenameFor: 5 * time.Second})
	if runtime.GOOS == "windows" && err == nil {
		t.Error("a write over a read-only file worked on Windows")
	} else if runtime.GOOS != "windows" && err != nil {
		t.Errorf("a write over a read-only file: %v; a rename replaces one off Windows", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("a write over a read-only file took %v", took)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp*")); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

// A write sweeps the temporary files of its own pattern that a killed write left, once they are
// stale, and leaves a fresh one, which may be another process's write in progress, and every other
// name.
func TestAWriteSweepsTheTemporaryFilesAKilledWriteLeft(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	old := time.Now().Add(-time.Hour)
	file := func(name string, at time.Time) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
		return p
	}
	gone := []string{file("state.json.tmp123", old), file(".part-456", old)}
	kept := []string{
		file("state.json.tmp789", time.Now()), // a write in progress
		file("state.json.tmpx", old),          // not a name os.CreateTemp makes
		file("keys.tmp123", old),              // another file's
		file(".part-", old),
	}
	if err := Write(filepath.Join(dir, "state.json"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteWith(filepath.Join(dir, "build.log"), []byte("b"), 0o600, Options{Temp: ".part-*"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range gone {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there: %v", filepath.Base(p), err)
		}
	}
	for _, p := range kept {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was swept: %v", filepath.Base(p), err)
		}
	}
}

// A write's own temporary file is there, so Windows showing it as missing, as it can for a moment
// while another file is renamed onto the path, is tried again (clones relies on this, #479); off
// Windows it is an answer.
func TestAWriteRidesOutItsTemporaryFileReadingAsMissing(t *testing.T) {
	was := rename
	defer func() { rename = was }()
	tries := 0
	rename = func(from, to string) error {
		if tries++; tries < 3 {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: os.ErrNotExist}
		}
		return was(from, to)
	}
	path := filepath.Join(t.TempDir(), "clone.json")
	err := Write(path, []byte("a"), 0o600)
	if runtime.GOOS == "windows" {
		if err != nil {
			t.Fatalf("missing for two tries: %v", err)
		}
		if b, _ := os.ReadFile(path); string(b) != "a" {
			t.Errorf("the file holds %q", b)
		}
	} else if !errors.Is(err, os.ErrNotExist) || tries != 1 {
		t.Errorf("off Windows: %v after %d tries, want the error at once", err, tries)
	}
}

// A file system that doesn't flush doesn't fail the write, as it didn't before writes were
// flushed; a flush that fails for any other reason does.
func TestAFlushTheFileSystemDoesntDoIsNoFailure(t *testing.T) {
	t.Parallel()
	unsupported := syscall.EINVAL
	if runtime.GOOS == "windows" {
		unsupported = syscall.Errno(50) // ERROR_NOT_SUPPORTED
	}
	path := filepath.Join(t.TempDir(), "here.json")
	flushFails := func(err error) Options {
		return Options{Sync: func(f *os.File) error {
			return &os.PathError{Op: "sync", Path: f.Name(), Err: err}
		}}
	}
	if err := WriteWith(path, []byte("a"), 0o600, flushFails(unsupported)); err != nil {
		t.Errorf("a flush the file system doesn't do: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "a" {
		t.Errorf("the file holds %q", b)
	}
	if err := WriteWith(path, []byte("b"), 0o600, flushFails(syscall.EIO)); !errors.Is(err, syscall.EIO) {
		t.Errorf("a flush that fails on I/O: %v, want its error", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "a" {
		t.Errorf("after a failed flush the file holds %q", b)
	}
}

// Retry tries again only on Windows, and there only on a file another process has open, or one
// the caller knows is there and that reads as missing; any other error is an answer at once.
func TestRetryTriesAgainOnlyForABusyFile(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		what  string
		err   error
		there bool
		again bool // on Windows
	}{
		{"a sharing violation", syscall.Errno(32), false, true},
		{"access denied", syscall.Errno(5), false, true},
		{"a missing file known to be there", os.ErrNotExist, true, true},
		{"a missing file", os.ErrNotExist, false, false},
		{"another error", errors.New("disk full"), false, false},
	} {
		tries := 0
		start := time.Now()
		err := Retry(50*time.Millisecond, c.there, func() error { tries++; return c.err })
		if !errors.Is(err, c.err) {
			t.Errorf("%s: %v, want it returned", c.what, err)
		}
		if want := c.again && runtime.GOOS == "windows"; (tries > 1) != want {
			t.Errorf("%s: tried %d times, want again: %v", c.what, tries, want)
		}
		if time.Since(start) > 5*time.Second {
			t.Errorf("%s: took %v", c.what, time.Since(start))
		}
	}
	tries := 0
	if err := Retry(time.Second, false, func() error {
		if tries++; tries < 3 && runtime.GOOS == "windows" {
			return syscall.Errno(32)
		}
		return nil
	}); err != nil {
		t.Errorf("a file free after two tries: %v", err)
	}
}

func TestMarkSweptIsBounded(t *testing.T) {
	sweptMu.Lock()
	clear(swept)
	sweptMu.Unlock()
	for i := range maxSwept + 200 {
		key := filepath.Join("dir", string(rune('a'+i%26)), time.Duration(i).String())
		if markSwept(key) {
			t.Fatalf("new key %d reported already swept", i)
		}
	}
	sweptMu.Lock()
	n := len(swept)
	sweptMu.Unlock()
	if n > maxSwept {
		t.Errorf("len(swept) = %d, want <= %d", n, maxSwept)
	}
}
