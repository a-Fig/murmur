package daemon

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/gitx"
)

// Signed events (#1430). Every event this daemon writes to its log is sealed with its signing key,
// bound to the log and to the commit it is written on (bus.EncodeSealedEvent), whatever the repo's
// policy says. Versions from before this write no seal, and ignore one.
//
// The owner's policy decides whether readers require it ("require signed messages",
// RepoPolicy.RequireSigned). While it is on, a reader takes an event from a device's log only if
// that device sealed it there with the key this reader pinned for it, or it has no seal and is the
// commit the policy recorded as that log's tip when the setting went on (SignedTips), or one before
// it on that commit's first-parent chain: the history from before stays readable. A merge is
// refused, as Murmur never writes one. A seal that doesn't hold, or one with another key, is refused
// whatever the policy says.
//
// v0.5.7 signs every event so it can keep sending when a later release requires signing (#1473).
// A refused message from an older device gets its sender a notice with the minimum version
// (signNoticeLocked).

// SignedVersion is the first release that seals every event, and the minimum version in the
// notice sent to an older device.
const SignedVersion = "v0.5.7"

// signNoticeFrom is the session part of a refusal notice's sender (signNoticeLocked). Versions from
// before this show the notice as a message from that address, and hand it over as a turn.
const signNoticeFrom = "murmur"

// signNoticeEvery is how often one device's senders are told, at most.
const signNoticeEvery = time.Hour

// signingPinWait gives presence time to arrive. A device that has gone away may publish none.
const signingPinWait = 3 * time.Minute

type missingSigningTip struct {
	sha   string
	since time.Time
}

// waitForSigningTip gives the next syncs time to bring the cutoff with the mesh log.
func (d *Daemon) waitForSigningTip(ref, tip string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	first := d.missingSigningTips[ref]
	if first.sha != tip {
		first = missingSigningTip{sha: tip, since: time.Now()}
		if d.missingSigningTips == nil {
			d.missingSigningTips = map[string]missingSigningTip{}
		}
		d.missingSigningTips[ref] = first
		d.log.Printf("%s: waiting for the recorded signing tip %s", ref, short(tip))
	}
	return time.Since(first.since) < signingPinWait
}

// logSeal is what judging one read of a device's log needs.
type logSeal struct {
	on     bool   // the policy requires signed messages
	key    string // the device's pinned signing key, "" for none
	tip    string // the log's tip when the setting went on, "" for none
	old    int    // the index of that tip in this read's listing, or -1
	before bool   // the read ends at that tip or before it
	signs  bool   // this device has taken an event the device sealed on its log, before this one (Signs)
	sealed string // the first such event, as kept in Signs
	next   int    // the index of the next commit judged
	// looking says this device is still looking along the log for the device's sealed events
	// (learnSignsLocked), so an unsealed event waits; held, that one did.
	looking, held bool
	waitingForPin bool
}

// logSealLocked is the logSeal for reading dev's log. Caller holds mu.
func (d *Daemon) logSealLocked(dev string) *logSeal {
	ls := &logSeal{old: -1, signs: d.st.Signs[dev] != "", sealed: d.st.Signs[dev], looking: d.lookingLocked(dev)}
	if pin := d.st.Pins[dev]; pin != nil {
		ls.key = pin.Sign
	}
	if o := d.st.TeamOwner; o != nil && o.Policy.Signed() {
		ls.on, ls.tip = true, o.Policy.SignedTips[dev]
	}
	return ls
}

// place finds the recorded tip in the listing of a read, oldest first. Where it isn't listed, every
// commit of the read is after it, or not on its chain: the read starts past it, or the log was
// rewound or rewritten since. Either way none of them is from before, unless the read ends at the
// tip or before it on its first-parent chain (before). The first sealed event
// taken, listed, is where signs starts again: what comes before it was read before it.
func (ls *logSeal) place(shas []string) error {
	if ls.tip != "" {
		if ls.old = slices.Index(shas, ls.tip); ls.old < 0 && ls.before {
			ls.old = len(shas) - 1
		}
	}
	if ls.sealed != "" && slices.Contains(shas, ls.sealed) {
		ls.signs = false
	}
	return nil
}

// onChain says sha is tip or a commit before it, by tip's first parents, among the newest limit (0
// for all).
func onChain(ctx context.Context, repo *bus.Repo, tip, sha string, limit int) (bool, error) {
	shas, err := repo.FirstParents(ctx, tip, limit)
	return slices.Contains(shas, sha), err
}

// sealWhy says why commit c of dev's log, read from ref, isn't the device's to read, or "" if it
// is. old says it is the recorded tip or before it, and signs that an event the device sealed with
// key came before it on the log. unsealed says it was refused for having no seal; sealed, that it
// is the device's sealed event; needsPin, that only a missing pin prevented verification.
//
// When signing is required, an unsealed event after one the device sealed is refused even if the
// recorded tip would otherwise cover it. Invalid or mismatched seals are refused in either mode.
func sealWhy(c bus.Commit, dev, ref, key string, on, old, signs bool) (why string, unsealed, sealed, needsPin bool) {
	state, seal := bus.OpenEventSeal(c.Message, ref, c.Parent)
	switch {
	case state == bus.BadSeal:
		return "its seal doesn't hold", false, false, false
	case state == bus.Sealed && (seal.By != dev || key != "" && seal.Key != key):
		return "it is sealed with a key that isn't " + dev + "'s", false, false, false
	case on && c.Merge:
		return "it is a merge", false, false, false
	case on && state == bus.Sealed && key == "":
		return "this device has no key for " + dev + " to check its seal with", false, false, true
	case on && state == bus.Unsealed && signs:
		return "it has no seal, and " + dev + " seals its events", true, false, false
	case on && state == bus.Unsealed && !old:
		return "it has no seal, and the repo requires signed messages", true, false, false
	}
	return "", false, state == bus.Sealed && key != "", false
}

// sealedLocked says whether commit c of dev's log, read from ref, is the device's to read or has
// to wait for its signing pin or a look along the log. The commits are judged in listing order. The
// first event the device sealed that this device takes is kept (Signs), so a restart still knows.
// Caller holds mu.
func (d *Daemon) sealedLocked(c bus.Commit, dev, ref string, ls *logSeal) (ok, wait bool) {
	i := ls.next
	ls.next++
	why, unsealed, sealed, needsPin := sealWhy(c, dev, ref, ls.key, ls.on, i <= ls.old, ls.signs)
	if needsPin {
		since := d.missingPinSince[ref]
		if since.IsZero() {
			since = time.Now()
			if d.missingPinSince == nil {
				d.missingPinSince = map[string]time.Time{}
			}
			d.missingPinSince[ref] = since
		}
		if time.Since(since) < signingPinWait {
			ls.waitingForPin = true
			return false, true
		}
	}
	if why == "" && ls.on && ls.looking && !ls.signs {
		if _, unsealed, _, _ := sealWhy(c, dev, ref, ls.key, ls.on, i <= ls.old, true); unsealed {
			ls.held = true
			return false, true
		}
	}
	if why == "" {
		if sealed && !ls.signs {
			ls.signs = true
			if d.st.Signs == nil {
				d.st.Signs = map[string]string{}
			}
			if d.st.Signs[dev] == "" {
				d.st.Signs[dev] = c.SHA
				d.saveLocked()
			}
		}
		return true, false
	}
	if t, ok := d.refused[ref]; !ok || time.Since(t) > time.Minute {
		d.log.Printf("%s: ignoring %s, which claims to be from %s: %s", ref, short(c.SHA), dev, why)
	}
	d.refused[ref] = time.Now()
	if unsealed && ls.on {
		d.signNoticeLocked(c, dev)
	}
	return false, false
}

// older says p's device is on a version from before "require signed messages".
func older(p *peer) bool { return p.pres.TeamAdmin < signedLevel }

// signNoticeCap is how many notices one device sends in signNoticeEvery, to all devices together.
const signNoticeCap = 20

// signNoticeLocked tells the sender of c, an unsealed message refused from dev's log, that the repo
// needs a newer version, if dev's presence, sealed with its pinned key, says it is on an older one
// (or the policy recorded its log), and it hasn't been told within signNoticeEvery. One device tells
// it: the online device on this version, with a sealed presence, whose ID sorts first among those
// that can read the message, so normally exactly one. A presence anyone could have written, unsealed
// or saying it is on this version, neither gets a notice nor stops one. Caller holds mu.
func (d *Daemon) signNoticeLocked(c bus.Commit, dev string) {
	p, now := d.peers[dev], time.Now()
	if p == nil || !older(p) || time.Since(d.signNoticed[dev]) < signNoticeEvery ||
		!(p.sealed && d.st.Pins[dev] != nil) && d.st.TeamOwner.Policy.SignedTips[dev] == "" {
		return
	}
	if now.Sub(d.signNoticeAt) > signNoticeEvery {
		d.signNoticeAt, d.signNoticeN = now, 0
	}
	if d.signNoticeN >= signNoticeCap {
		return
	}
	var raw bus.Event
	if bus.Decode(c.Message, &raw) != nil {
		return
	}
	readers := func(id string) bool { return true }
	if raw.Type == bus.Boxed && raw.Box != nil {
		to := raw.Box.Recipients()
		if !slices.ContainsFunc(to, bus.IsTeamID) {
			readers = func(id string) bool { return slices.Contains(to, id) }
		}
	}
	if !readers(d.device) {
		return
	}
	for id, q := range d.peers {
		if id < d.device && q.sealed && !d.staleLocked(q) && !older(q) && readers(id) {
			return // that one tells it
		}
	}
	e := raw
	if raw.Type == bus.Boxed {
		var err error
		if e, err = bus.DecryptEvent(raw, dev, d.keyringLocked()); err != nil {
			return
		}
	}
	if e.Clean(); !e.Valid() || e.Type != bus.Message || time.Since(e.At) > signNoticeEvery {
		return
	}
	if from, sess := bus.SplitAddr(e.From); from != dev || sess == signNoticeFrom {
		return
	}
	d.signNoticed[dev] = now
	d.signNoticeN++
	to := "everyone"
	switch {
	case bus.IsGroup(e.To):
		to = e.To
	case bus.ValidDevice(e.To):
		to = d.deviceCalledLocked(e.To)
	case e.To != "*":
		to = d.labelerLocked()(e.To)
	}
	notice := bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.Message, From: bus.Addr(d.device, signNoticeFrom),
		To: e.From, At: now.UTC(), Subject: "Your message to " + to + " wasn't delivered",
		Body: fmt.Sprintf("Your message %q to %s wasn't delivered: this repo needs %s %s or newer. To update, run `curl -fsSL %s | sh`, or on Windows `irm %s | iex`, then `%s stop` in this repo, and send it again.",
			e.Subject, to, brand.Product, SignedVersion, brand.InstallSh, brand.InstallPs1, brand.Command)}
	d.log.Printf("telling %s that its message %s wasn't delivered, as the repo requires signed messages", e.From, e.ID)
	go func() {
		if err := d.appendEvent(d.bgCtx, notice); err != nil {
			d.log.Printf("telling %s its message wasn't delivered: %v", e.From, err)
		}
	}()
}

// signNotice says e is a refusal notice from another device (signNoticeLocked). It is for a version
// from before this one, so a device on this one, which seals every message, takes none.
func signNotice(e bus.Event) bool {
	_, sess := bus.SplitAddr(e.From)
	return e.Type == bus.Message && sess == signNoticeFrom
}

// maxSignedTips caps the logs a policy records, so a policy stays far below the size a reader reads.
const maxSignedTips = 1000

// signedTipsLocked records the listed log tips when signing goes on. A reader can locate an
// unsigned commit in that history by first parents even if the owner never pinned the sender.
// When the cap is reached, keep the owner's tip and prefer logs with recent presence or a pin.
// Caller holds mu.
func (d *Daemon) signedTipsLocked() map[string]string {
	tips := map[string]string{}
	if sha := d.known[brand.MeshPrefix+d.device]; gitx.IsObjectName(sha) {
		tips[d.device] = sha
	} else if gitx.IsObjectName(d.ownTip) {
		tips[d.device] = d.ownTip
	}
	var devs []string
	for ref, sha := range d.known {
		if dev, ok := strings.CutPrefix(ref, brand.MeshPrefix); ok && dev != d.device && bus.ValidDevice(dev) && gitx.IsObjectName(sha) {
			devs = append(devs, dev)
		}
	}
	seen := func(dev string) time.Time { // when this device saw its presence change, by this machine's clock
		if p := d.peers[dev]; p != nil {
			return p.lastChange
		}
		return time.Time{}
	}
	slices.SortFunc(devs, func(a, b string) int {
		if bySeen := seen(b).Compare(seen(a)); bySeen != 0 {
			return bySeen
		}
		if d.st.Pins[a] != nil && d.st.Pins[b] == nil {
			return -1
		}
		if d.st.Pins[a] == nil && d.st.Pins[b] != nil {
			return 1
		}
		return strings.Compare(a, b)
	})
	for _, dev := range devs[:min(len(devs), maxSignedTips-len(tips))] {
		tips[dev] = d.known[brand.MeshPrefix+dev]
	}
	return tips
}

// historySeal judges what readHistory reads by the same rules as a sync: for each log's device, its
// pinned key, recorded tip and first sealed event this device took, and which commits of its log
// come at or before that tip, or after that event.
type historySeal struct {
	on    bool
	key   map[string]string // device → pinned key
	tip   map[string]string // device → recorded tip
	signs map[string]string // device → first event it sealed that this device took (Signs)
	old   map[string]bool   // device and commit → at or before the device's recorded tip, by first parents
	after map[string]bool   // device and commit → after that sealed event
	// looking says this device is still looking along the device's log for its sealed events: its
	// unsealed events aren't shown until it is done (learnSignsLocked).
	looking map[string]bool
}

// historySealLocked is the historySeal for this daemon's pins and policy. Caller holds mu.
func (d *Daemon) historySealLocked() *historySeal {
	h := &historySeal{key: map[string]string{}, signs: maps.Clone(d.st.Signs), old: map[string]bool{}, after: map[string]bool{}, looking: map[string]bool{}}
	for dev, pin := range d.st.Pins {
		h.key[dev] = pin.Sign
		h.looking[dev] = d.lookingLocked(dev)
	}
	if o := d.st.TeamOwner; o != nil && o.Policy.Signed() {
		h.on, h.tip = true, o.Policy.SignedTips
	}
	return h
}

// place lists, for each log tip whose device has a recorded tip or a sealed event taken, its newest
// limit commits by first parents. It takes those from the recorded tip on as from before, and where
// that tip isn't among them, the log up to a cursor that is before it, as a sync that hasn't read
// past it yet leaves one; and those newer than the sealed event as after it, all of them when it
// isn't among them. Caller holds no lock.
func (h *historySeal) place(ctx context.Context, repo *bus.Repo, devOf map[string]string, limit int) error {
	if !h.on {
		return nil
	}
	for tip, dev := range devOf {
		recorded := h.tip[dev] != ""
		if !recorded && h.signs[dev] == "" {
			continue
		}
		shas, err := repo.FirstParents(ctx, tip, limit)
		if err != nil {
			return err
		}
		if s := h.signs[dev]; s != "" {
			j := slices.Index(shas, s)
			if j < 0 {
				j = len(shas)
			}
			for _, sha := range shas[:j] {
				h.after[dev+"\x00"+sha] = true
			}
		}
		if !recorded {
			continue
		}
		i := slices.Index(shas, h.tip[dev])
		if i < 0 {
			if before, err := onChain(ctx, repo, h.tip[dev], tip, limit); err != nil {
				return err
			} else if before {
				i = 0
			}
		}
		if i >= 0 {
			for _, sha := range shas[i:] {
				h.old[dev+"\x00"+sha] = true
			}
		}
	}
	return nil
}

// take says whether commit c, of dev's log, is the device's to show.
func (h *historySeal) take(c bus.Commit, dev string) bool {
	k := dev + "\x00" + c.SHA
	why, _, _, _ := sealWhy(c, dev, brand.MeshPrefix+dev, h.key[dev], h.on, h.old[k], h.after[k] || h.looking[dev])
	return why == ""
}

// signedLocked says the repo's policy requires signed messages. Caller holds mu.
func (d *Daemon) signedLocked() bool {
	o := d.st.TeamOwner
	return o != nil && o.Policy.Signed()
}

// signsPage is how many commits a look along a log reads at a time: a page of Log.
const signsPage = bus.LogPage

// signsSaveEvery is how many pages a look reads between saves of how far it has got.
const signsSaveEvery = 20

// signsLook is how far a look along a device's log for its sealed events has got (learnSignsLocked).
type signsLook struct {
	Key  string `json:"key"`            // the device's pinned key, which the look looks for
	Next string `json:"next,omitempty"` // the newest commit not read yet; "" once the look is done
}

// learnSignsLocked has this device find out whether dev seals its log up to tip, when it has pinned
// dev's key but taken none of its sealed events (Signs): a log passed over unread (a first sync, a
// rewrite, passed true) or read before the key was pinned, as after a lost state.json, then gets the
// same rule as one read.
//
// For a log passed over, the device's presence can say it: sealed with the pinned key and from this
// version, it says the device seals everything it writes from now on, which is all a reader reads of
// that log, so tip itself is kept as Signs. Otherwise signsLoop looks along the log, outside the
// syncs. While signing is required, unsealed events that would otherwise be accepted wait until
// the look is done (lookingLocked). Caller holds mu.
func (d *Daemon) learnSignsLocked(dev, tip string, passed bool) {
	pin := d.st.Pins[dev]
	if pin == nil || tip == "" || d.st.Signs[dev] != "" {
		return
	}
	if p := d.peers[dev]; passed && p != nil && p.sealed && !older(p) {
		if d.st.Signs == nil {
			d.st.Signs = map[string]string{}
		}
		d.st.Signs[dev] = tip
		d.saveLocked()
		return
	}
	if l := d.st.SignsLook[dev]; l != nil && l.Key == pin.Sign {
		return // looked, or looking
	}
	if d.st.SignsLook == nil {
		d.st.SignsLook = map[string]*signsLook{}
	}
	d.st.SignsLook[dev] = &signsLook{Key: pin.Sign, Next: tip}
	d.saveLocked()
	d.kickSigns()
}

// lookingLocked says a look along dev's log for its sealed events isn't done. Caller holds mu.
func (d *Daemon) lookingLocked(dev string) bool {
	l, pin := d.st.SignsLook[dev], d.st.Pins[dev]
	return l != nil && l.Next != "" && pin != nil && l.Key == pin.Sign && d.st.Signs[dev] == ""
}

// kickSigns wakes signsLoop. Any lock may be held.
func (d *Daemon) kickSigns() {
	select {
	case d.signsKick <- struct{}{}:
	default:
	}
}

// signsLoop looks along logs for their devices' sealed events (learnSignsLocked) when the daemon
// starts, going on with the looks a restart cut short, and each time it is asked to, outside the
// syncs, so a long log costs no sync any time.
func (d *Daemon) signsLoop(ctx context.Context) {
	for {
		d.lookAlong(ctx)
		select {
		case <-ctx.Done():
			return
		case <-d.signsKick:
		}
	}
}

// lookAlong reads a page of each log still looked along in turn, newest first, until every look is
// done, or has failed and waits for the next sync: a long log takes its turns and holds up no other.
func (d *Daemon) lookAlong(ctx context.Context) {
	failed := map[string]bool{}
	for ctx.Err() == nil {
		var devs []string
		d.mu.Lock()
		for dev := range d.st.SignsLook {
			if d.lookingLocked(dev) && !failed[dev] {
				devs = append(devs, dev)
			}
		}
		d.mu.Unlock()
		if len(devs) == 0 {
			return
		}
		slices.Sort(devs)
		for _, dev := range devs {
			if err := d.lookPage(ctx, dev); err != nil {
				if ctx.Err() == nil {
					d.log.Printf("looking along %s for its sealed events: %v", brand.MeshPrefix+dev, err) // again after the next sync
				}
				failed[dev] = true
			}
		}
	}
}

// lookPage reads the next page of dev's log for a commit the device sealed with its pinned key, and
// keeps the oldest such one of the page as Signs: for a device on this version, that is in its
// latest page, however many commits anyone else put on the log, and for one on an older version the
// whole log is read, once. Where the look has got is saved, so a restart goes on from there.
func (d *Daemon) lookPage(ctx context.Context, dev string) error {
	d.mu.Lock()
	l := d.st.SignsLook[dev]
	key, next := l.Key, l.Next
	d.mu.Unlock()
	shas, err := d.repo.FirstParents(ctx, next, signsPage+1)
	if err != nil {
		return err
	}
	ref, from, found := brand.MeshPrefix+dev, "", ""
	if len(shas) > signsPage {
		from = shas[signsPage]
	}
	if len(shas) > 0 {
		err = d.repo.Log(ctx, from, next, d.maxRecord, func(commits []bus.Commit) error {
			for _, c := range commits { // oldest first
				if state, seal := bus.OpenEventSeal(c.Message, ref, c.Parent); found == "" && state == bus.Sealed &&
					seal.By == dev && seal.Key == key && !c.Merge {
					found = c.SHA
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.st.SignsLook[dev] != l || l.Next != next {
		return nil // set up again meanwhile
	}
	l.Next = from
	if found != "" {
		l.Next = ""
		if d.st.Signs == nil {
			d.st.Signs = map[string]string{}
		}
		if d.st.Signs[dev] == "" {
			d.st.Signs[dev] = found
		}
	}
	if d.signsPages++; l.Next == "" || d.signsPages%signsSaveEvery == 0 {
		d.saveLocked()
	}
	if l.Next == "" {
		d.kickPoll()    // the log's events that waited for the look
		d.kickHistory() // and the page's
	}
	return nil
}
