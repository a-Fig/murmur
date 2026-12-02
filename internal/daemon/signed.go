package daemon

import (
	"context"
	"fmt"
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
// The owner's device turns the setting on by itself once, when it first signs a policy written
// before the field existed (nextRepoPolicyLocked). A refused message from a device on an older
// version gets its sender one notice saying which version it needs (signNoticeLocked).

// SignedVersion is the first release with "require signed messages": what a refused sender is
// told to update to. The release sets it.
const SignedVersion = "v0.5.7"

// signNoticeFrom is the session part of a refusal notice's sender (signNoticeLocked). Versions from
// before this show the notice as a message from that address, and hand it over as a turn.
const signNoticeFrom = "murmur"

// signNoticeEvery is how often one device's senders are told, at most.
const signNoticeEvery = time.Hour

// logSeal is what judging one read of a device's log needs.
type logSeal struct {
	on     bool   // the policy requires signed messages
	key    string // the device's pinned signing key, "" for none
	tip    string // the log's tip when the setting went on, "" for none
	old    int    // the index of that tip in this read's listing, or -1
	before bool   // the read ends at that tip or before it
	next   int    // the index of the next commit judged
}

// logSealLocked is the logSeal for reading dev's log. Caller holds mu.
func (d *Daemon) logSealLocked(dev string) *logSeal {
	ls := &logSeal{old: -1}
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
// tip or before it (before, which only a given-up stretch asks git: onChain).
func (ls *logSeal) place(shas []string) error {
	if ls.tip != "" {
		if ls.old = slices.Index(shas, ls.tip); ls.old < 0 && ls.before {
			ls.old = len(shas) - 1
		}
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
// is. old says it is the recorded tip or before it; unsealed, that it was refused for having no seal.
func sealWhy(c bus.Commit, dev, ref, key string, on, old bool) (why string, unsealed bool) {
	state, seal := bus.OpenEventSeal(c.Message, ref, c.Parent)
	switch {
	case state == bus.BadSeal:
		return "its seal doesn't hold", false
	case state == bus.Sealed && (seal.By != dev || key != "" && seal.Key != key):
		return "it is sealed with a key that isn't " + dev + "'s", false
	case !on:
		return "", false
	case c.Merge:
		return "it is a merge", false
	case state == bus.Sealed && key == "":
		return "this device has no key for " + dev + " to check its seal with", false
	case state == bus.Unsealed && !old:
		return "it has no seal, and the repo requires signed messages", true
	}
	return "", false
}

// sealedLocked says whether commit c of dev's log, read from ref, is the device's to read. Every
// commit of the read is judged, in order, as the indexes go by the listing. Caller holds mu.
func (d *Daemon) sealedLocked(c bus.Commit, dev, ref string, ls *logSeal) bool {
	i := ls.next
	ls.next++
	why, unsealed := sealWhy(c, dev, ref, ls.key, ls.on, i <= ls.old)
	if why == "" {
		return true
	}
	if t, ok := d.refused[ref]; !ok || time.Since(t) > time.Minute {
		d.log.Printf("%s: ignoring %s, which claims to be from %s: %s", ref, short(c.SHA), dev, why)
	}
	d.refused[ref] = time.Now()
	if unsealed {
		d.signNoticeLocked(c, dev)
	}
	return false
}

// older says p's device is on a version from before "require signed messages".
func older(p *peer) bool { return !teamAdminKnown(p) }

// signNoticeLocked tells the sender of c, an unsealed message refused from dev's log, that the repo
// needs a newer version, if dev's presence says it is on an older one and it hasn't been told within
// signNoticeEvery. One device tells it: the online device on this version whose ID sorts first among
// those that can read the message, so normally exactly one. Caller holds mu.
func (d *Daemon) signNoticeLocked(c bus.Commit, dev string) {
	p := d.peers[dev]
	if p == nil || !older(p) || time.Since(d.signNoticed[dev]) < signNoticeEvery {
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
		if id < d.device && !d.staleLocked(q) && !older(q) && readers(id) {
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
	d.signNoticed[dev] = time.Now()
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
		To: e.From, At: time.Now().UTC(), Subject: "Your message to " + to + " wasn't delivered",
		Body: fmt.Sprintf("Your message %q to %s wasn't delivered: this repo needs %s %s or newer. Run `%s update`, then send it again.",
			e.Subject, to, brand.Product, SignedVersion, brand.Command)}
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

// signedTipsLocked is each device's log tip as this device last listed them: what the policy
// records when the owner turns the setting on. Caller holds mu.
func (d *Daemon) signedTipsLocked() map[string]string {
	tips := map[string]string{}
	for ref, sha := range d.known {
		if dev, ok := strings.CutPrefix(ref, brand.MeshPrefix); ok && bus.ValidDevice(dev) && gitx.IsObjectName(sha) {
			tips[dev] = sha
		}
	}
	if _, ok := tips[d.device]; !ok && d.ownTip != "" {
		tips[d.device] = d.ownTip
	}
	return tips
}

// historySeal judges what readHistory reads by the same rules as a sync: for each log's device, its
// pinned key and recorded tip, and the commits from before that tip on each log.
type historySeal struct {
	on  bool
	key map[string]string // device → pinned key
	tip map[string]string // device → recorded tip
	old map[string]bool   // commits at or before their log's recorded tip, by first parents
}

// historySealLocked is the historySeal for this daemon's pins and policy. Caller holds mu.
func (d *Daemon) historySealLocked() *historySeal {
	h := &historySeal{key: map[string]string{}, old: map[string]bool{}}
	for dev, pin := range d.st.Pins {
		h.key[dev] = pin.Sign
	}
	if o := d.st.TeamOwner; o != nil && o.Policy.Signed() {
		h.on, h.tip = true, o.Policy.SignedTips
	}
	return h
}

// place lists, for each log tip whose device has a recorded tip, its newest limit commits by first
// parents, and takes those from that tip on as from before; and where that tip isn't among them,
// the log up to a cursor that is before it, as a sync that hasn't read past it yet leaves one.
// Caller holds no lock.
func (h *historySeal) place(ctx context.Context, repo *bus.Repo, devOf map[string]string, limit int) error {
	for tip, dev := range devOf {
		if !h.on || h.tip[dev] == "" {
			continue
		}
		shas, err := repo.FirstParents(ctx, tip, limit)
		if err != nil {
			return err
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
				h.old[sha] = true
			}
		}
	}
	return nil
}

// take says whether commit c, of dev's log, is the device's to show.
func (h *historySeal) take(c bus.Commit, dev string) bool {
	why, _ := sealWhy(c, dev, brand.MeshPrefix+dev, h.key[dev], h.on, h.old[c.SHA])
	return why == ""
}

// signedLocked says the repo's policy requires signed messages. Caller holds mu.
func (d *Daemon) signedLocked() bool {
	o := d.st.TeamOwner
	return o != nil && o.Policy.Signed()
}
