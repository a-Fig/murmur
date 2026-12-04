package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/gitx"
	"github.com/a-Fig/murmur/internal/proto"
)

const recordedSigningTip = "0123456789abcdef0123456789abcdef01234567"

func (r *giveUpRig) signingPolicy(on bool) string {
	r.t.Helper()
	owner := "owner-0001"
	epoch, err := bus.NewEpoch(bus.NewBoxKey(), map[string]string{owner: bus.BoxPublic(bus.NewBoxKey())}, time.Now().UTC())
	if err != nil {
		r.t.Fatal(err)
	}
	epoch.AdminSeq = 1
	epoch.Policy = &bus.RepoPolicy{EncryptionMode: bus.EncryptionOff, RequireSigned: &on}
	if on {
		epoch.Policy.SignedTips = map[string]string{giveUpPeer: recordedSigningTip}
	}
	msg, err := bus.EncodeSealed(epoch, epoch.Subject(), bus.NewSignKey(), owner, brand.TeamRef)
	if err != nil {
		r.t.Fatal(err)
	}
	return r.pushRecord(brand.TeamRef, msg)
}

func (r *giveUpRig) pushRecord(ref, msg string) string {
	r.t.Helper()
	repo := bus.Repo{Git: gitx.Git{Dir: filepath.Join(r.author, ".git")}, Name: "Fixture", Email: "fixture@example.invalid"}
	sha, err := repo.NewCommit(r.ctx, "", msg)
	if err != nil {
		r.t.Fatal(err)
	}
	r.git(r.author, "push", "-q", r.remote, sha+":"+ref)
	return sha
}

func TestSigningPolicyReplaysAfterOlderStateSave(t *testing.T) {
	for _, tc := range []struct {
		name string
		on   bool
	}{{"on", true}, {"explicitly off", false}} {
		t.Run(tc.name, func(t *testing.T) {
			r := newGiveUpRig(t)
			tip := r.signingPolicy(tc.on)
			r.sync()
			// v0.5.6 retained the policy version but did not serialize the signing fields.
			var saved struct {
				Tip     string     `json:"teamTip"`
				Checked bool       `json:"teamHistoryVerified"`
				Owner   *meshOwner `json:"teamOwner"`
				Version int        `json:"teamPolicyV"`
			}
			saved.Tip, saved.Checked, saved.Owner, saved.Version = tip, true, r.d.st.TeamOwner, 2
			saved.Owner.Policy.RequireSigned = nil
			saved.Owner.Policy.SignedTips = nil
			b, err := json.Marshal(saved)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(r.d.statePath(), b, 0o600); err != nil {
				t.Fatal(err)
			}
			r.open()
			if r.d.st.TeamReplayThrough != tip {
				t.Error("the cached policy should need verification after a save by v0.5.6")
			}
			r.sync()
			if on := r.d.st.TeamOwner.Policy.RequireSigned; on == nil || *on != tc.on {
				t.Fatalf("replay did not restore the explicit signing policy (%s)", tc.name)
			}
			if tc.on && r.d.st.TeamOwner.Policy.SignedTips[giveUpPeer] != recordedSigningTip {
				t.Fatal("replay did not restore the recorded signing tip")
			}
		})
	}
}

func TestMeshDeliveryWaitsForUnreadTeamHistory(t *testing.T) {
	r := newGiveUpRig(t)
	r.sync()
	tip := r.signingPolicy(false)
	// The listing succeeds but the new team objects cannot be read in the first sync.
	r.d.known[brand.TeamRef] = tip
	e := r.message("waiting for team history")
	e.To = bus.Addr(r.d.device, proto.CLISession)
	meshTip := r.append("", e)

	_ = r.d.pollOnce(r.ctx)
	if r.d.st.Processed[giveUpRef] != "" || len(r.d.st.Inbox[proto.CLISession]) != 0 {
		t.Error("the sync advanced the mesh log before reading the team history")
	}

	delete(r.d.known, brand.TeamRef)
	r.sync()
	if got := r.d.st.Inbox[proto.CLISession]; r.d.st.Processed[giveUpRef] != meshTip || len(got) != 1 || got[0].Event.ID != e.ID {
		t.Fatal("the message should reach the inbox once the team history is available")
	}
}

func TestSignedInboxDeliveryWaitsForSenderPin(t *testing.T) {
	r := newGiveUpRig(t)
	r.signingPolicy(true)
	r.sync()
	const recipient = "bbbbbb"
	r.d.sessions[recipient] = &session{id: recipient, started: time.Now()}
	e := r.message("waiting for presence")
	e.To = bus.Addr(r.d.device, recipient)
	key := bus.NewSignKey()
	sealed, err := bus.EncodeSealedEvent(e, e.Line(), key, giveUpPeer, giveUpRef, "")
	if err != nil {
		t.Fatal(err)
	}
	tip := r.pushRecord(giveUpRef, sealed)
	r.sync()
	if r.d.st.Processed[giveUpRef] != "" || len(r.d.st.Inbox[recipient]) != 0 {
		t.Error("the sync should hold the message while the signing key is missing")
	}

	p := bus.Presence{V: bus.Version, Device: giveUpPeer, Host: "far", At: time.Now().UTC(), BoxKey: bus.BoxPublic(bus.NewBoxKey())}
	presence, err := bus.EncodeSealed(p, "presence", key, giveUpPeer, brand.PresencePrefix+giveUpPeer)
	if err != nil {
		t.Fatal(err)
	}
	r.pushPresence(presence)
	r.sync()
	r.sync()
	if got := r.d.st.Inbox[recipient]; r.d.st.Processed[giveUpRef] != tip || len(got) != 1 || got[0].Event.ID != e.ID {
		t.Fatalf("inbox has %d messages after pinning the sender, want the signed message once", len(got))
	}
}
