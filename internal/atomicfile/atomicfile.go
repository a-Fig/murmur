// Package atomicfile writes a file whole or not at all, and rides out the moment on Windows when
// another process has a file open. It is the one version of what Murmur's packages each wrote for
// themselves (#1383): some flushed and some didn't, some left their temporary file behind on a
// failure, two writers in different processes could share one temporary name, and Windows' refusal
// of a rename over a file someone was reading failed some writes outright.
package atomicfile

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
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
	// open, before Write gives up; 0 is a second. A path no rename can replace, a folder or a
	// read-only file, fails at once.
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
	return WriteFunc(path, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	}, perm, o)
}

// WriteFunc is WriteWith for a file that write puts out piece by piece, so that it is never whole in
// memory. If write fails, path is left as it was, as after any other failure.
func WriteFunc(path string, write func(io.Writer) error, perm os.FileMode, o Options) error {
	if o.KeepMode {
		if fi, err := os.Stat(path); err == nil {
			perm = fi.Mode().Perm()
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	flush := o.Sync
	if flush == nil {
		flush = (*os.File).Sync
	}
	pattern := o.Temp
	if pattern == "" {
		pattern = filepath.Base(path) + ".tmp*"
	}
	dir := filepath.Dir(path)
	sweep(dir, pattern)
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return err
	}
	tmp := f.Name()
	err = write(f)
	if err == nil {
		if err = flush(f); unflushable(err) {
			err = nil
		}
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, perm)
	}
	if err == nil {
		err = replace(tmp, path, o.RenameFor)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// rename is os.Rename; a test makes it fail.
var rename = os.Rename

// replace renames tmp, this write's own temporary file, over path, tried again for up to wait (0 is
// a second) on Windows while path is open elsewhere, or while tmp reads as missing: being this
// write's own, it is there, and Windows can show a file as missing for a moment while another is
// renamed onto path (clones has relied on that since #479). Windows refuses a rename over a folder
// or a read-only file with the same "access denied" as over an open file; that one can't succeed,
// so it fails at once rather than hold a caller, such as the daemon under its lock, for the wait.
func replace(tmp, path string, wait time.Duration) error {
	return retry(wait, func(err error) bool {
		return errors.Is(err, os.ErrNotExist) || Busy(err) && replaceable(path)
	}, func() error { return rename(tmp, path) })
}

// replaceable says a rename could put a file at path: it isn't a folder or a read-only file.
func replaceable(path string) bool {
	fi, err := os.Lstat(path)
	return err != nil || !fi.IsDir() && fi.Mode().Perm()&0o200 != 0
}

// unflushable says err is a file system that doesn't flush, as some network and FUSE ones refuse
// to. The write goes on unflushed, as these writes did before they were flushed at all; a flush
// that fails any other way, as on an I/O error, fails the write.
func unflushable(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	if runtime.GOOS == "windows" {
		return errno == 1 || errno == 50 // ERROR_INVALID_FUNCTION, ERROR_NOT_SUPPORTED
	}
	return errno == syscall.EINVAL || errno == syscall.ENOTSUP || errno == syscall.EOPNOTSUPP
}

// staleTemp is how old a temporary file is before sweep takes it for one a killed process left. A
// write keeps its own for milliseconds, or a second while Windows refuses the rename.
const staleTemp = time.Minute

// maxSwept bounds how many (dir, pattern) pairs sweep remembers so a long-running daemon that
// writes into many distinct directories (such as received-file folders) cannot grow swept without
// bound. Clearing it once reached only costs one extra os.ReadDir per folder.
const maxSwept = 512

// swept holds each folder and pattern sweep has looked in, in this process.
var (
	sweptMu sync.Mutex
	swept   = map[string]struct{}{}
)

func markSwept(key string) (already bool) {
	sweptMu.Lock()
	defer sweptMu.Unlock()
	if _, ok := swept[key]; ok {
		return true
	}
	if len(swept) >= maxSwept {
		clear(swept)
	}
	swept[key] = struct{}{}
	return false
}

// sweep removes the temporary files that writes to dir with pattern left when their process was
// killed between making one and renaming it. Nothing else would: they stay beside the file for
// good, some holding old key material. Such a file comes only from a process that is gone, so it
// looks once a process, on the first write, for each folder and pattern. It touches only names the
// pattern makes, the * as the digits os.CreateTemp puts there, and only ones older than staleTemp,
// so another process's write in progress is left alone.
func sweep(dir, pattern string) {
	if markSwept(dir + "\x00" + pattern) {
		return
	}
	prefix, suffix := pattern, ""
	if i := strings.LastIndex(pattern, "*"); i >= 0 {
		prefix, suffix = pattern[:i], pattern[i+1:]
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		mid, ok := strings.CutPrefix(e.Name(), prefix)
		if ok {
			mid, ok = strings.CutSuffix(mid, suffix)
		}
		if !ok || mid == "" || strings.Trim(mid, "0123456789") != "" || !e.Type().IsRegular() {
			continue
		}
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > staleTemp {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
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
	return retry(wait, func(err error) bool { return Busy(err) || there && errors.Is(err, os.ErrNotExist) }, f)
}

// retry runs f until it succeeds, for up to wait (0 is a second), trying again only on Windows and
// only while again says so of its error.
func retry(wait time.Duration, again func(error) bool, f func() error) error {
	if wait <= 0 {
		wait = time.Second
	}
	deadline := time.Now().Add(wait)
	for {
		err := f()
		if err == nil || runtime.GOOS != "windows" || !again(err) || !time.Now().Before(deadline) {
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
