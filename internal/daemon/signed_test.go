package daemon_test

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/daemon"
	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/web"
)

// Signed messages (#1430, encryption.md "Signed events"): while the owner's policy requires them, a
// reader takes from a device's log only what the device sealed there, and unsealed events up to the
// log's tip the policy recorded when the setting went on. These tests run whole daemons on real git,
// and write the rest by hand, as anyone who can push could.

// signedDevice is a device whose mesh, if it makes one, requires signed messages.
func signedDevice(t *testing.T, remote, signing string) *device {
	t.Helper()
	return newDeviceWith(t, remote, func(d *device) { d.signing = signing })
}

// commitOn writes msg on ref on the remote as a commit with parents (none: on the ref's tip), and
// returns it. The ref's device may write at the same moment, so a push that loses is made again.
// On the tip, the push is leased to the tip it was built on: a daemon writes in the background, as
// the session.started a session's start queues, and a plain --force that landed after such a write
// threw it away. Readers that had read it then took the log for rewritten and skipped the rest, the
// commit written here among it (#1482). With parents, the caller means to replace what is there.
func commitOn(t *testing.T, remote, ref, msg string, parents ...string) string {
	t.Helper()
	work, tree := junkTree(t)
	git(t, work, "fetch", "-q", remote, "+refs/murmur/*:refs/murmur/*")
	for try := 0; ; try++ {
		args := []string{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit-tree", tree, "-F", "-"}
		ps := parents
		tip := ""
		if len(ps) == 0 {
			if tip = gitOK(remote, "rev-parse", "--verify", "-q", ref); tip != "" {
				git(t, work, "fetch", "-q", remote, ref)
				ps = []string{tip}
			}
		}
		for _, p := range ps {
			args = append(args, "-p", p)
		}
		sha := strings.TrimSpace(gitIn(t, work, msg, args...))
		force := "--force"
		if len(parents) == 0 {
			force = "--force-with-lease=" + ref + ":" + tip
		}
		push := exec.Command("git", "push", "-q", force, remote, sha+":"+ref)
		push.Dir = work
		out, err := push.CombinedOutput()
		if err == nil {
			return sha
		}
		if try == 20 {
			t.Fatalf("pushing onto %s: %v\n%s", ref, err, out)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// onLog writes msg on dev's log on the remote, on its tip.
func onLog(t *testing.T, remote, dev, msg string) string {
	t.Helper()
	return commitOn(t, remote, brand.MeshPrefix+dev, msg)
}

// unsealedFrom is a message from session s of dev to "to", in the clear, with no seal.
func unsealedFrom(t *testing.T, dev, s, to, subject string) string {
	t.Helper()
	msg, err := bus.Encode(bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.Message, From: bus.Addr(dev, s), At: time.Now().UTC(),
		To: to, Subject: subject, Body: "body of " + subject}, bus.EventSubject)
	if err != nil {
		t.Fatal(err)
	}
	return msg
}

// devKeys is a device's signing key and box key, from its keys file.
type devKeys struct {
	sign ed25519.PrivateKey
	box  *ecdh.PrivateKey
}

func keysOf(t *testing.T, d *device) devKeys {
	t.Helper()
	var kf struct{ Sign, Box string }
	b, err := os.ReadFile(filepath.Join(d.gitDir, brand.StateDir, "keys"))
	if err != nil || json.Unmarshal(b, &kf) != nil {
		t.Fatalf("reading the keys: %v", err)
	}
	seed, _ := hex.DecodeString(kf.Sign)
	raw, _ := hex.DecodeString(kf.Box)
	box, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	return devKeys{ed25519.NewKeyFromSeed(seed), box}
}

// olderPresence writes dev's presence as v0.5.6 does, sealed with its keys, with sessions, newer
// than any before it.
func olderPresence(t *testing.T, remote, dev string, k devKeys, sessions ...string) {
	t.Helper()
	p := bus.Presence{V: bus.Version, Device: dev, Host: "older", At: time.Now().UTC(), BoxKey: bus.BoxPublic(k.box),
		Sessions: []bus.SessionInfo{}, TeamAdmin: 4}
	for _, s := range sessions {
		p.Sessions = append(p.Sessions, bus.SessionInfo{ID: s, Agent: "test", Started: time.Now().UTC()})
	}
	msg, err := bus.EncodeSealed(p, bus.PresenceSubject, k.sign, dev, brand.PresencePrefix+dev)
	if err != nil {
		t.Fatal(err)
	}
	commitOn(t, remote, brand.PresencePrefix+dev, msg)
}

// policies is the repo policies on the team ref, oldest first.
func policies(t *testing.T, remote string) []bus.RepoPolicy {
	t.Helper()
	var out []bus.RepoPolicy
	for _, body := range strings.Split(gitOK(remote, "log", "--reverse", "--format=%B%x1e", brand.TeamRef), "\x1e") {
		var r bus.TeamRecord
		if bus.Decode(strings.TrimSpace(body), &r) == nil && r.Policy != nil {
			out = append(out, *r.Policy)
		}
	}
	return out
}

// inbox gathers the subjects of what a session is given.
type inbox struct {
	d    *device
	sess string
	got  []string
}

func (in *inbox) has(subject string) bool {
	for _, m := range in.d.do(proto.Request{Op: proto.OpInbox, Session: in.sess}).Messages {
		in.got = append(in.got, m.Subject)
	}
	return slices.Contains(in.got, subject)
}

// pageShows says whether d's page lists a message with subject.
func pageShows(d *device, subject string) bool {
	msgs, _ := d.page().messages("")
	return slices.ContainsFunc(msgs, func(m web.Message) bool { return m.Subject == subject })
}

// refusedOn says d's log says it refused commit sha.
func refusedOn(d *device, sha string) bool {
	return strings.Contains(d.tail.String(), "ignoring "+sha[:12])
}

func send(t *testing.T, a *device, sess, to, subject string) {
	t.Helper()
	if resp := a.do(proto.Request{Op: proto.OpSend, Session: sess, To: to, Subject: subject, Body: "body of " + subject}); resp.Error != "" {
		t.Fatalf("send %s: %+v", subject, resp)
	}
}

// setSigned has owner a set "require signed messages", off with mur owner and on from its page, and
// waits for r to read it.
func setSigned(t *testing.T, a, r *device, on bool) {
	t.Helper()
	if on {
		p := a.page()
		if code, body := p.call("PATCH", "/api/repo-policy", p.token, `{"requireSigned":true}`); code != http.StatusNoContent {
			t.Fatalf("turning it on: %d %s", code, body)
		}
	} else if resp := a.do(proto.Request{Op: proto.OpRepoMode, RequireSigned: &on}); resp.Error != "" || !strings.Contains(resp.Note, "Require signed messages: off.") {
		t.Fatalf("turning it off: %+v", resp)
	}
	eventually(t, "r reads the setting", func() bool { return r.page().state().RequireSigned == on })
}

// signedRig is owner a, with session aaaaaa, and reader r, with session rrrrrr, in mode, in a mesh a
// made, which requires signed messages; a has sent r a message.
func signedRig(t *testing.T, mode string) (remote string, a, r *device, rAddr string) {
	t.Helper()
	remote = newRemote(t)
	a = signedDevice(t, remote, "on")
	a.session("aaaaaa", "")
	r = newDevice(t, remote)
	rAddr, _ = r.session("rrrrrr", "")
	eventually(t, "a sees r", func() bool { return a.seesSession(rAddr) })
	if mode != bus.EncryptionTeam {
		if resp := a.do(proto.Request{Op: proto.OpRepoMode, EncryptionMode: mode, AllowPlaintext: mode == bus.EncryptionOff}); resp.Error != "" {
			t.Fatalf("mode: %+v", resp)
		}
		eventually(t, "r reads the mode", func() bool { return r.page().state().EncryptionMode == mode })
	}
	if !r.page().state().RequireSigned {
		t.Fatal("a new mesh doesn't require signed messages")
	}
	send(t, a, "aaaaaa", rAddr, "first")
	in := &inbox{d: r, sess: "rrrrrr"}
	eventually(t, "r reads the first", func() bool { return in.has("first") })
	return remote, a, r, rAddr
}

// An event on a device's log that it didn't seal there is refused while the repo requires signed
// messages, in every mode, encrypted or not: one in the clear with no seal, one sealed with another
// key, one copied from another device's log, and a merge, here one that carries the device's own
// earlier event again. The device's real messages after it still arrive, and the page doesn't show
// it, read back from the logs after a restart either.
func TestAnEventItsDeviceDidntSignIsRefused(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, mode, kind string }{
		{"in the clear, team", bus.EncryptionTeam, "clear"},
		{"in the clear, private", bus.EncryptionPrivate, "clear"},
		{"in the clear, off", bus.EncryptionOff, "clear"},
		{"another key", bus.EncryptionTeam, "key"},
		{"from another log", bus.EncryptionTeam, "copy"},
		{"put back", bus.EncryptionTeam, "again"},
		{"put back, off", bus.EncryptionOff, "again"},
		{"a merge", bus.EncryptionTeam, "merge"},
		{"a merge, off", bus.EncryptionOff, "merge"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			remote, a, r, rAddr := signedRig(t, c.mode)
			dev := a.self()
			ref := brand.MeshPrefix + dev
			in := &inbox{d: r, sess: "rrrrrr"}
			subject := "fake"
			var fake string
			switch c.kind {
			case "clear":
				fake = onLog(t, remote, dev, unsealedFrom(t, dev, "aaaaaa", rAddr, "fake"))
			case "key":
				tip := gitOK(remote, "rev-parse", ref)
				msg, err := bus.EncodeSealedEvent(bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.Message, From: dev + "/aaaaaa",
					At: time.Now().UTC(), To: rAddr, Subject: "fake"}, bus.EventSubject, bus.NewSignKey(), dev, ref, tip)
				if err != nil {
					t.Fatal(err)
				}
				fake = onLog(t, remote, dev, msg)
			case "copy":
				b := newDevice(t, remote)
				b.session("bbbbbb", "")
				eventually(t, "r sees b", func() bool { return r.fresh(b.self()) })
				send(t, b, "bbbbbb", rAddr, "b's")
				eventually(t, "r reads b's", func() bool { return in.has("b's") })
				fake = onLog(t, remote, b.self(), gitOK(remote, "log", "-1", "--format=%B", ref)) // a's own event, on b's log
				subject = "first"
			case "again":
				// The tip's own event again, on the tip: its seal is for the commit before it.
				fake = onLog(t, remote, dev, gitOK(remote, "log", "-1", "--format=%B", ref))
				subject = "first"
			case "merge":
				// The tip's message again, on its own parent, merged with the tip: its seal holds.
				tip := gitOK(remote, "rev-parse", ref)
				last := gitOK(remote, "rev-parse", tip+"^")
				fake = commitOn(t, remote, ref, gitOK(remote, "log", "-1", "--format=%B", tip), last, tip)
				subject = "first"
				in.got = nil
			}
			send(t, a, "aaaaaa", rAddr, "after")
			eventually(t, "r reads what a sent after", func() bool { return in.has("after") })
			eventually(t, "r refuses the fake", func() bool { return refusedOn(r, fake) })
			if slices.Contains(in.got, subject) || subject == "fake" && pageShows(r, "fake") {
				t.Fatalf("r took the fake: inbox %v", in.got)
			}
			r.stop()
			r.start()
			eventually(t, "r's page, read back, has what a sent after", func() bool { return pageShows(r, "after") })
			if subject == "fake" && pageShows(r, "fake") {
				t.Fatal("r's page, read back from the logs, shows the fake")
			}
		})
	}
}

// With the setting off, unsealed events and merges are read as before; turned on again, it records
// the logs' tips anew: what was taken while it was off stays on the page, and an unsealed event
// after that is refused. Only the owner can change it.
func TestRequireSignedOffAndOnAgain(t *testing.T) {
	t.Parallel()
	remote, a, r, rAddr := signedRig(t, bus.EncryptionOff)
	if resp := r.do(proto.Request{Op: proto.OpRepoMode, RequireSigned: new(bool)}); resp.Error == "" {
		t.Fatal("a device that isn't the owner turned it off")
	}
	setSigned(t, a, r, false)
	in := &inbox{d: r, sess: "rrrrrr"}
	const old = "device-0a0a0a0a" // on a version that writes no seals
	defer showNames(t, remote, old, nil, false)()
	eventually(t, "r sees the older device", func() bool { return r.fresh(old) && a.fresh(old) })
	onLog(t, remote, old, unsealedFrom(t, old, "s0", rAddr, "while off"))
	eventually(t, "r takes it", func() bool { return in.has("while off") })
	eventually(t, "a has read it", func() bool { return pageShows(a, "while off") })
	setSigned(t, a, r, true)
	fake := onLog(t, remote, old, unsealedFrom(t, old, "s0", rAddr, "fake"))
	send(t, a, "aaaaaa", rAddr, "after")
	eventually(t, "r reads what a sent after", func() bool { return in.has("after") })
	eventually(t, "r refuses the fake", func() bool { return refusedOn(r, fake) })
	r.stop()
	r.start()
	eventually(t, "r's page, read back, has what came before and after", func() bool { return pageShows(r, "while off") && pageShows(r, "after") })
	if in.has("fake") || pageShows(r, "fake") {
		t.Fatal("r took the fake")
	}
}

// An owner from before the setting made the mesh, and devices wrote to their logs without seals, as
// older versions do. The owner updates: it turns the setting on by itself, once, recording the logs'
// tips. Everything up to them stays readable, to a device away throughout, reading its backlog, and to
// one that joins later, and an unsealed event after them is refused. The setting is written once.
func TestAnUpdatedOwnerTurnsItOnAndHistoryStays(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	a := signedDevice(t, remote, "older")
	a.session("aaaaaa", "")
	r := newDevice(t, remote)
	rAddr, _ := r.session("rrrrrr", "")
	eventually(t, "a sees r", func() bool { return a.seesSession(rAddr) })
	w := newDevice(t, remote)
	w.session("wwwwww", "")
	eventually(t, "r sees w", func() bool { return r.fresh(w.self()) })
	w.stop() // away until the setting is on
	in := &inbox{d: r, sess: "rrrrrr"}
	const old = "device-0a0a0a0a" // on a version that writes no seals
	defer showNames(t, remote, old, nil, false)()
	eventually(t, "r sees the older device", func() bool { return r.fresh(old) && a.fresh(old) })
	before := onLog(t, remote, old, unsealedFrom(t, old, "s0", rAddr, "before"))
	eventually(t, "r takes it", func() bool { return in.has("before") })
	if r.page().state().RequireSigned {
		t.Fatal("an older owner's mesh requires signed messages")
	}
	a.stop()
	a.signing = "on"
	a.start()
	a.session("aaaaaa", "")
	eventually(t, "r reads the setting, on", func() bool { return r.page().state().RequireSigned })
	ps := policies(t, remote)
	if tip := ps[len(ps)-1].SignedTips[old]; tip == "" || !slices.Contains(strings.Fields(gitOK(remote, "rev-list", "--first-parent", tip)), before) {
		t.Fatalf("the policy records %+v, want the older device's log at or after %s", ps[len(ps)-1], before)
	}
	fake := onLog(t, remote, old, unsealedFrom(t, old, "s0", rAddr, "fake"))
	send(t, a, "aaaaaa", rAddr, "after")
	eventually(t, "r reads what a sent after", func() bool { return in.has("after") })
	eventually(t, "r refuses the fake", func() bool { return refusedOn(r, fake) })
	w.start()
	w.session("wwwwww", "")
	eventually(t, "w, back, reads its backlog", func() bool { return pageShows(w, "after") && refusedOn(w, fake) })
	if refusedOn(w, before) {
		t.Fatal("w, back, refused what came before the setting went on")
	}
	late := newDevice(t, remote)
	late.session("llllll", "")
	eventually(t, "a later device's page shows what came before and after", func() bool { return pageShows(late, "before") && pageShows(late, "after") })
	if pageShows(late, "fake") || in.has("fake") || refusedOn(late, before) {
		t.Fatal("the fake was taken, or what came before refused")
	}
	if ps := policies(t, remote); len(ps) != 2 || ps[0].RequireSigned != nil || !ps[1].Signed() {
		t.Fatalf("the policies on the team ref: %+v; want the older owner's, then one turning it on", ps)
	}
}

// A device on an older version whose message is refused gets one notice, as a message to the session
// that sent it, from the online device on this version whose ID sorts first among those that can
// read it, naming the version it needs; not again within the hour. A device on this version shows
// the older one as such in who. In Private mode, only a recipient can read it, so the notice comes
// from that recipient. A notice sent to a device on this version is passed over.
func TestARefusedSenderIsTold(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{bus.EncryptionOff, bus.EncryptionPrivate} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			remote, a, r, rAddr := signedRig(t, mode)
			o := newDevice(t, remote)
			o.session("oooooo", "")
			eventually(t, "r sees o", func() bool { return r.fresh(o.self()) })
			ok := keysOf(t, o)
			old := o.self()
			o.stop()
			olderPresence(t, remote, old, ok, "oooooo")
			eventually(t, "r's who calls o older", func() bool {
				for _, dv := range r.do(proto.Request{Op: proto.OpWho}).Devices {
					if dv.ID == old {
						return dv.Older
					}
				}
				return false
			})
			// As v0.5.6 writes it: in Private, encrypted for its recipient's device and its own.
			olderMsg := func(subject string) string {
				msg := unsealedFrom(t, old, "oooooo", rAddr, subject)
				if mode != bus.EncryptionPrivate {
					return msg
				}
				var e bus.Event
				if bus.Decode(msg, &e) != nil {
					t.Fatal("decoding")
				}
				boxed, err := bus.EncryptEvent(e, old, map[string]string{r.self(): bus.BoxPublic(keysOf(t, r).box), old: bus.BoxPublic(ok.box)})
				if err != nil {
					t.Fatal(err)
				}
				if msg, err = bus.Encode(boxed, bus.EventSubject); err != nil {
					t.Fatal(err)
				}
				return msg
			}
			onLog(t, remote, old, olderMsg("from an older version"))
			teller := min(a.self(), r.self())
			if mode == bus.EncryptionPrivate {
				teller = r.self()
			}
			ring := bus.Keyring{old: ok.box, a.self(): keysOf(t, a).box, r.self(): keysOf(t, r).box}
			notices := func() []bus.Event {
				var out []bus.Event
				for _, dev := range []string{a.self(), r.self()} {
					for _, body := range strings.Split(gitOK(remote, "log", "--format=%B%x1e", brand.MeshPrefix+dev), "\x1e") {
						var e bus.Event
						if bus.Decode(strings.TrimSpace(body), &e) != nil {
							continue
						}
						if e.Type == bus.Boxed {
							in, err := bus.DecryptEvent(e, dev, ring)
							if err != nil {
								continue
							}
							e = in
						}
						if strings.HasSuffix(e.From, "/murmur") {
							out = append(out, e)
						}
					}
				}
				return out
			}
			eventually(t, "the notice", func() bool { return len(notices()) > 0 })
			onLog(t, remote, old, olderMsg("again"))
			holds(t, "one notice", 3*time.Second, func() bool { return len(notices()) == 1 })
			n := notices()[0]
			if dev, _ := bus.SplitAddr(n.From); dev != teller || n.To != old+"/oooooo" ||
				!strings.Contains(n.Body, daemon.SignedVersion+" or newer") || !strings.Contains(n.Body, brand.InstallSh) {
				t.Fatalf("the notice, from %s, want %s: %+v", dev, teller, n)
			}
			in := &inbox{d: r, sess: "rrrrrr"}
			// On the log of the updated device that doesn't tell, so the one that does would be the one
			// to tell it.
			if min(a.self(), r.self()) == a.self() {
				onLog(t, remote, r.self(), unsealedFrom(t, r.self(), "rrrrrr", a.self()+"/aaaaaa", "unsigned, from an updated device"))
			} else {
				onLog(t, remote, a.self(), unsealedFrom(t, a.self(), "aaaaaa", rAddr, "unsigned, from an updated device"))
			}
			holds(t, "no notice for an updated device's log", 2*time.Second, func() bool { return len(notices()) == 1 })
			if mode == bus.EncryptionOff {
				// Ownership goes only to a device that knows the setting.
				if resp := a.do(proto.Request{Op: proto.OpTransferOwner, To: old}); !strings.Contains(resp.Error, "update Murmur on") {
					t.Fatalf("handing ownership to an older device: %+v", resp)
				}
				// A device whose presence anyone could have written, unsealed, gets no notice.
				const made = "device-0f0f0f0f"
				pres, _ := bus.Encode(bus.Presence{V: bus.Version, Device: made, Host: "made", At: time.Now().UTC(),
					Sessions: []bus.SessionInfo{{ID: "s0", Agent: "test", Started: time.Now().UTC()}}}, bus.PresenceSubject)
				commitOn(t, remote, brand.PresencePrefix+made, pres)
				eventually(t, "r reads the made-up device", func() bool { return r.fresh(made) })
				onLog(t, remote, made, unsealedFrom(t, made, "s0", rAddr, "from a made-up device"))
				holds(t, "no notice for a device with an unsealed presence", 2*time.Second, func() bool { return len(notices()) == 1 })
				// A notice, sealed by a on its log, for r's session.
				ref := brand.MeshPrefix + a.self()
				tip := gitOK(remote, "rev-parse", ref)
				notice, err := bus.EncodeSealedEvent(bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.Message, From: a.self() + "/murmur",
					At: time.Now().UTC(), To: rAddr, Subject: "a notice"}, bus.EventSubject, keysOf(t, a).sign, a.self(), ref, tip)
				if err != nil {
					t.Fatal(err)
				}
				commitOn(t, remote, ref, notice, tip)
				send(t, a, "aaaaaa", rAddr, "after")
				eventually(t, "r reads what a sent after", func() bool { return in.has("after") })
				if in.has("a notice") {
					t.Fatal("a device on this version took a notice")
				}
			}
		})
	}
}

// A device rolling back can keep using the log it once sealed while signing is off.
func TestARolledBackSenderFollowsTheSigningPolicy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		on   bool
	}{{"off", false}, {"on", true}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			remote, a, r, rAddr := signedRig(t, bus.EncryptionOff)
			if !tc.on {
				setSigned(t, a, r, false)
			}
			r.stop()
			sender := a.self()
			a.stop()
			const subject = "after the rollback"
			tip := onLog(t, remote, sender, unsealedFrom(t, sender, "aaaaaa", rAddr, subject))
			r.start()
			r.session("rrrrrr", "")
			in := &inbox{d: r, sess: "rrrrrr"}
			if tc.on {
				eventually(t, "r refuses the unsealed message", func() bool { return refusedOn(r, tip) })
				if in.has(subject) || pageShows(r, subject) {
					t.Fatal("r took an unsealed message while signing was required")
				}
			} else {
				eventually(t, "r receives the rolled-back sender's message", func() bool { return in.has(subject) })
				eventually(t, "the page shows the unsealed message", func() bool { return pageShows(r, subject) })
			}
		})
	}
}

// A device that joins while another is away has no key for it, and can't show what it signed; once
// that device is back and its key pinned, the page shows its messages, without a restart.
func TestAPageShowsADeviceOnceItsKeyIsPinned(t *testing.T) {
	t.Parallel()
	remote, a, r, _ := signedRig(t, bus.EncryptionTeam)
	aAddr := a.self() + "/aaaaaa"
	send(t, r, "rrrrrr", aAddr, "from r")
	eventually(t, "a reads it", func() bool { return (&inbox{d: a, sess: "aaaaaa"}).has("from r") })
	r.stop()
	n := newDevice(t, remote)
	n.session("nnnnnn", "")
	eventually(t, "n's page shows a's first", func() bool { return pageShows(n, "first") })
	r.start()
	r.session("rrrrrr", "")
	eventually(t, "n's page shows r's, once r is back", func() bool { return pageShows(n, "from r") })
}

// A new reader can take an unsealed event on a previously sealed log while signing is off,
// even when its first sync passed over the sealed events.
func TestANewcomerTakesUnsealedEventsWithSigningOff(t *testing.T) {
	t.Parallel()
	for _, pad := range []int{0, 120} {
		t.Run(fmt.Sprintf("%d commits after", pad), func(t *testing.T) {
			t.Parallel()
			remote := newRemote(t)
			a, b := newDevice(t, remote), newDevice(t, remote)
			a.session("aaaaaa", "")
			bAddr, _ := b.session("bbbbbb", "")
			eventually(t, "a sees b", func() bool { return a.seesSession(bAddr) })
			send(t, a, "aaaaaa", bAddr, "sealed")
			eventually(t, "b reads it", func() bool { return (&inbox{d: b, sess: "bbbbbb"}).has("sealed") })
			aID := a.self()
			a.stop() // nothing sealed goes on a's log after the commits below
			if pad > 0 {
				ref := brand.MeshPrefix + aID
				tree := strings.TrimSpace(gitIn(t, remote, "", "hash-object", "-w", "-t", "tree", "--stdin"))
				tip := gitOK(remote, "rev-parse", ref)
				for i := range pad {
					tip = strings.TrimSpace(gitIn(t, remote, fmt.Sprintf("note %d\n", i), "-c", "user.name=t", "-c", "user.email=t@example.com",
						"commit-tree", tree, "-p", tip, "-F", "-"))
				}
				git(t, remote, "update-ref", ref, tip)
			}
			n := newDevice(t, remote)
			eventually(t, "n has read the logs, with no session to keep anything for", func() bool { return n.fresh(b.self()) })
			time.Sleep(time.Second)
			nAddr, _ := n.session("nnnnnn", "")
			time.Sleep(time.Second) // a sync or two past the first
			const subject = "unsealed with signing off"
			onLog(t, remote, aID, unsealedFrom(t, aID, "aaaaaa", nAddr, subject))
			in := &inbox{d: n, sess: "nnnnnn"}
			eventually(t, "n takes the unsealed message", func() bool { return in.has(subject) })
		})
	}
}

// longLogCommits is how long TestALongLogHoldsUpNoOtherLog's long log is. On Linux, where git starts
// fast, 400,000: reading that much 50 commits to a git call inside a sync, as the look along a log
// once did, held up the other logs for half a minute (2026-12-03). Elsewhere, where each git costs
// more, a shorter one keeps the test short and still shows the other logs aren't held up.
var longLogCommits = func() int {
	if runtime.GOOS == "linux" {
		return 400_000
	}
	return 50_000
}()

// longLog puts n commits with no event in them on dev's log on the remote, on its tip if it has one.
func longLog(t *testing.T, remote, dev string, n int) {
	t.Helper()
	ref := brand.MeshPrefix + dev
	tip := gitOK(remote, "rev-parse", "--verify", "-q", ref)
	var b strings.Builder
	for i := range n {
		msg := fmt.Sprintf("note %d\n", i)
		fmt.Fprintf(&b, "commit %s\ncommitter t <t@example.com> %d +0000\ndata %d\n%s", ref, 1700000000+i, len(msg), msg)
		if i == 0 && tip != "" {
			fmt.Fprintf(&b, "from %s\n", tip)
		}
		b.WriteString("\n")
	}
	gitIn(t, remote, b.String(), "fast-import", "--quiet", "--force")
}

// onLogIn puts msg on dev's log on the remote as a commit of its own, on the log's tip.
func onLogIn(t *testing.T, remote, dev, msg string) string {
	t.Helper()
	ref := brand.MeshPrefix + dev
	tree := strings.TrimSpace(gitIn(t, remote, "", "hash-object", "-w", "-t", "tree", "--stdin"))
	sha := strings.TrimSpace(gitIn(t, remote, msg, "commit-tree", tree, "-p", gitOK(remote, "rev-parse", ref), "-F", "-"))
	git(t, remote, "update-ref", ref, sha)
	return sha
}

// A device that joins looks along a long log for its device's sealed events outside the syncs: the
// other logs are read as usual meanwhile, and the long log's unsealed events wait for the look, which
// here finds none, as for a device on a version from before seals.
func TestALongLogHoldsUpNoOtherLog(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	b := newDevice(t, remote)
	b.session("bbbbbb", "")
	const old = "device-00000000" // its log is read before b's
	longLog(t, remote, old, longLogCommits)
	defer showNames(t, remote, old, nil, false)()
	n := newDevice(t, remote)
	nAddr, _ := n.session("nnnnnn", "")
	eventually(t, "b sees n", func() bool { return b.seesSession(nAddr) })
	in := &inbox{d: n, sess: "nnnnnn"}
	onLogIn(t, remote, old, unsealedFrom(t, old, "s0", nAddr, "from the older device"))
	promptly := func(subject string) {
		t.Helper()
		at := time.Now()
		send(t, b, "bbbbbb", nAddr, subject)
		eventually(t, "n reads "+subject, func() bool { return in.has(subject) })
		if took := time.Since(at); took > 10*time.Second {
			t.Fatalf("%s took %s to arrive", subject, took.Round(100*time.Millisecond))
		}
	}
	promptly("first")
	onLogIn(t, remote, old, "one more note\n") // the long log moves
	promptly("second")
	for end := time.Now().Add(5 * time.Minute); !in.has("from the older device"); time.Sleep(time.Second) {
		if time.Now().After(end) {
			t.Fatal("n never read the older device's message")
		}
	}
}

// signedOnRefused says owner a's daemon refuses to turn "require signed messages" on, from mur owner
// and from its page, saying it comes in a later release.
func signedOnRefused(t *testing.T, a *device) {
	t.Helper()
	on := true
	if resp := a.do(proto.Request{Op: proto.OpRepoMode, RequireSigned: &on}); !strings.Contains(resp.Error, "later release") {
		t.Fatalf("mur owner signed on: %+v, want it refused until a later release", resp)
	}
	p := a.page()
	if code, body := p.call("PATCH", "/api/repo-policy", p.token, `{"requireSigned":true}`); code == http.StatusNoContent || !strings.Contains(body, "later release") {
		t.Fatalf("the page turning it on: %d %s, want it refused until a later release", code, body)
	}
}

// A release's daemon turns "require signed messages" on nowhere (#1471): not in a mesh it makes, and
// not as the owner of a mesh from before the setting once it has updated, where it changes another
// setting and still writes none for this one. So a teammate on v0.5.6, which signs nothing, goes on
// being heard, and isn't marked older. Asked to turn it on, from mur owner or the page, it refuses,
// and asked to turn it off it writes nothing, leaving the policy with no setting.
func TestAReleaseTurnsSigningOnNowhere(t *testing.T) {
	t.Parallel()
	for _, made := range []string{"release", "older"} {
		t.Run("a mesh made by "+made, func(t *testing.T) {
			t.Parallel()
			remote := newRemote(t)
			a := signedDevice(t, remote, made)
			a.session("aaaaaa", "")
			r := signedDevice(t, remote, "release")
			rAddr, _ := r.session("rrrrrr", "")
			eventually(t, "a sees r", func() bool { return a.seesSession(rAddr) })
			if made != "release" {
				a.stop() // the owner updates
				a.signing = "release"
				a.start()
				a.session("aaaaaa", "")
			}
			// Signing a policy again is where an owner that turned it on by itself would.
			p := a.page()
			if code, body := p.call("PATCH", "/api/repo-policy", p.token, `{"allowFiles":false}`); code != http.StatusNoContent {
				t.Fatalf("turning files off: %d %s", code, body)
			}
			eventually(t, "r reads the files policy", func() bool { return r.page().state().RepoFilesOff })

			o := newDevice(t, remote)
			o.session("oooooo", "")
			eventually(t, "r sees o", func() bool { return r.fresh(o.self()) })
			ok, old := keysOf(t, o), o.self()
			o.stop()
			olderPresence(t, remote, old, ok, "oooooo") // o is on v0.5.6 from here
			in := &inbox{d: r, sess: "rrrrrr"}
			heard := onLog(t, remote, old, unsealedFrom(t, old, "oooooo", rAddr, "from v0.5.6"))
			eventually(t, "r takes the older device's message", func() bool { return in.has("from v0.5.6") })
			if refusedOn(r, heard) || refusedOn(a, heard) {
				t.Fatal("a message from v0.5.6 was refused")
			}
			for _, dv := range r.do(proto.Request{Op: proto.OpWho}).Devices {
				if dv.Older {
					t.Fatalf("who marks %s older, with the setting off", dv.ID)
				}
			}

			signedOnRefused(t, a)
			// Off, where there is no setting, writes none: an explicit Off would outlast this release.
			off := false
			if resp := a.do(proto.Request{Op: proto.OpRepoMode, RequireSigned: &off}); resp.Error != "" || !strings.Contains(resp.Note, "Require signed messages: off.") {
				t.Fatalf("mur owner signed off: %+v", resp)
			}
			if code, body := p.call("PATCH", "/api/repo-policy", p.token, `{"requireSigned":false}`); code != http.StatusNoContent {
				t.Fatalf("the page turning it off: %d %s", code, body)
			}
			send(t, a, "aaaaaa", rAddr, "after")
			eventually(t, "r reads what a sent after", func() bool { return in.has("after") })
			if a.page().state().RequireSigned || r.page().state().RequireSigned {
				t.Fatal("the repo requires signed messages")
			}
			ps := policies(t, remote)
			if len(ps) < 2 {
				t.Fatalf("the policies on the team ref: %+v; want the mesh's first and the files change", ps)
			}
			for _, p := range ps {
				if p.RequireSigned != nil || p.SignedTips != nil {
					t.Fatalf("a policy has a signing setting: %+v; want none, not even Off, in %+v", p, ps)
				}
			}
		})
	}
}

// A mesh that already requires signed messages, as one a nightly or a release candidate turned on,
// keeps the setting under a release's owner (#1471): it is enforced, and signing the policy again
// for another setting keeps it and its recorded tips. The owner can't turn it on again, and can turn
// it off, from mur owner and from the page, which writes Off.
func TestAReleaseKeepsRequireSignedAndCanTurnItOff(t *testing.T) {
	t.Parallel()
	for _, from := range []string{"mur owner", "the page"} {
		t.Run("off from "+from, func(t *testing.T) {
			t.Parallel()
			remote := newRemote(t)
			a := signedDevice(t, remote, "older")
			a.session("aaaaaa", "")
			r := signedDevice(t, remote, "release")
			rAddr, _ := r.session("rrrrrr", "")
			eventually(t, "a sees r", func() bool { return a.seesSession(rAddr) })
			in := &inbox{d: r, sess: "rrrrrr"}
			// The setting goes on with logs to record, so that there are tips to keep.
			send(t, a, "aaaaaa", rAddr, "before")
			eventually(t, "r reads what a sent before", func() bool { return in.has("before") })
			a.stop()
			a.signing = "on"
			a.start()
			a.session("aaaaaa", "")
			eventually(t, "r reads the setting, on", func() bool { return r.page().state().RequireSigned })
			a.stop() // the owner takes the release
			a.signing = "release"
			a.start()
			a.session("aaaaaa", "")
			was := policies(t, remote)
			if tips := was[len(was)-1].SignedTips; tips[a.self()] == "" {
				t.Fatalf("the policy that turned it on recorded %+v, want the owner's log", tips)
			}
			p := a.page()
			if code, body := p.call("PATCH", "/api/repo-policy", p.token, `{"allowFiles":false}`); code != http.StatusNoContent {
				t.Fatalf("turning files off: %d %s", code, body)
			}
			eventually(t, "r reads the files policy", func() bool { return r.page().state().RepoFilesOff })
			ps := policies(t, remote)
			if last, before := ps[len(ps)-1], was[len(was)-1]; len(ps) != len(was)+1 || !last.Signed() || last.AllowFiles || !maps.Equal(last.SignedTips, before.SignedTips) {
				t.Fatalf("the policy signed again: %+v, after %+v; want the setting and its tips kept", last, before)
			}
			fake := onLog(t, remote, a.self(), unsealedFrom(t, a.self(), "aaaaaa", rAddr, "fake"))
			send(t, a, "aaaaaa", rAddr, "real")
			eventually(t, "r reads the real one and refuses the fake", func() bool { return in.has("real") && refusedOn(r, fake) })

			signedOnRefused(t, a)
			off := false
			if from == "the page" {
				if code, body := p.call("PATCH", "/api/repo-policy", p.token, `{"requireSigned":false}`); code != http.StatusNoContent {
					t.Fatalf("turning it off: %d %s", code, body)
				}
			} else if resp := a.do(proto.Request{Op: proto.OpRepoMode, RequireSigned: &off}); resp.Error != "" || !strings.Contains(resp.Note, "Require signed messages: off.") {
				t.Fatalf("turning it off: %+v", resp)
			}
			eventually(t, "r reads the setting, off", func() bool { return !r.page().state().RequireSigned })
			ps = policies(t, remote)
			if last := ps[len(ps)-1]; last.RequireSigned == nil || last.Signed() || last.SignedTips != nil {
				t.Fatalf("the policy turning it off: %+v; want an explicit Off", last)
			}
			signedOnRefused(t, a)
			if in.has("fake") {
				t.Fatal("the fake was taken")
			}
		})
	}
}
