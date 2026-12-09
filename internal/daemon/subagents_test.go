package daemon_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/t3db"
	"github.com/a-Fig/murmur/internal/tags"
	"github.com/a-Fig/murmur/internal/title"
)

// Subagents stay off the Murmur mesh unless both the repo policy (on by default) and the device's
// own setting (off by default) allow them. When both are on, subagents join the mesh, can send and
// receive, and automatically carry the derived `subagent` tag (#1499).
func TestSubagentSettingsAndTag(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	exe, _ := useFakeT3(t)
	state := &fakeThreads{st: map[string]t3db.State{
		"thread-boss": {},
		"thread-kid":  {Parent: "thread-boss"},
	}}
	// a is the mesh owner; b is a teammate running a parent session and subagents.
	a := newDevice(t, remote)
	b := newDeviceWith(t, remote, func(d *device) {
		d.threadState = state.read
		d.codexLineage = (&fakeCodex{lin: map[string]title.Lineage{}}).read
	})
	pa, pb := a.page(), b.page()
	eventually(t, "both devices verify the mesh owner", func() bool {
		sa, sb := pa.state(), pb.state()
		return sa.OwnsMesh && !sa.RepoSubagentsOff && sb.MeshOwner != "" && !sb.RepoSubagentsOff && !sb.AllowSubagents
	})

	alice, _ := a.session("aaaaaa", "")
	aliceName := a.named(alice)
	boss, _ := b.agentSession("bbbbbb", "claude-code in T3", 100, proto.Route{T3CLI: exe, T3Thread: "thread-boss"})
	bossName := b.named(boss)
	t3Kid, _ := b.agentSession("cccccc", "claude-code in T3", 101, proto.Route{T3CLI: exe, T3Thread: "thread-kid"})
	codexKidRoute := codexIn("th-codex-kid")
	codexKidRoute.Child, codexKidRoute.ParentNative = true, "th-codex-main"
	codexKid, _ := b.agentSession("dddddd", "codex", 102, codexKidRoute)
	// Include T3CLI on piKid (simulating an inherited T3CODE_CLI_PATH without a T3 thread) to ensure
	// Pi children still respect the repo switch and carry the subagent tag.
	piKid, _ := b.agentSession("eeeeee", "pi", 103, proto.Route{T3CLI: exe, Native: "/s/pi-kid.jsonl", Child: true})
	hermesKid, _ := b.agentSession("ffffff", "hermes", 104, proto.Route{Native: "hermes:kid-1", Child: true, ParentNative: "hermes:main-1"})

	eventually(t, "parent and alice see each other", func() bool {
		return a.seesSession(boss) && b.seesSession(alice)
	})

	// With defaults (repo on, device off), none of the subagents is listed in who (not even to
	// itself), sends are refused naming the device setting, and OpSubagents says false.
	for _, kid := range []struct{ id, addr string }{
		{"cccccc", t3Kid}, {"dddddd", codexKid}, {"eeeeee", piKid}, {"ffffff", hermesKid},
	} {
		if a.listsSession(kid.addr) || b.listsSession(kid.addr) {
			t.Errorf("default settings: who lists subagent %s", kid.addr)
		}
		who := b.do(proto.Request{Op: proto.OpWho, Session: kid.id})
		if !who.OK || who.Self != "" || !strings.Contains(who.Note, "subagents are off on Murmur for this device") {
			t.Errorf("kept-off subagent %s who: ok=%v self=%q note=%q", kid.id, who.OK, who.Self, who.Note)
		}
		for _, dev := range who.Devices {
			for _, s := range dev.Sessions {
				if s.Addr == kid.addr {
					t.Errorf("kept-off subagent %s listed itself in who", kid.addr)
				}
			}
		}
		inbox := b.do(proto.Request{Op: proto.OpInbox, Session: kid.id})
		if !inbox.OK || len(inbox.Messages) != 0 || !strings.Contains(inbox.Note, "Do not keep trying") {
			t.Errorf("kept-off subagent %s inbox: ok=%v msgs=%d note=%q", kid.id, inbox.OK, len(inbox.Messages), inbox.Note)
		}
		send := b.trySend(kid.id, aliceName, "hi from kid")
		if send.OK || !strings.Contains(send.Error, "subagents are off on Murmur for this device") || !strings.Contains(send.Error, "Do not keep trying") {
			t.Errorf("kept-off subagent %s send: ok=%v err=%q", kid.id, send.OK, send.Error)
		}
		look := b.do(proto.Request{Op: proto.OpLookup, Session: kid.id, Name: aliceName})
		if look.OK || !strings.Contains(look.Error, "subagents are off on Murmur for this device") {
			t.Errorf("kept-off subagent %s lookup: ok=%v err=%q", kid.id, look.OK, look.Error)
		}
	}
	if resp := b.trySend("cccccc", aliceName, "hi"); resp.OK || !strings.Contains(resp.Error, bossName) {
		t.Errorf("T3 delegate refusal didn't name parent %s: %q", bossName, resp.Error)
	}
	if check := b.do(proto.Request{Op: proto.OpSubagents, Subagent: true}); !check.OK || check.SubagentsAllowed || !strings.Contains(check.Note, "Subagents are off on Murmur for this device") {
		t.Errorf("OpSubagents default: %+v", check)
	}

	// Turn on device setting via Settings API: all subagents join the mesh, get names, carry the
	// derived `subagent` tag, and can send and receive.
	if code, body := pb.call("PUT", "/api/settings", pb.token, `{"wake":{"when":"within"},"busy":"subject","allowSubagents":true,"filesSet":["allowSubagents"],"set":[]}`); code != http.StatusOK {
		t.Fatalf("enable device subagents: %d %s", code, body)
	}
	if check := b.do(proto.Request{Op: proto.OpSubagents, Subagent: true}); !check.OK || !check.SubagentsAllowed {
		t.Errorf("OpSubagents after device on: %+v", check)
	}
	eventually(t, "subagents join the mesh on both devices with subagent tag", func() bool {
		for _, addr := range []string{t3Kid, codexKid, piKid, hermesKid} {
			if !a.seesSession(addr) || !b.listsSession(addr) {
				return false
			}
		}
		return true
	})

	// Check derived `subagent` tag on both devices, filterable via `who subagent` and `who -subagent`,
	// and verify the subagent itself cannot remove the `subagent` tag.
	hasSubagentTag := func(d *device, addr string) bool {
		for _, dev := range d.do(proto.Request{Op: proto.OpWho}).Devices {
			for _, s := range dev.Sessions {
				if s.Addr == addr {
					for _, tg := range s.Tags {
						if tg.Name == tags.Subagent && tg.Src == tags.SrcDerived {
							return true
						}
					}
				}
			}
		}
		return false
	}
	for _, addr := range []string{t3Kid, codexKid, piKid, hermesKid} {
		if !hasSubagentTag(b, addr) {
			t.Errorf("local who missing derived subagent tag on %s", addr)
		}
		if !hasSubagentTag(a, addr) {
			t.Errorf("peer who missing derived subagent tag on %s", addr)
		}
	}
	if hasSubagentTag(b, boss) {
		t.Errorf("parent session %s unexpectedly has subagent tag", boss)
	}
	subOnly := a.do(proto.Request{Op: proto.OpWho, Tags: []string{tags.Subagent}})
	noSub := a.do(proto.Request{Op: proto.OpWho, Tags: []string{"-" + tags.Subagent}})
	countAddr := func(resp proto.Response, addr string) bool {
		for _, dev := range resp.Devices {
			for _, s := range dev.Sessions {
				if s.Addr == addr {
					return true
				}
			}
		}
		return false
	}
	if !countAddr(subOnly, t3Kid) || countAddr(subOnly, boss) {
		t.Errorf("who subagent: t3Kid=%v boss=%v", countAddr(subOnly, t3Kid), countAddr(subOnly, boss))
	}
	if countAddr(noSub, t3Kid) || !countAddr(noSub, boss) {
		t.Errorf("who -subagent: t3Kid=%v boss=%v", countAddr(noSub, t3Kid), countAddr(noSub, boss))
	}
	// Subagent cannot remove its own reserved subagent tag, a regular session cannot add it, and
	// filling up to MaxPerSession self-tags does not crowd out the subagent tag.
	if resp := b.do(proto.Request{Op: proto.OpTags, Session: "cccccc", Remove: []string{tags.Subagent}}); resp.OK {
		t.Errorf("subagent removing reserved subagent tag unexpectedly succeeded: %+v", resp)
	}
	if resp := b.do(proto.Request{Op: proto.OpTags, Session: "bbbbbb", Add: []string{tags.Subagent}}); resp.OK {
		t.Errorf("regular session adding reserved subagent tag unexpectedly succeeded: %+v", resp)
	}
	many := make([]string, tags.MaxPerSession)
	for i := range many {
		many[i] = "tag-" + string(rune('a'+i))
	}
	if resp := b.do(proto.Request{Op: proto.OpTags, Session: "cccccc", Add: many}); !resp.OK || !tags.Has(resp.Tags, tags.Subagent) {
		t.Errorf("subagent tag crowded out by %d self-tags: %+v", len(many), resp)
	}

	// Subagent can now send to Alice, and Alice receives it and can reply!
	t3KidName := b.named(t3Kid)
	a.nameIs(t3Kid, t3KidName)
	if resp := b.trySend("cccccc", aliceName, "hello from subagent"); !resp.OK {
		t.Fatalf("allowed subagent send failed: %s", resp.Error)
	}
	eventually(t, "alice receives message from subagent", func() bool {
		msgs := a.do(proto.Request{Op: proto.OpInbox, Session: "aaaaaa"}).Messages
		for _, m := range msgs {
			if m.Subject == "hello from subagent" && m.From == t3Kid {
				return true
			}
		}
		return false
	})
	if resp := a.trySend("aaaaaa", t3KidName, "reply to subagent"); !resp.OK {
		t.Fatalf("alice reply to allowed subagent failed: %s", resp.Error)
	}
	eventually(t, "subagent receives alice's reply", func() bool {
		msgs := b.do(proto.Request{Op: proto.OpInbox, Session: "cccccc"}).Messages
		for _, m := range msgs {
			if m.Subject == "reply to subagent" {
				return true
			}
		}
		return false
	})

	// Changing an unrelated repo policy (allowFiles) must not clear an allowed subagent's unread inbox.
	if resp := a.trySend("aaaaaa", t3KidName, "survives unrelated policy"); !resp.OK {
		t.Fatalf("alice second send to subagent failed: %s", resp.Error)
	}
	eventually(t, "message queued on b before unrelated policy change", func() bool {
		return logHas(b, "survives unrelated policy")
	})
	if code, body := pa.call("PATCH", "/api/repo-policy", pa.token, `{"allowFiles":false}`); code != http.StatusNoContent {
		t.Fatalf("owner disable repo files: %d %s", code, body)
	}
	eventually(t, "b syncs allowFiles=false", func() bool {
		return pb.state().RepoFilesOff
	})
	msgs := b.do(proto.Request{Op: proto.OpInbox, Session: "cccccc"}).Messages
	found := false
	for _, m := range msgs {
		if m.Subject == "survives unrelated policy" {
			found = true
		}
	}
	if !found {
		t.Errorf("unrelated repo policy change erased allowed subagent's unread inbox: %+v", msgs)
	}

	// Non-owner cannot change the repo subagents policy.
	if code, _ := pb.call("PATCH", "/api/repo-policy", pb.token, `{"allowSubagents":false}`); code != http.StatusConflict {
		t.Errorf("non-owner PATCH allowSubagents: %d, want 409", code)
	}

	// Owner turns off repo policy: subagents leave the mesh even though b's device setting is on.
	if code, body := pa.call("PATCH", "/api/repo-policy", pa.token, `{"allowSubagents":false}`); code != http.StatusNoContent {
		t.Fatalf("owner disable repo subagents: %d %s", code, body)
	}
	eventually(t, "b syncs repo policy off and takes subagents off the mesh", func() bool {
		return pb.state().RepoSubagentsOff && !b.listsSession(t3Kid) && !a.listsSession(t3Kid)
	})
	if send := b.trySend("cccccc", aliceName, "blocked by repo"); send.OK || !strings.Contains(send.Error, "mesh owner turned off subagents") {
		t.Errorf("repo-off refusal: ok=%v err=%q", send.OK, send.Error)
	}
	if check := b.do(proto.Request{Op: proto.OpSubagents, Subagent: true}); !check.OK || check.SubagentsAllowed || !strings.Contains(check.Note, "mesh owner turned off subagents") {
		t.Errorf("OpSubagents when repo off: %+v", check)
	}
	// Parent session keeps working as usual.
	if resp := b.trySend("bbbbbb", aliceName, "parent still works"); !resp.OK {
		t.Errorf("parent send while repo subagents off: %s", resp.Error)
	}

	// Owner turns repo policy back on via OpRepoMode (CLI): subagents return to the mesh on b.
	on := true
	if resp := a.do(proto.Request{Op: proto.OpRepoMode, AllowSubagents: &on}); !resp.OK || !strings.Contains(resp.Note, "on") {
		t.Fatalf("OpRepoMode AllowSubagents=true: %+v", resp)
	}
	eventually(t, "subagent returns once repo policy is back on", func() bool {
		return !pb.state().RepoSubagentsOff && b.listsSession(t3Kid) && a.seesSession(t3Kid) && hasSubagentTag(a, t3Kid)
	})

	// Turn device setting off via OpSubagents (CLI): subagents leave again.
	off := false
	if resp := b.do(proto.Request{Op: proto.OpSubagents, AllowSubagents: &off}); !resp.OK || resp.SubagentsAllowed {
		t.Fatalf("OpSubagents AllowSubagents=false: %+v", resp)
	}
	eventually(t, "subagent leaves once device setting is off", func() bool {
		return !pb.state().AllowSubagents && !b.listsSession(t3Kid) && !a.listsSession(t3Kid)
	})
}

// All repos propagates allowSubagents across clones (#816, #1499).
func TestAllReposSubagentsSetting(t *testing.T) {
	t.Parallel()
	clonesDir := t.TempDir()
	a := newDeviceWith(t, newRemote(t), func(d *device) { d.clones = clonesDir })
	b := newDeviceWith(t, newRemote(t), func(d *device) { d.clones = clonesDir })
	pa, pb := a.page(), b.page()

	if code, body := pa.call("PUT", "/api/settings/all", pa.token, `{"allowSubagents":true}`); code != http.StatusOK {
		t.Fatalf("PUT /api/settings/all allowSubagents=true: %d %s", code, body)
	}
	if !settingsOf(t, pa).AllowSubagents || !pa.state().AllowSubagents {
		t.Fatalf("clone a did not take allowSubagents=true at once")
	}
	eventually(t, "clone b takes allowSubagents=true from All repos", func() bool {
		return settingsOf(t, pb).AllowSubagents && pb.state().AllowSubagents
	})

	// A save of wake alone on b must not clobber allowSubagents.
	if code, body := pb.call("PUT", "/api/settings", pb.token, `{"wake":{"when":"always"},"busy":"subject","set":["wake"]}`); code != http.StatusOK {
		t.Fatalf("PUT /api/settings wake: %d %s", code, body)
	}
	if !settingsOf(t, pb).AllowSubagents {
		t.Fatalf("saving wake clobbered allowSubagents on b")
	}

	// Turning it off in All repos reaches b too.
	if code, body := pa.call("PUT", "/api/settings/all", pa.token, `{"allowSubagents":false}`); code != http.StatusOK {
		t.Fatalf("PUT /api/settings/all allowSubagents=false: %d %s", code, body)
	}
	eventually(t, "clone b takes allowSubagents=false from All repos", func() bool {
		return !settingsOf(t, pb).AllowSubagents && !pb.state().AllowSubagents
	})
	_ = context.Background()
}
