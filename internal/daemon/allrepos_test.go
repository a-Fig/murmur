package daemon_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/clones"
	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/setup"
	"github.com/a-Fig/murmur/internal/web"
)

// settingsOf is the settings a device's page reads.
func settingsOf(t *testing.T, p *page) web.Settings {
	t.Helper()
	code, body := p.call("GET", "/api/settings", p.token, "")
	if code != http.StatusOK {
		t.Fatalf("GET /api/settings: %d %s", code, body)
	}
	var s web.Settings
	if err := json.Unmarshal([]byte(body), &s); err != nil {
		t.Fatalf("settings %s: %v", body, err)
	}
	return s
}

// A change on one page's All repos tab reaches every clone on the machine: the clone whose page made
// it at once, another clone's running daemon within its look, and a clone that starts later. A
// repo's own change after it stands until All repos changes that same setting again (#816).
func TestAllReposSettingsReachEveryClone(t *testing.T) {
	t.Parallel()
	clonesDir := t.TempDir()
	a := newDeviceWith(t, newRemote(t), func(d *device) { d.clones = clonesDir })
	b := newDeviceWith(t, newRemote(t), func(d *device) { d.clones = clonesDir })
	pa, pb := a.page(), b.page()

	if code, body := pa.call("GET", "/api/settings/all", pa.token, ""); code != http.StatusOK || body != "{}\n" && body != "{}" {
		t.Fatalf("settings for all repos before any: %d %q, want none", code, body)
	}
	if code, body := pa.call("PUT", "/api/settings/all", pa.token, `{"wake":{"when":"sometimes"}}`); code != http.StatusBadRequest {
		t.Errorf("a wake the page wouldn't save: %d %s, want 400", code, body)
	}
	if code, body := pa.call("PUT", "/api/settings/all", pa.token, `{"wake":{"when":"never"},"sendFiles":true}`); code != http.StatusOK {
		t.Fatalf("PUT /api/settings/all: %d %s", code, body)
	}
	if s := settingsOf(t, pa); s.Wake.When != web.WakeNever || !s.SendFiles {
		t.Errorf("the clone whose page set them: %+v, want wake never and sending on at once", s)
	}
	eventually(t, "the other clone to take the settings for all repos", func() bool {
		s := settingsOf(t, pb)
		return s.Wake.When == web.WakeNever && s.SendFiles
	})

	// A page that loaded b's settings before it took them saves a change of the busy choice alone,
	// with the old wake beside it: the wake taken from All repos stays.
	if code, body := pb.call("PUT", "/api/settings", pb.token, `{"wake":{"when":"within"},"busy":"whole","set":["busy"]}`); code != http.StatusOK {
		t.Fatalf("a save naming busy: %d %s", code, body)
	}
	if s := settingsOf(t, pb); s.Wake.When != web.WakeNever || s.Busy != web.BusyWhole {
		t.Errorf("after a save naming busy alone: %+v, want the wake from All repos (never) kept and busy whole", s)
	}

	// A Do not disturb save names neither, and keeps both.
	if code, body := pb.call("PUT", "/api/settings", pb.token, `{"wake":{"when":"within"},"busy":"subject","mode":"dnd","set":[]}`); code != http.StatusOK {
		t.Fatalf("a Do not disturb save: %d %s", code, body)
	}
	if s := settingsOf(t, pb); s.Wake.When != web.WakeNever || s.Busy != web.BusyWhole || s.Mode != web.ModeDND {
		t.Errorf("after a Do not disturb save: %+v, want wake never and busy whole kept, and the mode dnd", s)
	}

	// b's own page changes the wake and the busy choice there.
	if code, body := pb.call("PUT", "/api/settings", pb.token, `{"wake":{"when":"always"},"busy":"whole","sendFiles":true}`); code != http.StatusOK {
		t.Fatalf("b's own save: %d %s", code, body)
	}
	// All repos changes the busy choice only: b's wake stands.
	if code, body := pa.call("PUT", "/api/settings/all", pa.token, `{"busy":"subject"}`); code != http.StatusOK {
		t.Fatalf("PUT /api/settings/all: %d %s", code, body)
	}
	eventually(t, "the other clone to take the new busy choice", func() bool {
		return settingsOf(t, pb).Busy == web.BusySubject
	})
	if s := settingsOf(t, pb); s.Wake.When != web.WakeAlways || !s.SendFiles {
		t.Errorf("b after a change of the busy choice for all repos: %+v, want its own wake (always) kept", s)
	}

	// A clone that starts later takes everything the record holds.
	c := newDeviceWith(t, newRemote(t), func(d *device) { d.clones = clonesDir })
	pc := c.page()
	eventually(t, "a clone started later to take the settings for all repos", func() bool {
		s := settingsOf(t, pc)
		return s.Wake.When == web.WakeNever && s.Busy == web.BusySubject && s.SendFiles
	})
	if code, body := pc.call("GET", "/api/settings/all", pc.token, ""); code != http.StatusOK || body == "{}\n" {
		t.Errorf("the later clone's page reads the settings for all repos: %d %s", code, body)
	}
}

// A daemon takes the settings it can read from a record that also holds ones a newer release wrote,
// and leaves the others as its repo has them. A save from its page goes on with the same record
// (Opus's review of fd0fc43b).
func TestAllReposSettingsFromANewerRelease(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, clones.AllReposFile)
	if err := os.WriteFile(path, []byte(`{"id":"x","seq":4,"settings":{"wake":{"when":"never"},"busy":"loud","receiveFiles":"images","newer":"on"},`+
		`"set":{"wake":1,"busy":2,"receiveFiles":3,"newer":4}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a := newDeviceWith(t, newRemote(t), func(d *device) { d.clones, d.filesOff = dir, true })
	pa := a.page()
	if s := settingsOf(t, pa); s.Wake.When != web.WakeNever || s.Busy != web.BusySubject || s.ReceiveFiles {
		t.Errorf("from a newer release's record: %+v, want wake never, and busy and receiving left as they were", s)
	}

	if code, body := pa.call("PUT", "/api/settings/all", pa.token, `{"sendFiles":true}`); code != http.StatusOK {
		t.Fatalf("PUT /api/settings/all: %d %s", code, body)
	}
	if s := settingsOf(t, pa); s.Wake.When != web.WakeNever || s.Busy != web.BusySubject || s.ReceiveFiles || !s.SendFiles {
		t.Errorf("after a save: %+v, want sending on and the rest as it was", s)
	}
	r, err := web.ReadAllRepos(path)
	if err != nil || r.ID != "x" || r.Seq != 5 || r.Settings.Wake == nil || r.Settings.Wake.When != web.WakeNever ||
		r.Settings.SendFiles == nil || !*r.Settings.SendFiles || r.Settings.Busy != nil || r.Settings.ReceiveFiles != nil {
		t.Errorf("the record after a save: %+v %v, want the same one at its fifth write, with wake and sending", r, err)
	}
}

// All repos holds a person's own settings, never a repo's policy (Tyler, 2026-11-28). With files
// off by the mesh owner's policy, turning them on there changes no policy and lets no file through
// either way, for the owner or a teammate. Once the owner allows files, the choices take effect.
func TestAllReposSettingsDoNotOverrideTheOwnersPolicy(t *testing.T) {
	remote := newRemote(t)
	clone := filepath.Join(t.TempDir(), "owner")
	git(t, filepath.Dir(clone), "clone", "-q", remote, clone)
	if _, err := setup.RefsOnly(t.Context(), clone); err != nil {
		t.Fatal(err)
	}
	// Two machines: each has a clones directory of its own.
	a := &device{t: t, gitDir: filepath.Join(clone, ".git"), stale: testStale, poll: 100 * time.Millisecond, clones: t.TempDir()}
	a.start()
	b := newDeviceWith(t, remote, func(d *device) { d.clones = t.TempDir() })
	pa, pb := a.page(), b.page()
	pa.choose("ada-lovelace")
	pb.choose("grace-hopper")
	a.session("aaaaaa", "")
	b.session("bbbbbb", "")

	const refused = "mesh owner has turned off file transfers"
	file := writeFile(t, "notes.txt", []byte("run notes"))
	ways := []struct {
		name, session, to string
		from              *device
		page, reader      *page
	}{
		{"from the owner", "aaaaaa", "grace-hopper", a, pa, pb},
		{"to the owner", "bbbbbb", "ada-lovelace", b, pb, pa},
	}
	// send sends the file each way and waits for its message, with the file, on the other page.
	send := func(when string) []web.Message {
		t.Helper()
		got := make([]web.Message, len(ways))
		for i, w := range ways {
			subject := "notes " + w.name + " " + when
			var r proto.Response
			eventually(t, subject+" to be sent", func() bool {
				r = w.from.do(proto.Request{Op: proto.OpSend, Session: w.session, To: w.to, Subject: subject, Files: []string{file}})
				return r.Error == ""
			})
			eventually(t, subject+" to arrive with its file", func() (ok bool) {
				got[i], ok = w.reader.messageWith(subject)
				return ok && len(got[i].Files) == 1
			})
		}
		return got
	}
	before := send("before the policy")

	// Each turns its files off here, so the choices that count later are All repos's.
	for _, p := range []*page{pa, pb} {
		if code, body := p.call("PUT", "/api/settings", p.token,
			`{"wake":{"when":"within"},"set":[],"filesSet":["sendFiles","receiveFiles"]}`); code != http.StatusOK {
			t.Fatalf("turning files off here: %d %s", code, body)
		}
	}
	if code, body := pa.call("PATCH", "/api/repo-policy", pa.token, `{"allowFiles":false}`); code != http.StatusNoContent {
		t.Fatalf("the owner turning files off: %d %s", code, body)
	}
	type policy struct {
		owner, mode        string
		filesOff, rotating bool
	}
	policyOf := func(p *page) policy {
		st := p.state()
		return policy{st.MeshOwner, st.EncryptionMode, st.RepoFilesOff, st.AutoRotate}
	}
	eventually(t, "both to have the owner's policy", func() bool {
		return policyOf(pa).filesOff && policyOf(pa) == policyOf(pb)
	})
	want := policyOf(pa)

	for _, w := range ways {
		if code, body := w.page.call("PUT", "/api/settings/all", w.page.token, `{"sendFiles":true,"receiveFiles":true}`); code != http.StatusOK {
			t.Fatalf("PUT /api/settings/all: %d %s", code, body)
		}
		if st := w.page.state(); !st.SendFiles || !st.ReceiveFiles {
			t.Errorf("%s: sending %v, receiving %v; want All repos's choices kept under the policy", w.name, st.SendFiles, st.ReceiveFiles)
		}
	}
	for i, w := range ways {
		if got := policyOf(w.page); got != want {
			t.Errorf("%s: the policy is %+v after All repos, want it unchanged: %+v", w.name, got, want)
		}
		if r := w.from.do(proto.Request{Op: proto.OpSend, Session: w.session, To: w.to, Subject: "notes", Files: []string{file}}); !strings.Contains(r.Error, refused) {
			t.Errorf("%s, an agent's file: %+v, want it refused by the policy", w.name, r)
		}
		if code, body := w.page.sendFiles(w.to, "notes", web.Upload{Name: "notes.txt", Data: []byte("run notes")}); code == http.StatusOK || !strings.Contains(body, refused) {
			t.Errorf("%s, a person's file: %d %s, want it refused by the policy", w.name, code, body)
		}
		if code, body := w.reader.call("GET", "/api/file?id="+before[i].ID+"&i=0", w.reader.token, ""); code != http.StatusNotFound {
			t.Errorf("%s, a file already sent: %d %s, want it not given under the policy", w.name, code, body)
		}
	}

	if code, body := pa.call("PATCH", "/api/repo-policy", pa.token, `{"allowFiles":true}`); code != http.StatusNoContent {
		t.Fatalf("the owner allowing files: %d %s", code, body)
	}
	eventually(t, "both to have the new policy", func() bool { return !policyOf(pa).filesOff && !policyOf(pb).filesOff })
	for i, m := range send("after the policy") {
		w := ways[i]
		if code, body := w.reader.call("GET", "/api/file?id="+m.ID+"&i=0", w.reader.token, ""); code != http.StatusOK || body != "run notes" {
			t.Errorf("%s, with files allowed and on in All repos: %d %q, want the file", w.name, code, body)
		}
	}
}
