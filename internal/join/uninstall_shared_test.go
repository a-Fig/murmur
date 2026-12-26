package join

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/clones"
	"github.com/a-Fig/murmur/internal/proc"
	"github.com/a-Fig/murmur/internal/web"
)

var (
	releaseNames  = []string{"releases.json", "releases.json.tmp", "releases.lock"}
	settingsNames = []string{".all-repos-123", "all-repos.json", "all-repos.json.lock"}
	sharedNames   = slices.Concat(releaseNames, settingsNames)
)

// shareIn writes every file clones share into dir.
func shareIn(t *testing.T, dir string) {
	t.Helper()
	for _, name := range sharedNames {
		write(t, filepath.Join(dir, name), "{}")
	}
}

func wantIn(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		if !exists(filepath.Join(dir, name)) {
			t.Errorf("%s is gone", name)
		}
	}
}

// recorded is a clone with a git directory, on the record in dir.
func recorded(t *testing.T, dir, name string) clones.Clone {
	t.Helper()
	c := clones.Clone{GitDir: filepath.Join(filepath.Dir(dir), name, ".git")}
	if err := os.MkdirAll(c.GitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := clones.Add(dir, c); err != nil {
		t.Fatal(err)
	}
	return c
}

func setSharedWait(t *testing.T, d time.Duration) {
	was := sharedWait
	sharedWait = d
	t.Cleanup(func() { sharedWait = was })
}

// defaultRecord puts the record in its default place, in the sandbox's home.
func defaultRecord(t *testing.T, sb *sandbox) string {
	t.Helper()
	t.Setenv(clones.DirEnv, "")
	t.Setenv(brand.SessionsDirEnv, "")
	dir, err := clones.DefaultDir()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(dir, sb.root) {
		t.Fatalf("the record %s isn't in the sandbox", dir)
	}
	return dir
}

// The last clone takes what the clones shared with it, and the report says so and speaks of no
// clones kept (#1347).
func TestUninstallRemovesWhatTheClonesShared(t *testing.T) {
	sb, _ := uninstallSandbox(t)
	dir := defaultRecord(t, sb)
	p, _ := clone(t)
	if err := clones.Add(dir, clones.Clone{GitDir: p.GitDir}); err != nil {
		t.Fatal(err)
	}
	shareIn(t, dir)
	r, err := Uninstall(context.Background(), sb.Env, true)
	if err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if exists(filepath.Dir(dir)) {
		t.Error("Murmur's folder is still there")
	}
	s := r.String()
	for _, want := range append([]string{"Removed the record of this machine's clones (" + dir + ")"}, sharedNames...) {
		if !strings.Contains(s, want) {
			t.Errorf("the report doesn't say %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "kept above") {
		t.Errorf("the report speaks of clones kept:\n%s", s)
	}
}

// A clone that stays keeps it all, and is the only one counted: here one whose folder isn't there now
// (a drive not mounted), which may come back with its consent and hooks in it (Sol's second review of
// #409).
func TestUninstallKeepsWhatTheClonesShareForOneLeft(t *testing.T) {
	sb, _ := uninstallSandbox(t)
	dir := defaultRecord(t, sb)
	p, _ := clone(t)
	gone := clones.Clone{GitDir: filepath.Join(sb.root, "unmounted", ".git")}
	for _, c := range []clones.Clone{{GitDir: p.GitDir}, gone} {
		if err := clones.Add(dir, c); err != nil {
			t.Fatal(err)
		}
	}
	shareIn(t, dir)
	r, err := Uninstall(context.Background(), sb.Env, true)
	if err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	wantIn(t, dir, append([]string{gone.ID() + ".json"}, sharedNames...)...)
	s := r.String()
	if !strings.Contains(s, "Kept 1 clone on") || !strings.Contains(s, "the record of the clones kept above") || strings.Contains(s, "releases.json") {
		t.Errorf("report:\n%s", s)
	}
}

// A file that isn't Murmur's stays, and so does its folder. The rest goes.
func TestUninstallLeavesAnUnknownFileInTheRecord(t *testing.T) {
	sb, _ := uninstallSandbox(t)
	dir := defaultRecord(t, sb)
	p, _ := clone(t)
	if err := clones.Add(dir, clones.Clone{GitDir: p.GitDir}); err != nil {
		t.Fatal(err)
	}
	shareIn(t, dir)
	write(t, filepath.Join(dir, "releases.json.bak"), "mine")
	r, err := Uninstall(context.Background(), sb.Env, true)
	if err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 || read(t, filepath.Join(dir, "releases.json.bak")) != "mine" {
		t.Errorf("the folder holds %v, want releases.json.bak only", entries)
	}
	s := r.String()
	if !strings.Contains(s, "still holds releases.json.bak") || !strings.Contains(s, "Took every clone off the record") ||
		strings.Contains(s, "Removed the record of") || strings.Contains(s, "kept above") {
		t.Errorf("report:\n%s", s)
	}
}

// A lock another process holds keeps its files, which doesn't fail the uninstall. Another uninstall
// removes them, though no clone is left for it to find, and says so.
func TestUninstallLeavesWhatIsInUse(t *testing.T) {
	for _, c := range []struct {
		lock       string
		stay, goes []string
	}{
		{"releases.lock", releaseNames, settingsNames},
		{"all-repos.json.lock", settingsNames, releaseNames},
	} {
		t.Run(c.lock, func(t *testing.T) {
			setSharedWait(t, 50*time.Millisecond)
			sb, dir := uninstallSandbox(t)
			shareIn(t, dir)
			held, err := proc.Lock(filepath.Join(dir, c.lock))
			if err != nil {
				t.Fatal(err)
			}
			defer held.Close()
			r, err := Uninstall(context.Background(), sb.Env, false)
			if err != nil {
				t.Fatalf("%v\n%s", err, r)
			}
			wantIn(t, dir, c.stay...)
			for _, name := range c.goes {
				if exists(filepath.Join(dir, name)) {
					t.Errorf("%s is still there", name)
				}
			}
			if err := held.StillAt(filepath.Join(dir, c.lock)); err != nil {
				t.Errorf("the lock held isn't the one at its path: %v", err)
			}
			if s := r.String(); !strings.Contains(s, "another process is using "+c.lock) || strings.Contains(s, "Removed the record of") {
				t.Errorf("report:\n%s", s)
			}

			held.Close()
			r, err = Uninstall(context.Background(), sb.Env, false)
			if err != nil || exists(dir) {
				t.Fatalf("again: %v; the folder is still there: %v\n%s", err, exists(dir), r)
			}
			if s := r.String(); !strings.Contains(s, c.lock) || strings.Contains(s, "Nothing to remove") {
				t.Errorf("the second report:\n%s", s)
			}
		})
	}
}

// An uninstall that stopped partway is finished by the next, whichever file it left.
func TestUninstallFinishesFromAnyFileLeft(t *testing.T) {
	for _, name := range sharedNames {
		dir := filepath.Join(t.TempDir(), "clones")
		write(t, filepath.Join(dir, name), "{}")
		if r, err := removeRecord(dir, nil); err != nil || len(r.held) != 0 || exists(dir) {
			t.Errorf("with only %s left: %+v, %v; the folder is still there: %v", name, r, err, exists(dir))
		}
	}
}

// A clone that joins again after the uninstall left it keeps its file and what the clones share.
func TestUninstallKeepsACloneThatJoinsAgain(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "clones")
	e := recorded(t, dir, "e")
	if _, err := (Place{GitDir: e.GitDir}).RecordConsent(); err != nil {
		t.Fatal(err)
	}
	shareIn(t, dir)
	r, err := removeRecord(dir, map[string]clones.Clone{e.ID(): e})
	if err != nil || r.kept != 1 {
		t.Errorf("%+v, %v; want 1 kept", r, err)
	}
	wantIn(t, dir, append([]string{e.ID() + ".json"}, sharedNames...)...)
}

// So does one that joins for the first time before the uninstall lists the record, whether its file
// is in place or still being written, or between that and the uninstall taking a lock.
func TestUninstallKeepsACloneThatJoinsMeanwhile(t *testing.T) {
	t.Run("before, in place", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "clones")
		f := recorded(t, dir, "f")
		shareIn(t, dir)
		if r, err := removeRecord(dir, nil); err != nil || r.kept != 1 {
			t.Errorf("%+v, %v; want 1 kept", r, err)
		}
		wantIn(t, dir, append([]string{f.ID() + ".json"}, sharedNames...)...)
	})
	t.Run("before, being written", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "clones")
		shareIn(t, dir)
		half := filepath.Join(dir, ".clone-123")
		write(t, half, "{")
		if r, err := removeRecord(dir, nil); err != nil || r.kept != 1 {
			t.Errorf("%+v, %v; want 1 kept", r, err)
		}
		wantIn(t, dir, append([]string{".clone-123"}, sharedNames...)...)
		// One left by a write that didn't finish is no clone.
		old := time.Now().Add(-time.Hour)
		if err := os.Chtimes(half, old, old); err != nil {
			t.Fatal(err)
		}
		if r, err := removeRecord(dir, nil); err != nil || r.kept != 0 || exists(dir) {
			t.Errorf("an hour later: %+v, %v; the folder is still there: %v", r, err, exists(dir))
		}
	})
	t.Run("as it is listed", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, ".clone-123"), "{}")
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 {
			t.Fatal(entries, err)
		}
		if err := os.Rename(filepath.Join(dir, ".clone-123"), filepath.Join(dir, "0123456789abcdef.json")); err != nil {
			t.Fatal(err)
		}
		if !onRecord(entries[0]) {
			t.Error("a clone's file put in place since it was listed isn't counted")
		}
	})
	for _, c := range []struct {
		lock string
		stay []string
	}{
		{"all-repos.json.lock", sharedNames},
		{"releases.lock", releaseNames}, // the settings went before it joined
	} {
		t.Run("after, as "+c.lock+" is taken", func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "clones")
			shareIn(t, dir)
			var f clones.Clone
			takeLock = func(path string) (*proc.Held, error) {
				if filepath.Base(path) == c.lock {
					f = recorded(t, dir, "f")
				}
				return proc.Lock(path)
			}
			t.Cleanup(func() { takeLock = proc.Lock })
			if r, err := removeRecord(dir, nil); err != nil || r.kept != 1 {
				t.Errorf("%+v, %v; want 1 kept", r, err)
			}
			wantIn(t, dir, append([]string{f.ID() + ".json"}, c.stay...)...)
		})
	}
}

// A daemon saving the settings for all repos holds their lock. The uninstall leaves the lock's file
// alone, so another daemon's save can't go ahead beside it, and lose one of the two.
func TestUninstallDoesNotSplitTheLockOfASave(t *testing.T) {
	setSharedWait(t, 50*time.Millisecond)
	dir := filepath.Join(t.TempDir(), "clones")
	path := filepath.Join(dir, clones.AllReposFile)
	on, whole := true, "whole"
	if _, err := web.SetAllRepos(path, web.AllRepos{SendFiles: &on}); err != nil {
		t.Fatal(err)
	}
	c, err := proc.Lock(path + ".lock") // a save under way
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if r, err := removeRecord(dir, nil); err != nil || len(r.held) != 1 {
		t.Errorf("%+v, %v; want the settings held", r, err)
	}
	if _, err := web.SetAllRepos(path, web.AllRepos{Busy: &whole}); !errors.Is(err, proc.ErrLocked) {
		t.Errorf("a second save beside the first: %v, want ErrLocked", err)
	}
	c.Close()
	rec, err := web.SetAllRepos(path, web.AllRepos{Busy: &whole})
	if err != nil || rec.Settings.SendFiles == nil || rec.Settings.Busy == nil {
		t.Errorf("after the first save: %+v, %v; want both settings", rec, err)
	}
}

// Another uninstall may delete the lock's file as this one locks it, and a daemon lock the one made
// since. This one doesn't count its lock as held, or it would delete the daemon's.
func TestUninstallDoesNotUseALockOnADeletedFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows doesn't delete a file that is open (TestUninstallLeavesALockThatIsOpen)")
	}
	setSharedWait(t, 50*time.Millisecond)
	dir := filepath.Join(t.TempDir(), "clones")
	write(t, filepath.Join(dir, "releases.json"), "{}")
	var daemon *proc.Held
	takeLock = func(path string) (*proc.Held, error) {
		l, err := proc.Lock(path)
		if daemon == nil && err == nil {
			os.Remove(path)
			if daemon, err = proc.Lock(path); err != nil {
				t.Fatal(err)
			}
		}
		return l, err
	}
	t.Cleanup(func() { takeLock = proc.Lock })
	r, err := removeRecord(dir, nil)
	if daemon == nil {
		t.Fatal("the lock was never taken")
	}
	defer daemon.Close()
	if err != nil || len(r.held) != 1 {
		t.Errorf("%+v, %v; want the files held", r, err)
	}
	wantIn(t, dir, "releases.json", "releases.lock")
	if err := daemon.StillAt(filepath.Join(dir, "releases.lock")); err != nil {
		t.Errorf("the daemon's lock was deleted: %v", err)
	}
}

// On Windows a lock's file can't be deleted while a process has it open as proc.Lock opens it,
// locked or not, so no process can lock it once it is deleted. The uninstall leaves it and says so,
// and another finishes.
func TestUninstallLeavesALockThatIsOpen(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows refuses to delete a file that is open")
	}
	for _, name := range []string{"releases.lock", "all-repos.json.lock"} {
		t.Run(name, func(t *testing.T) {
			setSharedWait(t, 100*time.Millisecond)
			sb, dir := uninstallSandbox(t)
			shareIn(t, dir)
			f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_RDWR, 0o600) // as proc.Lock does
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			r, err := Uninstall(context.Background(), sb.Env, false)
			if err != nil {
				t.Fatalf("%v\n%s", err, r)
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 1 || entries[0].Name() != name {
				t.Errorf("the folder holds %v, want %s only", entries, name)
			}
			if s := r.String(); !strings.Contains(s, "Not all removed from "+dir) {
				t.Errorf("report:\n%s", s)
			}
			f.Close()
			if r, err := Uninstall(context.Background(), sb.Env, false); err != nil || exists(dir) {
				t.Errorf("again: %v; the folder is still there: %v\n%s", err, exists(dir), r)
			}
		})
	}
}
