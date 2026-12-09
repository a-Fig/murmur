package join

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/clones"
	"github.com/a-Fig/murmur/internal/proc"
)

// rejoin is what a join writes, in its order: the consent, then the clone's file.
func rejoin(t *testing.T, dir string, c clones.Clone) {
	t.Helper()
	if _, err := (Place{GitDir: c.GitDir}).RecordConsent(); err != nil {
		t.Error(err)
	}
	if err := clones.Add(dir, c); err != nil {
		t.Error(err)
	}
}

// onReadDir runs f in place of each listing, with its number from 1. The first is the one that
// picks the files to delete.
func onReadDir(t *testing.T, f func(n int, dir string) ([]os.DirEntry, error)) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	readDir = func(dir string) ([]os.DirEntry, error) { return f(int(n.Add(1)), dir) }
	t.Cleanup(func() { readDir = os.ReadDir })
	return &n
}

// A clone that joined again stays though its file can't be read: the uninstall knows its git
// directory, and looks for its consent there.
func TestUninstallKeepsAJoinedCloneItCannotRead(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "clones")
	e := recorded(t, dir, "e")
	rejoin(t, dir, e)
	shareIn(t, dir)
	write(t, filepath.Join(dir, e.ID()+".json"), "{")
	if r, err := removeRecord(dir, map[string]clones.Clone{e.ID(): e}); err != nil || r.kept != 1 {
		t.Errorf("%+v, %v; want 1 kept", r, err)
	}
	wantIn(t, dir, append([]string{e.ID() + ".json"}, sharedNames...)...)
}

// Two uninstalls. The second lists the folder, with the clone's file in it. The first deletes that
// file as the clone joins again. The second goes on until it is about to look for the clone's
// consent, or to delete the file. The first then puts the file back and ends, and the second must
// not delete it.
func TestUninstallKeepsACloneAnotherUninstallPutsBack(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "clones")
	e := recorded(t, dir, "e")
	shareIn(t, dir)
	done := map[string]clones.Clone{e.ID(): e}
	deleted, goOn, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var paused atomic.Bool // the first is between deleting the file and looking again
	letFirstEnd := func() {
		if paused.CompareAndSwap(true, false) {
			close(goOn)
			<-ended
		}
	}
	var first recordRemoval
	var firstErr error
	onReadDir(t, func(n int, dir string) ([]os.DirEntry, error) {
		entries, err := os.ReadDir(dir)
		if n == 1 {
			go func() {
				defer close(ended)
				first, firstErr = removeRecord(dir, done)
			}()
			select {
			case <-deleted:
			case <-ended:
				t.Error("the first uninstall didn't delete the clone's file")
			}
		}
		return entries, err
	})
	statFile = func(path string) (os.FileInfo, error) {
		letFirstEnd()
		return os.Stat(path)
	}
	t.Cleanup(func() { statFile = os.Stat })
	var once sync.Once
	onRemove(t, e.ID()+".json", func(path string) error {
		isFirst := false
		once.Do(func() { isFirst = true })
		if !isFirst {
			letFirstEnd()
			return os.Remove(path)
		}
		rejoin(t, dir, e)
		err := os.Remove(path)
		paused.Store(true)
		close(deleted)
		<-goOn
		return err
	})
	r, err := removeRecord(dir, done)
	select {
	case <-ended:
	default:
		t.Fatal("the first uninstall is still paused")
	}
	if firstErr != nil || first.kept != 1 {
		t.Errorf("the first: %+v, %v; want 1 kept", first, firstErr)
	}
	if err != nil || r.kept != 1 {
		t.Errorf("the second: %+v, %v; want 1 kept", r, err)
	}
	wantIn(t, dir, append([]string{e.ID() + ".json"}, sharedNames...)...)
}

// A consent that can't be looked for isn't one that isn't there: the clone's file and what the
// clones share stay, and the uninstall says why.
func TestUninstallKeepsACloneWhoseConsentItCannotLookFor(t *testing.T) {
	broken := errors.New("broken disk")
	for _, c := range []struct {
		name    string
		fails   int // which look for the consent
		addFail bool
	}{
		{"before the deletion", 1, false},
		{"after it", 2, false},
		{"after it, and can't be put back", 2, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "clones")
			e := recorded(t, dir, "e")
			shareIn(t, dir)
			looks, deletes := 0, 0
			statFile = func(path string) (os.FileInfo, error) {
				if want := (Place{GitDir: e.GitDir}).consentPath(); path != want {
					t.Errorf("looked at %s, want %s", path, want)
				}
				if looks++; looks == c.fails {
					return nil, &fs.PathError{Op: "stat", Path: path, Err: broken}
				}
				return os.Stat(path)
			}
			t.Cleanup(func() { statFile = os.Stat })
			onRemove(t, e.ID()+".json", func(path string) error {
				deletes++
				err := os.Remove(path)
				if err == nil && c.addFail {
					err = os.Mkdir(path, 0o700) // which no file can be renamed over
				}
				return err
			})
			r, err := removeRecord(dir, map[string]clones.Clone{e.ID(): e})
			if err == nil || !strings.Contains(err.Error(), "may have joined again") || !strings.Contains(err.Error(), "broken disk") ||
				strings.Contains(err.Error(), "couldn't be put back") != c.addFail {
				t.Errorf("%+v, %v; want that the clone may have joined again", r, err)
			}
			if looks != c.fails || deletes != c.fails-1 || r.gone || len(r.removed) != 0 {
				t.Errorf("%d looks, %d deletions, %+v; want %d, %d, and nothing else removed", looks, deletes, r, c.fails, c.fails-1)
			}
			wantIn(t, dir, append([]string{e.ID() + ".json"}, sharedNames...)...)
		})
	}
}

// What the uninstall says to do when a clone couldn't be put back: another uninstall wouldn't find
// it, so not that another retries.
func TestUninstallSaysToLeaveACloneItCannotPutBack(t *testing.T) {
	sb, dir := uninstallSandbox(t)
	e := recorded(t, dir, "e")
	shareIn(t, dir)
	onRemove(t, e.ID()+".json", func(path string) error {
		rejoin(t, dir, e)
		if err := os.Remove(path); err != nil {
			return err
		}
		return os.Mkdir(path, 0o700) // which no file can be renamed over
	})
	r, err := Uninstall(context.Background(), sb.Env, false)
	if err == nil || strings.Contains(err.Error(), "Running it again retries") || !strings.Contains(err.Error(), "see above for what to do") {
		t.Errorf("the error: %v", err)
	}
	if s := r.String(); !strings.Contains(s, "couldn't be put back") || !strings.Contains(s, "Run `mur join --leave` in that clone before running uninstall again") {
		t.Errorf("the report doesn't say what to do:\n%s", s)
	}
	wantIn(t, dir, sharedNames...)
}

// A clone that joins as the uninstall first looks can make the folder between its two looks, which
// is neither gone nor a link. The uninstall starts again, a few times.
func TestUninstallStartsAgainWhenAJoinMakesTheFolder(t *testing.T) {
	t.Run("once", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "clones")
		var f clones.Clone
		onReadDir(t, func(n int, dir string) ([]os.DirEntry, error) {
			entries, err := os.ReadDir(dir)
			if n == 1 {
				f = recorded(t, dir, "f")
				shareIn(t, dir)
			}
			return entries, err
		})
		if r, err := removeRecord(dir, nil); err != nil || r.kept != 1 || r.link || r.gone {
			t.Errorf("%+v, %v; want 1 kept", r, err)
		}
		wantIn(t, dir, append([]string{f.ID() + ".json"}, sharedNames...)...)
	})
	t.Run("each time", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "clones")
		e := recorded(t, dir, "e")
		shareIn(t, dir)
		n := onReadDir(t, func(n int, dir string) ([]os.DirEntry, error) {
			if n > 20 {
				return nil, errors.New("listed more than 20 times")
			}
			return nil, &fs.PathError{Op: "open", Path: dir, Err: fs.ErrNotExist}
		})
		r, err := removeRecord(dir, map[string]clones.Clone{e.ID(): e})
		if !errors.Is(err, fs.ErrNotExist) || r.link || r.gone || n.Load() != 5 {
			t.Errorf("%+v, %v, after %d listings; want the listing's error after 5", r, err, n.Load())
		}
		wantIn(t, dir, append([]string{e.ID() + ".json"}, sharedNames...)...)
	})
}

// The last two listings. Another uninstall can take the folder away before either, and then it is
// gone, which is no error. Any other failure is one, and so is a link whose folder went.
func TestUninstallLastListing(t *testing.T) {
	broken := errors.New("broken listing")
	const last = 6 // after the first listing and two for each of the two counts
	for _, c := range []struct {
		name string
		at   int
		link bool
		do   func(t *testing.T, dir, real string) error // the listing's error, or nil to list
		want func(r recordRemoval, err error) bool
	}{
		{"the folder goes before the first", last, false, takeAway, isGone},
		{"the folder goes before the second", last + 1, false, takeAway, isGone},
		{"the first fails", last, false, func(*testing.T, string, string) error { return broken },
			func(r recordRemoval, err error) bool { return !r.gone && errors.Is(err, broken) }},
		{"the second fails", last + 1, false, func(*testing.T, string, string) error { return broken },
			func(r recordRemoval, err error) bool { return !r.gone && errors.Is(err, broken) }},
		{"a link's folder goes", last, true, func(t *testing.T, _, real string) error {
			if err := os.Rename(real, real+"-away"); err != nil {
				t.Error(err)
			}
			return nil
		}, func(r recordRemoval, err error) bool { return !r.gone && r.link && errors.Is(err, errNoTarget) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			setSharedWait(t, 20*time.Millisecond)
			root := t.TempDir()
			dir := filepath.Join(root, "clones")
			real := dir
			if c.link {
				real = filepath.Join(root, "elsewhere")
				mustMakeDir(t, real)
				linkOrSkip(t, real, dir)
			}
			write(t, filepath.Join(real, "releases.lock"), "")
			// Another uninstall has the lock, so this one leaves its file and gets to the last listings.
			takeLock = func(string) (*proc.Held, error) { return nil, proc.ErrLocked }
			t.Cleanup(func() { takeLock = proc.Lock })
			n := onReadDir(t, func(n int, dir string) ([]os.DirEntry, error) {
				if n == c.at {
					if err := c.do(t, dir, real); err != nil {
						return nil, err
					}
				}
				return os.ReadDir(dir)
			})
			r, err := removeRecord(dir, nil)
			if int(n.Load()) != c.at || !c.want(r, err) {
				t.Errorf("%+v, %v, after %d listings", r, err, n.Load())
			}
		})
	}
}

// takeAway removes the record's folder, as another uninstall that finishes does.
func takeAway(t *testing.T, dir, _ string) error {
	if err := os.RemoveAll(dir); err != nil {
		t.Error(err)
	}
	return nil
}

func isGone(r recordRemoval, err error) bool {
	return err == nil && r.gone && !r.link && len(r.held) == 0
}

// A clone that joins can make the folder between a last listing that doesn't find it and the look
// that tells whether it is gone. Then it is listed again, and the clone is found. If each listing
// doesn't find a folder that is there, that is an error, and never a record that has gone.
func TestUninstallListsAgainWhenAJoinMakesTheFolderLast(t *testing.T) {
	const last = 6 // as in TestUninstallLastListing
	start := func(t *testing.T) string {
		setSharedWait(t, 20*time.Millisecond)
		dir := filepath.Join(t.TempDir(), "clones")
		mustMakeDir(t, dir)
		write(t, filepath.Join(dir, "releases.lock"), "")
		takeLock = func(string) (*proc.Held, error) { return nil, proc.ErrLocked }
		t.Cleanup(func() { takeLock = proc.Lock })
		return dir
	}
	for name, at := range map[string]int{"before the first": last, "before the second": last + 1} {
		t.Run(name, func(t *testing.T) {
			dir := start(t)
			var f clones.Clone
			n := onReadDir(t, func(n int, dir string) ([]os.DirEntry, error) {
				if n != at {
					return os.ReadDir(dir)
				}
				takeAway(t, dir, "")
				entries, err := os.ReadDir(dir)
				f = recorded(t, dir, "f")
				return entries, err
			})
			r, err := removeRecord(dir, nil)
			if err != nil || r.kept != 1 || r.gone || r.link || len(r.held) != 0 || int(n.Load()) != at+2 {
				t.Errorf("%+v, %v, after %d listings; want 1 kept after %d", r, err, n.Load(), at+2)
			}
			wantIn(t, dir, f.ID()+".json")
		})
	}
	t.Run("each time", func(t *testing.T) {
		dir := start(t)
		n := onReadDir(t, func(n int, dir string) ([]os.DirEntry, error) {
			switch {
			case n < last:
				return os.ReadDir(dir)
			case n > last+20:
				return nil, errors.New("listed more than 20 times")
			}
			return nil, &fs.PathError{Op: "open", Path: dir, Err: fs.ErrNotExist}
		})
		r, err := removeRecord(dir, nil)
		if !errors.Is(err, fs.ErrNotExist) || r.gone || r.link || r.first || int(n.Load()) != last+4 {
			t.Errorf("%+v, %v, after %d listings; want the listing's error after %d", r, err, n.Load(), last+4)
		}
		wantIn(t, dir, "releases.lock")
	})
}

// A clone whose leave didn't finish isn't done, in either of Uninstall's loops: it stays on the
// record, and so does what the clones share. The second loop doesn't leave again one that the first
// did.
func TestUninstallKeepsACloneWhoseLeaveDidNotFinish(t *testing.T) {
	for _, joined := range []bool{true, false} {
		name := "the second loop, of clones that left before"
		if joined {
			name = "the first loop, of joined clones"
		}
		t.Run(name, func(t *testing.T) {
			sb, record := uninstallSandbox(t)
			p, _ := clone(t)
			if joined {
				if _, err := p.RecordConsent(); err != nil {
					t.Fatal(err)
				}
			}
			c := clones.Clone{GitDir: p.GitDir}
			if err := clones.Add(record, c); err != nil {
				t.Fatal(err)
			}
			shareIn(t, record)
			hook := filepath.Join(p.Top, filepath.FromSlash(hookFile))
			write(t, hook, "{") // which a leave can't read, so can't finish
			r, err := Uninstall(context.Background(), sb.Env, joined)
			s := r.String()
			if err == nil || Joined(p.GitDir) || !strings.Contains(s, "Kept 1 clone on") {
				t.Errorf("%v, joined %v; want the clone left, and kept on the record:\n%s", err, Joined(p.GitDir), s)
			}
			if n := strings.Count(s, ": hook: "); n != 1 {
				t.Errorf("the clone was left %d times, want 1:\n%s", n, s)
			}
			wantIn(t, record, append([]string{c.ID() + ".json"}, sharedNames...)...)
		})
	}
}

// With a clone kept on a record whose folder is a link, the report doesn't say another uninstall
// would remove Murmur's folder, which holds the link.
func TestUninstallOfALinkedRecordWithACloneKept(t *testing.T) {
	for kind, link := range linkKinds {
		t.Run(kind, func(t *testing.T) {
			sb, _ := uninstallSandbox(t)
			dir := defaultRecord(t, sb)
			real := filepath.Join(sb.root, "elsewhere")
			if err := clones.Add(real, clones.Clone{GitDir: filepath.Join(sb.root, "unmounted", ".git")}); err != nil {
				t.Fatal(err)
			}
			mustMakeDir(t, filepath.Dir(dir))
			link(t, real, dir)
			r, err := Uninstall(context.Background(), sb.Env, false)
			if err != nil {
				t.Fatalf("%v\n%s", err, r)
			}
			s := r.String()
			if !strings.Contains(s, "Kept 1 clone on") || !strings.Contains(s, "the record of the clones kept above") || !strings.Contains(s, "which is a link") {
				t.Errorf("the report doesn't say what stays:\n%s", s)
			}
			if strings.Contains(s, "or run uninstall again") {
				t.Errorf("the report says another uninstall would remove Murmur's folder:\n%s", s)
			}
			if strings.Contains(s, "in use, delete the folder") || !strings.Contains(s, mayHoldClones+"Not done above") {
				t.Errorf("the report says to delete Murmur's folder, with a clone kept:\n%s", s)
			}
		})
	}
}

// mayHoldClones is the report's line in place of one to delete what may hold the record of a clone.
const mayHoldClones = "Clones may still be recorded there: see "

// While clones may still be on the record, the report doesn't say to delete Murmur's folder, or what
// it or its sessions link to: that would hide those that are joined from every later uninstall. With
// only harmless files left, it does.
func TestUninstallDoesNotSayToDeleteWhatMayRecordAClone(t *testing.T) {
	broken := errors.New("broken disk")
	for _, c := range []struct {
		name string
		do   func(t *testing.T, dir string, e clones.Clone)
		see  string // where the report says more, or "" if it can say to delete the folder
	}{
		{"a file it doesn't know", func(t *testing.T, dir string, _ clones.Clone) {
			write(t, filepath.Join(dir, "notes.txt"), "mine")
		}, ""},
		{"a lock in use", func(t *testing.T, _ string, _ clones.Clone) {
			takeLock = func(string) (*proc.Held, error) { return nil, proc.ErrLocked }
			t.Cleanup(func() { takeLock = proc.Lock })
		}, ""},
		{"a clone whose folder isn't there", func(t *testing.T, dir string, e clones.Clone) {
			if err := os.RemoveAll(e.GitDir); err != nil {
				t.Fatal(err)
			}
		}, "Not done above"},
		{"a clone that can't be put back", func(t *testing.T, dir string, e clones.Clone) {
			onRemove(t, e.ID()+".json", func(path string) error {
				rejoin(t, dir, e)
				if err := os.Remove(path); err != nil {
					return err
				}
				return os.Mkdir(path, 0o700) // which no file can be renamed over
			})
		}, "Problems above"},
		{"a consent it can't look for", func(t *testing.T, _ string, _ clones.Clone) {
			statFile = func(path string) (os.FileInfo, error) {
				return nil, &fs.PathError{Op: "stat", Path: path, Err: broken}
			}
			t.Cleanup(func() { statFile = os.Stat })
		}, "Problems above"},
		{"the first listing fails", func(t *testing.T, _ string, _ clones.Clone) {
			onReadDir(t, func(int, string) ([]os.DirEntry, error) { return nil, broken })
		}, "Problems above"},
		{"the last listing fails", func(t *testing.T, dir string, _ clones.Clone) {
			write(t, filepath.Join(dir, "notes.txt"), "mine") // so the folder stays
			onReadDir(t, func(_ int, dir string) ([]os.DirEntry, error) {
				if !exists(filepath.Join(dir, "releases.lock")) { // the last of the shared files to go
					return nil, broken
				}
				return os.ReadDir(dir)
			})
		}, "Problems above"},
		{"a link to a folder that isn't there", func(t *testing.T, dir string, _ clones.Clone) {
			real := filepath.Join(t.TempDir(), "real")
			if err := os.Rename(dir, real); err != nil {
				t.Fatal(err)
			}
			linkOrSkip(t, real, dir)
			if err := os.Rename(real, real+"-away"); err != nil {
				t.Fatal(err)
			}
		}, "Problems above"},
		// Kept as a clone since #1356, its target away or not.
		{"a clone's file that is a link", func(t *testing.T, dir string, _ clones.Clone) {
			linkOrSkip(t, filepath.Join(filepath.Dir(dir), "away.json"), filepath.Join(dir, "0123456789abcdef.json"))
		}, "Not done above"},
	} {
		for _, at := range []string{"a folder", "a link", "a folder whose sessions are a link"} {
			t.Run(c.name+", in "+at, func(t *testing.T) {
				setSharedWait(t, 20*time.Millisecond)
				sb, _ := uninstallSandbox(t)
				dir := defaultRecord(t, sb)
				murmur := filepath.Dir(dir)
				elsewhere := filepath.Join(sb.root, "elsewhere")
				mustMakeDir(t, elsewhere)
				del := "Once nothing in it is in use, delete the folder"
				switch at {
				case "a link":
					mustMakeDir(t, filepath.Dir(murmur))
					linkOrSkip(t, elsewhere, murmur)
					del = "Delete what it points to once"
				case "a folder whose sessions are a link":
					mustMakeDir(t, murmur)
					linkOrSkip(t, elsewhere, filepath.Join(murmur, "sessions"))
					del = "Delete them, and what they point to, once"
				}
				e := clones.Clone{GitDir: filepath.Join(sb.root, "e", ".git")}
				mustMakeDir(t, e.GitDir)
				if err := clones.Add(dir, e); err != nil {
					t.Fatal(err)
				}
				shareIn(t, dir)
				c.do(t, dir, e)
				r, _ := Uninstall(context.Background(), sb.Env, false)
				s := r.String()
				if says := strings.Contains(s, del); says != (c.see == "") {
					t.Errorf("says %q: %v, want %v:\n%s", del, says, c.see == "", s)
				}
				if says := strings.Contains(s, mayHoldClones+c.see); c.see != "" && !says || c.see == "" && strings.Contains(s, mayHoldClones) {
					t.Errorf("want it to say where to look: %q:\n%s", c.see, s)
				}
				if kept := strings.Contains(s, "Kept 1 clone on"); kept && !strings.Contains(s, "only if every one of them is gone for good") {
					t.Errorf("the note on the clone kept:\n%s", s)
				}
			})
		}
	}
}
