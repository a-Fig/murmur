package daemon

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/gitx"
)

// Signed events (#1430). Every event this daemon writes to its log is sealed with its signing key,
// bound to the log and to the commit it is written on (bus.EncodeSealedEvent). Its sealed presence
// says it seals them (Seals), and once chosen, the commit of its log after which it seals them all
// (SignsAfter, see chooseSigning). A reader that pinned the device's key, and has taken that from its
// presence, takes an event from the device's log only if it is sealed with that key, or is that
// commit or one before it. A seal that doesn't hold is refused whatever the presence says.
//
// A device back on a version from before this says so in a newer presence, without Seals, which
// turns the check off (takeSignsLocked). A sync reads presence before logs, so a reader has it by
// the time it reads the events that version writes, unless this sync couldn't read the device's
// presence: the listing showed it at a commit the fetch or the read didn't get to. Then an unsealed
// event the reader would refuse holds the log there, in the backlog's mode, until a sync has read
// that presence (holdLocked). Nothing about it is kept: a hold lasts only while the presence on the
// remote is one this reader can't read.

// logSeal is what judging the seals on one read of a device's log needs.
type logSeal struct {
	key   string  // the device's pinned signing key, "" for none
	after *string // where the device's sealing began, as its presence says; nil if it doesn't
	old   int     // the index, in this read's listing, of the last commit from before that, or -1
	next  int     // the index of the next commit judged
	hold  bool    // this sync couldn't read the device's presence
	held  bool    // the read stopped at an unsealed event for that
}

// logSealLocked is the logSeal for reading dev's log. Caller holds mu.
func (d *Daemon) logSealLocked(dev string) *logSeal {
	ls := &logSeal{old: -1, hold: d.presenceUnread[dev] && dev != d.device}
	if pin := d.st.Pins[dev]; pin != nil {
		ls.key, ls.after = pin.Sign, pin.SignsAfter
	}
	if dev == d.device {
		ls.after = d.st.SignsAfter
	}
	return ls
}

// placeSeal finds, for a read of ref's log listing shas up to to, which of them come from before
// the device's sealing began. Where the commit it began after is listed, those up to it; where it
// isn't, all of them if to comes before it, and none if it comes after it or isn't on this log at
// all. Once a read has gone past it, later reads of the log ask git nothing (sealPassed). Caller
// holds no lock.
func (d *Daemon) placeSeal(ctx context.Context, ref, to string, ls *logSeal, shas []string) error {
	if ls.key == "" || ls.after == nil || *ls.after == "" {
		return nil
	}
	after := *ls.after
	if ls.old = slices.Index(shas, after); ls.old >= 0 || len(shas) == 0 {
		return nil
	}
	d.mu.Lock()
	passed := d.sealPassed[ref] == after
	d.mu.Unlock()
	if passed {
		return nil
	}
	past, err := d.repo.IsAncestor(ctx, after, to)
	if err != nil {
		return err
	}
	if past {
		d.mu.Lock()
		if d.sealPassed == nil {
			d.sealPassed = map[string]string{}
		}
		d.sealPassed[ref] = after
		d.mu.Unlock()
		return nil
	}
	before, err := d.repo.IsAncestor(ctx, to, after)
	if before {
		ls.old = len(shas) - 1
	}
	return err
}

// sealedLocked judges commit c of dev's log, read from ref: take says the event is the device's to
// read, and wait that the read stops there, to go on after a sync that reads the device's presence.
// Every commit of the read is judged, in order, as the indexes go by the listing. Caller holds mu.
func (d *Daemon) sealedLocked(c bus.Commit, dev, ref string, ls *logSeal) (take, wait bool) {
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
	case ls.hold:
		ls.held = true
		return false, true
	default:
		why = "it has no seal, and " + dev + " seals its events"
	}
	if t, ok := d.refused[ref]; !ok || time.Since(t) > time.Minute {
		d.log.Printf("%s: ignoring %s, which claims to be from %s: %s", ref, short(c.SHA), dev, why)
	}
	d.refused[ref] = time.Now()
	return false, false
}

// notePresenceUnreadLocked notes, for this sync, the devices whose presence the listing showed at a
// commit this daemon couldn't read: its fetch failed, or the read didn't get to it. Caller holds mu.
func (d *Daemon) notePresenceUnreadLocked(listed map[string]string, failed map[string]error) {
	d.presenceUnread = map[string]bool{}
	for ref, sha := range listed {
		dev, ok := strings.CutPrefix(ref, brand.PresencePrefix)
		if !ok {
			continue
		}
		if p := d.peers[dev]; failed[ref] != nil || (p == nil || p.sha != sha) && d.refusedSHA[dev] != sha {
			d.presenceUnread[dev] = true
		}
	}
}

// takeSignsLocked takes, from a presence of dev's sealed with its pinned key and signed at at, what
// it says of sealing: from one no older than every other taken from it, so that a presence put back
// from before can't change it, while one already read by a version from before this, whose time is
// the mark, is taken again. A presence without seals is a version's from before this, which turns
// the check off; one with seals and no after, a device that hasn't chosen yet, which leaves it as it
// was. A daemon gives each of its presences a later time than the last (nextPresenceAtLocked).
// Caller holds mu.
func (d *Daemon) takeSignsLocked(dev string, at time.Time, seals bool, after *string) {
	pin := d.st.Pins[dev]
	if pin == nil || at.Before(pin.At) || seals && after == nil {
		return
	}
	if !seals || after != nil && *after != "" && !gitx.IsObjectName(*after) {
		after = nil // a version from before this, or not a commit: not what Murmur writes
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
//   - state.json that was read whole but has neither it nor SignsFromLog: this is the first run of a
//     version that seals, or the first since the device ran one from before it, which saves
//     state.json without the fields it doesn't know. Either way every event on the log is this
//     device's but those anyone else pushed onto it, so the sealing begins after its tip.
//   - No state.json, or one that didn't read: that says nothing of the log, so it is read, and the
//     sealing begins where it did, before the first event sealed with this device's key, bound to
//     its real parent; with none, the device never sealed one, and it begins after the tip.
//     SignsFromLog says so in every save until the choice is made, so a stop before it doesn't
//     leave a state.json that reads as the case above.
//
// The tip is the remote's when it holds what this clone wrote (startTip), and this clone's when the
// remote's log is gone, rewound or isn't a commit: what a later push puts back there. It is saved
// before the presence says it, and before any event is sealed, so that a stop between the steps
// chooses again and nothing the presence said is unsaid.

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
			err = d.fetchOne(ctx, ref)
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
	chosen, fromLog := d.st.SignsAfter != nil, d.st.SignsFromLog
	d.mu.Unlock()
	if chosen {
		return
	}
	base, err := d.signBase(ctx, tip)
	if err != nil {
		d.log.Printf("reading this device's log for where its sealing begins: %v", err)
		return // the next sync tries again
	}
	after := base
	if fromLog && base != "" {
		first, err := d.firstSealed(ctx, base)
		switch {
		case err == nil:
			after = first
		case !errors.Is(err, errNoOwnSeal):
			d.log.Printf("reading this device's log for where its sealing began: %v", err)
			return
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.st.SignsAfter != nil {
		return
	}
	d.st.SignsAfter, d.st.SignsFromLog = &after, false
	if err := writeJSON(d.statePath(), d.st); err != nil {
		d.st.SignsAfter, d.st.SignsFromLog = nil, fromLog
		d.log.Printf("saving state: %v", err)
		return
	}
	close(d.signReady)
	d.kickPresence()
}

// signBase is the tip of this device's log its sealing is chosen at: the remote's, tip, when it is a
// commit that holds what this clone had of its log when it started (startTip), and that otherwise.
func (d *Daemon) signBase(ctx context.Context, tip string) (string, error) {
	if tip == "" || tip == d.startTip {
		return d.startTip, nil
	}
	ok, err := d.repo.IsCommit(ctx, tip)
	if err == nil && ok && d.startTip != "" {
		ok, err = d.repo.IsAncestor(ctx, d.startTip, tip)
	}
	if err != nil || !ok {
		return d.startTip, err
	}
	return tip, nil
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

// historySeal judges the seals of what readHistory reads: for each log's device, its pinned key and
// where its sealing began, and for each log, its commits after that, by the log's own first parents.
type historySeal struct {
	key   map[string]string  // device → pinned key
	after map[string]*string // device → where its sealing began
	newer map[string]bool    // commits after where their log's device's sealing began
}

// historySealLocked is the historySeal for this daemon's pins. Caller holds mu.
func (d *Daemon) historySealLocked() *historySeal {
	h := &historySeal{key: map[string]string{}, after: map[string]*string{}, newer: map[string]bool{}}
	for dev, pin := range d.st.Pins {
		h.key[dev], h.after[dev] = pin.Sign, pin.SignsAfter
	}
	h.after[d.device] = d.st.SignsAfter
	return h
}

// place lists, for each log tip whose device seals from a commit, its newest limit commits after
// that commit, by the log's own first parents: a walk across logs goes by their writers' clocks,
// which say nothing of where a commit is on its log. A log that commit isn't on has all of them.
// Caller holds no lock.
func (h *historySeal) place(ctx context.Context, repo *bus.Repo, devOf map[string]string, limit int) error {
	for tip, dev := range devOf {
		after := h.after[dev]
		if h.key[dev] == "" || after == nil || *after == "" {
			continue
		}
		shas, err := repo.After(ctx, tip, *after, limit)
		if err != nil {
			return err
		}
		for _, sha := range shas {
			h.newer[sha] = true
		}
	}
	return nil
}

// take says whether commit c, of dev's log, is the device's to show. It never holds: a sync does
// that, and what is left out here is read back once a sync has taken it.
func (h *historySeal) take(c bus.Commit, dev string) bool {
	state, seal := bus.OpenEventSeal(c.Message, brand.MeshPrefix+dev, c.Parent)
	switch state {
	case bus.Sealed:
		return seal.By == dev && (h.key[dev] == "" || seal.Key == h.key[dev])
	case bus.BadSeal:
		return false
	}
	after := h.after[dev]
	return h.key[dev] == "" || after == nil || *after != "" && !h.newer[c.SHA]
}
