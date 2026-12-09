package daemon_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/setup"
	"github.com/a-Fig/murmur/internal/web"
)

// setAllRepos saves a change on the All repos tab of d's page.
func setAllRepos(t *testing.T, d *device, change string) {
	t.Helper()
	p := d.page()
	if code, body := p.call("PUT", "/api/settings/all", p.token, change); code != http.StatusOK {
		t.Fatalf("PUT /api/settings/all %s: %d %s", change, code, body)
	}
}

// sendLog sends a file of that name, holding its name, from a's session aaaaaa to b's bbbbbb, at
// the address to, and waits until its message is in b's inbox, where it stays.
func sendLog(t *testing.T, a, b *device, to, name string) {
	t.Helper()
	eventually(t, "a to see "+to, func() bool { return a.seesSession(to) })
	if r := a.do(proto.Request{Op: proto.OpSend, Session: "aaaaaa", To: to, Subject: name,
		Files: []string{writeFile(t, name, []byte(name))}}); r.Error != "" {
		t.Fatalf("sending %s: %+v", name, r)
	}
	eventually(t, "b to be told of "+name, func() bool {
		return slices.ContainsFunc(b.do(proto.Request{Op: proto.OpNotices, Session: "bbbbbb"}).Messages,
			func(m proto.MessageView) bool { return m.Subject == name })
	})
}

// savedLogs is where the files of that name are saved on d.
func savedLogs(t *testing.T, d *device, name string) []string {
	t.Helper()
	got, err := filepath.Glob(filepath.Join(d.gitDir, brand.StateDir, "files", "*", name))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// fetchedLog waits until the file of that name is fetched to d, and returns its path.
func fetchedLog(t *testing.T, d *device, name string) string {
	t.Helper()
	var got []string
	eventually(t, name+" to be fetched", func() bool { got = savedLogs(t, d, name); return len(got) == 1 })
	return got[0]
}

// checkLog reads b's one message and checks that it gives path as its file's, and what is there.
func checkLog(t *testing.T, b *device, name, path string) {
	t.Helper()
	m := inboxMessage(t, b, "bbbbbb")
	if len(m.FilesKept) != 0 || len(m.Files) != 1 || m.Files[0].Name != name || m.Files[0].Path != path || m.Files[0].Fetching {
		t.Fatalf("the message's Files %+v, FilesKept %+v; want %s at %s", m.Files, m.FilesKept, name, path)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != name {
		t.Errorf("%s holds %q (%v), want %q", path, got, err, name)
	}
}

// checkNotSentFor checks, with d stopped, that the files of that name aren't here, and that d was
// fetching none. Its one message must be in session bbbbbb's inbox still, and not be marked as
// fetched. The state is saved as files are sent for and as their fetch ends, so this needs no wait.
func checkNotSentFor(t *testing.T, d *device, when, name string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(d.gitDir, brand.StateDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Inbox     map[string][]struct{ FilesDone bool }
		FilesWait map[string]json.RawMessage
	}
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	if box := st.Inbox["bbbbbb"]; len(box) != 1 || box[0].FilesDone || len(st.FilesWait) != 0 {
		t.Errorf("%s: the inbox %+v, and %d messages whose files are being fetched; want one message, its files not sent for", when, box, len(st.FilesWait))
	}
	if got := savedLogs(t, d, name); len(got) != 0 {
		t.Errorf("%s, %s was fetched: %v", when, name, got)
	}
}

// A message that came while Receive files was off has its files fetched once the switch goes on
// before the session reads it, and then gives their paths (#1316). Before, it listed them with no
// path for good: it had been queued at once, with no fetch, and nothing fetched them after. That
// is so whether the switch goes on in the repo or in All repos, however the change reaches the
// repo; and a daemon that starts with it on fetches them, as a daemon from before #1316 left such a
// message for good. Its switches are read after the first look at the inboxes, which refused
// everything.
func TestReceiveFilesTurnedOnFetchesWhatCameWithoutThem(t *testing.T) {
	t.Parallel()
	const on = `{"receiveFiles":true}`
	for _, tc := range []struct {
		name string
		// allRepos gives b a clone beside it, other, that shares its All repos settings.
		allRepos bool
		turnOn   func(t *testing.T, b, other *device)
	}{
		{"from the repo's page", false, func(t *testing.T, b, _ *device) {
			pb := b.page()
			if code, body := pb.call("PUT", "/api/settings", pb.token,
				`{"wake":{"when":"within"},"receiveFiles":true,"agentsReceiveOff":false,"filesSet":["receiveFiles","agentsReceiveOff"]}`); code != 200 {
				t.Fatalf("turning Receive files on: %d %s", code, body)
			}
		}},
		{"in the repo's settings at its daemon's start", false, func(t *testing.T, b, _ *device) {
			b.stop()
			settings := filepath.Join(b.gitDir, brand.StateDir, "settings.json")
			if err := os.WriteFile(settings, []byte(`{"sendFiles":true,"receiveFiles":true}`), 0o600); err != nil {
				t.Fatal(err)
			}
			checkNotSentFor(t, b, "before the start", "build.log")
			b.start()
			b.session("bbbbbb", "")
		}},
		{"from its own All repos page", true, func(t *testing.T, b, other *device) { setAllRepos(t, b, on) }},
		{"from another clone's All repos page", true, func(t *testing.T, b, other *device) { setAllRepos(t, other, on) }},
		{"in All repos at its daemon's start", true, func(t *testing.T, b, other *device) {
			b.stop()
			setAllRepos(t, other, on)
			checkNotSentFor(t, b, "before the start", "build.log")
			b.start()
			if s := settingsOf(t, b.page()); !s.ReceiveFiles {
				t.Errorf("once the page is served: %+v, want Receive files on", s)
			}
			b.session("bbbbbb", "")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			remote, dir := newRemote(t), t.TempDir()
			a := newDevice(t, remote)
			var b, other *device
			if tc.allRepos {
				b = newDeviceWith(t, remote, func(d *device) { d.clones, d.filesOff = dir, true })
				other = newDeviceWith(t, newRemote(t), func(d *device) { d.clones, d.filesOff = dir, true })
			} else {
				b = newDeviceWith(t, remote, func(d *device) { d.filesOff = true })
			}
			a.session("aaaaaa", "")
			bob, _ := b.session("bbbbbb", "")
			sendLog(t, a, b, bob, "build.log")
			tc.turnOn(t, b, other)
			checkLog(t, b, "build.log", fetchedLog(t, b, "build.log"))
		})
	}
}

// With Agents too off, Receive files turned on in All repos fetches nothing for the agents, then or
// at a start. Agents too turned on there does. It is the same after a settings.json the daemon
// can't use, which turns Agents too off.
func TestAllReposFetchesWhatCameForAgentsOnceAgentsTooIsOn(t *testing.T) {
	t.Parallel()
	for name, settings := range map[string]string{
		"Agents too off":                       `{"agentsReceiveOff":true}`,
		"a settings.json the daemon can't use": `{"wake":{"when":"someday"},"receiveFiles":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			remote := newRemote(t)
			a := newDevice(t, remote)
			b := newDeviceWith(t, remote, func(d *device) { d.clones, d.files = t.TempDir(), settings })
			a.session("aaaaaa", "")
			bob, _ := b.session("bbbbbb", "")
			sendLog(t, a, b, bob, "build.log")

			setAllRepos(t, b, `{"receiveFiles":true}`)
			for _, when := range []string{"with Receive files on", "with Receive files on, after a restart"} {
				if s := settingsOf(t, b.page()); !s.ReceiveFiles || !s.AgentsReceiveOff {
					t.Errorf("%s: %+v, want Receive files on and the agents' off", when, s)
				}
				b.stop()
				checkNotSentFor(t, b, when, "build.log")
				b.start()
			}
			b.session("bbbbbb", "")

			setAllRepos(t, b, `{"agentsReceiveOff":false}`)
			checkLog(t, b, "build.log", fetchedLog(t, b, "build.log"))
		})
	}
}

// Files that Receive files in All repos fetched aren't fetched again by picking On again, or by Off
// and then On, though they have been deleted since and their message is still in the inbox.
func TestAllReposFetchesWhatCameWithoutThemOnce(t *testing.T) {
	t.Parallel()
	const on, off = `{"receiveFiles":true}`, `{"receiveFiles":false}`
	remote := newRemote(t)
	a := newDevice(t, remote)
	b := newDeviceWith(t, remote, func(d *device) { d.clones, d.filesOff = t.TempDir(), true })
	a.session("aaaaaa", "")
	bob, _ := b.session("bbbbbb", "")
	sendLog(t, a, b, bob, "first.log")
	setAllRepos(t, b, on)
	first := fetchedLog(t, b, "first.log")
	// Files are fetched for one message at a time, and this one is queued once its own are here: by
	// then the first message's fetch has ended, and not only saved the file.
	sendLog(t, a, b, bob, "between.log")
	if err := os.RemoveAll(filepath.Dir(first)); err != nil {
		t.Fatal(err)
	}

	setAllRepos(t, b, on)
	setAllRepos(t, b, off)
	// One that comes meanwhile is fetched, so Off and On did what they do.
	sendLog(t, a, b, bob, "second.log")
	setAllRepos(t, b, on)
	fetchedLog(t, b, "second.log")
	sendLog(t, a, b, bob, "last.log") // as above: the second's fetch has ended

	b.stop()
	raw, err := os.ReadFile(filepath.Join(b.gitDir, brand.StateDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Inbox map[string][]struct {
			Event     struct{ Subject string }
			FilesDone bool
		}
		FilesWait map[string]json.RawMessage
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	if box := st.Inbox["bbbbbb"]; len(box) != 4 || box[0].Event.Subject != "first.log" || !box[0].FilesDone {
		t.Errorf("the inbox: %+v; want four messages, the first one's files fetched", box)
	}
	if len(st.FilesWait) != 0 {
		t.Errorf("%d messages' files are being fetched, want none", len(st.FilesWait))
	}
	if got := savedLogs(t, b, "first.log"); len(got) != 0 {
		t.Errorf("first.log was fetched again after it was deleted: %v", got)
	}
}

// A repo joined later takes every setting in All repos, the file switches and Agents too included
// (Tyler, 2026-11-28), and keeps them over a restart.
func TestAllReposSettingsAllReachARepoJoinedLater(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ change, lookup string }{
		"sending on, with the agents": {
			`{"wake":{"when":"never"},"busy":"whole","sendFiles":true,"receiveFiles":false,"agentsSendOff":false,"agentsReceiveOff":true,"allowSubagents":true}`,
			"  files: sends them, takes none from other devices (Receive files is off for agents here)\n"},
		"receiving on, with the agents": {
			`{"wake":{"when":"within","minutes":42},"busy":"whole","sendFiles":false,"receiveFiles":true,"agentsSendOff":true,"agentsReceiveOff":false,"allowSubagents":false}`,
			"  files: sends none (Send files is off for agents here), takes them\n"},
		"both on, without the agents": {
			`{"wake":{"when":"always"},"busy":"whole","sendFiles":true,"receiveFiles":true,"agentsSendOff":true,"agentsReceiveOff":true,"allowSubagents":true}`,
			"  files: sends none (Send files is off for agents here), takes none from other devices (Receive files is off for agents here)\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var want web.AllRepos
			if err := json.Unmarshal([]byte(tc.change), &want); err != nil {
				t.Fatal(err)
			}
			for v, i := reflect.ValueOf(want), 0; i < v.NumField(); i++ {
				if v.Field(i).IsNil() {
					t.Fatalf("this test sets no %s, and should set them all", v.Type().Field(i).Name)
				}
			}
			dir := t.TempDir()
			other := newDeviceWith(t, newRemote(t), func(d *device) { d.clones, d.filesOff = dir, true })
			setAllRepos(t, other, tc.change)

			joined := newDeviceWith(t, newRemote(t), func(d *device) { d.clones, d.filesOff = dir, true })
			for _, when := range []string{"once joined", "after a restart"} {
				if when == "after a restart" {
					joined.restart()
				}
				p := joined.page()
				_, body := p.call("GET", "/api/settings", p.token, "")
				var got web.AllRepos // the repo's settings have the same names
				if err := json.Unmarshal([]byte(body), &got); err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("%s: %s (%v), want %s", when, body, err, tc.change)
				}
				me, _ := joined.session("bbbbbb", "")
				lookupShows(t, joined, "bbbbbb", joined.named(me), tc.lookup)
			}
		})
	}
}

// The mesh owner's Allow files wins in a repo joined later too: with files on for everyone in All
// repos, none goes out or is shown there until the owner allows files.
func TestAllReposFilesInARepoJoinedLaterFollowTheOwnersPolicy(t *testing.T) {
	t.Parallel()
	remote, dir := newRemote(t), t.TempDir()
	clone := filepath.Join(t.TempDir(), "owner")
	git(t, filepath.Dir(clone), "clone", "-q", remote, clone)
	if _, err := setup.RefsOnly(t.Context(), clone); err != nil {
		t.Fatal(err)
	}
	a := &device{t: t, gitDir: filepath.Join(clone, ".git"), stale: testStale, poll: 100 * time.Millisecond}
	a.start()
	mate := newDevice(t, remote)
	pa := a.page()
	pa.choose("ada-lovelace")
	a.session("aaaaaa", "")
	mate.session("cccccc", "")
	file := writeFile(t, "notes.txt", []byte("run notes"))
	eventually(t, "a file to be sent before the policy", func() bool {
		return mate.do(proto.Request{Op: proto.OpSend, Session: "cccccc", To: "ada-lovelace", Subject: "earlier notes", Files: []string{file}}).Error == ""
	})
	setPolicy(t, pa, `{"allowFiles":false}`)

	other := newDeviceWith(t, newRemote(t), func(d *device) { d.clones, d.filesOff = dir, true })
	setAllRepos(t, other, `{"sendFiles":true,"receiveFiles":true,"agentsSendOff":false,"agentsReceiveOff":false}`)
	joined := newDeviceWith(t, remote, func(d *device) { d.clones, d.filesOff = dir, true })
	p := joined.page()
	p.choose("grace-hopper")
	bob, _ := joined.session("bbbbbb", "")
	eventually(t, "the joined repo to have the owner's policy", func() bool { return p.state().RepoFilesOff })
	if s := settingsOf(t, p); !s.SendFiles || !s.ReceiveFiles || s.AgentsSendOff || s.AgentsReceiveOff {
		t.Errorf("under the policy: %+v, want All repos's choices kept", s)
	}
	lookupShows(t, joined, "bbbbbb", joined.named(bob), "  files: the mesh owner has turned off file transfers for this repo\n")
	const refused = "mesh owner has turned off file transfers"
	send := proto.Request{Op: proto.OpSend, Session: "bbbbbb", To: "ada-lovelace", Subject: "notes", Files: []string{file}}
	if r := joined.do(send); !strings.Contains(r.Error, refused) {
		t.Errorf("an agent's file: %+v, want it refused by the policy", r)
	}
	if code, body := p.sendFiles("ada-lovelace", "notes", web.Upload{Name: "notes.txt", Data: []byte("run notes")}); code == http.StatusOK || !strings.Contains(body, refused) {
		t.Errorf("a person's file: %d %s, want it refused by the policy", code, body)
	}
	var earlier web.Message
	eventually(t, "the joined repo to show the earlier message", func() (ok bool) {
		earlier, ok = p.messageWith("earlier notes")
		return ok
	})
	open := func() (int, string) { return p.call("GET", "/api/file?id="+earlier.ID+"&i=0", p.token, "") }
	if code, body := open(); code != http.StatusNotFound {
		t.Errorf("a file sent before: %d %s, want it not given under the policy", code, body)
	}

	setPolicy(t, pa, `{"allowFiles":true}`)
	eventually(t, "the joined repo to have the new policy", func() bool { return !p.state().RepoFilesOff })
	if r := joined.do(send); r.Error != "" {
		t.Errorf("with files allowed, an agent's file: %+v, want it sent", r)
	}
	if code, body := open(); code != http.StatusOK || body != "run notes" {
		t.Errorf("with files allowed, the file sent before: %d %q, want it", code, body)
	}
	sendLog(t, a, joined, bob, "build.log")
	checkLog(t, joined, "build.log", fetchedLog(t, joined, "build.log"))
}

// setPolicy has the owner's page change the repo policy. A busy machine can run the change's sync
// past the page's time for it, which says nothing about the change, so a timeout is asked again: a
// change already made is made again as nothing.
func setPolicy(t *testing.T, p *page, body string) {
	t.Helper()
	var code int
	var resp string
	eventually(t, "the owner's policy change "+body, func() bool {
		code, resp = p.call("PATCH", "/api/repo-policy", p.token, body)
		if code != http.StatusNoContent && !strings.Contains(resp, "deadline exceeded") {
			t.Fatalf("the owner's policy change %s: %d %s", body, code, resp)
		}
		return code == http.StatusNoContent
	})
}
