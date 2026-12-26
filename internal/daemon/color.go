package daemon

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/web"
)

// A device's colour (#573): the pick its user made of bus.Colors, carried in presence, and settled
// the same way by every daemon (bus.DeviceColors). docs/design/presence.md ("Device colours") has
// the rules and their reasons.
//
// A pick that loses is given up, not kept (st.ColorLostTo): kept, it would come back each time the
// holder's daemon went idle, and two devices would swap colours day by day.

// colorHold is how long a device's pick holds its colour after its presence last changed, so that a
// killed daemon or an abandoned clone doesn't hold it for good (#581). It isn't staleness's
// minutes, as each reader judges by its own clock: two pages a few minutes apart would show
// different colours for a device that only slept. After a week they disagree only about a device
// gone that long.
const colorHold = 7 * 24 * time.Hour

// colorGoneLocked says p's presence went unchanged so long that its pick no longer holds its
// colour, as of this daemon's last successful sync. It is judged as staleLocked judges, but by the
// wall clock (Round strips the other reading): the time a machine spent asleep counts toward a
// week, where it must not toward staleness's minutes. Caller holds mu.
//
// A presence read only after a long sleep of this daemon's own is dated from now (updatePeer), so
// one dated over colorHold ago by colorFrom, with nothing newer listed, holds no colour either
// (#1165).
func (d *Daemon) colorGoneLocked(p *peer) bool {
	if d.lastPollOK.IsZero() {
		return false
	}
	hold, now := cmp.Or(d.opt.ColorHold, colorHold), d.lastPollOK.Round(0)
	return now.Sub(p.lastChange.Round(0)) > hold || p.writtenOf == p.listed && !p.colorFrom.IsZero() && now.Sub(p.colorFrom.Round(0)) > hold
}

// colorDate dates a presence for its colour: its commit time by the writer's clock, but no earlier
// than lastGood, this daemon's last good sync before it read it. A reader that slept a week has a
// lastGood a week back, so an old presence it reads on waking is judged old; a reader that has
// kept syncing has a lastGood seconds back, so a live writer whose clock runs a week behind isn't
// (#1169). Before a first good sync there is nothing to clamp to, and the writer's clock stands,
// as it does for a device seen for the first time (firstSight).
func colorDate(written, lastGood time.Time) time.Time {
	if !lastGood.IsZero() && written.Before(lastGood) {
		return lastGood
	}
	return written
}

// colorsLocked is every device's colour, this one's included, by the devices in presence. A
// device whose presence is stale still holds its colour, until it has been gone for colorHold:
// then it is shown as though it had picked none. Caller holds mu.
func (d *Daemon) colorsLocked() map[string]bus.DeviceColor {
	color, at := d.shownColorLocked() // as the peers see it
	picks := []bus.ColorPick{{Device: d.device, Color: color, At: at}}
	for id, p := range d.peers {
		pick := bus.ColorPick{Device: id}
		if !d.colorGoneLocked(p) {
			pick.Color, pick.At = p.pres.Color, p.pres.ColorAt
		}
		picks = append(picks, pick)
	}
	return bus.DeviceColors(picks)
}

// colorAwayLocked takes this device's pick out of its presence until a full sync begun after now
// has settled it again, if the last presence of its own to reach the remote was built longer ago
// than colorHold: its teammates let the colour go meanwhile, and one may have picked it. A
// restarted daemon starts unsettled; this is for one that slept through the week, or was awake and
// couldn't push. It is called before each presence is built. Caller holds mu.
func (d *Daemon) colorAwayLocked() {
	now := time.Now()
	if d.presenceLanded.IsZero() {
		d.presenceLanded = now.Round(0) // none yet: counted from the first one built
	}
	if d.colorSettled && now.Round(0).Sub(d.presenceLanded) > cmp.Or(d.opt.ColorHold, colorHold) {
		d.colorSettled, d.colorAwayAt = false, now
	}
}

// shownColorLocked is the pick this device's presence carries: none until its first full sync
// has settled it, and none while it is invisible or just back. The page shows this device's own
// faces by it too, so they are in an automatic colour meanwhile. Caller holds mu.
func (d *Daemon) shownColorLocked() (int, time.Time) {
	if !d.colorSettled {
		return 0, time.Time{}
	}
	return d.st.Color, d.st.ColorAt
}

// settleColorLocked gives up this device's pick if a peer holds that colour: one that picked it
// first, or, at the first full sync, one that picked it while this device was away. Called after
// each full sync, with when the sync began. The pick stays out of presence while any peer's is
// locked (no team key for it yet), since it could hide the holder; a lost pick is still given up
// meanwhile. Caller holds mu.
func (d *Daemon) settleColorLocked(began time.Time) {
	if d.st.Color != 0 {
		for _, id := range sortedKeys(d.peers) {
			p := d.peers[id].pres
			if p.Color != d.st.Color || d.colorGoneLocked(d.peers[id]) {
				continue // another colour, or a device gone so long its pick holds none
			}
			if !d.colorSettled || p.ColorAt.Before(d.st.ColorAt) || p.ColorAt.Equal(d.st.ColorAt) && id < d.device {
				d.st.Color, d.st.ColorAt, d.st.ColorLostTo = 0, time.Time{}, d.deviceCalledLocked(id)
				d.saveLocked()
				d.kickPresence()
				break
			}
		}
	}
	for _, p := range d.peers {
		// A live holder could be hiding in it: settled once every live presence can be read. A
		// stale one may never open (written before its device read a team key), and whether to
		// hold this device's own pick back is this device's call, so its clock may judge. A
		// presence listed but not fetched (sawPresence) could hide one too: a teammate who picked
		// the colour while this device was away, whose newest presence this sync failed to fetch,
		// would lose the pick to this device's older one (#1165).
		if (p.locked || p.sha != p.listed) && !d.staleLocked(p) {
			return
		}
	}
	// Not while the device is invisible: it has no presence for the pick to go in, and a teammate
	// may pick the colour before it is back (#1084). And a sync that began before this device found
	// it had been away may have listed the remote before then, and knows nothing of a pick made
	// meanwhile: the next one settles.
	if !d.colorSettled && !d.hidden.Load() && (d.colorAwayAt.IsZero() || began.After(d.colorAwayAt)) {
		d.colorSettled = true
		if d.st.Color != 0 {
			d.kickPresence()
		}
	}
}

// deviceCalledLocked is what the page calls device id: its nickname or person's name, else its
// owner, else its ID. Caller holds mu.
func (d *Daemon) deviceCalledLocked(id string) string {
	owner := ""
	if p := d.peers[id]; p != nil {
		owner = p.pres.Owner
	}
	return cmp.Or(d.nickOfLocked(id), owner, id)
}

// SetColor is the page picking this device's colour, 1 to bus.Colors, or with 0 letting it be
// chosen. A colour another device holds is refused. It waits for the first sync, as a nickname
// does: before it, this daemon knows no other device's colour.
func (s pageSource) SetColor(ctx context.Context, color int) (web.Account, error) {
	d := s.d
	d.mu.Lock()
	d.pageSeenLocked(ctx, time.Now())
	d.mu.Unlock()
	if color < 0 || color > bus.Colors {
		return web.Account{}, fmt.Errorf("there is no colour %d", color)
	}
	if color != 0 {
		d.awaitFirstSync(ctx)
	}
	d.mu.Lock()
	if color != d.st.Color {
		for id, c := range d.colorsLocked() {
			if id != d.device && c.Picked && c.Color == color-1 {
				called := d.deviceCalledLocked(id)
				d.mu.Unlock()
				return web.Account{}, fmt.Errorf("%s has that colour", called)
			}
		}
		d.st.Color, d.st.ColorAt, d.st.ColorLostTo = color, time.Time{}, ""
		if color != 0 {
			d.st.ColorAt = time.Now().UTC()
		}
		d.saveLocked()
		d.kickPresence()
	} else if d.st.ColorLostTo != "" {
		d.st.ColorLostTo = "" // seen: picking Auto again takes the note away
		d.saveLocked()
	}
	d.mu.Unlock()
	return d.accountWithOffers(ctx), nil
}
