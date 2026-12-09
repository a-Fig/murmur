package daemon

import (
	"context"
	"crypto/ed25519"
	"errors"
	"log"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/gitx"
	"github.com/a-Fig/murmur/internal/proto"
)

func TestMeshOwnerOrdersTeamAdministration(t *testing.T) {
	d, _ := keyRig(t)
	owner, teammate := bus.NewSignKey(), bus.NewSignKey()
	policy := bus.RepoPolicy{EncryptionMode: "team", AllowFiles: true}
	apply := func(r bus.TeamRecord, sign ed25519.PrivateKey, device string, root bool) {
		t.Helper()
		msg, err := bus.EncodeSealed(r, r.Subject(), sign, device, brand.TeamRef)
		if err != nil {
			t.Fatal(err)
		}
		d.applyTeamRecordLocked(bus.Commit{Message: msg}, root)
	}
	epoch := func(seq uint64) bus.TeamRecord {
		t.Helper()
		r, err := bus.NewEpoch(bus.NewBoxKey(), map[string]string{d.device: bus.BoxPublic(d.boxKey)}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		r.AdminSeq = seq
		return r
	}
	genesis := epoch(1)
	genesis.Policy = &policy
	apply(genesis, owner, "owner-0001", false)
	if d.st.TeamOwner != nil || len(d.st.Epochs) != 0 {
		t.Fatal("a non-root epoch made this mesh owned")
	}
	apply(genesis, owner, "owner-0001", true)
	apply(epoch(2), teammate, "peer-0001", false)
	apply(epoch(2), teammate, "owner-0001", false)
	apply(epoch(0), owner, "owner-0001", false)
	if d.st.TeamOwner == nil || d.st.TeamOwner.Key != bus.SignPublic(owner) || len(d.st.Epochs) != 1 {
		t.Fatal("the root did not pin the owner or an unauthorized epoch was accepted")
	}
	update := bus.TeamRecord{V: bus.Version, Type: bus.TeamPolicy, AdminSeq: 2, Policy: &policy}
	apply(update, teammate, "owner-0001", false)
	if d.st.TeamOwner.Seq != 1 {
		t.Fatal("accepted a policy with the wrong owner key")
	}
	apply(update, owner, "owner-0001", false)
	apply(epoch(3), owner, "owner-0001", false)
	apply(update, owner, "owner-0001", false)
	if d.st.TeamOwner.Seq != 3 || len(d.st.Epochs) != 2 {
		t.Fatalf("after rotation and replay, owner sequence %d and %d epochs", d.st.TeamOwner.Seq, len(d.st.Epochs))
	}
}

func TestAutomaticRotationSkipsNonOwnerDevices(t *testing.T) {
	d, _ := keyRig(t)
	d.st.TeamOwnerChecked = true
	d.st.TeamOwner = &meshOwner{Device: "owner-0001", Policy: bus.RepoPolicy{EncryptionMode: "team", AllowFiles: true, AutoRotate: true}}
	delay := d.checkForDepartures(t.Context(), func(context.Context, string) ([]string, error) {
		t.Fatal("a teammate's daemon called GitHub to check collaborators")
		return nil, nil
	})
	if delay != rotationCheck {
		t.Fatalf("next check in %s, want %s", delay, rotationCheck)
	}
}

// With automatic rotation off (#1285), the owner's own daemon doesn't call GitHub either.
func TestAutomaticRotationOffSkipsTheOwner(t *testing.T) {
	d, _ := keyRig(t)
	d.signKey = bus.NewSignKey()
	d.st.TeamOwnerChecked = true
	d.st.TeamOwner = &meshOwner{Device: d.device, Key: bus.SignPublic(d.signKey), Policy: bus.RepoPolicy{EncryptionMode: "team", AllowFiles: true}}
	if !d.isOwnerLocked() {
		t.Fatal("fixture device doesn't own the mesh")
	}
	delay := d.checkForDepartures(t.Context(), func(context.Context, string) ([]string, error) {
		t.Fatal("the owner's daemon called GitHub with automatic rotation off")
		return nil, nil
	})
	if delay != rotationCheck {
		t.Fatalf("next check in %s, want %s", delay, rotationCheck)
	}
}

func TestLegacyOwnershipKeepsEarlierEpochs(t *testing.T) {
	d, _ := keyRig(t)
	owner := bus.Seal{By: "owner-0001", Key: bus.SignPublic(bus.NewSignKey())}
	peer := bus.Seal{By: "peer-0001", Key: bus.SignPublic(bus.NewSignKey())}
	epoch := bus.TeamRecord{Type: bus.TeamEpoch}
	if !d.acceptTeamAdminLocked("first", epoch, owner, false) ||
		!d.acceptTeamAdminLocked("rotation", epoch, peer, false) {
		t.Fatal("legacy epochs were rejected")
	}
	policy := d.st.TeamOwner.Policy
	checkpoint := bus.TeamRecord{Type: bus.TeamPolicy, AdminSeq: 1, Policy: &policy}
	if d.acceptTeamAdminLocked("untrusted", checkpoint, peer, false) {
		t.Fatal("a later epoch's creator sealed the legacy checkpoint")
	}
	if !d.acceptTeamAdminLocked("checkpoint", checkpoint, owner, false) {
		t.Fatal("the first epoch's creator could not seal the legacy checkpoint")
	}
	if d.acceptTeamAdminLocked("late", epoch, peer, false) {
		t.Fatal("accepted an unsequenced rotation after sealing ownership")
	}
}

func TestFirstLegacyEpochTakesPrecedenceOverPresencePin(t *testing.T) {
	d, _ := keyRig(t)
	creator, conflicting := bus.NewSignKey(), bus.NewSignKey()
	device := "owner-0001"
	d.st.Pins[device] = &keyPin{Sign: bus.SignPublic(conflicting)}
	r, err := bus.NewEpoch(bus.NewBoxKey(), map[string]string{d.device: bus.BoxPublic(d.boxKey)}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	msg, err := bus.EncodeSealed(r, r.Subject(), creator, device, brand.TeamRef)
	if err != nil {
		t.Fatal(err)
	}
	d.applyTeamLocked(bus.Commit{SHA: "first", Message: msg})
	o := d.st.TeamOwner
	if o == nil || o.Key != bus.SignPublic(creator) || d.st.Pins[device].Sign != o.Key {
		t.Fatal("the first epoch did not bind the owner to its signing key")
	}
}

func TestTransferWaitsForActiveDevicesToUnderstandIt(t *testing.T) {
	d, _ := keyRig(t)
	d.signKey = bus.NewSignKey()
	d.st.TeamOwner = &meshOwner{Device: d.device, Key: bus.SignPublic(d.signKey), Seq: 1}
	d.st.TeamOwnerChecked = true
	to := "peer-0001"
	d.st.Pins[to] = &keyPin{Sign: bus.SignPublic(bus.NewSignKey()), Box: bus.BoxPublic(bus.NewBoxKey())}
	d.peers[to] = &peer{pres: bus.Presence{Device: to, TeamAdmin: teamAdminLevel}}
	old := "peer-0002"
	d.peers[old] = &peer{pres: bus.Presence{Device: old}}
	if _, err := d.ownerTransferLocked(to, time.Now()); err == nil {
		t.Fatal("transferred ownership with an older device online")
	}
	d.peers[old].pres.TeamAdmin = signedLevel
	// A bystander peer at v0.5.7 (signedLevel) understands TeamTransfer and does not block a
	// transfer between two updated clones, while the recipient itself must be at teamAdminLevel (#1499).
	d.peers[to].pres.TeamAdmin = signedLevel
	if _, err := d.ownerTransferLocked(to, time.Now()); err == nil || !strings.Contains(err.Error(), "update Murmur on") {
		t.Fatalf("transferred ownership to a recipient below teamAdminLevel: %v", err)
	}
	d.peers[to].pres.TeamAdmin = teamAdminLevel
	if _, err := d.ownerTransferLocked(to, time.Now()); err != nil {
		t.Fatalf("transfer blocked by an active v0.5.7 bystander peer: %v", err)
	}
	d.peers[old].pres.TeamAdmin = teamAdminLevel
	// The recipient also has to follow the automatic rotation setting: as owner, an older version
	// would rotate with it off, and drop it when it signs the next policy (Sol's review of #1289).
	d.peers[to].pres.TeamAdmin = 0
	if _, err := d.ownerTransferLocked(to, time.Now()); err == nil || !strings.Contains(err.Error(), "update Murmur on") {
		t.Fatalf("transferred ownership to a device that ignores the rotation setting: %v", err)
	}
	d.peers[to].pres.TeamAdmin = teamAdminLevel
	if _, err := d.ownerTransferLocked(to, time.Now()); err != nil {
		t.Fatalf("transfer after the active device updates: %v", err)
	}
	// A sync, not this transfer's own, can list a newer presence from the recipient before this
	// device reads it: the one read is superseded once it is listed (Sol's third review of #1289).
	d.peers[to].writtenOf, d.peers[to].listed = "read", "read"
	d.notePresencesListedLocked(map[string]string{brand.PresencePrefix + to: "listed"})
	if _, err := d.ownerTransferLocked(to, time.Now()); err == nil || !strings.Contains(err.Error(), "Try again after it syncs") {
		t.Fatalf("transferred ownership on a presence a listing superseded: %v", err)
	}
	d.peers[to].writtenOf, d.peers[to].listed = "listed", "listed"
	if _, err := d.ownerTransferLocked(to, time.Now()); err != nil {
		t.Fatalf("transfer once the listed presence is read: %v", err)
	}
	// A newer presence from the recipient, listed but not read (its fetch failed), may say it went
	// back to an older version: what the one before said isn't taken for it (Sol's re-review of #1289).
	d.sawPresence(to, "newer", false)
	if _, err := d.ownerTransferLocked(to, time.Now()); err == nil || !strings.Contains(err.Error(), "Try again after it syncs") {
		t.Fatalf("transferred ownership on a superseded presence: %v", err)
	}
	// A presence the sync read and refused (it doesn't verify, is from a newer version, or is
	// too large) won't be read again: the owner is told to update Murmur on it, not to try again,
	// and the transfer still waits, as a refused presence may say less than the one before (#1293).
	d.peers[to].writtenOf, d.peers[to].listed, d.peers[to].sha = "good", "good", "good"
	d.sawPresence(to, "refused", true)
	d.notePresencesListedLocked(map[string]string{brand.PresencePrefix + to: "refused"})
	for range 2 {
		_, err := d.ownerTransferLocked(to, time.Now())
		if err == nil || !strings.Contains(err.Error(), "Update Murmur on both devices") || strings.Contains(err.Error(), "Try again") {
			t.Fatalf("transfer on a presence the sync refused: %v", err)
		}
	}
	d.peers[to].writtenOf, d.peers[to].listed, d.peers[to].sha = "good", "good", "good"
	d.refusedSHA = map[string]string{to: "forged"}
	d.notePresencesListedLocked(map[string]string{brand.PresencePrefix + to: "forged"})
	if _, err := d.ownerTransferLocked(to, time.Now()); err == nil || !strings.Contains(err.Error(), "Update Murmur on both devices") {
		t.Fatalf("transfer on a presence that isn't the device's own: %v", err)
	}
}

type cancelOnUnsealed struct{ cancel context.CancelFunc }

func (w cancelOnUnsealed) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "which isn't sealed") {
		w.cancel()
	}
	return len(p), nil
}

func TestTeamReadPausesWritesThroughAnInterruptedModeChange(t *testing.T) {
	d, _ := keyRig(t)
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", dir)
	d.repo = &bus.Repo{
		Git: gitx.Git{Dir: filepath.Join(dir, ".git")}, Page: 1,
		Name: "Fixture Owner", Email: "owner@example.invalid",
	}
	d.maxRecord = bus.MaxRecord
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d.log = log.New(cancelOnUnsealed{cancel}, "", 0)
	sign := bus.NewSignKey()
	add := func(parent string, r bus.TeamRecord) string {
		t.Helper()
		msg, err := bus.EncodeSealed(r, r.Subject(), sign, "owner-0001", brand.TeamRef)
		if err != nil {
			t.Fatal(err)
		}
		sha, err := d.repo.NewCommit(t.Context(), parent, msg)
		if err != nil {
			t.Fatal(err)
		}
		return sha
	}
	now := time.Now().UTC()
	epoch, err := bus.NewEpoch(bus.NewBoxKey(), map[string]string{"owner-0001": bus.BoxPublic(bus.NewBoxKey())}, now)
	if err != nil {
		t.Fatal(err)
	}
	epoch.AdminSeq = 1
	epoch.Policy = &bus.RepoPolicy{EncryptionMode: bus.EncryptionOff, AllowFiles: true}
	root := add("", epoch)
	junk, err := d.repo.NewCommit(t.Context(), root, "unsealed record")
	if err != nil {
		t.Fatal(err)
	}
	tip := add(junk, bus.TeamRecord{V: bus.Version, Type: bus.TeamPolicy, At: now, AdminSeq: 2,
		Policy: &bus.RepoPolicy{EncryptionMode: bus.EncryptionPrivate, AllowFiles: true}})

	d.processTeam(ctx, tip)
	if d.st.TeamTip != junk || d.repoModeLocked() != bus.EncryptionOff {
		t.Fatalf("expected the read to pause on Off: tip %s, mode %s", d.st.TeamTip, d.repoModeLocked())
	}
	teamMsg := bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.Message, At: now,
		From: bus.Addr("owner-0001", "aaaaaa"), To: bus.Addr(d.device, "bbbbbb"), Subject: "needs a grant"}
	encrypted, err := bus.EncryptEvent(teamMsg, "owner-0001", map[string]string{epoch.ID: epoch.Pub})
	if err != nil {
		t.Fatal(err)
	}
	assertBlocked := func(d *Daemon) {
		t.Helper()
		if _, err := d.encryptEventLocked(bus.Event{}); !errors.Is(err, errTeamHistoryPending) {
			t.Fatalf("event encoding used the intermediate policy: %v", err)
		}
		if err := d.publishPresence(t.Context()); !errors.Is(err, errTeamHistoryPending) {
			t.Fatalf("presence used the intermediate policy: %v", err)
		}
		if err := d.checkRepoWriteMode(d.repoModeStamp.Load()); !errors.Is(err, errTeamHistoryPending) {
			t.Fatalf("push slot accepted an already encoded record: %v", err)
		}
		if _, ok, wait := d.openEventLocked(encrypted, "owner-0001", "mesh/owner-0001", "message"); ok || !wait {
			t.Fatal("the intermediate Off policy skipped an event awaiting its team key")
		}
	}
	assertBlocked(d)

	// The rig's state.json has no teamPolicyCacheV, so the restart reads the history again from its root,
	// one commit a page, past the cached tip: only the first page starts the state over.
	restarted, _ := keyRig(t)
	restarted.dir, restarted.repo, restarted.maxRecord = d.dir, d.repo, d.maxRecord
	if err := restarted.loadState(); err != nil {
		t.Fatal(err)
	}
	assertBlocked(restarted)
	restarted.processTeam(t.Context(), junk) // a rewound remote still has to finish the accepted tip
	if restarted.st.TeamTip != tip || restarted.repoModeLocked() != bus.EncryptionPrivate {
		t.Fatalf("expected the verified Private policy: tip %s, mode %s", restarted.st.TeamTip, restarted.repoModeLocked())
	}
	e := bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.Message, At: now,
		From: bus.Addr(restarted.device, "aaaaaa"), To: bus.Addr("peer-0001", "bbbbbb"), Subject: "test"}
	boxed, err := restarted.encryptEventLocked(e)
	if err != nil || boxed.Box == nil {
		t.Fatalf("expected writing to resume with Private encryption: %v", err)
	}
}

// Upgrading from a cached state before #1499 — or rolling back to v0.5.7 (which preserves
// teamPolicyCacheV >= 2 while dropping unknown fields) and re-upgrading — replays team history and
// restores SubagentsOff. An older v0.5.7 owner writing another policy setting (SubagentsOff == nil)
// also preserves the last explicit SubagentsOff until a newer owner explicitly sets subagentsOff=false.
// And on a fresh clone before first sync, the daemon's own subagentsAllowed gate fails closed (#1499).
func TestTeamPolicyVersionRestoresSubagentsOff(t *testing.T) {
	d, _ := keyRig(t)
	// Fresh clone with deviceSubagents on before any sync: subagentPolicyKnown is false, so
	// subagentsAllowed fails closed without falsely marking repoSubagentsOff.
	d.deviceSubagents.Store(true)
	d.refreshRepoSubagentsLocked()
	if d.subagentsAllowed() || d.subagentPolicyKnown.Load() || !d.repoAllowsSubagents() {
		t.Fatalf("fresh clone before sync: allowed=%v known=%v repoAllows=%v",
			d.subagentsAllowed(), d.subagentPolicyKnown.Load(), d.repoAllowsSubagents())
	}

	dir := t.TempDir()
	runGit(t, dir, "init", "-q", dir)
	d.repo = &bus.Repo{
		Git: gitx.Git{Dir: filepath.Join(dir, ".git")}, Page: 10,
		Name: "Fixture Owner", Email: "owner@example.invalid",
	}
	d.maxRecord = bus.MaxRecord
	sign := bus.NewSignKey()
	add := func(parent string, r bus.TeamRecord) string {
		t.Helper()
		msg, err := bus.EncodeSealed(r, r.Subject(), sign, "owner-0001", brand.TeamRef)
		if err != nil {
			t.Fatal(err)
		}
		sha, err := d.repo.NewCommit(t.Context(), parent, msg)
		if err != nil {
			t.Fatal(err)
		}
		return sha
	}
	now := time.Now().UTC()
	epoch, err := bus.NewEpoch(bus.NewBoxKey(), map[string]string{"owner-0001": bus.BoxPublic(bus.NewBoxKey())}, now)
	if err != nil {
		t.Fatal(err)
	}
	epoch.AdminSeq = 1
	epoch.Policy = &bus.RepoPolicy{EncryptionMode: bus.EncryptionTeam, AllowFiles: true}
	root := add("", epoch)
	off := true
	disabledTip := add(root, bus.TeamRecord{V: bus.Version, Type: bus.TeamPolicy, At: now, AdminSeq: 2,
		Policy: &bus.RepoPolicy{EncryptionMode: bus.EncryptionTeam, AllowFiles: true, SubagentsOff: &off}})
	// Simulate an older v0.5.7 owner changing AllowFiles without knowing SubagentsOff (nil).
	tip := add(disabledTip, bus.TeamRecord{V: bus.Version, Type: bus.TeamPolicy, At: now, AdminSeq: 3,
		Policy: &bus.RepoPolicy{EncryptionMode: bus.EncryptionTeam, AllowFiles: false}})

	// Simulate state saved by v0.5.7 after a rollback: v0.5.7 keeps teamPolicyCacheV == 3 and
	// TeamTip, drops SubagentsOff from Policy, and drops SubagentPolicyCached from state.json.
	d.st.TeamTip = tip
	d.st.TeamPolicyV = teamPolicyVersion
	d.st.SubagentPolicyCached = false
	d.st.TeamOwner = &meshOwner{Device: "owner-0001", Key: bus.SignPublic(sign), Seq: 3,
		Policy: bus.RepoPolicy{EncryptionMode: bus.EncryptionTeam, AllowFiles: false}}
	d.st.TeamOwnerChecked = true
	d.saveLocked()

	restarted, _ := keyRig(t)
	restarted.dir, restarted.repo, restarted.maxRecord = d.dir, d.repo, d.maxRecord
	restarted.deviceSubagents.Store(true)
	if err := restarted.loadState(); err != nil {
		t.Fatal(err)
	}
	// While team history verification is pending, subagentsAllowed fails closed (#1499).
	restarted.refreshRepoSubagentsLocked()
	if restarted.subagentsAllowed() || restarted.subagentPolicyKnown.Load() {
		t.Fatal("expected subagentsAllowed to fail closed while team history is unverified")
	}
	restarted.processTeam(t.Context(), tip)
	if restarted.st.TeamPolicyV != teamPolicyVersion || !restarted.st.SubagentPolicyCached ||
		!restarted.st.TeamOwner.Policy.SubagentsDisabled() || restarted.repoAllowsSubagents() || restarted.subagentsAllowed() {
		t.Fatalf("after replay past v0.5.7 allowFiles update: cacheV=%d cached=%v subagentsOff=%v repoAllows=%v allowed=%v",
			restarted.st.TeamPolicyV, restarted.st.SubagentPolicyCached, restarted.st.TeamOwner.Policy.SubagentsOff,
			restarted.repoAllowsSubagents(), restarted.subagentsAllowed())
	}

	// An explicit subagentsOff=false from an updated owner turns subagents back on.
	on := false
	reEnabledTip := add(tip, bus.TeamRecord{V: bus.Version, Type: bus.TeamPolicy, At: now, AdminSeq: 4,
		Policy: &bus.RepoPolicy{EncryptionMode: bus.EncryptionTeam, AllowFiles: false, SubagentsOff: &on}})
	restarted.processTeam(t.Context(), reEnabledTip)
	if restarted.st.TeamOwner.Policy.SubagentsDisabled() || !restarted.repoAllowsSubagents() || !restarted.subagentsAllowed() {
		t.Fatalf("after explicit subagentsOff=false: subagentsOff=%v repoAllows=%v allowed=%v",
			restarted.st.TeamOwner.Policy.SubagentsOff, restarted.repoAllowsSubagents(), restarted.subagentsAllowed())
	}

	// Between pages of a live team sync (e.g. a grant-only update setting TeamReplayThrough), a
	// readiness query (OpSubagents) or refreshRepoSubagentsLocked must not clear child inboxes or
	// advance subagentsEpoch (#1499).
	restarted.firstSync = make(chan struct{})
	close(restarted.firstSync)
	restarted.kids = map[string]kid{"kid1": {}}
	restarted.st.Inbox["kid1"] = []*inMsg{{Event: bus.Event{ID: "m1", Subject: "keep me"}}}
	epochBefore := restarted.subagentsEpoch.Load()
	restarted.st.TeamReplayThrough = "deadbeef"
	resp := restarted.handle(t.Context(), proto.Request{Op: proto.OpSubagents, Subagent: true})
	restarted.refreshRepoSubagentsLocked()
	if !resp.OK || !resp.SubagentsAllowed {
		t.Fatalf("OpSubagents during live mid-page sync: %+v, want allowed", resp)
	}
	if len(restarted.st.Inbox["kid1"]) != 1 {
		t.Fatalf("child inbox cleared during live mid-page sync: %d messages left", len(restarted.st.Inbox["kid1"]))
	}
	if got := restarted.subagentsEpoch.Load(); got != epochBefore {
		t.Fatalf("subagentsEpoch advanced during live mid-page sync: %d -> %d", epochBefore, got)
	}
}
