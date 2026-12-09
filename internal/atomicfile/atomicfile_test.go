package atomicfile

import (
	"errors"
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
