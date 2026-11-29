package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/proc"
)

// deletedOnce makes the first lock taken one whose file was deleted between its opening and its
// locking, as `mur uninstall` can. then runs after that, before the lock is returned.
func deletedOnce(t *testing.T, then func(path string)) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows doesn't delete a lock's file while it is open (proc's TestStillAt)")
	}
	first := true
	takeLock = func(path string) (*proc.Held, error) {
		l, err := proc.Lock(path)
		if first && err == nil {
			first = false
			if err := os.Remove(path); err != nil {
				t.Error(err)
			}
			then(path)
		}
		return l, err
	}
	t.Cleanup(func() { takeLock = proc.Lock })
}

// A daemon whose lock is on a file since deleted doesn't write the record while another holds the
// lock made in its place (#1347). It asks GitHub itself, as when it can't get the lock.
func TestALockOnADeletedFileIsNotHeld(t *testing.T) {
	was := sharedWait
	sharedWait = 200 * time.Millisecond
	t.Cleanup(func() { sharedWait = was })
	srv, asks, _ := releasesServer(t, "v1.2.3")
	o := Options{Version: "1.2.3", URL: srv.URL, Client: srv.Client(), Every: time.Hour, Shared: t.TempDir()}
	var other *proc.Held
	deletedOnce(t, func(path string) {
		var err error
		if other, err = proc.Lock(path); err != nil {
			t.Error(err)
		}
	})
	rel, err := pick(context.Background(), o, false)
	if err != nil || rel == nil || rel.Tag != "v1.2.3" || asks.Load() != 1 {
		t.Errorf("pick: %+v, %v, after %d asks", rel, err, asks.Load())
	}
	if other == nil {
		t.Fatal("no lock was taken")
	}
	if _, err := os.Stat(filepath.Join(o.Shared, sharedFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the record was written beside the other daemon's lock: %v", err)
	}
	other.Close()
	if _, err := pick(context.Background(), o, false); err != nil || readAnswers(o.Shared).Seq != 1 {
		t.Errorf("once the other let go: %v, and %d writes of the record, want 1", err, readAnswers(o.Shared).Seq)
	}
}

// With no file in its place, the next try makes one and locks it.
func TestALockOnADeletedFileIsTakenAgain(t *testing.T) {
	deletedOnce(t, func(string) {})
	path := filepath.Join(t.TempDir(), sharedLock)
	l, err := waitLock(context.Background(), path, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.StillAt(path); err != nil {
		t.Errorf("the lock isn't on the file at its path: %v", err)
	}
	if again, err := proc.Lock(path); !errors.Is(err, proc.ErrLocked) {
		if again != nil {
			again.Close()
		}
		t.Errorf("another lock beside it: %v, want ErrLocked", err)
	}
}

// Files that are deleted each time don't make it wait past its limit, or try without a pause.
func TestWaitingForALockEnds(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows doesn't delete a lock's file while it is open (proc's TestStillAt)")
	}
	tries := 0
	takeLock = func(path string) (*proc.Held, error) {
		tries++
		l, err := proc.Lock(path)
		os.Remove(path)
		return l, err
	}
	t.Cleanup(func() { takeLock = proc.Lock })
	l, err := waitLock(context.Background(), filepath.Join(t.TempDir(), sharedLock), 300*time.Millisecond)
	if l != nil || !errors.Is(err, proc.ErrLocked) {
		t.Errorf("%v, %v; want no lock and ErrLocked", l, err)
	}
	if tries < 2 || tries > 8 { // 50 ms apart
		t.Errorf("%d tries in 300 ms", tries)
	}
}

// Once `mur uninstall` has taken the folder away, a daemon still running asks GitHub, unrecorded,
// and doesn't put the folder back. It checks once more on seeing the record go, and no more.
func TestTheFolderOfTheAnswersIsNotPutBack(t *testing.T) {
	was := checkGap
	checkGap = 50 * time.Millisecond
	t.Cleanup(func() { checkGap = was })
	srv, asks, _ := releasesServer(t, "v1.2.3")
	shared := filepath.Join(t.TempDir(), "clones")
	if err := os.Mkdir(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "mur")
	if err := os.WriteFile(path, []byte("running"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitDir := repo(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	done := make(chan struct{})
	var reports atomic.Int32
	go func() {
		defer close(done)
		Run(ctx, Options{Version: "1.2.3", GitDir: gitDir, Executable: path, URL: srv.URL, Client: srv.Client(),
			Every: time.Hour, Watch: 20 * time.Millisecond, Shared: shared, Getenv: func(string) string { return "" },
			Report: func(Status) { reports.Add(1) }}, func() { t.Error("restarted") })
	}()
	defer func() { cancel(); <-done }()
	wait := func(n int32) {
		t.Helper()
		for reports.Load() < n {
			if ctx.Err() != nil {
				t.Fatalf("waited too long for check %d", n)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	wait(1)
	if _, err := os.Stat(filepath.Join(shared, sharedFile)); err != nil {
		t.Fatalf("the first check recorded nothing: %v", err)
	}
	// Windows doesn't delete the record in the moment the daemon reads it.
	for err := os.RemoveAll(shared); err != nil; err = os.RemoveAll(shared) {
		if ctx.Err() != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	wait(2)
	time.Sleep(10 * checkGap)
	if r, a := reports.Load(), asks.Load(); r != 2 || a != 2 {
		t.Errorf("%d checks and %d asks of GitHub, want 2 of each", r, a)
	}
	if _, err := os.Stat(shared); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder is back: %v", err)
	}
}
