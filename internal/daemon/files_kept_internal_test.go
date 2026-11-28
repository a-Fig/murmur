package daemon

import (
	"io"
	"log"
	"path/filepath"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/bus"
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
