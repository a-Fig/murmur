package daemon

import (
	"fmt"
	"slices"
	"time"

	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/proto"
)

// A sender is told, once, that the T3 thread its direct message went to was settled with the
// message unanswered (#1738, docs/design/delegates.md). The recipient's device decides, as it
// alone knows what its session read and sent, and lists the message in its presence; the sender's
// device tells the sender. A send to a thread already known to be settled is refused instead
// (offlineWhyLocked).

// gotKeep is how long a message is remembered in case its thread is settled: as long as its
// sender's device remembers sending it.
const gotKeep = muteDropKeep

// maxGot caps st.Got; past it the oldest is let go, and its sender isn't told.
const maxGot = 200

// gotAnswered is the state of a message whose sender the session has messaged since. It is kept
// rather than forgotten, so a second copy (catchUpLocked) doesn't bring the message back as unread.
const gotAnswered = "answered"

// gotMsg is a direct message from an agent that came for a session of this device in T3. State is
// a mark's (bus.MarkQueued and on), bus.UnansweredDropped, or gotAnswered.
type gotMsg struct {
	ID   string `json:"id"`
	Sess string `json:"sess"`
	// Home and Thread are the session's T3 thread, which another session may be in by the time it
	// is settled: T3 gives a restarted MCP server a new session ID.
	Home     string    `json:"home,omitempty"`
	Thread   string    `json:"thread,omitempty"`
	From     string    `json:"from"`
	FromName string    `json:"fromName,omitempty"`
	At       time.Time `json:"at"`
	State    string    `json:"state"`
}

// noteGotLocked records that message e got to state with session id. A message is remembered only
// if it was sent to one session, in T3, by an agent. The caller saves the state. Caller holds mu.
func (d *Daemon) noteGotLocked(id string, e bus.Event, state string) {
	if i := slices.IndexFunc(d.st.Got, func(g *gotMsg) bool { return g.ID == e.ID }); i >= 0 {
		g := d.st.Got[i]
		// One dropped can still come, from what is held for a reconnecting session.
		if g.State == bus.UnansweredDropped || g.State != gotAnswered && gotRank(state) > gotRank(g.State) {
			g.Sess, g.State = id, state
		}
		return
	}
	if state != bus.MarkQueued && state != bus.UnansweredDropped {
		return // from before this daemon remembered them
	}
	_, to := bus.SplitAddr(e.To)
	_, from := bus.SplitAddr(e.From)
	if e.Type != bus.Message || to == "" || id == bus.PersonSession || id == proto.CLISession ||
		from == "" || from == bus.PersonSession || from == proto.CLISession || from == bus.ReceiptFrom ||
		d.routeOfLocked(id).T3CLI == "" {
		return
	}
	now := time.Now()
	d.st.Got = slices.DeleteFunc(d.st.Got, func(g *gotMsg) bool { return now.Sub(g.At) > gotKeep })
	name, _, _ := d.sessionInfoLocked(e.From)
	g := &gotMsg{ID: e.ID, Sess: id, From: e.From, FromName: name, At: now, State: state}
	d.gotThreadLocked(g)
	d.st.Got = append(d.st.Got, g)
	if n := len(d.st.Got) - maxGot; n > 0 {
		d.st.Got = slices.Delete(d.st.Got, 0, n)
	}
}

// gotRank orders a gotMsg's states. Unlike a mark's (bus.MarkRank), a handoff comes after a
// notice: a message told of during a turn is handed over at its end, and "hasn't read it" would no
// longer be safe to say.
func gotRank(state string) int {
	return slices.Index([]string{bus.MarkQueued, bus.MarkDelivered, bus.MarkHanded, bus.MarkRead}, state)
}

// gotThreadLocked is the T3 thread of g's session, noted in g while the session is known: it may
// have had none yet when the message came. Caller holds mu.
func (d *Daemon) gotThreadLocked(g *gotMsg) threadKey {
	if r := d.routeOfLocked(g.Sess); r.T3Thread != "" {
		g.Home, g.Thread = r.T3Home, r.T3Thread
	}
	return threadKey{g.Home, g.Thread}
}

// droppedSettledLocked notes that e was dropped on arrival for session id, whose thread is
// settled. A subagent kept off the mesh is another case, with its own refusal. The caller saves
// the state. Caller holds mu.
func (d *Daemon) droppedSettledLocked(id string, e bus.Event) {
	if !d.childOffMeshLocked(id) {
		d.noteGotLocked(id, e, bus.UnansweredDropped)
	}
}

// answeredLocked notes that session id sent e: what it got from those e is for is answered, as far
// as Murmur can tell. The caller saves the state. Caller holds mu.
func (d *Daemon) answeredLocked(id string, e bus.Event) {
	r := d.routeOfLocked(id)
	var members []string
	if bus.IsGroup(e.To) {
		members = d.groupMembersLocked(e.To, e.From)
	}
	at := d.queuedAtNamedLocked(e.To, e.ToName)
	for _, g := range d.st.Got {
		if g.State == bus.UnansweredDropped {
			continue
		}
		if k := d.gotThreadLocked(g); g.Sess != id && (k.thread == "" || k != threadKey{r.T3Home, r.T3Thread}) {
			continue
		}
		dev, _ := bus.SplitAddr(g.From)
		if e.To == "*" || e.To == dev || e.To == g.From || at == d.queuedAtLocked(g.From) ||
			g.FromName != "" && g.FromName == e.ToName ||
			slices.Contains(members, g.FromName) || slices.Contains(members, g.From) {
			g.State = gotAnswered
		}
	}
}

// unansweredLocked is what presence lists: the messages dropped on arrival, and those unanswered
// whose thread has been settled, with no run going, for SettleGrace. Caller holds mu.
func (d *Daemon) unansweredLocked() []bus.Unanswered {
	var out []bus.Unanswered
	now := time.Now()
	for _, g := range d.st.Got {
		if now.Sub(g.At) > gotKeep {
			continue
		}
		state := ""
		switch g.State {
		case gotAnswered:
			continue
		case bus.UnansweredDropped:
			if now.Sub(d.started) <= catchUpWindow && !d.caughtUp[g.Sess] {
				continue // the session may still be given it (catchUpLocked)
			}
			state = bus.UnansweredDropped
		case bus.MarkHanded:
			state = bus.UnansweredHanded
		case bus.MarkRead:
			state = bus.UnansweredRead
		default:
			state = bus.UnansweredUnread
		}
		if state != bus.UnansweredDropped {
			since := d.settledSince[d.gotThreadLocked(g)]
			if since.IsZero() || now.Sub(since) < d.opt.SettleGrace || d.childOffMeshLocked(g.Sess) {
				continue
			}
		}
		out = append(out, bus.Unanswered{ID: g.ID, State: state})
	}
	if n := len(out) - bus.MaxUnanswered; n > 0 {
		out = out[n:]
	}
	return out
}

// noteSettledLocked keeps since when each thread has been settled, tells this device's own senders
// of the messages that leaves unanswered, and says whether presence has any new one to list.
// Caller holds mu.
func (d *Daemon) noteSettledLocked() (news bool) {
	since := map[threadKey]time.Time{}
	for k, st := range d.threads {
		if !st.Settled || runGoing(st) { // a turn still going may yet answer
			continue
		}
		if since[k] = d.settledSince[k]; since[k].IsZero() {
			since[k] = time.Now()
		}
	}
	d.settledSince = since
	list := d.unansweredLocked()
	d.settledThereLocked(d.device, list)
	news = slices.ContainsFunc(list, func(u bus.Unanswered) bool { return !slices.Contains(d.unanswered, u) })
	d.unanswered = list
	return news
}

// settledThereLocked tells this device's senders of the messages device dev lists as unanswered in
// a settled thread, each once. Caller holds mu.
func (d *Daemon) settledThereLocked(dev string, list []bus.Unanswered) {
	told := false
	for _, u := range list {
		o := d.st.Outgoing[u.ID]
		if o == nil || o.Settled {
			continue
		}
		if to, sess := bus.SplitAddr(o.Addr); to != dev || sess == "" {
			continue // only the device it was sent to is believed, and only of a direct message
		}
		addr := d.queuedAtLocked(o.From)
		at, sess := bus.SplitAddr(addr)
		if at != d.device || sess == "" || d.offMeshLocked(sess) {
			continue // a sender settled itself is told if it is opened again while this is listed
		}
		o.Settled = true
		told = true
		subject, body := settledText(o.To, bus.OneLine(o.Subject, 60), u.State)
		d.addInboxLocked(sess, bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.Message,
			From: bus.Addr(d.device, bus.ReceiptFrom), To: addr, At: time.Now().UTC(), Subject: subject, Body: body})
	}
	if told {
		d.saveLocked()
	}
}

// settledText is the notice for a message about subject to to. One that was read is all in the
// subject, which keeps it from ever starting a turn or keeping one going (quietNotice).
func settledText(to, subject, state string) (string, string) {
	const unlessOpened = "Its T3 thread is settled now, so it won't unless someone opens the thread again."
	switch state {
	case bus.UnansweredRead:
		return fmt.Sprintf("%s read %q and hasn't answered. %s", to, subject, unlessOpened), ""
	case bus.UnansweredHanded:
		return fmt.Sprintf("%s was handed %q as a turn and hasn't answered. %s", to, subject, unlessOpened), ""
	case bus.UnansweredDropped:
		return fmt.Sprintf("%s didn't get %q: its T3 thread is settled", to, subject),
			"Your message was dropped when it arrived. If someone opens the thread again and it still matters, send it again."
	}
	return fmt.Sprintf("%s hasn't read %q: its T3 thread is settled", to, subject),
		"It won't read or answer your message unless someone opens the thread again."
}

// quietNotice says m is a notice of Murmur's with no body. The hook shows all of it, so it is never
// held for a turn's end, where it would keep the turn going.
func quietNotice(m *inMsg) bool {
	_, from := bus.SplitAddr(m.Event.From)
	return from == bus.ReceiptFrom && subjectOnly(m)
}
