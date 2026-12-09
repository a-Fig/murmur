package join

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/clones"
	"github.com/a-Fig/murmur/internal/proc"
)

// onRemove runs f in place of the deletion of the file name, and leaves others to os.Remove.
func onRemove(t *testing.T, name string, f func(path string) error) {
	t.Helper()
	removeFile = func(path string) error {
		if filepath.Base(path) == name {
			return f(path)
		}
		return os.Remove(path)
	}
	t.Cleanup(func() { removeFile = os.Remove })
}

// Each lock is held, and its file is at its path, until the files it is the lock of are gone.
func TestUninstallDeletesALockLast(t *testing.T) {
	for _, s := range sharedByClones {
		t.Run(s.lock, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "clones")
			shareIn(t, dir)
			path := filepath.Join(dir, s.lock)
			var lock *proc.Held
			takeLock = func(path string) (*proc.Held, error) {
				var err error
				lock, err = proc.Lock(path)
				return lock, err
			}
			t.Cleanup(func() { takeLock = proc.Lock })
			files := 0
			kept, err := removeShared(dir, s, func(name string) error {
				if name != s.lock {
					files++
					if err := lock.StillAt(path); err != nil {
						t.Errorf("as %s is deleted, the lock isn't the one at its path: %v", name, err)
					}
					if other, err := proc.Lock(path); !errors.Is(err, proc.ErrLocked) {
						if other != nil {
							other.Close()
						}
						t.Errorf("as %s is deleted, the lock can be taken: %v", name, err)
					}
				}
				return os.Remove(filepath.Join(dir, name))
			})
			if kept != 0 || err != nil || files != 2 || exists(path) {
				t.Errorf("kept %d, %v, after %d files; the lock is still there: %v", kept, err, files, exists(path))
			}
		})
	}
}

// With a clone on the record, its daemon's locks are left alone, and no lock's file is made.
func TestUninstallTakesNoLockWithACloneLeft(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "clones")
	recorded(t, dir, "f")
	write(t, filepath.Join(dir, "releases.json"), "{}")
	write(t, filepath.Join(dir, "all-repos.json"), "{}")
	takeLock = func(path string) (*proc.Held, error) {
		t.Errorf("took %s with a clone on the record", filepath.Base(path))
		return proc.Lock(path)
	}
	t.Cleanup(func() { takeLock = proc.Lock })
	if r, err := removeRecord(dir, nil); err != nil || r.kept != 1 {
		t.Errorf("%+v, %v; want 1 kept", r, err)
	}
}

// A clone that joins once the locks are gone is counted, and the lock its daemon makes isn't one
// that couldn't be deleted.
func TestUninstallCountsACloneThatJoinsLast(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "clones")
	shareIn(t, dir)
	var f clones.Clone
	onRemove(t, "releases.lock", func(path string) error {
		err := os.Remove(path)
		if err == nil {
			f = recorded(t, dir, "f")
			write(t, path, "")
		}
		return err
	})
	if r, err := removeRecord(dir, nil); err != nil || r.kept != 1 || len(r.held)+len(r.others) != 0 {
		t.Errorf("%+v, %v; want 1 kept, and nothing said to be left", r, err)
	}
	wantIn(t, dir, f.ID()+".json", "releases.lock")
}

// Nor is a lock that a clone's daemon holds, when the clone is found only after the wait for it.
func TestUninstallDoesNotReportTheLockOfACloneThatJoins(t *testing.T) {
	setSharedWait(t, 50*time.Millisecond)
	dir := filepath.Join(t.TempDir(), "clones")
	shareIn(t, dir)
	joined := false
	takeLock = func(path string) (*proc.Held, error) {
		if !joined {
			joined = true
			recorded(t, dir, "f")
		}
		return nil, proc.ErrLocked
	}
	t.Cleanup(func() { takeLock = proc.Lock })
	if r, err := removeRecord(dir, nil); err != nil || r.kept != 1 || len(r.held) != 0 {
		t.Errorf("%+v, %v; want 1 kept, and nothing held", r, err)
	}
	wantIn(t, dir, sharedNames...)
}

// A clone found to have joined again keeps its file where it is, rather than losing it and having
// it put back, which a crash between the two would undo.
func TestUninstallDoesNotDeleteTheFileOfACloneThatJoinedAgain(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "clones")
	e := recorded(t, dir, "e")
	if _, err := (Place{GitDir: e.GitDir}).RecordConsent(); err != nil {
		t.Fatal(err)
	}
	onRemove(t, e.ID()+".json", func(path string) error {
		t.Error("deleted the file of a clone that had joined again")
		return os.Remove(path)
	})
	if r, err := removeRecord(dir, map[string]clones.Clone{e.ID(): e}); err != nil || r.kept != 1 {
		t.Errorf("%+v, %v; want 1 kept", r, err)
	}
}

// One that joins again after that look, and whose new file is deleted, gets it back.
func TestUninstallPutsBackACloneThatJoinsAsItIsDeleted(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "clones")
	e := recorded(t, dir, "e")
	shareIn(t, dir)
	onRemove(t, e.ID()+".json", func(path string) error {
		if _, err := (Place{GitDir: e.GitDir}).RecordConsent(); err != nil {
			t.Error(err)
		}
		if err := clones.Add(dir, e); err != nil {
			t.Error(err)
		}
		return os.Remove(path)
	})
	if r, err := removeRecord(dir, map[string]clones.Clone{e.ID(): e}); err != nil || r.kept != 1 {
		t.Errorf("%+v, %v; want 1 kept", r, err)
	}
	wantIn(t, dir, append([]string{e.ID() + ".json"}, sharedNames...)...)
}

// If it can't be put back, the uninstall says so, and keeps what the clones share though no
// clone's file is there.
func TestUninstallSaysWhenACloneCannotBePutBack(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "clones")
	e := recorded(t, dir, "e")
	shareIn(t, dir)
	onRemove(t, e.ID()+".json", func(path string) error {
		if _, err := (Place{GitDir: e.GitDir}).RecordConsent(); err != nil {
			t.Error(err)
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		return os.Mkdir(path, 0o700) // which no file can be renamed over
	})
	r, err := removeRecord(dir, map[string]clones.Clone{e.ID(): e})
	if err == nil || !strings.Contains(err.Error(), filepath.Dir(e.GitDir)+" joined again while this ran, and couldn't be put back") {
		t.Errorf("%+v, %v; want that the clone couldn't be put back", r, err)
	}
	if r.gone || len(r.removed) != 0 {
		t.Errorf("%+v; want nothing removed", r)
	}
	wantIn(t, dir, sharedNames...)
}

// One listing can miss a clone's file. One that either of the two has counts, and a listing that
// fails doesn't count as one with no clones.
func TestUninstallListsTheRecordTwice(t *testing.T) {
	broken := errors.New("broken listing")
	for _, c := range []struct {
		name        string
		first, next string // what each of a pair of listings does
	}{
		{"the first misses it", "misses", "lists"},
		{"the second misses it", "lists", "misses"},
		{"the first fails", "fails", "misses"},
		{"the second fails", "misses", "fails"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "clones")
			f := recorded(t, dir, "f")
			shareIn(t, dir)
			calls := 0
			list := func(how string) ([]os.DirEntry, error) {
				if how == "fails" {
					return nil, broken
				}
				all, err := os.ReadDir(dir)
				var out []os.DirEntry
				for _, en := range all {
					if how == "lists" || en.Name() != f.ID()+".json" {
						out = append(out, en)
					}
				}
				return out, err
			}
			readDir = func(string) ([]os.DirEntry, error) {
				calls++
				if calls == 0 {
					return os.ReadDir(dir) // the one that picks the files to delete
				}
				if calls%2 == 1 {
					if c.first == "fails" {
						calls = 0 // the next call starts a pair
					}
					return list(c.first)
				}
				return list(c.next)
			}
			t.Cleanup(func() { readDir = os.ReadDir })
			// One count on its own: in an uninstall, another could find a clone that this one missed.
			fails := c.first == "fails" || c.next == "fails"
			if n, err := countClones(dir); fails && !errors.Is(err, broken) || !fails && (n != 1 || err != nil) {
				t.Errorf("one count: %d, %v; want 1, or the listing's error if one fails", n, err)
			}
			calls = -1
			r, err := removeRecord(dir, nil)
			if fails {
				if !errors.Is(err, broken) || r.kept != 0 {
					t.Errorf("%+v, %v; want the listing's error", r, err)
				}
			} else if err != nil || r.kept != 1 {
				t.Errorf("%+v, %v; want 1 kept", r, err)
			}
			wantIn(t, dir, append([]string{f.ID() + ".json"}, sharedNames...)...)
		})
	}
}

// A clone's file being written counts if it is dated within a minute of now, either way.
func TestOnRecordByDate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".clone-123")
	write(t, path, "{")
	for _, c := range []struct {
		from time.Duration // now
		want bool
	}{
		{-90 * time.Second, false}, {-30 * time.Second, true}, {0, true}, {30 * time.Second, true}, {90 * time.Second, false},
	} {
		at := time.Now().Add(c.from)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 {
			t.Fatal(entries, err)
		}
		if got := onRecord(entries[0]); got != c.want {
			t.Errorf("dated %v from now: %v, want %v", c.from, got, c.want)
		}
	}
}

// linkKinds are the ways a folder can be a link, each made by its function.
var linkKinds = map[string]func(t *testing.T, target, link string){
	"symlink": func(t *testing.T, target, link string) { linkOrSkip(t, target, link) },
	"junction": func(t *testing.T, target, link string) {
		if runtime.GOOS != "windows" {
			t.Skip("junctions are Windows'")
		}
		// cmd splits an argument at a comma, and Go quotes only those with spaces: a test whose name
		// has a comma, kept in t.TempDir's path, gets "The syntax of the command is incorrect".
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J: %v\n%s", err, out)
		}
	},
}

// A record's folder that is a link stays, as does what it points to, so another uninstall finds
// what this one left there. The report doesn't say the record is gone, or that another would
// remove the link.
func TestUninstallLeavesALinkedRecord(t *testing.T) {
	for kind, link := range linkKinds {
		t.Run(kind, func(t *testing.T) {
			setSharedWait(t, 50*time.Millisecond)
			sb, _ := uninstallSandbox(t)
			dir := defaultRecord(t, sb)
			real := filepath.Join(sb.root, "elsewhere")
			p, _ := clone(t)
			if err := clones.Add(real, clones.Clone{GitDir: p.GitDir}); err != nil {
				t.Fatal(err)
			}
			shareIn(t, real)
			if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
				t.Fatal(err)
			}
			link(t, real, dir)
			held, err := proc.Lock(filepath.Join(real, "releases.lock"))
			if err != nil {
				t.Fatal(err)
			}
			defer held.Close()
			run := func() string {
				t.Helper()
				r, err := Uninstall(context.Background(), sb.Env, true)
				if err != nil {
					t.Fatalf("%v\n%s", err, r)
				}
				if fi, err := os.Lstat(dir); err != nil || fi.IsDir() || !exists(real) {
					t.Fatalf("the link or its folder is gone or changed: %v, %v", fi, err)
				}
				s := r.String()
				if !strings.Contains(s, "("+dir+"), which is a link") {
					t.Errorf("the report doesn't name the link:\n%s", s)
				}
				if !strings.Contains(s, "which still holds clones. Once nothing in it is in use, delete the folder.") {
					t.Errorf("with no clone left, the report doesn't say that Murmur's folder can go:\n%s", s)
				}
				if strings.Contains(s, "Removed the record of") || strings.Contains(s, "or run uninstall again") {
					t.Errorf("the report says the record is gone, or that another uninstall would remove the link:\n%s", s)
				}
				return s
			}
			if s := run(); !strings.Contains(s, "another process is using releases.lock") {
				t.Errorf("report:\n%s", s)
			}
			wantIn(t, real, releaseNames...)
			held.Close()
			run()
			if entries, err := os.ReadDir(real); err != nil || len(entries) != 0 {
				t.Errorf("after another, the folder holds %v, %v; want nothing", entries, err)
			}

			// The folder it points to isn't there, as on a drive that isn't mounted.
			if err := os.Rename(real, real+"-away"); err != nil {
				t.Fatal(err)
			}
			r, err := removeRecord(dir, nil)
			if err == nil || r.gone || !r.link || !strings.Contains(err.Error(), "a link to a folder that isn't there now") {
				t.Errorf("with its folder away: %+v, %v; want that it isn't there", r, err)
			}
			// Uninstall refuses before it changes anything (#1352), and says what to do.
			rep, err := Uninstall(context.Background(), sb.Env, false)
			if err == nil || !strings.Contains(err.Error(), "nothing was removed") ||
				!strings.Contains(err.Error(), "Bring that folder back and run uninstall again, or delete the link if the folder is gone for good") {
				t.Errorf("with its folder away, the error: %v", err)
			}
			if len(rep.Did) != 0 {
				t.Errorf("with its folder away, it changed things:\n%s", rep)
			}
			if _, err := os.Lstat(dir); err != nil {
				t.Errorf("with its folder away, the link went: %v", err)
			}
		})
	}
}

// A folder in a lock's place stays, with the files it is the lock of, and the report doesn't say
// another uninstall would remove them.
func TestUninstallLeavesAFolderInALocksPlace(t *testing.T) {
	sb, _ := uninstallSandbox(t)
	dir := defaultRecord(t, sb)
	write(t, filepath.Join(dir, "releases.json"), "{}")
	if err := os.Mkdir(filepath.Join(dir, "releases.lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	r, err := Uninstall(context.Background(), sb.Env, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	wantIn(t, dir, "releases.json", "releases.lock")
	s := r.String()
	if !strings.Contains(s, "releases.lock isn't an ordinary file") || !strings.Contains(s, "still holds releases.lock, which uninstall doesn't remove") ||
		strings.Contains(s, "Running uninstall again removes") || strings.Contains(s, "or run uninstall again") {
		t.Errorf("report:\n%s", s)
	}
}

// Nothing is said to be left once the folder is gone, such as a file another uninstall deleted
// while this one couldn't.
func TestUninstallSaysNothingIsLeftOnceTheRecordIsGone(t *testing.T) {
	setSharedWait(t, 50*time.Millisecond)
	dir := filepath.Join(t.TempDir(), "clones")
	shareIn(t, dir)
	onRemove(t, "releases.lock", func(path string) error {
		os.Remove(path)
		return errors.New("in use")
	})
	if r, err := removeRecord(dir, nil); err != nil || !r.gone || len(r.held) != 0 || exists(dir) {
		t.Errorf("%+v, %v; want the folder gone and nothing held", r, err)
	}
}

// A record that may be on a drive that isn't mounted, because the record's folder or Murmur's
// folder it is in is a link to a folder that isn't there, is refused before anything is changed:
// read through, it would look like no record, and uninstall would clear every agent's setup while
// clones are joined (#1352). Once the folder is back, uninstall runs.
func TestUninstallRefusesARecordAway(t *testing.T) {
	for kind, link := range linkKinds {
		for _, which := range []string{"Murmur's folder", "the record's folder"} {
			t.Run(which+" as a "+kind, func(t *testing.T) {
				sb, _ := uninstallSandbox(t)
				dir := defaultRecord(t, sb)
				linked := dir
				if which == "Murmur's folder" {
					linked = filepath.Dir(dir)
				}
				real := filepath.Join(sb.root, "elsewhere")
				if err := os.MkdirAll(real, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(linked), 0o700); err != nil {
					t.Fatal(err)
				}
				link(t, real, linked)
				if err := os.Rename(real, real+"-away"); err != nil {
					t.Fatal(err)
				}
				r, err := Uninstall(context.Background(), sb.Env, false)
				if err == nil || !strings.Contains(err.Error(), "nothing was removed") || !strings.Contains(err.Error(), "Bring that folder back") {
					t.Errorf("error %v", err)
				}
				if len(r.Did)+len(r.Notes)+len(r.Problems) != 0 {
					t.Errorf("it went on:\n%s", r)
				}
				if err := os.Rename(real+"-away", real); err != nil {
					t.Fatal(err)
				}
				if r, err := Uninstall(context.Background(), sb.Env, false); err != nil {
					t.Errorf("with the folder back: %v\n%s", err, r)
				}
			})
		}
	}
}
