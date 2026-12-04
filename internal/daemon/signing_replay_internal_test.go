package daemon

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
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

func TestSigningDefaultsFollowTheRunningVersion(t *testing.T) {
	for _, tc := range []struct {
		version string
		stable  bool
	}{
		{"0.5.7", true}, // the release build strips the tag's v
		{"v0.5.7", true},
		{"0.5.7-nightly.20261204", false},
		{"v0.5.7-rc.1", false},
		{"0.1.0-dev", false},
		{"", false},
		{"0.5.7+local", false},
	} {
		t.Run(tc.version, func(t *testing.T) {
			policyMatches := func(policy bus.RepoPolicy) bool {
				return policy.Signed() == tc.stable && (policy.RequireSigned != nil) == tc.stable
			}

			newMesh := newGiveUpRig(t)
			msg, err := InitialTeamRecord(t.Context(), newMesh.gitDir, tc.version)
			if err != nil {
				t.Fatal(err)
			}
			var initial bus.TeamRecord
			if err := bus.Decode(msg, &initial); err != nil || initial.Policy == nil || !policyMatches(*initial.Policy) {
				t.Fatalf("init policy = %+v, decode error %v, stable = %v", initial.Policy, err, tc.stable)
			}
			newMesh.d.opt.BinaryVersion = tc.version
			newMesh.sync()
			if _, pushed, err := newMesh.d.teamWork(t.Context(), nil); err != nil || !pushed {
				t.Fatalf("seeding a new mesh: pushed = %v, error = %v", pushed, err)
			}
			if owner := newMesh.d.st.TeamOwner; owner == nil || !policyMatches(owner.Policy) {
				t.Fatalf("daemon's new mesh owner = %+v, stable = %v", owner, tc.stable)
			}

			upgrade := newGiveUpRig(t)
			upgrade.d.opt.MeshSigning = "older"
			upgrade.sync()
			if _, pushed, err := upgrade.d.teamWork(t.Context(), nil); err != nil || !pushed {
				t.Fatalf("seeding the older mesh: pushed = %v, error = %v", pushed, err)
			}
			if owner := upgrade.d.st.TeamOwner; owner == nil || owner.Policy.RequireSigned != nil {
				t.Fatalf("older owner should leave the setting absent, got %+v", owner)
			}
			upgrade.d.opt.MeshSigning = ""
			upgrade.d.opt.BinaryVersion = tc.version
			files := false
			policy, err := upgrade.d.nextRepoPolicyLocked(repoPolicyChange{allowFiles: &files})
			if err != nil || !policyMatches(policy) {
				t.Fatalf("owner changing an unrelated setting: policy = %+v, error = %v, stable = %v", policy, err, tc.stable)
			}
			if _, pushed, err := upgrade.d.teamWork(t.Context(), nil); err != nil || pushed != tc.stable {
				t.Fatalf("automatic policy update: pushed = %v, error = %v, stable = %v", pushed, err, tc.stable)
			}
			if !policyMatches(upgrade.d.st.TeamOwner.Policy) {
				t.Fatalf("owner's policy after upgrade = %+v, stable = %v", upgrade.d.st.TeamOwner.Policy, tc.stable)
			}
			on := true
			policy, err = upgrade.d.nextRepoPolicyLocked(repoPolicyChange{signed: &on})
			if err != nil || !policy.Signed() {
				t.Fatalf("explicitly enabling signing: policy = %+v, error = %v", policy, err)
			}
		})
	}
}

func (r *giveUpRig) signingPolicy(on bool, signingTip string) (string, ed25519.PrivateKey) {
	r.t.Helper()
	owner := "owner-0001"
	epoch, err := bus.NewEpoch(bus.NewBoxKey(), map[string]string{owner: bus.BoxPublic(bus.NewBoxKey())}, time.Now().UTC())
	if err != nil {
		r.t.Fatal(err)
	}
	epoch.AdminSeq = 1
	epoch.Policy = &bus.RepoPolicy{EncryptionMode: bus.EncryptionOff, RequireSigned: &on}
	if signingTip != "" {
		epoch.Policy.SignedTips = map[string]string{giveUpPeer: signingTip}
	}
	key := bus.NewSignKey()
	msg, err := bus.EncodeSealed(epoch, epoch.Subject(), key, owner, brand.TeamRef)
	if err != nil {
		r.t.Fatal(err)
	}
	return r.pushRecord(brand.TeamRef, "", msg), key
}

func (r *giveUpRig) pushRecord(ref, parent, msg string) string {
	r.t.Helper()
	repo := bus.Repo{Git: gitx.Git{Dir: filepath.Join(r.author, ".git")}, Name: "Fixture", Email: "fixture@example.invalid"}
	sha, err := repo.NewCommit(r.ctx, parent, msg)
	if err != nil {
		r.t.Fatal(err)
	}
	r.git(r.author, "push", "-q", r.remote, sha+":"+ref)
	return sha
}

func (r *giveUpRig) changeFilesPolicy(parent string, key ed25519.PrivateKey) string {
	on := false
	return r.pushPolicy(parent, key, bus.RepoPolicy{EncryptionMode: bus.EncryptionOff, AllowFiles: true, RequireSigned: &on})
}

func (r *giveUpRig) pushPolicy(parent string, key ed25519.PrivateKey, policy bus.RepoPolicy) string {
	r.t.Helper()
	rec := bus.TeamRecord{V: bus.Version, Type: bus.TeamPolicy, At: time.Now().UTC(), AdminSeq: 2,
		Policy: &policy}
	msg, err := bus.EncodeSealed(rec, rec.Subject(), key, "owner-0001", brand.TeamRef)
	if err != nil {
		r.t.Fatal(err)
	}
	return r.pushRecord(brand.TeamRef, parent, msg)
}

func TestSigningPolicyReplaysAfterOlderStateSave(t *testing.T) {
	for _, tc := range []struct {
		name string
		on   bool
	}{{"on", true}, {"explicitly off", false}} {
		t.Run(tc.name, func(t *testing.T) {
			r := newGiveUpRig(t)
			signingTip := ""
			if tc.on {
				signingTip = recordedSigningTip
			}
			tip, _ := r.signingPolicy(tc.on, signingTip)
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
	tip, _ := r.signingPolicy(false, "")
	// The listing succeeds but the new team objects cannot be read in the first sync.
	r.d.known[brand.TeamRef] = tip
	const recipient = "bbbbbb"
	r.d.sessions[recipient] = &session{id: recipient, started: time.Now()}
	e := r.message("waiting for team history")
	e.To = bus.Addr(r.d.device, recipient)
	meshTip := r.append("", e)
	r.d.mode = modeCatchUp
	r.d.backlog[giveUpRef] = true
	r.d.backlogAt = time.Now()

	_ = r.d.pollOnce(r.ctx)
	if r.d.st.Processed[giveUpRef] != "" || len(r.d.st.Inbox[recipient]) != 0 {
		t.Error("the sync advanced the mesh log before reading the team history")
	}
	if r.d.backlogHold.IsZero() {
		t.Error("the catch-up timer was not paused")
	}
	r.d.backlogAt = r.d.backlogAt.Add(-catchUpLimit)
	r.d.backlogHold = r.d.backlogHold.Add(-catchUpLimit)

	delete(r.d.known, brand.TeamRef)
	r.sync()
	if got := r.d.st.Inbox[recipient]; r.d.st.Processed[giveUpRef] != meshTip || len(got) != 1 || got[0].Event.ID != e.ID {
		t.Fatal("the message should reach the inbox once the team history is available")
	}
}

func TestMeshFetchPastListingReadsTheLatestTeamPolicy(t *testing.T) {
	r := newGiveUpRig(t)
	root, owner := r.signingPolicy(false, "")
	r.sync()
	first := r.append("", r.message("listed message"))
	unlock := r.failFetches()
	var meshTip, teamTip string
	// A retry can see records published after the original listing. Both messages are valid
	// under either policy, so the assertion is on the policy the sync read before delivery.
	r.d.testFetched = func([]string) {
		r.d.testFetched = nil
		unlock()
		teamTip = r.changeFilesPolicy(root, owner)
		meshTip = r.append(first, r.message("message from after the listing"))
	}
	r.sync()
	if r.d.st.TeamTip != teamTip || r.d.st.Processed[giveUpRef] != meshTip || !r.d.st.TeamOwner.Policy.AllowFiles {
		t.Fatal("the sync should read the newer team policy along with the newer mesh tip")
	}
}

func TestMissingTeamRefKeepsTheFetchedSigningPolicy(t *testing.T) {
	r := newGiveUpRig(t)
	root, owner := r.signingPolicy(false, "")
	r.sync()
	before := r.message("before signing was required")
	before.To = bus.Addr(r.d.device, proto.CLISession)
	listed := r.append("", before)
	on := true
	teamTip := r.pushPolicy(root, owner, bus.RepoPolicy{EncryptionMode: bus.EncryptionOff,
		RequireSigned: &on, SignedTips: map[string]string{giveUpPeer: listed}})

	// Fetch the team ref in the batch and retry the mesh ref on its own.
	r.d.unfetched[giveUpRef] = fetchFail{sha: listed}
	var meshTip string
	r.d.testFetched = func([]string) {
		if meshTip == "" {
			after := r.message("after signing was required")
			after.To = before.To
			meshTip = r.append(listed, after)
			return
		}
		r.d.testFetched = nil
		r.git(r.remote, "update-ref", "-d", brand.TeamRef)
	}
	r.sync()

	if got := r.d.st.Inbox[proto.CLISession]; len(got) != 1 || got[0].Event.ID != before.ID {
		t.Errorf("inbox has %d messages, want only the message from before signing was required", len(got))
	}
	if r.d.st.TeamTip != teamTip || !r.d.st.TeamOwner.Policy.Signed() {
		t.Error("the sync should keep the fetched signing policy when the team ref disappears")
	}
	if r.d.st.Processed[giveUpRef] != meshTip {
		t.Error("the sync should finish reading the fetched mesh tip")
	}
}

func TestInterruptedTeamReadRetriesTheFetchedSigningPolicy(t *testing.T) {
	r := newGiveUpRig(t)
	root, owner := r.signingPolicy(false, "")
	r.sync()
	before := r.message("before signing was required")
	before.To = bus.Addr(r.d.device, proto.CLISession)
	cutoff := r.append("", before)
	on := true
	teamTip := r.pushPolicy(root, owner, bus.RepoPolicy{EncryptionMode: bus.EncryptionOff,
		RequireSigned: &on, SignedTips: map[string]string{giveUpPeer: cutoff}})
	after := r.message("after signing was required")
	after.To = before.To
	meshTip := r.append(cutoff, after)

	limit := r.d.opt.ReadFirstLimit
	r.d.testFetched = func([]string) {
		r.d.testFetched = nil
		r.git(r.remote, "update-ref", "-d", brand.TeamRef)
		r.d.opt.ReadFirstLimit = -time.Second // the read expires before it can apply a page
	}
	if err := r.d.pollOnce(r.ctx); !errors.Is(err, context.DeadlineExceeded) ||
		r.d.st.TeamTip != root || r.d.st.Processed[giveUpRef] != "" {
		t.Fatalf("the first poll should time out before reading the team or mesh log, got %v", err)
	}

	r.d.opt.ReadFirstLimit = limit
	r.sync()
	if got := r.d.st.Inbox[proto.CLISession]; len(got) != 1 || got[0].Event.ID != before.ID {
		t.Errorf("inbox has %d messages, want only the message from before signing was required", len(got))
	}
	if r.d.st.TeamTip != teamTip || r.d.st.TeamReadPending != "" || r.d.st.Processed[giveUpRef] != meshTip {
		t.Error("the second poll should verify the fetched policy and finish reading the mesh log")
	}
}

func TestSigningCutoffCoversTheOlderListedMeshTip(t *testing.T) {
	r := newGiveUpRig(t)
	root, owner := r.signingPolicy(false, "")
	r.sync()
	e := r.message("listed before signing was required")
	e.To = bus.Addr(r.d.device, proto.CLISession)
	listed := r.append("", e)
	unlock := r.failFetches()

	var fetched, teamTip string
	r.d.testFetched = func([]string) {
		if fetched == "" {
			// The first fetch failed after listing A. The retry fetches B.
			unlock()
			fetched = r.append(listed, r.message("recorded signing tip"))
			return
		}
		// The reader has B. The owner records it, then the sender writes C before the
		// second listing. The sync reads A with the new policy and keeps B for later.
		r.d.testFetched = nil
		on := true
		teamTip = r.pushPolicy(root, owner, bus.RepoPolicy{EncryptionMode: bus.EncryptionOff, RequireSigned: &on,
			SignedTips: map[string]string{giveUpPeer: fetched}})
		r.append(fetched, r.message("after the signing tip"))
	}
	r.sync()

	if r.d.st.TeamTip != teamTip || r.d.known[giveUpRef] != fetched || r.d.st.Processed[giveUpRef] != listed {
		t.Fatal("the sync should read the new policy and advance only to the first listed mesh tip")
	}
	if got := r.d.st.Inbox[proto.CLISession]; len(got) != 1 || got[0].Event.ID != e.ID {
		t.Fatal("the recorded signing tip should cover the message in the older listing")
	}
}

func TestMeshDeliveryWaitsForTheRecordedSigningTip(t *testing.T) {
	r := newGiveUpRig(t)
	root, owner := r.signingPolicy(false, "")
	r.sync()
	e := r.message("before the signing cutoff")
	e.To = bus.Addr(r.d.device, proto.CLISession)
	listed := r.append("", e)

	// The team ref is fetched separately after the mesh batch. The newer policy records
	// a tip the mesh fetch hasn't brought yet.
	teamListed := r.pushRecord(brand.TeamRef, root, "team log note")
	r.d.unfetched[brand.TeamRef] = fetchFail{sha: teamListed}
	var cutoff, policyTip string
	r.d.testFetched = func([]string) {
		r.d.testFetched = nil
		cutoff = r.append(listed, r.message("recorded cutoff"))
		on := true
		policyTip = r.pushPolicy(teamListed, owner, bus.RepoPolicy{EncryptionMode: bus.EncryptionOff, RequireSigned: &on,
			SignedTips: map[string]string{giveUpPeer: cutoff}})
	}
	r.sync()

	if local, err := r.d.repo.IsCommit(r.ctx, cutoff); local || err != nil {
		t.Fatalf("the recorded cutoff should still be missing, local = %v, err = %v", local, err)
	}
	if r.d.st.TeamTip != policyTip || r.d.known[giveUpRef] != listed {
		t.Fatal("the sync should see the newer policy with only the older mesh tip")
	}
	if r.d.st.Processed[giveUpRef] != "" || len(r.d.st.Inbox[proto.CLISession]) != 0 {
		t.Error("delivery and its cursor should wait for the recorded signing tip")
	}

	r.sync()
	if got := r.d.st.Inbox[proto.CLISession]; r.d.st.Processed[giveUpRef] != cutoff || len(got) != 2 || got[0].Event.ID != e.ID {
		t.Fatal("the earlier message should reach the inbox once the recorded tip is fetched")
	}
}

func TestMeshDeliveryStopsWaitingForAnUnavailableSigningTip(t *testing.T) {
	r := newGiveUpRig(t)
	r.signingPolicy(true, recordedSigningTip)
	r.sync()
	e := r.message("without a verifiable cutoff")
	e.To = bus.Addr(r.d.device, proto.CLISession)
	tip := r.append("", e)
	r.sync()
	wait := r.d.missingSigningTips[giveUpRef]
	if wait.sha != recordedSigningTip || r.d.st.Processed[giveUpRef] != "" {
		t.Fatal("the log should wait for the recorded tip before advancing")
	}

	wait.since = wait.since.Add(-signingPinWait)
	r.d.missingSigningTips[giveUpRef] = wait
	r.sync()
	if r.d.st.Processed[giveUpRef] != tip || len(r.d.st.Inbox[proto.CLISession]) != 0 {
		t.Fatal("after the wait expires the cursor should pass the unsigned message without delivering it")
	}
}

func TestRejectedTeamRewindKeepsDeliveryRunning(t *testing.T) {
	r := newGiveUpRig(t)
	root, owner := r.signingPolicy(false, "")
	tip := r.changeFilesPolicy(root, owner)
	r.sync()
	r.git(r.remote, "update-ref", brand.TeamRef, root)
	e := r.message("after a team rewind")
	e.To = bus.Addr(r.d.device, proto.CLISession)
	meshTip := r.append("", e)
	r.sync()
	if got := r.d.st.Inbox[proto.CLISession]; r.d.st.TeamTip != tip ||
		r.d.st.Processed[giveUpRef] != meshTip || len(got) != 1 || got[0].Event.ID != e.ID {
		t.Fatal("the sync should keep the verified policy and deliver the message")
	}
}

func TestSignedInboxDeliveryWaitsForSenderPin(t *testing.T) {
	r := newGiveUpRig(t)
	r.signingPolicy(true, "")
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
	tip := r.pushRecord(giveUpRef, "", sealed)
	old := r.message("older broadcast")
	old.At = old.At.Add(-2 * time.Minute)
	sealed, err = bus.EncodeSealedEvent(old, old.Line(), key, giveUpPeer, giveUpRef, tip)
	if err != nil {
		t.Fatal(err)
	}
	tip = r.pushRecord(giveUpRef, tip, sealed)
	r.d.mode = modeCatchUp
	r.d.backlog[giveUpRef] = true
	r.sync()
	if r.d.st.Processed[giveUpRef] != "" || len(r.d.st.Inbox[recipient]) != 0 || !r.d.backlog[giveUpRef] {
		t.Error("the sync should hold the message in catch-up mode while the signing key is missing")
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
		t.Fatalf("inbox has %d messages after pinning the sender, want the recent signed message once", len(got))
	}
}

func TestSigningPinWaitExpiresForTheWholeLog(t *testing.T) {
	r := newGiveUpRig(t)
	r.signingPolicy(true, "")
	r.sync()
	key := bus.NewSignKey()
	var tip string
	for _, subject := range []string{"first message", "second message"} {
		e := r.message(subject)
		e.To = bus.Addr(r.d.device, proto.CLISession)
		sealed, err := bus.EncodeSealedEvent(e, e.Line(), key, giveUpPeer, giveUpRef, tip)
		if err != nil {
			t.Fatal(err)
		}
		tip = r.pushRecord(giveUpRef, tip, sealed)
	}
	r.sync()
	since := r.d.missingPinSince[giveUpRef]
	if since.IsZero() || r.d.st.Processed[giveUpRef] != "" {
		t.Fatal("the log should be held for its missing signing key")
	}
	r.d.missingPinSince[giveUpRef] = since.Add(-signingPinWait)
	r.sync()
	if r.d.st.Processed[giveUpRef] != tip || len(r.d.st.Inbox[proto.CLISession]) != 0 {
		t.Fatal("the cursor should pass both unverifiable messages once the wait expires")
	}
}
