package daemon

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// How state.json and the daemon's other private files are written and kept (#1380).

// writeSynced writes b to a new file at path and flushes it to the disk before it returns. A file
// renamed into place unflushed can be empty, or null bytes, after a power cut, with the old one
// already gone (#1380). A write or flush that fails takes the file out again, so nothing is renamed
// over the good one.
func writeSynced(path string, b []byte) error { return writeSyncedFlag(path, b, os.O_TRUNC) }

// writeSyncedNew is writeSynced for a file that mustn't be there yet: one that is, is os.ErrExist,
// and left as it was.
func writeSyncedNew(path string, b []byte) error { return writeSyncedFlag(path, b, os.O_EXCL) }

func writeSyncedFlag(path string, b []byte, flag int) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|flag, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

// maxBadStates is how many damaged state files keepBadState keeps, so one that keeps going bad
// can't fill the disk.
const maxBadStates = 3

// writeBadState writes a kept copy; a test makes it fail.
var writeBadState = func(path string, b []byte) error { return writeSyncedNew(path, b) }

// keepBadState keeps b, the bytes of the state file at path that didn't parse, as
// <path>.bad-<time> beside it, and returns where (#1380). A start leaves state.json in place and
// saves over it later, so the copy is written from b, flushed, rather than the file renamed: on
// Windows another program holding state.json open would stop a rename, and the daemon with it. A
// copy with the same bytes as b is there already (a daemon that stopped before its first save) is
// the one returned. Each copy is a new file, never one written over, and the oldest beyond
// maxBadStates go. They hold what state.json held, message text included, so they are private as
// it is. The state is not loaded from them: what is in one stays for a person to read.
func keepBadState(path string, b []byte, now time.Time) (string, error) {
	dir, prefix := filepath.Dir(path), filepath.Base(path)+".bad-"
	// The copies there, oldest first by when each was written: a name freed by the limit can be
	// taken again by a copy made in the same instant, and a clock set back gives earlier names.
	type copyAt struct {
		name string
		at   time.Time
	}
	var have []copyAt
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if info, err := e.Info(); err == nil && e.Type().IsRegular() && strings.HasPrefix(e.Name(), prefix) {
				have = append(have, copyAt{e.Name(), info.ModTime()})
			}
		}
	}
	slices.SortStableFunc(have, func(a, b copyAt) int { return a.at.Compare(b.at) })
	var kept []string
	for _, c := range have {
		kept = append(kept, c.name)
	}
	for _, name := range kept {
		if have, err := os.ReadFile(filepath.Join(dir, name)); err == nil && bytes.Equal(have, b) {
			return filepath.Join(dir, name), nil
		}
	}
	stamp := prefix + now.UTC().Format("20060102T150405.000000000Z")
	var out string
	for i := 0; out == ""; i++ {
		p := filepath.Join(dir, stamp)
		if i > 0 {
			p += "-" + strconv.Itoa(i)
		}
		switch err := writeBadState(p, b); {
		case err == nil:
			out = p
		case !errors.Is(err, os.ErrExist) || i >= 100:
			return "", err
		}
	}
	for len(kept) >= maxBadStates {
		os.Remove(filepath.Join(dir, kept[0]))
		kept = kept[1:]
	}
	return out, nil
}
