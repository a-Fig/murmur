package daemon

import (
	"crypto/ed25519"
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

func TestSigningDefaultsFollowTheRunningVersion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		version string
		on      bool
	}{
		{"0.5.7", false},
		{"0.5.8", true},
		{"v0.5.8", true},
		{"0.5.8-nightly.20261209", false},
		{"0.5.8-rc.1", false},
		{"0.1.0-dev", false},
		{"", false},
		{"0.5.8+local", false},
	} {
		t.Run(tc.version, func(t *testing.T) {
			check := func(source string, policy bus.RepoPolicy) {
				t.Helper()
				if policy.Signed() != tc.on || (policy.RequireSigned != nil) != tc.on {
					t.Fatalf("%s policy for %q = %+v; default on = %v", source, tc.version, policy, tc.on)
				}
			}

			newMesh := newGiveUpRig(t)
			msg, err := InitialTeamRecord(t.Context(), newMesh.gitDir, tc.version)
			if err != nil {
				t.Fatal(err)
			}
			var initial bus.TeamRecord
			if err := bus.Decode(msg, &initial); err != nil || initial.Policy == nil {
				t.Fatalf("init policy = %+v, decode error %v", initial.Policy, err)
			}
			check("mur init", *initial.Policy)
			newMesh.d.opt.BinaryVersion = tc.version
			newMesh.sync()
			if _, pushed, err := newMesh.d.teamWork(t.Context(), nil); err != nil || !pushed {
				t.Fatalf("seeding a new mesh: pushed = %v, error = %v", pushed, err)
			}
			check("daemon's new mesh", newMesh.d.st.TeamOwner.Policy)

			upgrade := newGiveUpRig(t)
			upgrade.d.opt.BinaryVersion = SignedVersion
			upgrade.sync()
			if _, pushed, err := upgrade.d.teamWork(t.Context(), nil); err != nil || !pushed {
				t.Fatalf("seeding a v0.5.7 mesh: pushed = %v, error = %v", pushed, err)
			}
			if upgrade.d.st.TeamOwner.Policy.RequireSigned != nil {
				t.Fatal("v0.5.7 left a signing setting")
			}
			upgrade.d.opt.BinaryVersion = tc.version
			if _, pushed, err := upgrade.d.teamWork(t.Context(), nil); err != nil || pushed != tc.on {
				t.Fatalf("an updated owner's first team work: pushed = %v, error = %v; want pushed = %v", pushed, err, tc.on)
			}
			check("updated owner's", upgrade.d.st.TeamOwner.Policy)
			if _, pushed, err := upgrade.d.teamWork(t.Context(), nil); err != nil || pushed {
				t.Fatalf("an updated owner's next team work: pushed = %v, error = %v; want nothing written", pushed, err)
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

func TestSigningPolicySurvivesAnOwnerOmittingIt(t *testing.T) {
	t.Parallel()
	for _, on := range []bool{true, false} {
		r := newGiveUpRig(t)
		signingTip := ""
		if on {
			signingTip = recordedSigningTip
		}
		root, owner := r.signingPolicy(on, signingTip)
		// A v0.5.7 owner that omits RequireSigned also omits SubagentsOff when changing files.
		tip := r.pushPolicy(root, owner, bus.RepoPolicy{EncryptionMode: bus.EncryptionOff, AllowFiles: true})
		r.sync()
		check := func() {
			t.Helper()
			p := r.d.st.TeamOwner.Policy
			if p.RequireSigned == nil || p.Signed() != on || p.SignedTips[giveUpPeer] != signingTip || !p.AllowFiles {
				t.Fatalf("setting on=%v and cutoff %q were lost after the files change: %+v", on, signingTip, p)
			}
		}
		check()

		// The old daemon can keep the cache version while replacing the cached policy with the
		// record that had no setting. The re-upgrade must replay before acting on the unset field.
		r.d.st.SigningPolicyCached = false
		r.d.st.TeamOwner.Policy.RequireSigned = nil
		r.d.st.TeamOwner.Policy.SignedTips = nil
		r.d.saveLocked()
		r.open()
		if r.d.st.TeamReplayThrough != tip {
			t.Fatalf("cached policy should be replayed through %s", tip)
		}
		r.sync()
		check()
	}
}

func TestManualSigningRequiresOnlineDevicesToSupportSigning(t *testing.T) {
	t.Parallel()
	r := newGiveUpRig(t)
	r.sync()
	if _, pushed, err := r.d.teamWork(t.Context(), nil); err != nil || !pushed {
		t.Fatalf("seeding an unset policy: pushed = %v, error = %v", pushed, err)
	}
	now := r.d.lastPollOK
	r.d.peers["old-a"] = &peer{pres: bus.Presence{Owner: "Ada", TeamAdmin: 4}, lastChange: now}
	r.d.peers["old-b"] = &peer{pres: bus.Presence{Owner: "Bo"}, lastChange: now}
	r.d.peers["old-c"] = &peer{pres: bus.Presence{Owner: "Cy", TeamAdmin: 4}, lastChange: now.Add(-2 * r.d.opt.StaleAfter)}
	r.d.peers["v057"] = &peer{pres: bus.Presence{Owner: "Dee", TeamAdmin: 5}, lastChange: now}
	on := true
	change := repoPolicyChange{signed: &on}
	if _, err := r.d.nextRepoPolicyLocked(change); err == nil || err.Error() != "update Murmur on Ada, Bo before requiring signed messages" {
		t.Fatalf("manual On should name both online older devices, got %v", err)
	}
	delete(r.d.peers, "old-a")
	delete(r.d.peers, "old-b")
	policy, err := r.d.nextRepoPolicyLocked(change)
	if err != nil || !policy.Signed() {
		t.Fatalf("manual On with v0.5.7 online: policy %+v, error %v", policy, err)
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
