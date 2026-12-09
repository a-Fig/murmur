package daemon

import (
	"context"
	"errors"
	"fmt"

	"github.com/a-Fig/murmur/internal/bus"
)

// teamAdminLevel is what this daemon's presence says in TeamAdmin: it understands every signed team
// action, ownership transfers, encryption modes, the files policy, the policy's AutoRotate (#1285),
// RequireSigned (#1430) and SubagentsOff (#1499). Released daemons publish 0 (v0.5.5 and older),
// 4 (v0.5.6) or 5 (v0.5.7); levels 1 to 3 were in nightlies only. An owner from before a setting
// drops it when it re-signs the policy, so ownership goes only to a device at this level.
const teamAdminLevel = 6

// signedLevel is the TeamAdmin of the first release that signs every event (v0.5.7, #1430).
const signedLevel = 5

// teamAdminKnown says the device of p understands every signed team action (teamAdminLevel).
func teamAdminKnown(p *peer) bool {
	return p.pres.TeamAdmin >= teamAdminLevel
}

// teamPolicyVersion is the RepoPolicy fields this daemon caches (state.TeamPolicyV): 1 is AutoRotate,
// 2 RequireSigned and SignedTips, 3 SubagentsOff.
const teamPolicyVersion = 3

var errRepoModeChanged = errors.New("the repo's encryption mode changed. Send the message again.")

// A policy change names only the setting the owner asked to change. The daemon merges it with
// the policy read at the current team tip, so a retry preserves other settings changed meanwhile.
type repoPolicyChange struct {
	mode           *string
	allowFiles     *bool
	autoRotate     *bool
	signed         *bool
	allowSubagents *bool
}

func (d *Daemon) setRepoMode(ctx context.Context, mode string) error {
	if !bus.ValidEncryptionMode(mode) {
		return fmt.Errorf("%q is not a repo encryption mode. Choose team, private or off.", mode)
	}
	return d.writeTeamAdmin(ctx, &teamAsk{policy: &repoPolicyChange{mode: &mode}})
}

func (d *Daemon) setRepoFilesAllowed(ctx context.Context, allow bool) error {
	return d.writeTeamAdmin(ctx, &teamAsk{policy: &repoPolicyChange{allowFiles: &allow}})
}

func (d *Daemon) setRepoAutoRotate(ctx context.Context, on bool) error {
	return d.writeTeamAdmin(ctx, &teamAsk{policy: &repoPolicyChange{autoRotate: &on}})
}

func (d *Daemon) setRepoSubagentsAllowed(ctx context.Context, allow bool) error {
	return d.writeTeamAdmin(ctx, &teamAsk{policy: &repoPolicyChange{allowSubagents: &allow}})
}

// errSignedLater is what turning "require signed messages" on gets in a release (#1471).
var errSignedLater = errors.New("Require signed messages can't be turned on in this version of Murmur. A later release brings it, once every device signs what it sends.")

// setRepoSigned turns "require signed messages" on or off, from mur owner or the page. No release
// turns it on (#1471): a device on v0.5.6 or older can't sign, so its messages would stop arriving
// the moment the owner did. v0.5.7 only signs, and a later release brings the switch back, when
// every updated device already signs (#1473). Off is always taken, for a mesh that a nightly or a
// release candidate turned on, and changes nothing where the policy has no setting
// (nextRepoPolicyLocked). Tests turn it on, with MeshSigning set.
func (d *Daemon) setRepoSigned(ctx context.Context, on bool) error {
	if on && d.opt.MeshSigning == "" {
		return errSignedLater
	}
	return d.writeTeamAdmin(ctx, &teamAsk{policy: &repoPolicyChange{signed: &on}})
}

// modesLevel is the TeamAdmin of the first release that switches encryption modes (v0.5.6).
const modesLevel = 4

// defaultSigning says this daemon turns "require signed messages" on by itself, in a mesh it makes
// and for a policy that has no setting. No release does (#1471): until rc.1 a stable one did, which
// would have cut off every teammate who updated after the owner. Only a test's MeshSigning says so
// now, and #1473 is where a release does again.
func (d *Daemon) defaultSigning() bool {
	return d.opt.MeshSigning == "on"
}

// nextRepoPolicyLocked applies the change. A policy with no signing setting keeps none, unless
// defaultSigning. Turning it on records the logs' tips as this device last listed them.
func (d *Daemon) nextRepoPolicyLocked(change repoPolicyChange) (bus.RepoPolicy, error) {
	if err := d.checkOwnerHistoryLocked(); err != nil {
		return bus.RepoPolicy{}, err
	}
	if !d.isOwnerLocked() {
		return bus.RepoPolicy{}, errors.New("only the mesh owner can change repo settings")
	}
	policy := d.st.TeamOwner.Policy
	if change.mode != nil && *change.mode != policy.EncryptionMode {
		for _, dev := range sortedKeys(d.peers) {
			p := d.peers[dev]
			if !d.staleLocked(p) && p.pres.TeamAdmin < modesLevel {
				return bus.RepoPolicy{}, fmt.Errorf("update Murmur on %s before switching encryption modes", d.deviceCalledLocked(dev))
			}
		}
		policy.EncryptionMode = *change.mode
	}
	if change.allowFiles != nil {
		policy.AllowFiles = *change.allowFiles
	}
	if change.autoRotate != nil {
		policy.AutoRotate = *change.autoRotate
	}
	if change.allowSubagents != nil {
		off := !*change.allowSubagents
		policy.SubagentsOff = &off
	}
	if on := change.signed == nil && policy.RequireSigned == nil && d.defaultSigning() || change.signed != nil && *change.signed; on && !policy.Signed() {
		policy.RequireSigned, policy.SignedTips = &on, d.signedTipsLocked()
	} else if change.signed != nil && !*change.signed && (policy.RequireSigned != nil || d.opt.MeshSigning != "") {
		// In a release, Off is written only over a setting: a policy that has none keeps none, as an
		// explicit Off there would keep a later release from turning it on (#1471, #1473).
		policy.RequireSigned, policy.SignedTips = change.signed, nil
	}
	return policy, nil
}

// checkRepoWriteMode is used at the push slot, after a record was encoded.
func (d *Daemon) checkRepoWriteMode(stamp uint64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.repoModeStamp.Load() != stamp {
		return errRepoModeChanged
	}
	return d.checkOwnerHistoryLocked()
}

// repoModeLocked defaults to team encryption until this device has an owner policy.
func (d *Daemon) repoModeLocked() string {
	if o := d.st.TeamOwner; o != nil {
		return o.Policy.EncryptionMode
	}
	return bus.EncryptionTeam
}
