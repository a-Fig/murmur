package daemon_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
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
	if code, body := pa.call("PUT", "/api/settings/all", pa.token, `{"wake":{"when":"never"},"sendFiles":true,"allowSubagents":true}`); code != http.StatusOK {
		t.Fatalf("PUT /api/settings/all: %d %s", code, body)
	}
	if s := settingsOf(t, pa); s.Wake.When != web.WakeNever || !s.SendFiles || !s.AllowSubagents || !pa.state().AllowSubagents {
		t.Errorf("the clone whose page set them: %+v, want wake never, and sending and subagents on at once", s)
	}
	eventually(t, "the other clone to take the settings for all repos", func() bool {
		s := settingsOf(t, pb)
		return s.Wake.When == web.WakeNever && s.SendFiles && s.AllowSubagents && pb.state().AllowSubagents
	})

	// A page that loaded b's settings before it took them saves a change of the busy choice alone,
	// with the old wake beside it: the wake taken from All repos stays.
	if code, body := pb.call("PUT", "/api/settings", pb.token, `{"wake":{"when":"within"},"busy":"whole","set":["busy"]}`); code != http.StatusOK {
		t.Fatalf("a save naming busy: %d %s", code, body)
	}
	if s := settingsOf(t, pb); s.Wake.When != web.WakeNever || s.Busy != web.BusyWhole || !s.AllowSubagents {
		t.Errorf("after a save naming busy alone: %+v, want the wake (never) and subagents (on) from All repos kept and busy whole", s)
	}

	// A Do not disturb save names neither, and keeps both.
	if code, body := pb.call("PUT", "/api/settings", pb.token, `{"wake":{"when":"within"},"busy":"subject","mode":"dnd","set":[]}`); code != http.StatusOK {
		t.Fatalf("a Do not disturb save: %d %s", code, body)
	}
	if s := settingsOf(t, pb); s.Wake.When != web.WakeNever || s.Busy != web.BusyWhole || s.Mode != web.ModeDND {
		t.Errorf("after a Do not disturb save: %+v, want wake never and busy whole kept, and the mode dnd", s)
	}

	// b's own page changes the wake and the busy choice there.
	if code, body := pb.call("PUT", "/api/settings", pb.token, `{"wake":{"when":"always"},"busy":"whole","sendFiles":true,"allowSubagents":true}`); code != http.StatusOK {
		t.Fatalf("b's own save: %d %s", code, body)
	}
	// All repos changes the busy choice and turns subagents off: b's wake stands.
	if code, body := pa.call("PUT", "/api/settings/all", pa.token, `{"busy":"subject","allowSubagents":false}`); code != http.StatusOK {
		t.Fatalf("PUT /api/settings/all: %d %s", code, body)
	}
	eventually(t, "the other clone to take the new busy choice and subagents off", func() bool {
		s := settingsOf(t, pb)
		return s.Busy == web.BusySubject && !s.AllowSubagents && !pb.state().AllowSubagents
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

// A settings.json the daemon can't use is left as it is at a start, whatever the record holds, with
// files off. What All repos changes later is taken, and nothing from before it (Opus's review of
// 8dd57383). A clone with no settings.json takes the whole record.
func TestAllReposLeavesASettingsFileItCannotUse(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		spoil func(t *testing.T, b []byte) []byte
	}{
		{"a newer release's value", func(t *testing.T, b []byte) []byte {
			return withField(t, b, "wake", `{"when":"someday"}`)
		}},
		{"a damaged file", func(t *testing.T, b []byte) []byte { return b[:len(b)/2] }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			record := filepath.Join(dir, clones.AllReposFile)
			a := newDeviceWith(t, newRemote(t), func(d *device) { d.clones, d.filesOff = dir, true })
			settings := filepath.Join(a.gitDir, brand.StateDir, "settings.json")
			p := a.page()
			put := func(path, body string) {
				t.Helper()
				if code, got := p.call("PUT", path, p.token, body); code != http.StatusOK {
					t.Fatalf("PUT %s %s: %d %s", path, body, code, got)
				}
			}
			put("/api/settings/all", `{"sendFiles":true}`)
			put("/api/settings/all", `{"receiveFiles":true}`)
			if s := settingsOf(t, p); !s.SendFiles || !s.ReceiveFiles {
				t.Fatalf("after All repos turned files on: %+v", s)
			}
			// The repo's own choices, files off among them.
			put("/api/settings", `{"wake":{"when":"within"},"sessionWake":{"quiet-otter":{"when":"never"}},"busy":"whole","mode":"dnd","filesSet":["sendFiles","receiveFiles"]}`)
			a.stop()

			b, err := os.ReadFile(settings)
			if err != nil {
				t.Fatal(err)
			}
			spoiled := tc.spoil(t, b)
			if err := os.WriteFile(settings, spoiled, 0o600); err != nil {
				t.Fatal(err)
			}
			if b, err = os.ReadFile(record); err != nil {
				t.Fatal(err)
			}
			// Write 3 is a newer release's.
			b = withField(t, b, "seq", `3`)
			b = withField(t, b, "settings", `{"wake":{"when":"someday"},"sendFiles":true,"receiveFiles":true}`)
			b = withField(t, b, "set", `{"sendFiles":1,"receiveFiles":2,"wake":3}`)
			if err := os.WriteFile(record, b, 0o600); err != nil {
				t.Fatal(err)
			}

			for _, when := range []string{"a start", "another start"} {
				a.start()
				p = a.page()
				if s := settingsOf(t, p); s.SendFiles || s.ReceiveFiles {
					t.Errorf("after %s: sending %v, receiving %v; want both off", when, s.SendFiles, s.ReceiveFiles)
				}
				if got, err := os.ReadFile(settings); err != nil || string(got) != string(spoiled) {
					t.Errorf("after %s, settings.json is %q (%v), want it as it was: %q", when, got, err, spoiled)
				}
				if when == "a start" {
					a.stop()
				}
			}

			put("/api/settings/all", `{"busy":"whole"}`)
			if s := settingsOf(t, p); s.Busy != web.BusyWhole || s.SendFiles || s.ReceiveFiles {
				t.Errorf("after a later change to busy: %+v, want it taken and files still off", s)
			}
			a.restart()
			p = a.page()
			if s := settingsOf(t, p); s.Busy != web.BusyWhole || s.SendFiles || s.ReceiveFiles {
				t.Errorf("after a restart with the saved file: %+v, want busy whole and files still off", s)
			}

			a.stop()
			if err := os.Remove(settings); err != nil {
				t.Fatal(err)
			}
			a.start()
			p = a.page()
			if s := settingsOf(t, p); s.Busy != web.BusyWhole || !s.SendFiles || !s.ReceiveFiles {
				t.Errorf("with no settings.json: %+v, want everything in the record", s)
			}
		})
	}
}

// With no record at the start either, the first change on All repos is a later one, and is taken.
func TestAllReposFirstChangeAfterASettingsFileItCannotUse(t *testing.T) {
	t.Parallel()
	const unusable = `{"wake":{"when":"someday"},"busy":"whole"}`
	a := newDeviceWith(t, newRemote(t), func(d *device) { d.clones, d.filesOff = t.TempDir(), true })
	settings := filepath.Join(a.gitDir, brand.StateDir, "settings.json")
	a.stop()
	if err := os.WriteFile(settings, []byte(unusable), 0o600); err != nil {
		t.Fatal(err)
	}
	a.start()
	p := a.page()
	if got, err := os.ReadFile(settings); err != nil || string(got) != unusable {
		t.Errorf("after a start, settings.json is %q (%v), want it as it was", got, err)
	}
	if code, body := p.call("PUT", "/api/settings/all", p.token, `{"sendFiles":true}`); code != http.StatusOK {
		t.Fatalf("PUT /api/settings/all: %d %s", code, body)
	}
	if s := settingsOf(t, p); !s.SendFiles || s.ReceiveFiles {
		t.Errorf("after the first change: sending %v, receiving %v; want sending alone on", s.SendFiles, s.ReceiveFiles)
	}
}

// After a settings.json the daemon can't use, files turned on again on All repos are the person's
// alone, as the agents are refused them there and after a restart, until Agents too is turned on,
// which works though the record may have it on already (Opus's review of 6c98d6f0).
func TestAllReposKeepsFilesFromAgentsAfterASettingsFileItCannotUse(t *testing.T) {
	t.Parallel()
	const none = "  files: sends none (Send files is off for agents here), takes none from other devices (Receive files is off for agents here)\n"
	const both = "  files: sends them, takes them\n"
	for name, record := range map[string]string{
		"no record":                  "",
		"a record with agents off":   `{"sendFiles":true,"receiveFiles":true,"agentsSendOff":true,"agentsReceiveOff":true}`,
		"a record with agents on":    `{"sendFiles":true,"receiveFiles":true,"agentsSendOff":false,"agentsReceiveOff":false}`,
		"a record of the mains only": `{"sendFiles":true,"receiveFiles":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newDeviceWith(t, newRemote(t), func(d *device) { d.clones, d.filesOff = t.TempDir(), true })
			put := func(body string) {
				t.Helper()
				p := a.page()
				if code, got := p.call("PUT", "/api/settings/all", p.token, body); code != http.StatusOK {
					t.Fatalf("PUT /api/settings/all %s: %d %s", body, code, got)
				}
			}
			if record != "" {
				put(record)
			}
			a.stop()
			if err := os.WriteFile(filepath.Join(a.gitDir, brand.StateDir, "settings.json"), []byte(`{"wake":{"when":"someday"}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			a.start()
			me, _ := a.session("aaaaaa", "")

			file := writeFile(t, "notes.txt", []byte("run notes"))
			check := func(when string, files, agents bool) {
				t.Helper()
				s := settingsOf(t, a.page())
				if s.SendFiles != files || s.ReceiveFiles != files || s.AgentsSendOff == agents || s.AgentsReceiveOff == agents {
					t.Errorf("%s: %+v, want files on %v, and the agents' %v", when, s, files, agents)
				}
				want := none
				if agents {
					want = both
				}
				lookupShows(t, a, "aaaaaa", a.named(me), want)
				r := a.do(proto.Request{Op: proto.OpSend, Session: "aaaaaa", To: "*", Subject: "notes", Files: []string{file}})
				if refused := strings.Contains(r.Error, "sending files is off for agents"); refused == agents || agents && r.Error != "" {
					t.Errorf("%s, an agent's send with a file: %q, want it refused: %v", when, r.Error, !agents)
				}
			}
			check("at the start", false, false)
			put(`{"sendFiles":true}`)
			put(`{"receiveFiles":true}`)
			check("with files on again", true, false)
			a.restart()
			a.session("aaaaaa", "")
			check("with files on again, after a restart", true, false)
			put(`{"agentsSendOff":false}`)
			put(`{"agentsReceiveOff":false}`)
			check("with Agents too on", true, true)
			a.restart()
			a.session("aaaaaa", "")
			check("with Agents too on, after a restart", true, true)
		})
	}
}

// withField is the JSON object b with the field name set to value.
func withField(t *testing.T, b []byte, name, value string) []byte {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	m[name] = json.RawMessage(value)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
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
