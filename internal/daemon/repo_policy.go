package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/update"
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

// teamPolicyVersion is the cached policy format (state.TeamPolicyV): 1 added AutoRotate,
// 2 RequireSigned and SignedTips, 3 SubagentsOff, and 4 preserves the last explicit signing policy
// when a later record omits it.
const teamPolicyVersion = 4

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

// setRepoSigned turns "require signed messages" on or off, from mur owner or the page.
func (d *Daemon) setRepoSigned(ctx context.Context, on bool) error {
	return d.writeTeamAdmin(ctx, &teamAsk{policy: &repoPolicyChange{signed: &on}})
}

// modesLevel is the TeamAdmin of the first release that switches encryption modes (v0.5.6).
const modesLevel = 4

// releaseRequiresSigning enables signing by default in stable releases after v0.5.7, which signed
// every event to give teammates a release to upgrade to before owners start requiring seals.
func releaseRequiresSigning(version string) bool {
	return update.StableVersion(version) && update.After(version, SignedVersion)
}

// defaultSigning is the daemon's default for a new mesh or an existing policy with no setting.
func (d *Daemon) defaultSigning() bool {
	if d.opt.MeshSigning != "" {
		return d.opt.MeshSigning == "on"
	}
	return releaseRequiresSigning(d.opt.BinaryVersion)
}

// requireSigningLocked records the logs' tips as this device last listed them.
func (d *Daemon) requireSigningLocked(policy *bus.RepoPolicy) {
	on := true
	policy.RequireSigned, policy.SignedTips = &on, d.signedTipsLocked()
}

// nextRepoPolicyLocked applies a change requested by the owner.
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
	if change.signed != nil && *change.signed && !policy.Signed() {
		var older []string
		for _, dev := range sortedKeys(d.peers) {
			p := d.peers[dev]
			if !d.staleLocked(p) && p.pres.TeamAdmin < signedLevel {
				older = append(older, d.deviceCalledLocked(dev))
			}
		}
		if len(older) != 0 {
			return bus.RepoPolicy{}, fmt.Errorf("update Murmur on %s before requiring signed messages", strings.Join(older, ", "))
		}
		d.requireSigningLocked(&policy)
	} else if change.signed != nil && !*change.signed {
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
