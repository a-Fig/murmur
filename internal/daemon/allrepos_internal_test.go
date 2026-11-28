package daemon

import (
	"errors"
	"os"
	"testing"

	"github.com/a-Fig/murmur/internal/web"
)

// allReposRecord turns files on, in its second and third writes.
const allReposRecord = `{"id":"x","seq":3,"settings":{"busy":"whole","sendFiles":true,"receiveFiles":true},"set":{"busy":1,"sendFiles":2,"receiveFiles":3}}`

// A settings.json that can't be read at the start, as one another program holds open for a moment
// on Windows, is left as it is, with files off. Once it can be read, its choices stand.
func TestAllReposAfterAFailedReadOfSettings(t *testing.T) {
	t.Parallel()
	d := tagsDaemon(t)
	d.opt.Clones = t.TempDir()
	const own = `{"wake":{"when":"never"},"busy":"subject","allID":"x","allSeq":3}`
	if err := os.WriteFile(d.settingsPath(), []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.allReposPath(), []byte(allReposRecord), 0o600); err != nil {
		t.Fatal(err)
	}
	asOwn := func(when string) {
		t.Helper()
		if err := d.takeAllRepos(); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if d.settings.SendFiles || d.settings.ReceiveFiles || d.pageSend.Load() || d.agentSend.Load() {
			t.Errorf("%s, files are on: %+v", when, d.settings)
		}
		if b, err := os.ReadFile(d.settingsPath()); err != nil || string(b) != own {
			t.Errorf("%s, settings.json is %q (%v), want it as it was", when, b, err)
		}
	}
	d.useSettings(nil, errors.New("another program has it open"))
	asOwn("after a failed read")
	asOwn("at the next look")

	d.loadSettings()
	asOwn("once it can be read")
	if d.settings.Wake.When != web.WakeNever {
		t.Errorf("once it can be read, the wake choice is %q, want its own", d.settings.Wake.When)
	}
}

// A save from the page before the record could be read replaces the file it couldn't use, and the
// record isn't taken over that save, in this daemon or the next.
func TestAllReposAfterASaveBeforeTheRecordIsRead(t *testing.T) {
	t.Parallel()
	for _, restart := range []bool{false, true} {
		d := tagsDaemon(t)
		d.opt.Clones = t.TempDir()
		if err := os.WriteFile(d.settingsPath(), []byte(`{"wake":{"when":"someday"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		// A folder where the record goes: reading it fails.
		if err := os.Mkdir(d.allReposPath(), 0o700); err != nil {
			t.Fatal(err)
		}
		d.loadSettings()
		if err := d.takeAllRepos(); err == nil {
			t.Fatal("reading a folder as the record gave no error")
		}
		if _, err := (pageSource{d}).SetSettings(t.Context(), web.Settings{Wake: web.Wake{When: web.WakeNever}}); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(d.allReposPath()); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(d.allReposPath(), []byte(allReposRecord), 0o600); err != nil {
			t.Fatal(err)
		}
		if restart {
			d.loadSettings()
		}
		if err := d.takeAllRepos(); err != nil {
			t.Fatal(err)
		}
		d.loadSettings() // and at the start after
		if err := d.takeAllRepos(); err != nil {
			t.Fatal(err)
		}
		if s := d.settings; s.SendFiles || s.ReceiveFiles || s.Wake.When != web.WakeNever || s.Busy != web.BusySubject {
			t.Errorf("restart %v: %+v, want the page's save to stand, with files off", restart, s)
		}

		// A later write is taken, alone.
		if _, err := web.SetAllRepos(d.allReposPath(), web.AllRepos{Wake: &web.Wake{When: web.WakeAlways}}); err != nil {
			t.Fatal(err)
		}
		if err := d.takeAllRepos(); err != nil {
			t.Fatal(err)
		}
		if s := d.settings; s.SendFiles || s.ReceiveFiles || s.Wake.When != web.WakeAlways || s.Busy != web.BusySubject || s.AllSeq != 4 {
			t.Errorf("restart %v, after a later write: %+v, want its wake choice alone", restart, s)
		}
	}
}
