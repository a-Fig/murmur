package web

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/a-Fig/murmur/internal/proc"
)

// A save whose lock is on a file `mur uninstall` has since deleted doesn't go ahead while another
// save holds the lock made in its place, which would lose one of the two (#1347). It fails and says
// so. With no other save, it locks a new file and is kept.
func TestASaveForAllReposNeedsTheLockAtItsPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows doesn't delete a lock's file while it is open (proc's TestStillAt)")
	}
	t.Cleanup(func() { takeLock = proc.Lock })
	on := true
	// save runs a save whose first lock is on a file deleted as it was locked. then runs after that.
	save := func(path string, then func(lock string)) error {
		first := true
		takeLock = func(lock string) (*proc.Held, error) {
			l, err := proc.Lock(lock)
			if first && err == nil {
				first = false
				if err := os.Remove(lock); err != nil {
					t.Error(err)
				}
				then(lock)
			}
			return l, err
		}
		_, err := SetAllRepos(path, AllRepos{SendFiles: &on})
		return err
	}

	path := filepath.Join(t.TempDir(), "all-repos.json")
	if err := save(path, func(string) {}); err != nil {
		t.Errorf("alone: %v", err)
	}
	if rec, err := ReadAllRepos(path); err != nil || rec.Settings.SendFiles == nil {
		t.Errorf("alone, the record is %+v, %v", rec, err)
	}

	path = filepath.Join(t.TempDir(), "all-repos.json")
	var other *proc.Held
	err := save(path, func(lock string) {
		var err error
		if other, err = proc.Lock(lock); err != nil {
			t.Error(err)
		}
	})
	if other == nil {
		t.Fatal("no lock was taken")
	}
	defer other.Close()
	if !errors.Is(err, proc.ErrLocked) {
		t.Errorf("beside another save: %v, want ErrLocked", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the save that failed wrote the record: %v", err)
	}
}

// A save doesn't make its folder again if an uninstall takes it away while it waits for the lock.
// It fails, and the next save makes it.
func TestASaveForAllReposFailsWhenItsFolderGoes(t *testing.T) {
	on := true
	path := filepath.Join(t.TempDir(), "clones", "all-repos.json")
	first := true
	takeLock = func(lock string) (*proc.Held, error) {
		if first {
			first = false
			if err := os.Remove(filepath.Dir(lock)); err != nil {
				t.Error(err)
			}
			return nil, proc.ErrLocked
		}
		return proc.Lock(lock)
	}
	t.Cleanup(func() { takeLock = proc.Lock })
	if _, err := SetAllRepos(path, AllRepos{SendFiles: &on}); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a save whose folder went: %v, want that it isn't there", err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder is back: %v", err)
	}
	if _, err := SetAllRepos(path, AllRepos{SendFiles: &on}); err != nil {
		t.Errorf("the next save: %v", err)
	}
}
