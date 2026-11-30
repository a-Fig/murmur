package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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

// syncFile flushes f to the disk; a test makes it fail.
var syncFile = func(f *os.File) error { return f.Sync() }

func writeSyncedFlag(path string, b []byte, flag int) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|flag, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = syncFile(f)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

// stateDecodeError is why b, a state file's contents, isn't one loadState can read: nil for one
// that is, or that is empty, which is a state file with nothing in it yet.
func stateDecodeError(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	var st state
	return json.Unmarshal(b, &st)
}

// badStateError is a start, of the daemon or of `mur init`'s team record, stopping because the
// state file at path doesn't decode (why) and a copy of it couldn't be kept (err).
func badStateError(path string, why, err error) error {
	return fmt.Errorf("%s can't be read (%v), and a copy of it couldn't be kept (%w), so this stopped before anything was written, which leaves the file as it is",
		filepath.Base(path), why, err)
}

// stateReadError is a state file that is there and couldn't be read at all, by keepDamagedState.
type stateReadError struct{ err error }

func (e stateReadError) Error() string {
	return fmt.Sprintf("state.json can't be read (%v), so the daemon didn't start, which leaves the file as it is", e.err)
}

func (e stateReadError) Unwrap() error { return e.err }

// readStateFile reads the state file for keepDamagedState; a test makes it fail.
var readStateFile = os.ReadFile

// keepDamagedState keeps a copy of the state file at path if it is there and doesn't decode
// (keepBadState), and says where, and why it doesn't: "" where it is missing, empty or decodes. A
// start calls it before anything can write the file or the device ID, since loadIdentity, giving a
// device whose keys are gone a new ID, rewrites the file through dropOldNames, which reads it as
// any JSON object: one field of the wrong type doesn't stop it. A copy that can't be kept is an
// error, and the start stops before either is written: the new ID beside the old names is what
// #617 was. So is a file that is there and can't be read (stateReadError), which a daemon's start
// stops on too: unread here, it could be rewritten before it was copied. `mur init`'s team record
// goes on past one, as it did before.
func keepDamagedState(path string, now time.Time) (kept string, why, err error) {
	b, err := readStateFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, stateReadError{err}
	}
	if why = stateDecodeError(b); why == nil {
		return "", nil, nil
	}
	if kept, err = keepBadState(path, b, now); err != nil {
		return "", why, badStateError(path, why, err)
	}
	return kept, why, nil
}

// maxBadStates is how many damaged state files keepBadState keeps, so one that keeps going bad
// can't fill the disk.
const maxBadStates = 3

// writeBadState writes a kept copy; a test makes it fail.
var writeBadState = func(path string, b []byte) error { return writeSyncedNew(path, b) }

// badStateStamp is the time in a kept copy's name.
const badStateStamp = "20060102T150405.000000000Z"

// isBadStateName says name is one keepBadState gives a copy of the state file base: base, ".bad-",
// the time and an optional -N. Only those are counted, reused and deleted: a file of the person's
// own that merely starts the same is left alone.
func isBadStateName(base, name string) bool {
	return regexp.MustCompile(`^` + regexp.QuoteMeta(base) + `\.bad-\d{8}T\d{6}\.\d{9}Z(-\d+)?$`).MatchString(name)
}

// keepBadState keeps b, the bytes of the state file at path that didn't parse, as
// <path>.bad-<time> beside it, and returns where (#1380). A start leaves state.json in place and
// saves over it later, so the copy is written from b, flushed, rather than the file renamed: on
// Windows another program holding state.json open would stop a rename, and the daemon with it. A
// copy with the same bytes as b is there already (a daemon that stopped before its first save) is
// the one returned, and its time set to now, so that the newest copies are the ones last seen.
// Each copy is a new file, never one written over, and the oldest beyond maxBadStates go, never
// the one just kept. Oldest is by modification time, which comes from the same clock as the names:
// a clock set back can make a later copy look older, and it goes first. They hold what state.json
// held, message text included, so they are private as it is. The state is not loaded from them:
// what is in one stays for a person to read.
func keepBadState(path string, b []byte, now time.Time) (string, error) {
	dir, base := filepath.Dir(path), filepath.Base(path)
	type copyAt struct {
		name string
		at   time.Time
	}
	var have []copyAt
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if info, err := e.Info(); err == nil && e.Type().IsRegular() && isBadStateName(base, e.Name()) {
				have = append(have, copyAt{e.Name(), info.ModTime()})
			}
		}
	}
	// Oldest first; a name freed by the limit can be taken again by a copy made in the same
	// instant, so the names don't say which is older.
	slices.SortStableFunc(have, func(a, b copyAt) int { return a.at.Compare(b.at) })
	for _, c := range have {
		p := filepath.Join(dir, c.name)
		if got, err := os.ReadFile(p); err == nil && bytes.Equal(got, b) {
			os.Chtimes(p, now, now) // a start goes on if it can't
			return p, nil
		}
	}
	stamp := base + ".bad-" + now.UTC().Format(badStateStamp)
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
	for len(have) >= maxBadStates {
		os.Remove(filepath.Join(dir, have[0].name))
		have = have[1:]
	}
	return out, nil
}
