package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/bus"
)

// meshOwner remains pinned if the team ref disappears or is rewritten.
type meshOwner struct {
	Device string         `json:"device"`
	Key    string         `json:"key"`
	Seq    uint64         `json:"seq"`
	Tip    string         `json:"tip"` // most recent verified owner action
	Policy bus.RepoPolicy `json:"policy"`
}

// OwnerNote is what `mur owner` says in the owning clone. Ownership is this clone's device ID and
// signing key, so deleting the clone, or its .git/murmur, before a transfer leaves the mesh with no
// one who can administer it (#1287).
const OwnerNote = "This clone is the mesh owner. Before you delete it or its .git/" + brand.StateDir + " folder, run `" +
	brand.Command + " owner transfer DEVICE`. Without this clone, nobody can rotate the team key, change the repo's settings or transfer ownership again."

// OwnsMesh says whether the clone with this git directory owns its mesh, as its daemon last saved,
// read from its files so a leave or an uninstall can ask with the daemon stopped. A clone whose files
// can't be read says no: a missing or corrupt state.json reads as not owning, though its device and
// keys still own the mesh and its daemon finds that again on its next start. A no never blocks
// anyone, so the cost of a wrong no is a missed warning. It reads the saved owner as is, without
// the history-verification flags `mur owner` waits on, so a daemon stopped partway through its first
// owner-aware replay can leave an earlier owner here (narrow, and it errs toward a warning).
func OwnsMesh(gitDir string) bool {
	dir := filepath.Join(gitDir, brand.StateDir)
	b, err := readStateRetry(filepath.Join(dir, "state.json"))
	if err != nil {
		return false
	}
	var st struct {
		TeamOwner *meshOwner `json:"teamOwner"`
	}
	if json.Unmarshal(b, &st) != nil || st.TeamOwner == nil {
		return false
	}
	id, err := os.ReadFile(filepath.Join(dir, "device"))
	if err != nil || strings.TrimSpace(string(id)) != st.TeamOwner.Device {
		return false
	}
	keys, err := os.ReadFile(filepath.Join(dir, "keys"))
	if err != nil {
		return false
	}
	sign, _, ok := parseKeys(keys)
	return ok && bus.SignPublic(sign) == st.TeamOwner.Key
}

// readStateRetry reads a running daemon's state.json. On Windows the daemon saves it by renaming a
// new file over it, which fails while another process has it open, and a read during that rename
// fails too; a few short tries ride out the gap (Fable's review of #1290).
func readStateRetry(path string) ([]byte, error) {
	var b []byte
	var err error
	for i := 0; i < 4; i++ {
		if b, err = os.ReadFile(path); err == nil || errors.Is(err, os.ErrNotExist) {
			return b, err
		}
		time.Sleep(25 * time.Millisecond)
	}
	return b, err
}

func (d *Daemon) canAdministerLocked() bool {
	return d.st.TeamOwner == nil || d.isOwnerLocked()
}

func (d *Daemon) isOwnerLocked() bool {
	o := d.st.TeamOwner
	return o != nil && o.Device == d.device && o.Key == bus.SignPublic(d.signKey)
}

func (d *Daemon) checkOwnerLocked() error {
	if err := d.checkOwnerHistoryLocked(); err != nil {
		return err
	}
	if d.canAdministerLocked() {
		return nil
	}
	return fmt.Errorf("only the mesh owner (%s) can rotate the team key", d.deviceCalledLocked(d.st.TeamOwner.Device))
}

var errTeamHistoryPending = errors.New("Murmur is still verifying the team history. Try again after it syncs.")

func (d *Daemon) checkOwnerHistoryLocked() error {
	if d.st.TeamTip != "" && !d.st.TeamOwnerChecked || d.st.TeamReplayThrough != "" {
		return errTeamHistoryPending
	}
	return nil
}

// teamContinues checks the first-parent chain that Repo.Log will read. A merge with the previous
// owner record only on its second parent can't put an older policy back into effect.
func (d *Daemon) teamContinues(ctx context.Context, from, to string) (bool, error) {
	if from == to {
		return true, nil
	}
	out, err := d.repo.Git.Run(ctx, "", "log", "--no-show-signature", "--no-notes", "--no-color", "--first-parent", "--reverse", "--format=%P", to, "^"+from, "--")
	parents := strings.Fields(strings.SplitN(out, "\n", 2)[0])
	return len(parents) > 0 && parents[0] == from, err
}

// acceptTeamAdminLocked orders owner actions independently of grants written by teammates.
// A replayed epoch or policy carries its original sequence inside its seal.
func (d *Daemon) acceptTeamAdminLocked(sha string, r bus.TeamRecord, seal bus.Seal, root bool) bool {
	if r.Type != bus.TeamGrant {
		clear(d.keyWaits) // the owner or its policy may change how a log is judged (keyWait)
	}
	o := d.st.TeamOwner
	if root && o == nil && r.Type == bus.TeamEpoch && r.AdminSeq == 1 && r.Policy != nil {
		d.st.TeamOwner = &meshOwner{Device: seal.By, Key: seal.Key, Seq: 1, Tip: sha, Policy: *r.Policy}
		d.pinOwnerLocked(seal.By, seal.Key)
		d.autoRotateChangedLocked()
		return true
	}
	if o == nil {
		if r.Type == bus.TeamEpoch && r.AdminSeq == 0 {
			// The first legacy epoch signs the creator's device ID. A Git author name
			// and a presence label can match without authenticating either one.
			d.st.TeamOwner = &meshOwner{Device: seal.By, Key: seal.Key, Tip: sha,
				Policy: bus.RepoPolicy{EncryptionMode: "team", AllowFiles: true}}
			d.pinOwnerLocked(seal.By, seal.Key)
			d.autoRotateChangedLocked()
		}
		return r.AdminSeq == 0
	}
	if r.Type == bus.TeamGrant {
		return true
	}
	if o.Seq == 0 {
		// Legacy epochs and rosters precede the first policy checkpoint. The first epoch's
		// device is the only one that can seal the checkpoint and start the admin sequence.
		if r.AdminSeq == 0 {
			o.Tip = sha
			return true
		}
		if r.Type != bus.TeamPolicy {
			return false
		}
	}
	if r.Policy != nil && r.Type != bus.TeamPolicy || o.Device != seal.By || o.Key != seal.Key || r.AdminSeq != o.Seq+1 {
		return false
	}
	if r.Type == bus.TeamTransfer {
		if r.To == o.Device || r.NextOwnerKey == o.Key {
			return false
		}
		o.Device, o.Key = r.To, r.NextOwnerKey
		d.pinOwnerLocked(o.Device, o.Key)
		d.autoRotateChangedLocked()
	}
	o.Seq, o.Tip = r.AdminSeq, sha
	if r.Policy != nil {
		changed := o.Policy.EncryptionMode != r.Policy.EncryptionMode
		if changed || o.Policy.AutoRotate != r.Policy.AutoRotate {
			d.autoRotateChangedLocked()
		}
		prevSubagents := o.Policy.SubagentsOff
		prevSigned, prevTips := o.Policy.RequireSigned, o.Policy.SignedTips
		o.Policy = *r.Policy
		if o.Policy.RequireSigned == nil {
			// An older owner can omit the setting when re-signing the policy. Keep the last
			// explicit choice along with its cutoff for unsigned history.
			o.Policy.RequireSigned, o.Policy.SignedTips = prevSigned, prevTips
		}
		if o.Policy.SubagentsOff == nil && prevSubagents != nil {
			// An older owner (such as v0.5.7) does not know subagentsOff and omits it when signing
			// another setting (like allowFiles). Preserve the last explicit subagent setting; a
			// newer owner turning subagents back on writes an explicit subagentsOff=false (#1499).
			v := *prevSubagents
			o.Policy.SubagentsOff = &v
		}
		if changed {
			d.repoModeStamp.Add(1)
			d.signalTeamLocked()
			d.kickPresence()
		}
	}
	return true
}

func (d *Daemon) pinOwnerLocked(device, key string) {
	if pin := d.st.Pins[device]; pin == nil || pin.Sign != key {
		d.st.Pins[device] = &keyPin{Sign: key}
		clear(d.keyWaits) // a pin changes how a log is judged (keyWait)
		delete(d.peers, device)
		delete(d.refusedSHA, device)
	}
}

// ownerTransferLocked binds the recipient's current verified device key to the transfer.
// The receiving daemons use that key even if they have never seen the recipient's presence.
func (d *Daemon) ownerTransferLocked(to string, at time.Time) (bus.TeamRecord, error) {
	if err := d.checkOwnerHistoryLocked(); err != nil {
		return bus.TeamRecord{}, err
	}
	if d.st.TeamOwner == nil {
		return bus.TeamRecord{}, errors.New("this mesh has no owner to transfer")
	}
	if !d.isOwnerLocked() {
		return bus.TeamRecord{}, errors.New("only the mesh owner can transfer ownership")
	}
	if to == d.device {
		return bus.TeamRecord{}, errors.New("this device already owns the mesh")
	}
	pin := d.st.Pins[to]
	if pin == nil || pin.Box == "" {
		return bus.TeamRecord{}, errors.New("Murmur has no verified key for that device. Ask its user to come online first.")
	}
	if rp := d.peers[to]; rp != nil {
		newest := rp.listed
		if l := d.presenceListed[to].sha; l != "" && l != rp.writtenOf {
			newest = l
		}
		if rp.writtenOf != newest {
			// What the recipient can do is what its latest presence says. A newer one listed but not
			// read yet may say less, after a downgrade (Sol's re-review of #1289). presenceListed is
			// the newest a sync has seen, which a background sync can note after this transfer's own
			// sync and before this device reads it (Sol's third review).
			name := d.deviceCalledLocked(to)
			if d.refusedSHA[to] == newest || rp.sha == newest {
				// The sync is done with it and won't read it again, so trying again changes nothing.
				// It stays pending: taking it for read would trust what an older presence said
				// (#1293).
				return bus.TeamRecord{}, fmt.Errorf("Murmur can't read the latest presence of %s. Update Murmur on both devices.", name)
			}
			return bus.TeamRecord{}, fmt.Errorf("Murmur hasn't read the latest presence of %s yet. Try again after it syncs.", name)
		}
	}
	for _, dev := range sortedKeys(d.peers) {
		p := d.peers[dev]
		// The new owner must understand every current policy field (teamAdminLevel), while other
		// active peers only need to understand the signed transfer record (signedLevel / v0.5.7) so
		// an unrelated v0.5.7 peer online doesn't block a transfer between updated clones (#1499).
		if dev == to && !teamAdminKnown(p) || dev != to && !d.staleLocked(p) && p.pres.TeamAdmin < signedLevel {
			return bus.TeamRecord{}, fmt.Errorf("update Murmur on %s before transferring ownership", d.deviceCalledLocked(dev))
		}
	}
	if d.peers[to] == nil {
		return bus.TeamRecord{}, errors.New("ask the new owner to come online in Murmur before transferring ownership")
	}
	return bus.TeamRecord{V: bus.Version, Type: bus.TeamTransfer, To: to, NextOwnerKey: pin.Sign, At: at}, nil
}

func (d *Daemon) transferOwner(ctx context.Context, to string) error {
	if !bus.ValidDevice(to) {
		return errors.New("choose the new owner's device ID from mur who")
	}
	return d.writeTeamAdmin(ctx, &teamAsk{transferTo: to})
}

func (d *Daemon) writeTeamAdmin(ctx context.Context, ask *teamAsk) error {
	for attempt := 0; attempt < 3; attempt++ {
		if err := d.pollOnce(ctx); err != nil {
			return err
		}
		_, pushed, err := d.teamWork(ctx, ask)
		if err != nil || pushed {
			return err
		}
	}
	return fmt.Errorf("%s kept moving. Try again.", brand.TeamRef)
}
