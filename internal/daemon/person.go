package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/names"
	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/tags"
	"github.com/a-Fig/murmur/internal/web"
)

// A person's account (#242). A human chooses a name on the page, and from then on is a participant:
// their address is device/human, presence lists them, agents find them in who and send to their
// name, and the messages to and from them are kept on this device past a restart.
// docs/design/people.md has the reasons.
//
// The account is one per clone, like the CLI's mailbox it sits beside. It is unlike it in three ways:
// it has a name, what is sent to it reaches the page and only the page, and it gets what was sent
// while the daemon was down, because a person's daemon exits soon after their page closes, and the
// agent they asked may answer hours later.

// maxPersonLog is how many of a person's direct messages this device keeps. maxGroupLog is the
// separate budget for other senders' messages in groups the person has posted in, so a busy group
// cannot evict DMs (#1266). maxPersonGroups caps how many groups the person's state remembers.
const (
	maxPersonLog    = 2000
	maxGroupLog     = 2000
	maxPersonGroups = 100
)

type msgBucket uint8

const (
	bucketOther msgBucket = iota
	bucketDirect
	bucketGroup
)

func (d *Daemon) personAddr() string { return bus.Addr(d.device, bus.PersonSession) }

// directPersonMsgLocked says e is directly to or from this device's person. Caller holds mu.
func (d *Daemon) directPersonMsgLocked(e bus.Event) bool {
	addr := d.personAddr()
	return e.From == addr || e.To == addr
}

// groupPersonMsgLocked says e is another sender's message in a group this device's person has
// posted in (#1266). Caller holds mu.
func (d *Daemon) groupPersonMsgLocked(e bus.Event) bool {
	return bus.IsGroup(e.To) && e.From != d.personAddr() && slices.Contains(d.st.Groups, e.To)
}

// ownPersonMsgLocked says e belongs to this device's person — either direct or in a group chat they
// have posted in (#1266). Caller holds mu.
func (d *Daemon) ownPersonMsgLocked(e bus.Event) bool {
	return d.directPersonMsgLocked(e) || d.groupPersonMsgLocked(e)
}

func (d *Daemon) msgBucketLocked(e bus.Event) msgBucket {
	if d.directPersonMsgLocked(e) {
		return bucketDirect
	}
	if d.groupPersonMsgLocked(e) {
		return bucketGroup
	}
	return bucketOther
}

func (d *Daemon) personGroupSetLocked() map[string]bool {
	if len(d.st.Groups) == 0 {
		return nil
	}
	out := make(map[string]bool, len(d.st.Groups))
	for _, g := range d.st.Groups {
		out[g] = true
	}
	return out
}

func (d *Daemon) recountMsgsLocked() {
	d.ownMsgs, d.groupMsgs = 0, 0
	for _, m := range d.msgs {
		switch d.msgBucketLocked(m.e) {
		case bucketDirect:
			d.ownMsgs++
		case bucketGroup:
			d.groupMsgs++
		}
	}
}

// addPersonGroupLocked ensures group is in state.Groups if there is room (up to maxPersonGroups),
// without bumping an already-known group ahead of newer ones. Used for historical discovery
// (loadPersonLog, readHistory) where a post itself may have aged out of the direct budget (#1266).
// Caller holds mu.
func (d *Daemon) addPersonGroupLocked(group string) bool {
	if !bus.IsGroup(group) || slices.Contains(d.st.Groups, group) || len(d.st.Groups) >= maxPersonGroups {
		return false
	}
	d.st.Groups = append(slices.Clone(d.st.Groups), group)
	d.recountMsgsLocked()
	return true
}

// notePersonGroupLocked records a group chat this device's person has posted in (#1266), keeping
// the maxPersonGroups most recently posted groups in state.Groups. Returns whether any messages
// already in memory were promoted into the group bucket and whether state.Groups changed.
// Caller holds mu.
func (d *Daemon) notePersonGroupLocked(e bus.Event) (promoted bool, changed bool) {
	addr := d.personAddr()
	if e.From != addr || !bus.IsGroup(e.To) {
		return false, false
	}
	wasIn := slices.Contains(d.st.Groups, e.To)
	if wasIn && d.st.Groups[len(d.st.Groups)-1] == e.To {
		return false, false
	}
	next := slices.DeleteFunc(slices.Clone(d.st.Groups), func(g string) bool { return g == e.To })
	next = append(next, e.To)
	evicted := len(next) > maxPersonGroups
	if evicted {
		next = next[len(next)-maxPersonGroups:]
	}
	d.st.Groups = next
	if !wasIn {
		for _, m := range d.msgs {
			if m.e.To == e.To && m.e.From != addr {
				promoted = true
				break
			}
		}
	}
	if !wasIn || evicted {
		d.recountMsgsLocked()
	}
	return promoted, true
}

// resolvePersonLocked finds who is called name: whoever claimed it in the names registry (#268), then
// this device's person, then the first person this daemon saw with that name (People), which reaches
// a person whose daemon has gone: their device reads the message when it comes back. Then a person in
// another device's presence, for a state from before People held everyone presence shows. The last
// three are for names from before people were in the registry, and for a daemon that hasn't read it
// yet. The first sighting goes before presence because any device can say its person has any name,
// and the first to be seen with one keeps it, as with sessions' names. Caller holds mu.
func (d *Daemon) resolvePersonLocked(name string) (string, bool) {
	if addr := d.st.PersonClaims[name]; addr != "" {
		return addr, true
	}
	if name == d.st.Person && name != "" {
		return d.personAddr(), true
	}
	if addr, ok := d.st.People[name]; ok {
		return addr, true
	}
	for _, dev := range sortedKeys(d.peers) {
		for _, s := range d.peers[dev].pres.Sessions {
			if s.ID == bus.PersonSession && s.Name == name {
				return bus.Addr(dev, s.ID), true
			}
		}
	}
	return "", false
}

// listedPersonNameLocked is the name who and the page list a peer's person under: the one its
// presence gives, if that name reaches them, and "" otherwise, when they are listed by address. Any
// device can say its person has any name, so one whose presence says ada while ada is someone
// else's would be listed as a second ada (#350); sending to ada reaches whoever holds the name, the
// way a message's name counts only if its sender holds it (personSenderLocked). Caller holds mu.
func (d *Daemon) listedPersonNameLocked(addr, name string) string {
	if name == "" {
		return ""
	}
	if got, ok := d.resolvePersonLocked(name); ok && got != addr {
		return ""
	}
	return name
}

// personNameOfLocked is the name of the person at addr, "" if addr isn't a person's or their name
// isn't known. A person who changed their name has the earlier one in People too, so presence, which
// has only the current one, goes first. Another device's person has a name only if it reaches them
// (listedPersonNameLocked), so a lookup, a turn or the page never labels them, or a message to
// them, with a name that is someone else's (#350). Caller holds mu.
func (d *Daemon) personNameOfLocked(addr string) string {
	if !bus.IsPerson(addr) {
		return ""
	}
	dev, _ := bus.SplitAddr(addr)
	if dev == d.device {
		return d.st.Person
	}
	if p := d.peers[dev]; p != nil {
		for _, s := range p.pres.Sessions {
			if s.ID == bus.PersonSession {
				if name := d.listedPersonNameLocked(addr, s.Name); name != "" {
					return name
				}
			}
		}
	}
	found := ""
	for name, a := range d.st.People {
		if a == addr && (found == "" || name < found) && d.listedPersonNameLocked(addr, name) != "" {
			found = name
		}
	}
	return found
}

// personSenderLocked is the name a person's message e is shown from: the one it carries, which may
// be an earlier name of theirs, or else the one their device gives them. A message can carry any
// name, so the one it carries counts only if its sender holds it: by a claim in the registry, in
// its live presence, or in People, as a name they have had. People has only what a presence or a
// claim gave it, never a message's name (notePersonLocked), so this holds for a sender whose
// presence has gone, as one that renamed before #272 and has no claim. Either name then
// counts only if it doesn't reach someone else; otherwise the message is from its address. onMany
// says a live presence of another device says the name too, so whoever reads the message should be
// told which device sent it; it lasts only as long as that presence does. Caller holds mu.
func (d *Daemon) personSenderLocked(e bus.Event) (name string, onMany bool) {
	carried := e.Person
	if carried != "" && d.st.PersonClaims[carried] != e.From && d.livePersonLocked(e.From) != carried &&
		d.st.People[carried] != e.From {
		carried = ""
	}
	for _, n := range []string{carried, d.personNameOfLocked(e.From)} {
		if addr, ok := d.resolvePersonLocked(n); n != "" && (!ok || addr == e.From) {
			return n, d.nameOnOthersLocked(n, e.From)
		}
	}
	return "", false
}

// personInfoLocked is this device's person as presence carries them. Last active is when a page
// someone can see last called, so a green dot means they are looking at it. Caller holds mu.
func (d *Daemon) personInfoLocked() bus.SessionInfo {
	// The tag goes out for daemons from before #267, which show presence's tags as they are. A daemon
	// since works it out from the address.
	info := bus.SessionInfo{ID: bus.PersonSession, Name: d.st.Person, Agent: bus.AgentPerson, Started: d.st.PersonSince.UTC(),
		Tags: tags.Person()}
	if !d.lastPage.IsZero() {
		info.LastActive = d.lastPage.UTC()
	}
	return info
}

// personViewLocked is this device's person as who shows them. Caller holds mu.
func (d *Daemon) personViewLocked() proto.SessionView {
	return proto.SessionView{Addr: d.personAddr(), Name: d.st.Person, Agent: bus.AgentPerson, Started: d.st.PersonSince,
		LastActive: d.lastPage, Tags: tags.Person()}
}

// personAsks says m is a person's message to one session, not to a device or to everyone: only that
// may wake a session that has been idle for long, or a broadcast from the page would wake them all.
func personAsks(m *inMsg) bool {
	return bus.IsPerson(m.Event.From) && strings.Contains(m.Event.To, "/")
}

// personWakesLocked says session id may be woken for a person's message, however long it has been
// idle. A wake setting of Never is a human's choice too, and holds, as do not disturb does for any
// message it holds, which the callers pass over (heldLocked). Caller holds mu.
func (d *Daemon) personWakesLocked(id string, wake pageSettings) bool {
	return !d.offMeshLocked(id) && wake.choice(d.settingsNameLocked(id)).When != web.WakeNever
}

func (d *Daemon) personLogPath() string { return filepath.Join(d.dir, "person-messages.jsonl") }
func (d *Daemon) groupLogPath() string  { return filepath.Join(d.dir, "group-messages.jsonl") }

func (d *Daemon) personGroupsPath() string { return filepath.Join(d.dir, "person-groups.json") }

// Older daemons leave person-groups.json alone. When both files have membership, use the one
// saved more recently in case the other write failed.
func (d *Daemon) loadPersonGroups(stateWritten time.Time) {
	var groups []string
	b, err := os.ReadFile(d.personGroupsPath())
	if err == nil {
		err = json.Unmarshal(b, &groups)
	}
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			d.log.Printf("reading a person's groups: %v", err)
		}
		return
	}
	d.savedGroups = slices.Clone(groups)
	if info, err := os.Stat(d.personGroupsPath()); len(d.st.Groups) == 0 || err == nil && !info.ModTime().Before(stateWritten) {
		d.st.Groups = groups
	}
}

func (d *Daemon) savePersonGroupsLocked() {
	if slices.Equal(d.savedGroups, d.st.Groups) {
		return
	}
	if err := writeJSON(d.personGroupsPath(), d.st.Groups); err != nil {
		d.log.Printf("saving a person's groups: %v", err)
		return
	}
	d.savedGroups = slices.Clone(d.st.Groups)
}

// readMsgLog reads the newest limit message events from a JSONL log, bounding memory while
// scanning and returning the total valid lines seen so oversized files can be cut back. If onEvent
// is non-nil, it is called for every valid event in file order before older events are trimmed.
func (d *Daemon) readMsgLog(path string, limit int, what string, onEvent func(bus.Event)) (events []bus.Event, total int, ok bool) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, false
	}
	if err != nil {
		d.log.Printf("reading %s: %v", what, err)
		return nil, 0, false
	}
	lines := bufio.NewScanner(f)
	lines.Buffer(nil, 8*bus.MaxBody) // a line is one JSON-escaped event, at most a body and a subject
	for lines.Scan() {
		var e bus.Event
		if json.Unmarshal(lines.Bytes(), &e) != nil {
			continue
		}
		if e.Clean(); e.Valid() && e.Type == bus.Message {
			if onEvent != nil {
				onEvent(e)
			}
			total++
			events = append(events, e)
			if len(events) >= 2*limit {
				events = append(events[:0], events[len(events)-limit:]...)
			}
		}
	}
	if err := lines.Err(); err != nil {
		d.log.Printf("reading %s: %v", what, err)
	}
	f.Close() // before rewriteMsgLog: Windows won't rename over a file that is open
	if len(events) > limit {
		events = events[len(events)-limit:]
	}
	return events, total, true
}

// loadPersonLog puts the person's direct messages kept on disk among the page's, before the first
// sync, so that a read of the log they came from knows them by ID. A line that doesn't read is
// passed over. A log grown past twice what is kept is cut back here and at runtime.
func (d *Daemon) loadPersonLog() {
	// Track up to maxPersonGroups most recent groups seen across the whole file, so a cold upgrade
	// with >maxPersonLog lines still seeds state.Groups even when older group posts are trimmed.
	addr := d.personAddr()
	var seenGroups []string
	events, total, ok := d.readMsgLog(d.personLogPath(), maxPersonLog, "a person's messages", func(e bus.Event) {
		if e.From != addr || !bus.IsGroup(e.To) {
			return
		}
		seenGroups = slices.DeleteFunc(seenGroups, func(g string) bool { return g == e.To })
		seenGroups = append(seenGroups, e.To)
		if len(seenGroups) > maxPersonGroups {
			seenGroups = seenGroups[len(seenGroups)-maxPersonGroups:]
		}
	})
	if !ok {
		return
	}
	groupsChanged := false
	for _, g := range seenGroups {
		if d.addPersonGroupLocked(g) {
			groupsChanged = true
		}
	}
	for _, e := range events {
		if !d.msgKeys[msgKey(e)] { // a line written twice is one message
			d.keepMessageLocked(e)
		}
	}
	d.recoverUnreadLocked(events)
	if total > 2*maxPersonLog && d.rewriteMsgLog(d.personLogPath(), events, "a person's messages") {
		d.personLogLines = len(events)
	} else {
		d.personLogLines = total
	}
	if groupsChanged {
		d.saveLocked()
	}
}

// loadGroupLog puts other senders' messages in the person's group chats kept on disk among the
// page's, apart from person-messages.jsonl so group traffic can't push out direct messages (#1266).
// The newest maxGroupLog are taken from the replies in groups the person is still in, each once: the
// log also holds replies kept from groups that have since aged out of st.Groups, and counted among
// the newest lines, those pushed a tracked group's older replies out at every restart (#1458).
func (d *Daemon) loadGroupLog() {
	logged := map[string]bool{}
	var mine []bus.Event
	_, total, ok := d.readMsgLog(d.groupLogPath(), maxGroupLog, "group messages", func(e bus.Event) {
		key := msgKey(e)
		if logged[key] {
			return
		}
		logged[key] = true
		if d.groupPersonMsgLocked(e) {
			if mine = append(mine, e); len(mine) >= 2*maxGroupLog {
				mine = append(mine[:0], mine[len(mine)-maxGroupLog:]...)
			}
		}
	})
	if !ok {
		return
	}
	if d.groupLogged == nil {
		d.groupLogged = map[string]bool{}
	}
	maps.Copy(d.groupLogged, logged)
	for _, e := range mine[max(0, len(mine)-maxGroupLog):] {
		if !d.msgKeys[msgKey(e)] {
			d.keepMessageLocked(e)
		}
	}
	if total > 2*maxGroupLog && d.rewriteGroupLogLocked() {
		return
	}
	d.groupLogLines = total
}

// recoverUnreadLocked gives the person's inbox what the log holds past the last save. The sync that
// read those messages will read them again, but finds them known (msgKey) and adds nothing, so
// without this they would stay on the page and never count as unread.
func (d *Daemon) recoverUnreadLocked(events []bus.Event) {
	if len(events) == 0 {
		return
	}
	from := 0
	if d.st.PersonLogged != "" {
		// The last with that ID: an ID can be in the log twice (#603), and an earlier one would
		// make unread again everything logged since.
		at := -1
		for i := len(events) - 1; i >= 0 && at < 0; i-- {
			if events[i].ID == d.st.PersonLogged {
				at = i
			}
		}
		if at < 0 {
			at = len(events) - 1 // cut out of the log, so nothing says which came later
		}
		from = at + 1
	}
	for _, e := range events[from:] {
		if e.To == d.personAddr() && e.From != d.personAddr() {
			d.addInboxLocked(bus.PersonSession, e)
		}
	}
	d.st.PersonLogged = events[len(events)-1].ID
}

func (d *Daemon) rewriteMsgLog(path string, events []bus.Event, what string) bool {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	for _, e := range events {
		if enc.Encode(e) != nil {
			return false
		}
	}
	if err := writeFileAtomic(path, []byte(b.String())); err != nil {
		d.log.Printf("cutting back %s: %v", what, err)
		return false
	}
	return true
}

func (d *Daemon) retainedBucketLocked(bucket msgBucket) []bus.Event {
	var out []bus.Event
	for _, m := range d.msgs {
		if d.msgBucketLocked(m.e) == bucket {
			out = append(out, m.e)
		}
	}
	return out
}

func (d *Daemon) appendMsgLog(path string, e bus.Event, what string) bool {
	b, err := json.Marshal(e)
	if err != nil {
		return false
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = f.Write(append(b, '\n'))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		d.log.Printf("keeping %s: %v", what, err)
		return false
	}
	return true
}

// logPersonLocked appends one direct message to person-messages.jsonl, cutting it back at runtime
// once it grows past twice maxPersonLog. Caller holds mu.
func (d *Daemon) logPersonLocked(e bus.Event) {
	if !d.appendMsgLog(d.personLogPath(), e, "a person's message") {
		return
	}
	d.st.PersonLogged = e.ID
	d.personLogLines++
	if d.personLogLines > 2*maxPersonLog {
		kept := d.retainedBucketLocked(bucketDirect)
		if d.rewriteMsgLog(d.personLogPath(), kept, "a person's messages") {
			d.personLogLines = len(kept)
		}
	}
}

// rewriteGroupLogLocked writes the deduplicated, time-ordered retained group messages in one
// atomic replacement and refreshes groupLogged to match what reached disk (#1266). Caller holds mu.
func (d *Daemon) rewriteGroupLogLocked() bool {
	path := d.groupLogPath()
	// Retained replies still count toward the log's budget if membership was lost or aged out.
	saved, _, _ := d.readMsgLog(path, maxGroupLog, "group messages", nil)
	var kept []bus.Event
	logged := make(map[string]bool, len(saved))
	for _, e := range append(saved, d.retainedBucketLocked(bucketGroup)...) {
		if key := msgKey(e); !logged[key] {
			kept = append(kept, e)
			logged[key] = true
		}
	}
	slices.SortStableFunc(kept, func(a, b bus.Event) int { return a.At.Compare(b.At) })
	if len(kept) > maxGroupLog {
		for _, e := range kept[:len(kept)-maxGroupLog] {
			delete(logged, msgKey(e))
		}
		kept = kept[len(kept)-maxGroupLog:]
	}
	if !d.rewriteMsgLog(path, kept, "group messages") {
		return false
	}
	d.groupLogLines = len(kept)
	d.groupLogged = logged
	return true
}

// syncGroupLogLocked rewrites group-messages.jsonl in one time-ordered pass whenever any retained
// group message in memory has not yet reached disk (recovered by readHistory, promoted from the
// ordinary bucket, or missed by an earlier failed append). Caller holds mu.
func (d *Daemon) syncGroupLogLocked() {
	for _, m := range d.msgs {
		if d.groupPersonMsgLocked(m.e) && !d.groupLogged[msgKey(m.e)] {
			d.rewriteGroupLogLocked()
			return
		}
	}
}

// logGroupLocked appends one group reply to group-messages.jsonl, cutting it back at runtime once
// it grows past twice maxGroupLog (#1266). Caller holds mu.
func (d *Daemon) logGroupLocked(e bus.Event) {
	if !d.appendMsgLog(d.groupLogPath(), e, "a group message") {
		return
	}
	if d.groupLogged == nil {
		d.groupLogged = map[string]bool{}
	}
	d.groupLogged[msgKey(e)] = true
	d.groupLogLines++
	if d.groupLogLines > 2*maxGroupLog {
		d.rewriteGroupLogLocked()
	}
}

// personNameProblemLocked says why name can't be this device's person's, "" if it can. Caller holds
// mu.
func (d *Daemon) personNameProblemLocked(name string) string {
	if !bus.ValidPerson(name) {
		return fmt.Sprintf("%q can't be a name. Use 2 to %d lowercase letters and digits, with single dashes between words.", name, names.MaxPerson)
	}
	if _, isDevice := d.peers[name]; isDevice || name == d.device {
		return fmt.Sprintf("%s is a device's ID here, so a message to it would go to that device.", name)
	}
	if dev := d.nameTakenLocked(name); dev != "" {
		return fmt.Sprintf("%s is taken, by the person on %s.", name, dev)
	}
	return ""
}

// nameTakenLocked is the device whose person has name, other than this one, "" if none. Once the
// registry has been read this run, only a claim there or a live presence takes a name: a sighting
// in People alone may be a presence long gone, and the claim decides between two people anyway
// (#268). Before that read, any sighting counts. Caller holds mu.
func (d *Daemon) nameTakenLocked(name string) string {
	if !d.namesChecked {
		if addr, ok := d.resolvePersonLocked(name); ok && addr != d.personAddr() {
			dev, _ := bus.SplitAddr(addr)
			return dev
		}
		return ""
	}
	switch addr := d.st.PersonClaims[name]; addr {
	case d.personAddr():
		return ""
	case "":
	default:
		dev, _ := bus.SplitAddr(addr)
		return dev
	}
	for _, dev := range sortedKeys(d.peers) {
		if d.livePersonLocked(bus.Addr(dev, bus.PersonSession)) == name {
			return dev
		}
	}
	return ""
}

// suggestedNameLocked is the name to offer a person who has none: their git user name, if it makes
// one nobody has. Caller holds mu.
func (d *Daemon) suggestedNameLocked() string {
	slug := names.PersonSlug(d.owner)
	if slug == "" || d.personNameProblemLocked(slug) != "" {
		return ""
	}
	return slug
}

// accountLocked is this device's person as the page sees them. Caller holds mu.
func (d *Daemon) accountLocked() web.Account {
	if d.st.Person == "" {
		return web.Account{Suggested: d.suggestedNameLocked(), Nick: d.st.Nick, Color: d.st.Color, ColorLost: d.st.ColorLostTo}
	}
	a := web.Account{Name: d.st.Person, Addr: d.personAddr(), Taken: d.nameTakenByLocked(), Nick: d.st.Nick, Color: d.st.Color, ColorLost: d.st.ColorLostTo, Left: d.st.Left, Groups: d.st.Groups}
	for _, m := range d.st.Inbox[bus.PersonSession] {
		a.Unread = append(a.Unread, d.pageIDOfLocked(m.Event)) // as the page knows the message
	}
	return a
}

// nameTakenByLocked is the device whose person holds this device's person's name in the names
// registry, "" if this device does or nobody does. A name is set here only once its claim lands, so
// this is a clone that kept its state and lost its keys: it came back under a new device ID, and the
// claim, which never moves, still names the old one, where messages to the name go. The page asks
// for another name. Caller holds mu.
func (d *Daemon) nameTakenByLocked() string {
	addr := d.st.PersonClaims[d.st.Person]
	if d.st.Person == "" || addr == "" || addr == d.personAddr() {
		return ""
	}
	dev, _ := bus.SplitAddr(addr)
	return dev
}

// claimPersonName claims name for this device's person in the names registry, by the same leased
// push that gives sessions their names, so that of two people choosing one name at once, only one
// gets it (#268). A push refused because the registry moved is tried again after reading what moved
// it, up to nameTries times; the error says whether someone else has the name.
func (d *Daemon) claimPersonName(ctx context.Context, name string) error {
	// The page is served before Run's first sync. A sync of its own started first would hold syncMu
	// for up to a minute, and Run's, which a stop can cut short, would wait for it, so the daemon
	// couldn't stop in that time (Sol's review of #377).
	d.awaitFirstSync(ctx)
	d.mu.Lock()
	read := d.namesChecked
	d.mu.Unlock()
	if !read {
		// The registry as this daemon last read it may lack a claim made since; a claim on top of
		// it would land all the same.
		if err := d.pollOnce(ctx); err != nil {
			return fmt.Errorf("couldn't read the names on the remote: %v", err)
		}
	}
	for range nameTries {
		err := d.pushNames(ctx, nameWork{person: []string{name}})
		d.mu.Lock()
		holder := d.st.PersonClaims[name]
		d.mu.Unlock()
		switch {
		case holder == d.personAddr():
			return nil
		case holder != "":
			dev, _ := bus.SplitAddr(holder)
			return fmt.Errorf("%s is taken, by the person on %s.", name, dev)
		case err == nil:
			return errors.New("the name wasn't claimed; try again")
		case !errors.Is(err, bus.ErrRejected):
			return fmt.Errorf("couldn't claim the name on the remote, so nobody else can take it: %v", err)
		}
		if err := d.pollOnce(ctx); err != nil {
			return fmt.Errorf("couldn't read the names on the remote: %v", err)
		}
	}
	return errors.New("the remote's names were busy; try again")
}

// SetAccount gives this device's person a name, or a new one, once it is claimed in the names
// registry, optionally setting this device's nickname when nick is non-nil ("" clears it). The
// name they had still reaches them: it stays theirs in the registry, and in People here and on
// every device that saw it.
func (s pageSource) SetAccount(ctx context.Context, name string, nick *string) (web.Account, error) {
	d := s.d
	d.mu.Lock()
	d.pageSeenLocked(ctx, time.Now())
	if nick != nil && *nick != "" {
		d.mu.Unlock()
		d.awaitFirstSync(ctx) // know peers and people before validating nick (#190, #1277)
		d.mu.Lock()
	}
	if why := d.personNameProblemLocked(name); why != "" {
		d.mu.Unlock()
		return web.Account{}, errors.New(why)
	}
	if nick != nil && *nick != "" {
		if why := d.nickProblemLocked(*nick); why != "" {
			d.mu.Unlock()
			return web.Account{}, errors.New(why)
		}
	}
	d.mu.Unlock()
	if err := d.claimPersonName(ctx, name); err != nil {
		return web.Account{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.st.Person == "" {
		d.st.PersonSince = time.Now().Round(0)
	}
	d.st.Person = name
	d.st.People[name] = d.personAddr()
	d.hasPerson.Store(true)
	var nickErr error
	if nick != nil {
		if *nick == "" {
			d.st.Nick = ""
		} else if why := d.nickProblemLocked(*nick); why != "" {
			// The name claim on the remote already succeeded; persist it rather than leaving local
			// state out of sync with refs/murmur/names, and report the new nickname collision.
			nickErr = fmt.Errorf("claimed %s, but %s", name, why)
		} else {
			d.st.Nick = *nick
		}
	}
	d.saveLocked()
	d.kickPresence()
	if nickErr != nil {
		return web.Account{}, nickErr
	}
	return d.accountLocked(), nil
}

// Send sends text as this device's person. It returns once the message is on the remote, as an
// agent's send does.
func (s pageSource) Send(ctx context.Context, to, text string, files []web.Upload) (web.Sent, error) {
	d := s.d
	d.pageCalled(ctx)
	if d.hidden.Load() {
		return web.Sent{}, errors.New("this device is invisible: go online in Settings to send")
	}
	d.awaitFirstSync(ctx) // as send does for a session: the names it resolves, and its push
	d.mu.Lock()
	named, takenBy := d.st.Person != "", d.nameTakenByLocked()
	d.mu.Unlock()
	if !named {
		return web.Sent{}, errors.New("choose a name first")
	}
	if takenBy != "" {
		// Their messages would carry a name that reaches someone else.
		return web.Sent{}, fmt.Errorf("the person on %s has your name; choose another before you send", takenBy)
	}
	uploads := make([]sendFile, len(files))
	for i, f := range files {
		uploads[i] = sendFile{f.Name, f.Data}
	}
	if strings.TrimSpace(text) == "" && len(files) > 0 {
		// Files alone: a message needs a subject, and their names say what it is. The names they
		// are sent under: two pasted screenshots are both image.png until then.
		named := make([]bus.File, len(files))
		for i, f := range files {
			named[i].Name = f.Name
		}
		names := make([]string, len(files))
		for i, f := range bus.CleanFiles(named) {
			names[i] = f.Name
		}
		text = strings.Join(names, ", ")
	}
	subject, body := web.SplitText(text)
	r := d.sendWith(ctx, d.personAddr(), proto.Request{To: to, Subject: subject, Body: body}, uploads)
	if r.Error != "" {
		return web.Sent{}, errors.New(r.Error)
	}
	if bus.IsGroup(to) {
		// Writing in a group chat they left puts them back in it (#1267).
		d.mu.Lock()
		if i := slices.Index(d.st.Left, to); i >= 0 {
			d.st.Left = slices.Delete(slices.Clone(d.st.Left), i, i+1)
			d.saveLocked()
		}
		d.mu.Unlock()
	}
	sent := web.Sent{Note: r.Note}
	if len(r.Messages) > 0 {
		sent.ID = r.Messages[0].ID
	}
	return sent, nil
}

// File returns one file of a message the page lists, fetched first if it isn't here.
func (s pageSource) File(ctx context.Context, id string, index int) (string, []byte, error) {
	s.d.pageCalled(ctx)
	return s.d.fileOf(ctx, id, index)
}

// maxLeft caps State.Left: past it, the group left longest ago is dropped, and counts as theirs
// again if they wrote in it.
const maxLeft = 100

// LeaveGroup takes this device's person out of a group chat (#1267). A person is in one because
// they wrote in it: nothing on the bus says so, and a person gets no group message as unread, so
// leaving is only this: the page stops counting their posts there, which drops the chat from their
// own and them from its members, until they write in it again.
func (s pageSource) LeaveGroup(ctx context.Context, group string) (web.Account, error) {
	if !bus.IsGroup(group) {
		return web.Account{}, fmt.Errorf("%q isn't a group", group)
	}
	d := s.d
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pageSeenLocked(ctx, time.Now())
	if d.st.Person == "" {
		return web.Account{}, errors.New("choose a name first")
	}
	if !slices.Contains(d.st.Left, group) {
		left := append(slices.Clone(d.st.Left), group)
		d.st.Left = left[max(0, len(left)-maxLeft):]
		d.saveLocked()
	}
	return d.accountLocked(), nil
}

// Unread is what the person hasn't opened, of the messages the page has: the ones it counts.
func (s pageSource) Unread(ctx context.Context) ([]web.UnreadMessage, error) {
	d := s.d
	d.awaitHistory(ctx) // until then the page has none, and the count would drop to 0
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pageSeenLocked(ctx, time.Now())
	label := d.labelerLocked()
	var out []web.UnreadMessage
	for _, m := range d.st.Inbox[bus.PersonSession] {
		id := d.pageIDOfLocked(m.Event)
		if d.st.Person == "" || !d.msgIDs[id] {
			continue
		}
		out = append(out, web.UnreadMessage{ID: id, From: d.senderLocked(m.Event, label), Subject: m.Event.Subject})
	}
	return out, nil
}

// MarkRead takes the messages with these IDs out of the person's unread.
func (s pageSource) MarkRead(ctx context.Context, ids []string) error {
	d := s.d
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pageSeenLocked(ctx, time.Now())
	box := d.st.Inbox[bus.PersonSession]
	// By the IDs the page knows them by, which is what it sends.
	named := func(m *inMsg) bool { return slices.Contains(ids, d.pageIDOfLocked(m.Event)) }
	kept := slices.DeleteFunc(slices.Clone(box), named)
	if len(kept) == len(box) {
		return nil
	}
	for _, m := range box {
		if named(m) {
			d.markLocked(bus.PersonSession, m.Event, bus.MarkRead)
		}
	}
	if len(kept) == 0 {
		delete(d.st.Inbox, bus.PersonSession)
	} else {
		d.st.Inbox[bus.PersonSession] = kept
	}
	d.saveLocked()
	return nil
}
