package daemon

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/gitx"
)

// Signed events (#1430). Every event this daemon writes to its log is sealed with its signing key,
// bound to the log and to the commit it is written on (bus.EncodeSealedEvent), and its sealed
// presence says the commit of its log after which it seals them all (SignsAfter, see chooseSigning).
// A reader that pinned the device's key, and has taken that from its presence, takes an event from
// the device's log only if it is sealed with that key, or is that commit or one before it. A seal
// that doesn't hold is refused whatever the presence says.
//
// A reader that meets an unsealed event it would refuse waits a sync before refusing it: one in
// which it reads the device's presence again, since a device that went back to a version from
// before sealing says so in a newer presence, which turns the check off (takeSignsLocked), and one
// back from that says where its sealing begins now. The wait is saved, so a restart doesn't make it
// longer, and the next sync's read decides it. A presence that can't be fetched holds it longer, so a
// real event isn't refused for a fetch that failed.

// logSeal is what judging the seals on one read of a device's log needs.
type logSeal struct {
	key    string  // the device's pinned signing key, "" for none
	after  *string // where the device's sealing began, as its presence says; nil if it doesn't
	old    int     // the index, in this read's listing, of that commit, or -1 if it isn't in it
	next   int     // the index of the next commit judged
	wait   bool    // a sync's read: an unsealed event may be waited on
	waited bool    // the read stopped at one
}

// logSealLocked is the logSeal for reading dev's log. Caller holds mu.
func (d *Daemon) logSealLocked(dev string, wait bool) *logSeal {
	ls := &logSeal{old: -1, wait: wait && dev != d.device}
	if pin := d.st.Pins[dev]; pin != nil {
		ls.key, ls.after = pin.Sign, pin.SignsAfter
	}
	if dev == d.device {
		ls.after = d.st.SignsAfter
	}
	return ls
}

// listed notes where the commit the device's sealing began after falls among those a read lists.
func (ls *logSeal) listed(shas []string) {
	if ls.after != nil && *ls.after != "" {
		ls.old = slices.Index(shas, *ls.after)
	}
}

// sealedLocked judges commit c of dev's log, read from ref: take says the event is the device's to
// read, and wait that it is to be read again after the next sync. Every commit of the read is judged,
// in order, as the indexes go by the listing. Caller holds mu.
func (d *Daemon) sealedLocked(c bus.Commit, dev, ref string, ls *logSeal) (take, wait bool) {
	if take, wait = d.judgeSealLocked(c, dev, ref, ls); !wait && (d.sealWait[ref].sha == c.SHA || d.st.SealWait[ref] == c.SHA) {
		delete(d.sealWait, ref) // decided: the read goes on past it
		delete(d.st.SealWait, ref)
		d.saveLocked()
	}
	return take, wait
}

func (d *Daemon) judgeSealLocked(c bus.Commit, dev, ref string, ls *logSeal) (take, wait bool) {
	i := ls.next
	ls.next++
	state, seal := bus.OpenEventSeal(c.Message, ref, c.Parent)
	why := ""
	switch {
	case state == bus.Sealed && seal.By == dev && (ls.key == "" || seal.Key == ls.key):
		return true, false
	case state == bus.BadSeal:
		why = "its seal doesn't hold"
	case state == bus.Sealed:
		why = "it is sealed with a key that isn't " + dev + "'s"
	case ls.key == "" || ls.after == nil || i <= ls.old:
		return true, false // from a device that doesn't seal, or from before it did
	default:
		if ls.wait {
			met, ok := d.sealWait[ref]
			if !ok || met.sha != c.SHA {
				met = unknownKey{sha: c.SHA, seq: d.syncSeq}
				if d.st.SealWait[ref] == c.SHA {
					met.seq = 0 // met before a restart: this run's first read of the presence decides
				}
				if d.sealWait == nil {
					d.sealWait = map[string]unknownKey{} // a test's daemon, made without New
				}
				if d.st.SealWait == nil {
					d.st.SealWait = map[string]string{}
				}
				d.sealWait[ref] = met
				d.st.SealWait[ref] = c.SHA
				d.saveLocked()
			}
			if d.presenceSeq[dev] <= met.seq {
				ls.waited = true
				return false, true
			}
		}
		why = "it has no seal, and " + dev + " seals its events"
	}
	if t, ok := d.refused[ref]; !ok || time.Since(t) > time.Minute {
		d.log.Printf("%s: ignoring %s, which claims to be from %s: %s", ref, short(c.SHA), dev, why)
	}
	d.refused[ref] = time.Now()
	return false, false
}

// presenceReadLocked notes that this sync has the device's presence as the remote has it: read, or
// found unreadable, or not there at all. Caller holds mu.
func (d *Daemon) presenceReadLocked(dev string) {
	if d.presenceSeq == nil {
		d.presenceSeq = map[string]int64{} // a test's daemon, made without New
	}
	d.presenceSeq[dev] = d.syncSeq
}

// takeSignsLocked takes, from a presence of dev's sealed with its pinned key and signed at at, where
// the device's sealing began, or that it doesn't seal: from one no older than every other taken
// from it, so that a presence put back from before can't turn the check off, while one already
// read by a version from before this, whose time is the mark, is taken again. A daemon gives each
// of its presences a later time than the last (nextPresenceAtLocked). Caller holds mu.
func (d *Daemon) takeSignsLocked(dev string, at time.Time, after *string) {
	pin := d.st.Pins[dev]
	if pin == nil || at.Before(pin.At) {
		return
	}
	if after != nil && *after != "" && !gitx.IsObjectName(*after) {
		after = nil // not a commit: a presence that says this is not one Murmur wrote
	}
	if (pin.SignsAfter == nil) != (after == nil) || after != nil && *pin.SignsAfter != *after {
		pin.SignsAfter = after
		d.saveLocked()
	}
}

// Where this device's own sealing began is chosen once, before it writes any event (awaitSigning),
// at a sync that has read the tip of its log on the remote (chooseSigning), and kept in state.json:
//
//   - state.json that has it: it never moves, whatever the remote holds.
//   - state.json that was read whole but doesn't have it: this is the first run of a version that
//     seals, or the first since the device ran one from before it, which saves state.json without
//     the fields it doesn't know. Either way every event on the log is this device's but those
//     anyone else pushed onto it, so the sealing begins after the remote's tip.
//   - No state.json, or one that didn't read: that says nothing of the log, so it is read, and the
//     sealing begins where it did, before the first event sealed with this device's key, bound to its
//     real parent. With none, the device never sealed one, and it begins after the tip.
//
// It is saved before the presence says it, and before any event is sealed, so that a stop between
// the steps chooses again and nothing the presence said is unsaid.

// awaitSigning has this device choose where its sealing begins, if no sync has yet, by asking the
// remote for its log's tip itself. Caller holds no lock.
func (d *Daemon) awaitSigning(ctx context.Context) error {
	if d.signReady == nil {
		return nil // a test's daemon, made without New
	}
	select {
	case <-d.signReady:
		return nil
	default:
	}
	ref := d.meshRef()
	tip, err := d.repo.RemoteRef(ctx, ref)
	if err == nil && tip != "" {
		var here bool
		if here, err = d.repo.IsCommit(ctx, tip); err == nil && !here {
			err = d.fetchOne(ctx, ref) // read for where the sealing began, with no state.json
		}
	}
	if err != nil {
		return err
	}
	d.chooseSigning(ctx, tip)
	select {
	case <-d.signReady:
		return nil
	default:
		return errors.New("this device couldn't read its own log on the remote, which it does before it writes to it")
	}
}

// chooseSigning chooses where this device's sealing begins, if it hasn't, with tip the remote's tip
// of its log ("" for none), fetched. Caller holds no lock.
func (d *Daemon) chooseSigning(ctx context.Context, tip string) {
	d.mu.Lock()
	chosen, found := d.st.SignsAfter != nil, d.stateFound
	d.mu.Unlock()
	if chosen {
		return
	}
	after := tip
	if !found && tip != "" {
		first, err := d.firstSealed(ctx, tip)
		switch {
		case err == nil:
			after = first
		case !errors.Is(err, errNoOwnSeal):
			d.log.Printf("reading this device's log for where its sealing began: %v", err)
			return // the next sync tries again
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.st.SignsAfter != nil {
		return
	}
	d.st.SignsAfter = &after
	if err := writeJSON(d.statePath(), d.st); err != nil {
		d.st.SignsAfter = nil
		d.log.Printf("saving state: %v", err)
		return
	}
	close(d.signReady)
	d.kickPresence()
}

var errNoOwnSeal = errors.New("no event on this device's log is sealed with its key")

// firstSealed is the parent of the first commit on this device's log, up to sha, sealed with its key.
func (d *Daemon) firstSealed(ctx context.Context, sha string) (string, error) {
	ref, key := d.meshRef(), bus.SignPublic(d.signKey)
	after, found := "", false
	err := d.repo.Log(ctx, "", sha, d.maxRecord, func(commits []bus.Commit) error {
		for _, c := range commits {
			if state, seal := bus.OpenEventSeal(c.Message, ref, c.Parent); state == bus.Sealed && seal.By == d.device && seal.Key == key {
				after, found = c.Parent, true
				return errStalled // found: read no further
			}
		}
		return nil
	})
	switch {
	case found:
		return after, nil
	case err != nil:
		return "", err
	}
	return "", errNoOwnSeal
}

// historySeal judges the seals of what readHistory reads, newest first across logs: for each log's
// device, its pinned key and where its sealing began, and whether the walk has gone back past that.
type historySeal struct {
	key    map[string]string  // device → pinned key
	after  map[string]*string // device → where its sealing began
	passed map[string]bool    // log tip → the walk has reached where its device's sealing began
}

// historySealLocked is the historySeal for this daemon's pins. Caller holds mu.
func (d *Daemon) historySealLocked() *historySeal {
	h := &historySeal{key: map[string]string{}, after: map[string]*string{}, passed: map[string]bool{}}
	for dev, pin := range d.st.Pins {
		h.key[dev], h.after[dev] = pin.Sign, pin.SignsAfter
	}
	h.after[d.device] = d.st.SignsAfter
	return h
}

// take says whether commit c, of dev's log, read newest first, is the device's to show. It never
// waits: a sync does that, and what is left out here is read back once a sync has taken it.
func (h *historySeal) take(c bus.Commit, dev string) bool {
	after := h.after[dev]
	if after != nil && *after == c.SHA {
		h.passed[c.Tip] = true
	}
	state, seal := bus.OpenEventSeal(c.Message, brand.MeshPrefix+dev, c.Parent)
	switch state {
	case bus.Sealed:
		return seal.By == dev && (h.key[dev] == "" || seal.Key == h.key[dev])
	case bus.BadSeal:
		return false
	}
	return h.key[dev] == "" || after == nil || h.passed[c.Tip]
}
