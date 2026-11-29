package daemon

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/gitx"
	"github.com/a-Fig/murmur/internal/web"
)

// keptRig is a daemon with a message in an inbox that came while its files were kept, with
// Receive files on for agents and the mesh owner's policy keeping files.
func keptRig(t *testing.T) (*Daemon, bus.Event) {
	d := &Daemon{repoFiles: &fileSwitch{}, dir: t.TempDir(), device: "dev-0001", savesHeld: true,
		opt: Options{FileKeep: 7 * 24 * time.Hour}, log: log.New(io.Discard, "", 0)}
	d.agentRecv.on.Store(true)
	d.st.TeamOwnerChecked = true
	d.st.TeamOwner = &meshOwner{Policy: bus.RepoPolicy{AllowFiles: false}}
	d.st.FilesWait = map[string]*fileWait{}
	e := bus.Event{V: bus.Version, ID: "m1", Type: bus.Message, From: "peer-0001/aaaaaa", To: "dev-0001/bbbbbb", At: time.Now(),
		FilesAt: "files-1", Files: []bus.File{{Name: "build.log", Size: 7, Sum: "00", Key: "k"}}}
	d.st.Inbox = map[string][]*inMsg{"bbbbbb": {{Event: e, Arrived: time.Now()}}}
	d.refreshRepoFilesLocked()
	if len(d.st.FilesWait) != 0 {
		t.Fatalf("fetching while the policy keeps files: %v", d.st.FilesWait)
	}
	return d, e
}

// The mesh owner's policy letting files in again fetches the files of the messages that came while
// it kept them, as Receive files turned on does, and until they are here a session is told where
// they will be saved (#1316).
func TestTheOwnerLettingFilesInFetchesWhatCameWithoutThem(t *testing.T) {
	d, e := keptRig(t)
	d.st.TeamOwner.Policy.AllowFiles = true
	d.refreshRepoFilesLocked()
	if d.st.FilesWait[e.ID] == nil {
		t.Fatal("the message's files weren't sent for")
	}
	views := d.fileViewsLocked(e, false)
	want := filepath.Join(d.filesDir(e), "build.log")
	if len(views) != 1 || views[0].Path != want || !views[0].Fetching {
		t.Errorf("the file on its way: %+v, want it on its way to %s", views, want)
	}
}

// allow lets files in, as the mesh owner's policy does, without fetching what was kept.
func allow(d *Daemon) {
	d.st.TeamOwner.Policy.AllowFiles = true
	d.repoFiles.set(true)
}

// A message older than FileKeep is left alone, by when it was sent or when it came: its files are
// gone from the remote, and fetching them holds up the rest.
func TestFilesPastTheirTimeAreNotSentFor(t *testing.T) {
	for name, age := range map[string]func(m *inMsg, at time.Time){
		"sent":    func(m *inMsg, at time.Time) { m.Event.At = at },
		"arrived": func(m *inMsg, at time.Time) { m.Arrived = at },
	} {
		t.Run(name, func(t *testing.T) {
			d, e := keptRig(t)
			allow(d)
			m := d.st.Inbox["bbbbbb"][0]
			age(m, time.Now().Add(-30*24*time.Hour))
			d.fetchKeptLocked()
			if d.st.FilesWait[e.ID] != nil {
				t.Error("sent for, past FileKeep")
			}
			age(m, time.Now().Add(-6*24*time.Hour))
			d.fetchKeptLocked()
			if d.st.FilesWait[e.ID] == nil {
				t.Error("not sent for, within FileKeep")
			}
		})
	}
}

// What a session waits for is fetched before what is already in an inbox, however long that has
// waited.
func TestANewMessagesFilesComeBeforeKeptOnes(t *testing.T) {
	d, e := keptRig(t)
	allow(d)
	d.fetchKeptLocked()
	d.st.FilesWait[e.ID].Since = time.Now().Add(-time.Hour)
	later := e
	later.ID, later.FilesAt = "m0", "files-0"
	d.st.FilesWait[later.ID] = &fileWait{Event: later, Since: time.Now().Add(time.Minute), For: []string{"bbbbbb"}}
	if next, ok := d.nextFileWaitLocked(); !ok || next.ID != later.ID {
		t.Errorf("next is %s, want the new message's %s", next.ID, later.ID)
	}
	delete(d.st.FilesWait, later.ID)
	if next, ok := d.nextFileWaitLocked(); !ok || next.ID != e.ID {
		t.Errorf("next is %s, want the kept message's %s", next.ID, e.ID)
	}
}

// A message's files are sent for once, whether the fetch failed or worked and they were deleted
// since. One ended by Receive files going off is sent for again when it is back on.
func TestKeptFilesAreSentForOnce(t *testing.T) {
	for _, c := range []struct {
		name  string
		err   error
		again bool
	}{{"deleted since", nil, false}, {"failed", errFetchLater, false}, {"gone from the remote", bus.ErrNoFile, false}, {"switched off", errReceiveOff, true}} {
		t.Run(c.name, func(t *testing.T) {
			d, e := keptRig(t)
			allow(d)
			d.fetchKeptLocked()
			if d.st.FilesWait[e.ID] == nil {
				t.Fatal("not sent for, so this tests nothing")
			}
			if c.again {
				d.repoFiles.set(false)
			}
			d.filesFetchedLocked(e.ID, c.err)
			if d.st.FilesWait[e.ID] != nil {
				t.Fatal("sent for again at once")
			}
			d.repoFiles.set(true)
			d.fetchKeptLocked() // as a daemon does at its start
			if got := d.st.FilesWait[e.ID] != nil; got != c.again {
				t.Errorf("sent for again is %v, want %v", got, c.again)
			}
		})
	}
}

// Receive files back on before the fetch its going off ended is over sends for the files again.
func TestFilesSwitchedOffAndOnDuringTheirFetchAreSentForAgain(t *testing.T) {
	d, e := keptRig(t)
	allow(d)
	d.fetchKeptLocked()
	d.filesFetchedLocked(e.ID, errReceiveOff)
	if d.st.FilesWait[e.ID] == nil {
		t.Error("not sent for again")
	}
}

// A message queued with Receive files on had its fetch before it was queued, so it isn't sent for
// again, as at each start: its files may be ones that couldn't be fetched, or were deleted since.
func TestAMessageQueuedWithFilesOnIsNotSentFor(t *testing.T) {
	d, e := keptRig(t)
	allow(d)
	d.st.Inbox = map[string][]*inMsg{}
	d.st.FilesWait[e.ID] = &fileWait{Event: e, Since: time.Now(), For: []string{"bbbbbb"}}
	d.filesFetchedLocked(e.ID, errFetchLater)
	if len(d.st.Inbox["bbbbbb"]) != 1 {
		t.Fatalf("the message wasn't queued: %v", d.st.Inbox)
	}
	d.fetchKeptLocked()
	if d.st.FilesWait[e.ID] != nil {
		t.Error("sent for again after its fetch failed")
	}

	// One whose files were here already, so it was queued with no fetch, once they are deleted.
	d.st.Inbox = map[string][]*inMsg{}
	d.queueInboxLocked("bbbbbb", e)
	d.fetchKeptLocked()
	if d.st.FilesWait[e.ID] != nil {
		t.Error("sent for again after its files were deleted")
	}

	// One kept as it came is sent for.
	d.repoFiles.set(false)
	d.st.Inbox = map[string][]*inMsg{}
	d.queueInboxLocked("bbbbbb", e)
	d.repoFiles.set(true)
	d.fetchKeptLocked()
	if d.st.FilesWait[e.ID] == nil {
		t.Error("kept as it came, and not sent for")
	}
}

// fetchRig is keptRig with files let in, the message's files sent for, and a remote that takes a
// connection and never answers. fetch starts the real fetch, and returns once git has connected.
func fetchRig(t *testing.T) (d *Daemon, e bus.Event, fetch func(ctx context.Context) <-chan error) {
	d, e = keptRig(t)
	allow(d)
	d.agentRecv.on.Store(false)
	d.agentRecv.set(true)
	d.fileOne, d.opt.FilesHeld = make(chan struct{}, 1), 1<<30
	e.FilesAt = bus.NewFilesAt()
	d.st.Inbox["bbbbbb"][0].Event = e
	d.fetchKeptLocked()
	if d.st.FilesWait[e.ID] == nil {
		t.Fatal("not sent for, so this tests nothing")
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	conns := make(chan net.Conn, 10)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			conns <- c
		}
	}()
	dir := filepath.Join(d.dir, "repo.git")
	for _, args := range [][]string{{"init", "-q", "--bare", dir}, {"-C", dir, "remote", "add", "origin", "git://" + l.Addr().String() + "/x"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	d.repo = &bus.Repo{Git: gitx.Git{Dir: dir}, Remote: "origin", Name: "n", Email: "e@example.invalid"}
	return d, e, func(ctx context.Context) <-chan error {
		ended := make(chan error, 1)
		go func() { ended <- d.fetchFiles(ctx, e, fileTries, &d.agentRecv) }()
		select {
		case c := <-conns:
			t.Cleanup(func() { c.Close() })
		case err := <-ended:
			t.Fatalf("the fetch ended before it reached the remote: %v", err)
		case <-time.After(30 * time.Second):
			t.Fatal("git never reached the remote")
		}
		return ended
	}
}

// fetchEnd is how the fetch ended.
func fetchEnd(t *testing.T, ended <-chan error) error {
	t.Helper()
	select {
	case err := <-ended:
		return err
	case <-time.After(30 * time.Second):
		t.Fatal("the fetch didn't end")
		return nil
	}
}

// A fetch that either switch's going off ended is sent for again, though the switch is on again
// before git has gone. It read as a remote that couldn't be reached, so it wasn't (Opus review).
func TestAFetchCutOffBySwitchingOffAndOnIsSentForAgain(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		sw   func(d *Daemon) *fileSwitch
	}{
		{"Receive files", func(d *Daemon) *fileSwitch { return &d.agentRecv }},
		{"the owner's policy", func(d *Daemon) *fileSwitch { return d.repoFiles }},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d, e, fetch := fetchRig(t)
			ended := fetch(context.Background())
			c.sw(d).set(false)
			c.sw(d).set(true)
			err := fetchEnd(t, ended)
			if !errors.Is(err, errReceiveOff) {
				t.Errorf("the fetch ended with %v, want %v", err, errReceiveOff)
			}
			d.mu.Lock()
			defer d.mu.Unlock()
			d.fetchKeptLocked() // as turning it on does, while the message still waits
			d.filesFetchedLocked(e.ID, err)
			if d.st.FilesWait[e.ID] == nil || d.st.Inbox["bbbbbb"][0].FilesDone {
				t.Error("not sent for again")
			}
		})
	}
}

// A fetch the daemon's stop ends isn't one a switch ended.
func TestAFetchCutOffByAShutdownIsNotASwitchGoingOff(t *testing.T) {
	t.Parallel()
	_, _, fetch := fetchRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := fetch(ctx)
	cancel()
	if err := fetchEnd(t, ended); errors.Is(err, errReceiveOff) || !errors.Is(err, errFetchLater) {
		t.Errorf("the fetch ended with %v, want %v alone", err, errFetchLater)
	}
}

// Nothing reads or queues a message between Receive files going on and what it kept being sent
// for: SetSettings holds mu throughout. This stops it partway, with the agents' switch on and the
// page's lock held, and looks.
func TestReceiveFilesGoesOnWithMuHeld(t *testing.T) {
	t.Parallel()
	d, e := keptRig(t)
	allow(d)
	d.agentRecv.on.Store(false)
	d.pageRecv.mu.Lock()
	saved := make(chan error, 1)
	go func() {
		_, err := pageSource{d}.SetSettings(context.Background(), web.Settings{Wake: web.Wake{When: "within"}, Busy: web.BusySubject,
			ReceiveFiles: true, FilesSet: []string{"receiveFiles", "agentsReceiveOff"}})
		saved <- err
	}()
	for end := time.Now().Add(30 * time.Second); !d.agentRecv.on.Load(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			d.pageRecv.mu.Unlock()
			t.Fatalf("Receive files never went on (%d saves ended)", len(saved))
		}
	}
	if d.mu.TryLock() {
		d.mu.Unlock()
		t.Error("mu is free between the switch going on and the files being sent for")
	}
	d.pageRecv.mu.Unlock()
	if err := <-saved; err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.st.FilesWait[e.ID] == nil {
		t.Error("the message's files weren't sent for")
	}
}
