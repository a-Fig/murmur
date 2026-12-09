// Package atomicfile writes a file whole or not at all, and rides out the moment on Windows when
// another process has a file open. It is the one version of what Murmur's packages each wrote for
// themselves (#1383): some flushed and some didn't, some left their temporary file behind on a
// failure, two writers in different processes could share one temporary name, and Windows' refusal
// of a rename over a file someone was reading failed some writes outright.
package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

// Options changes how Write writes. The zero value is a private file, flushed, made with the mode
// given.
type Options struct {
	// KeepMode gives a file that is there already the mode it has, rather than the one given.
	KeepMode bool
	// Sync flushes the temporary file to the disk before it replaces path; nil is f.Sync. A test
	// can make it fail.
	Sync func(f *os.File) error
	// RenameFor is how long Windows may refuse the rename over path, as a file another process has
	// open, before Write gives up; 0 is a second.
	RenameFor time.Duration
	// Temp is the temporary file's name pattern, as os.CreateTemp takes it; "" is path's name and
	// .tmp*. A folder whose readers tell files being written by their name has its own.
	Temp string
}

// Write writes data to path with mode perm: to a new temporary file beside it, flushed to the
// disk, then renamed over it, so a reader or a crash sees the old file or the new one, never part
// of either. Every write has a temporary file of its own, so writers in two processes can't mix
// their bytes, and it is removed if anything fails. Being new, it takes the access list of the
// folder it is in, not one a file left by a crash had (proc.Protect).
func Write(path string, data []byte, perm os.FileMode) error {
	return WriteWith(path, data, perm, Options{})
}

// WriteWith is Write with options.
func WriteWith(path string, data []byte, perm os.FileMode, o Options) error {
	if o.KeepMode {
		if fi, err := os.Stat(path); err == nil {
			perm = fi.Mode().Perm()
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	sync := o.Sync
	if sync == nil {
		sync = (*os.File).Sync
	}
	pattern := o.Temp
	if pattern == "" {
		pattern = filepath.Base(path) + ".tmp*"
	}
	f, err := os.CreateTemp(filepath.Dir(path), pattern)
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = sync(f)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, perm)
	}
	if err == nil {
		err = Rename(tmp, path, o.RenameFor)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// Rename is os.Rename, tried again for up to wait (0 is a second) while Windows refuses it because
// another process has one of the files open. Anything else fails at once, as does every error off
// Windows, where a rename over an open file works.
func Rename(from, to string, wait time.Duration) error {
	return Retry(wait, false, func() error { return os.Rename(from, to) })
}

// Retry runs f until it succeeds, for up to wait (0 is a second), trying again only on Windows and
// only while it fails as Busy says, or, where the caller knows the file is there (there), as a file
// that isn't: Windows can show a file being renamed over as missing for a moment. Any other error is
// an answer, and is returned at once.
func Retry(wait time.Duration, there bool, f func() error) error {
	if wait <= 0 {
		wait = time.Second
	}
	deadline := time.Now().Add(wait)
	for {
		err := f()
		if err == nil || runtime.GOOS != "windows" || !Busy(err) && !(there && errors.Is(err, os.ErrNotExist)) ||
			!time.Now().Before(deadline) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Busy says err is Windows refusing a file another process has open: ERROR_ACCESS_DENIED (5), which
// a rename over an open file gets, or ERROR_SHARING_VIOLATION (32).
func Busy(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && (errno == 5 || errno == 32)
}
