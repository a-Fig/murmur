package daemon

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/here"
	"github.com/a-Fig/murmur/internal/proto"
)

// Following Claude Code's session ID (#9), and finding the holder of a name (#37).
//
// A Claude Code session's ID changes under it on /clear, /branch and a switch with /resume, and an
// MCP server's copy never does, so the daemon learns the live ID from the hook, which always has
// it, and pairs the hook with its sessions by process: the hook's CLAUDE_PID is the MCP server's
// parent. A session that follows keeps its Murmur ID and its inbox; its key, and so its name,
// change. docs/design/session-names.md ("When a session stays the same session") has the reasons.

// uniqueKeyLocked is key, unless another live session has it, or has the name it would bring: two
// live sessions of one client session (two MCP servers in it) would share a name, and a name is an
// address, so the later one is a session of its own. The name matters as well as the key because a
// session that finds its T3 thread keeps the name under its old key too (see rekeyLocked), so the
// client's session ID brings the same name, though the session has another key now.
//
// The later of two servers of one client process stays a session of its own for that key (Later,
// #38). Which of the two is the later was decided each time by who was live, so after both had
// dropped, or the daemon had restarted, the one that came back first took the plain key and its
// sibling's name, and the sibling, back to find them taken, got a new one: both names changed,
// and a message to either went to the other or to nobody. Only siblings, which pid, the client's
// process, tells from a second program on the same conversation: that one takes the plain key
// and the conversation's name once the first has gone, as before. Caller holds mu.
func (d *Daemon) uniqueKeyLocked(key, id string, pid int) string {
	if d.st.ThreadLeft[id] == key {
		return key + "/" + id // a thread it gave up (yieldThreadLocked)
	}
	if slices.Contains(d.st.Later[id], key) {
		return key + "/" + id // the later of two servers of its client, once
	}
	name := d.st.NameKeys[key]
	taken, sibling := false, false
	for _, o := range d.sessions {
		if o.id != id && o.dropped.IsZero() && (o.key == key || (name != "" && o.name == name)) {
			taken = true
			sibling = sibling || (o.key == key && o.clientPID == pid)
		}
	}
	if !taken {
		return key
	}
	if sibling {
		if d.st.Later == nil {
			d.st.Later = map[string][]string{}
		}
		// Each conversation it was the later on, not only the last: the two move together on a
		// /clear and a /resume, and back in one they left, it is still the later there.
		d.st.Later[id] = d.trimLaterLocked(id, append(d.st.Later[id], key))
		d.saveLocked()
	}
	return key + "/" + id
}

// laterKeys is how many conversations a session is remembered as the later of two on whose own
// key (key/id) has no name yet.
const laterKeys = 16

// trimLaterLocked is keys, session id's Later, with the oldest past laterKeys dropped, of those
// whose own key has no name. One that has a name is kept: NameKeys keeps it for good, and without
// the record the later, back first in that conversation, would take the plain key and its
// sibling's name. Caller holds mu.
func (d *Daemon) trimLaterLocked(id string, keys []string) []string {
	unnamed := 0
	for _, k := range keys {
		if d.st.NameKeys[k+"/"+id] == "" {
			unnamed++
		}
	}
	return slices.DeleteFunc(keys, func(k string) bool {
		if unnamed <= laterKeys || d.st.NameKeys[k+"/"+id] != "" {
			return false
		}
		unnamed--
		return true
	})
}

// yieldThreadLocked makes the live Codex sessions of other processes that hold key, a Codex
// thread's, give it up to session id of process pid, which has just shown the thread is its
// own, and returns their IDs. Codex keeps a thread's ID when another program resumes it, as the
// app does a conversation begun in the command line, and each program starts an MCP server of
// its own for it. With the first still open, the two were two live sessions of one key, and the
// later one kept the name it had registered with: the conversation had a new name for having
// moved (#568). The one that showed the thread last is where the conversation is, since a tool
// call carried the thread there, so it takes the name. The other is a session of its own from
// then on, with a new name, and stays one (ThreadLeft): it never says it has the thread again,
// having said so once.
//
// A Claude Code conversation does the same between the command line and T3 (#643), in either
// direction: T3 imports a command-line conversation and resumes its Claude session, and `claude
// --resume` goes on with one T3 had. Its keys differ in the two, the T3 thread's and the Claude
// session's, so it is known by its Claude session ID, claude, instead (and shareNameLocked gives
// the two keys one name).
//
// Only between processes: two servers of one Codex process on one thread are two MCP servers
// in one client session, and the later is the session of its own, as before. A session with no
// PID, or of an agent other than Codex outside T3 or Claude Code (a Codex one in T3 that hasn't
// found its T3 thread has a Codex key meanwhile), is left as it was. The caller, once id is the
// thread's session, gives it what the others had unread (takeInboxLocked). Caller holds mu.
func (d *Daemon) yieldThreadLocked(id, agent string, pid int, key, claude string) []string {
	codex := strings.HasPrefix(key, "codex:") && agent == "codex"
	claude = cmp.Or(claude, "-") // no session ID matches none
	// One that gave its conversation up never takes it back, having shown it once; a Claude
	// session's record goes at its server's next first registration (hello).
	if pid == 0 || !codex && !isClaudeCode(agent) || codex && d.st.ThreadLeft[id] == key || !codex && d.st.ThreadLeft[id] != "" ||
		slices.Contains(d.st.Later[id], key) { // the later of two servers on it won't take its plain key (uniqueKeyLocked)
		return nil
	}
	var left []string
	for _, o := range d.sortedSessionsLocked() {
		if o.id == id || !o.dropped.IsZero() || o.clientPID == 0 || o.clientPID == pid {
			continue
		}
		// A Claude Code conversation is the same one under either key it can have, its T3 thread's
		// or its Claude session's, as Claude keeps its session ID where T3 imports a conversation from
		// the command line or the command line resumes one T3 had (#643).
		if codex && (o.key != key || o.agent != "codex") || !codex && (o.claudeSession != claude || !isClaudeCode(o.agent) || d.st.ThreadLeft[o.id] != "") {
			continue // a Claude session that gave the conversation up once has it no more
		}
		if !codex && slices.Contains(d.st.Later[o.id], strings.TrimSuffix(o.key, "/"+o.id)) {
			// The later of two MCP servers of one client process, a session of its own with its own
			// name (Later, #38), has nothing to give up (Sol's review of 7e4ead79). Another session
			// of its own on the conversation, such as one resumed on the command line while T3 had
			// the name, is the conversation's only holder once T3 has stopped, and gives it up as any
			// holder does (Sol's review of 8d031b55).
			continue
		}
		if d.st.ThreadLeft == nil {
			d.st.ThreadLeft = map[string]string{}
		}
		gave := o.key
		d.st.ThreadLeft[o.id] = gave
		from := o.name
		o.key = d.uniqueKeyLocked(gave, o.id, o.clientPID)
		d.setNameLocked(o, d.nameForKeyLocked(o, o.key))
		if o.name == "" {
			d.kickNames()
		}
		addr := bus.Addr(d.device, o.id)
		d.noteLocked(time.Now(), fmt.Sprintf("%s's conversation went on in another program: %s -> %s", addr, from, cmp.Or(o.name, "(no name yet)")))
		d.log.Printf("session %s's conversation went on in another program, as session %s; it had the name %s, and has %s now",
			addr, bus.Addr(d.device, id), from, cmp.Or(o.name, "none yet"))
		left = append(left, o.id)
	}
	if len(left) > 0 {
		d.saveLocked()
		d.kickPresence()
	}
	return left
}

// isClaudeCode says agent is Claude Code, in T3 or not.
func isClaudeCode(agent string) bool {
	return agent == "claude-code" || agent == "claude-code in T3"
}

// shareNameLocked gives a Claude Code conversation's two name keys one name (#643): key, the one it
// registers with, and alias, its Claude session's, where key is its T3 thread's. T3 imports a
// conversation from the command line and resumes its Claude session; `claude --resume` goes on
// with one T3 had. Each key had a name of its own, so the conversation was named anew whichever
// way it moved. Where one key has a name and the other none, the other takes it; where both have
// one, each keeps its own, as the registry has them. id is the session sharing them. Caller holds
// mu.
func (d *Daemon) shareNameLocked(key, alias, id string) {
	if alias == "" || alias == key {
		return
	}
	k, a := d.st.NameKeys[key], d.st.NameKeys[alias]
	switch {
	case k == "" && a != "":
		d.st.NameKeys[key] = a
		// From the command line, unless the name is at session id's own address and was given to a
		// session in T3: one that registered before it knew its thread, and has just found it, gave
		// the name itself, and its thread's next session is to take that address (threadIDLocked,
		// Opus's review). Its ID is made from its Claude session, as the command line's is, so a
		// name the command line gave, which T3 imported, is at that address too. Where nothing says
		// which, the thread keeps an address of its own: taking the command line's would have the
		// two ask for one ID (Sol's reviews).
		if d.st.Used[a] != bus.Addr(d.device, id) || !d.st.NamedInT3[a] {
			if d.st.NamedFromCLI == nil {
				d.st.NamedFromCLI = map[string]bool{}
			}
			d.st.NamedFromCLI[key] = true
		}
	case a == "" && k != "":
		d.st.NameKeys[alias] = k
	case k == "" && a == "":
		if d.assigning {
			d.pendingShares = append(d.pendingShares, pendingShare{key: key, alias: alias, id: id})
		}
		return
	default:
		return
	}
	d.saveLocked()
}

// shareSessionNameLocked gives s's name to the other key of its conversation, if it is a Claude Code
// one in a T3 thread: wherever its key is named, in hello, by the pool or the assigner, or by a
// hook's correction of its Claude session (#643). Caller holds mu.
func (d *Daemon) shareSessionNameLocked(s *session) {
	if t3, ok := strings.CutPrefix(s.key, "t3:"); ok && !strings.Contains(t3, "/") {
		d.shareNameLocked(s.key, claudeAlias(s.agent, t3, s.claudeSession), s.id)
	}
}

// claudeAlias is the other name key of a conversation whose key is from t3Thread: its Claude
// session's, if it is a Claude Code one in a T3 thread (see shareNameLocked), else "".
func claudeAlias(agent, t3Thread, claude string) string {
	if t3Thread == "" || claude == "" || !isClaudeCode(agent) {
		return ""
	}
	return "claude:" + claude
}

// noteNamedInT3Locked records that name was given first as the name of key to a session of agent,
// if that is a Claude Code session in T3 that hasn't found its thread, its key its Claude
// session's (see NamedInT3). The agent is the one the session had when it asked for a name: the
// assigner's name can land after the session has gone. The caller saves. Caller holds mu.
func (d *Daemon) noteNamedInT3Locked(agent, key, name string) {
	if agent != "claude-code in T3" || !strings.HasPrefix(key, "claude:") {
		return
	}
	if d.st.NamedInT3 == nil {
		d.st.NamedInT3 = map[string]bool{}
	}
	d.st.NamedInT3[name] = true
}

// keptForLocked is the name that what is sent to session id, which isn't running, is for: the
// last it took, unless it gave its Codex thread up to another program (yieldThreadLocked). The
// name it was given then was for a session that ends with its server, while the registry still
// has the thread's name at its address, which is where another device sends a message for the
// thread once the saved device's presence doesn't show the name. Such a message is the thread's
// (#568). Caller holds mu.
func (d *Daemon) keptForLocked(id string) string {
	if name := d.st.NameKeys[d.st.ThreadLeft[id]]; name != "" {
		return name
	}
	return d.st.SessionNames[id]
}

// threadIDLocked is the session ID for a hello: h.ID, unless the server made it from its T3 thread
// (h.ByThread, #642) and the thread already has a name, which the registry has at a session of this
// device. That session's ID is the thread's then. A thread named before servers took their ID from
// it has its name at the address of the session that first had it, a Claude-derived one, and every
// device names that address and no other: another would show as a bare address on other devices
// once it stopped. If another session (such as the command line on a resumed conversation, #873)
// currently holds that ID, h keeps its thread-derived ID so the two don't collide on one address
// and the conversation can move cleanly; a live session of this same thread still holds it, so a
// second server for the thread is refused as in use. The server takes the ID the reply's Self
// names. Caller holds mu.
func (d *Daemon) threadIDLocked(h *proto.Hello) string {
	if !h.ByThread || h.T3Thread == "" {
		return h.ID
	}
	key := nameKey(h.T3Thread, "", "", "")
	name := d.st.NameKeys[key]
	if name == "" || d.st.NamedFromCLI[key] {
		return h.ID // a name from the command line is at its session's address, which it goes on using (#643)
	}
	dev, id := bus.SplitAddr(d.st.Used[name])
	if dev != d.device || !validName(id) || id == proto.CLISession || id == bus.PersonSession {
		return h.ID
	}
	if last, ok := d.st.SessionNames[id]; ok && last != name {
		return h.ID // that session went on to another conversation, whose inbox it may hold
	}
	if o := d.sessions[id]; o != nil && o.route.T3Thread != h.T3Thread {
		return h.ID // another session (such as the command line on this conversation) holds id (#873)
	}
	return id
}

// piFile is the session ID a Pi session file's server registers at (State.PiFiles), and when that
// was last used.
type piFile struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
}

// isPi says whether agent, as a hello names it, is Pi.
func isPi(agent string) bool { return strings.TrimSuffix(agent, " in T3") == "pi" }

// piIDLocked is the session ID for a hello of Pi's MCP server, h.ID for any other, and says whether
// the hello follows a move (#1145). Pi moves a session to another file on /new, /resume and /fork,
// in the same process, and starts Murmur's server again with the new file, from which the server
// makes its ID. That made a new session with a new name, and the old one, its server gone for good,
// kept what was sent to its name until its grace ran out. Now the hello says the file the session
// left (h.From), and gets the ID of the session of the same process that had it, in its grace or
// still live. It takes that session over, as any server back from its grace does, and its key, and
// so its name, follow the new file, as followLocked moves a Claude Code session on /clear: its
// address, inbox and place on the bus stay, and the registry still has the old name at that
// address, so a message to it reaches the session. A session still live there is the server Pi is
// closing, not yet seen gone: the hello is refused as in use, and tried again. Only the same
// process, as a hook's PID moves only its own process's sessions.
//
// From then on the session's ID isn't the one its file makes, and the file it left still makes
// that ID, so the two are recorded (notePiMoveLocked): a server on either file registers at the
// recorded ID. So a /reload, which starts the server again without a From, or Pi started again on
// the file, finds the session that moved there, and a Pi on the file it left is a session of its
// own, never handed what the moved one had. A recorded session live in another Pi process is that
// process's, and the hello keeps its own ID, as two Pis on one file did before, unless that ID is
// already held by another conversation's session or name, in which case it gets a fresh ID. The
// same check guards against PiFiles being lost to a downgrade or pruned after 30 quiet days
// (#1187): a Pi on the left file gets a fresh ID rather than taking over the moved session's grace,
// its kept inbox, or a registry name that still points at its address.
//
// Only a server's first registration, as one coming back (Reconnect) has its ID already, and only
// a server that goes by the ID the reply's Self names (TakesSelf): one from before #1145 would
// register at the ID it asked for whatever the reply said, and then be another session. Caller
// holds mu.
func (d *Daemon) piIDLocked(h *proto.Hello) (string, bool) {
	if !isPi(h.Agent) || !h.TakesSelf || h.Native == "" || h.ClaudeSession != "" || h.Reconnect {
		return h.ID, false
	}
	ofProcess := func(file string) *session {
		for _, s := range d.sortedSessionsLocked() {
			if s.route.Native == file && s.claudeSession == "" && s.clientPID == h.ClientPID && s.hold == nil {
				return s
			}
		}
		return nil
	}
	if h.From != "" && h.From != h.Native && h.ClientPID != 0 {
		if s := ofProcess(h.From); s != nil {
			return s.id, true
		}
	}
	// A server of the same process on the same file, back after /reload, is the session there,
	// whatever was recorded: the file may not be the session's in PiFiles, as another Pi had it open
	// when the session moved to it (notePiMoveLocked). Not for a server that took another ID, after
	// a live server of the same process held the session (one hanging while Pi reloads): it keeps
	// that ID, or it would be refused as in use for as long as the other stays.
	if h.ClientPID != 0 {
		if s := ofProcess(h.Native); s != nil && (h.ID == proto.NativeID(h.Native) || !s.dropped.IsZero()) {
			return s.id, false
		}
	}
	// Only for the ID the server made from its file: one that took another, after its own was in
	// use for too long, keeps that.
	if h.ID != proto.NativeID(h.Native) {
		return h.ID, false
	}
	if f, ok := d.st.PiFiles[h.Native]; ok {
		// The recorded ID is another conversation's while a live Pi of another process holds it,
		// while a T3 thread other than h's has it, live, in its grace or stopped, or while a
		// session on the other side of T3 from h holds it (#1260): a Pi outside T3 and a T3
		// thread's Pi on one file are two conversations, either way round.
		if o := d.sessions[f.ID]; o != nil && (o.dropped.IsZero() && o.clientPID != h.ClientPID || t3Apart(o, h)) || t3Other(d.t3ThreadOfLocked(f.ID), h) {
			if d.piIDOtherLocked(h) {
				// Not recorded: the file is the other session's in PiFiles. So this second Pi on the
				// file takes a fresh ID, and with it a new name, at each full restart (a /reload
				// finds its session through ofProcess), where it had kept the file's ID before. A
				// new name each time is the price of not taking another conversation's address.
				return d.freshPiIDLocked(), false
			}
			return h.ID, false
		}
		if time.Since(f.At) > 24*time.Hour {
			d.st.PiFiles[h.Native] = piFile{ID: f.ID, At: time.Now().UTC().Truncate(time.Hour)}
			d.saveLocked()
		}
		return f.ID, false
	}
	if !d.piIDOtherLocked(h) {
		return h.ID, false
	}
	id := d.freshPiIDLocked()
	shared := false
	for _, o := range d.sessions {
		shared = shared || o.route.Native == h.Native && o.claudeSession == "" && o.clientPID != h.ClientPID
	}
	if !shared {
		if d.st.PiFiles == nil {
			d.st.PiFiles = map[string]piFile{}
		}
		d.st.PiFiles[h.Native] = piFile{ID: id, At: time.Now().UTC().Truncate(time.Hour)}
		d.saveLocked()
	}
	return id, false
}

// piIDOtherLocked says whether h.ID (proto.NativeID(h.Native)) is held by a conversation other than
// h.Native on this device (#1187): a session (live or in its grace) on another file or client, of
// a T3 thread other than h's, or on the other side of T3 from h (#1260), another file's PiFiles record, a stopped T3 route for
// another thread, a session whose last name isn't h.Native's, or, when no last name is known, any
// registry name in Used at this address that isn't h.Native's. Caller holds mu.
func (d *Daemon) piIDOtherLocked(h *proto.Hello) bool {
	id := h.ID
	if t3Other(d.t3ThreadOfLocked(id), h) {
		return true
	}
	if o := d.sessions[id]; o != nil {
		return o.route.Native != h.Native || o.claudeSession != "" || t3Apart(o, h)
	}
	for file, f := range d.st.PiFiles {
		if file != h.Native && f.ID == id {
			return true
		}
	}
	t3Thread := h.T3Thread
	if t3Thread == "" && h.T3CLI != "" {
		t3Thread = d.st.T3Routes[id].Thread
	}
	// The file's names: its key's, and the one its session at id has under that key with id after
	// it (uniqueKeyLocked), as a Pi that came back to the file while another Pi held its key does.
	base := nameKey(t3Thread, "", h.Native, id)
	fileName, ownName := d.st.NameKeys[base], d.st.NameKeys[base+"/"+id]
	isFiles := func(name string) bool { return name == fileName || ownName != "" && name == ownName }
	// The session's last name settles it when it is known: a conversation that moved off the file
	// and back (/new, then /resume) has its own earlier names at this address in Used too, and is
	// still this file's. SessionNames outlives a pool name's move, as it is kept while Used has the
	// name at this address (pruneSessionNamesLocked); only once it is gone do Used's names decide.
	if last := d.st.SessionNames[id]; last != "" {
		return !isFiles(last)
	}
	if kept := d.keptForLocked(id); kept != "" && !isFiles(kept) {
		return true
	}
	addr := bus.Addr(d.device, id)
	for name, a := range d.st.Used {
		if a == addr && !isFiles(name) {
			return true
		}
	}
	return false
}

// t3ThreadOfLocked is the T3 thread of the session at id: its own route's, or, where it has none
// (stopped, or a server that hasn't found its thread yet), the route kept for it. Caller holds mu.
func (d *Daemon) t3ThreadOfLocked(id string) string {
	if o := d.sessions[id]; o != nil && o.route.T3Thread != "" {
		return o.route.T3Thread
	}
	return d.st.T3Routes[id].Thread
}

// t3Apart says whether session o and hello h are on either side of T3: one is a T3 thread's, by its
// T3 command line (or, for o, its agent), and the other isn't. A thread's Pi and a Pi in a terminal
// on one file are two conversations, whether or not the thread is known yet. The price: a thread's
// Pi that registered under `t3 serve`, which names no T3 command line, and comes back under T3's
// app, which does, or the other way round, is a session of its own, with a new name.
func t3Apart(o *session, h *proto.Hello) bool {
	return (o.route.T3CLI != "" || strings.HasSuffix(o.agent, " in T3")) != (h.T3CLI != "")
}

// t3Other says whether thread, a T3 thread a session is in, is another conversation than
// h's: h is outside T3, or in T3 and names another thread. A Pi in T3 that hasn't found its thread
// yet may be that thread's, back after a restart, so it is not taken as another.
func t3Other(thread string, h *proto.Hello) bool {
	return thread != "" && (h.T3CLI == "" || h.T3Thread != "" && thread != h.T3Thread)
}

// freshPiIDLocked picks a random 6-hex session ID not held by any session, stopped inbox, PiFiles
// record, or known name on this device. Caller holds mu.
func (d *Daemon) freshPiIDLocked() string {
	used := func(id string) bool {
		if d.sessions[id] != nil {
			return true
		}
		if _, stopped := d.st.Stopped[id]; stopped {
			return true
		}
		if d.st.SessionNames[id] != "" {
			return true
		}
		for _, f := range d.st.PiFiles {
			if f.ID == id {
				return true
			}
		}
		addr := bus.Addr(d.device, id)
		for _, a := range d.st.Used {
			if a == addr {
				return true
			}
		}
		return false
	}
	id := bus.RandHex(6)
	for used(id) {
		id = bus.RandHex(6)
	}
	return id
}

// notePiMoveLocked records that Pi session s has moved to the file it is on from the file from
// (piIDLocked). The file left gets an ID of its own, new, unless another file's move gave it one
// already. The file s is on now is recorded as s's only if no session of another Pi process is on
// it, live or in its grace: that Pi has the file open too (a /resume of a file another Pi has, or
// one restarting its server), its server would be given s's ID at its next start, and its unread
// messages stay its own. A session left on the file whose Pi has gone hands its unread messages
// to s as its grace ends, as s now holds the file's name (adoptLocked), as after a Claude Code
// /resume. Caller holds mu.
func (d *Daemon) notePiMoveLocked(s *session, from string) {
	if d.st.PiFiles == nil {
		d.st.PiFiles = map[string]piFile{}
	}
	now := time.Now().UTC().Truncate(time.Hour)
	if f, ok := d.st.PiFiles[from]; !ok || f.ID == s.id {
		d.st.PiFiles[from] = piFile{ID: d.freshPiIDLocked(), At: now}
	}
	shared := false
	for _, o := range d.sessions {
		shared = shared || o != s && o.route.Native == s.route.Native && o.claudeSession == "" && o.clientPID != s.clientPID
	}
	if !shared {
		d.st.PiFiles[s.route.Native] = piFile{ID: s.id, At: now}
	}
	d.saveLocked()
}

// setNameLocked gives s its name, "" if it has none yet. A name that lands is also recorded as
// held by s, the last to take it, and as s's own last: that is how a message for the session the
// registry has the name down for finds s (see forwardLocked). s also takes what was kept for the
// name (see adoptLocked). Caller holds mu.
func (d *Daemon) setNameLocked(s *session, name string) {
	s.name = name
	if name == "" {
		return
	}
	d.adoptLeftLocked(s) // first: what it kept before stands over what it kept by its ID since
	d.shareSessionNameLocked(s)
	d.adoptTagsLocked(s)
	d.adoptMutesLocked(s)
	d.adoptExplainedLocked(s)
	adopted := d.adoptLocked(s, name)
	if !adopted && d.st.NameHolders[name] == s.id && d.st.SessionNames[s.id] == name {
		return
	}
	if d.st.NameHolders == nil {
		d.st.NameHolders = map[string]string{}
	}
	if d.st.SessionNames == nil {
		d.st.SessionNames = map[string]string{}
	}
	d.st.NameHolders[name], d.st.SessionNames[s.id] = s.id, name
	if d.st.NamesSeen == nil {
		d.st.NamesSeen = map[string]time.Time{}
	}
	d.st.NamesSeen[s.id] = time.Now().UTC().Truncate(time.Hour)
	d.saveLocked()
}

// adoptLeftLocked moves to s's name, now that it has landed, what its key kept under the name it
// had before this clone lost its keys and became a new device (NamesLeft, #827): the tags, unless
// the new name has some already, the mutes, added to its own up to what a session may have, and
// who has been explained to it. They are kept by name, and the old name stays on the old device
// (#617), so without this the session came back with none of them. Until now it went by the old
// name's (keptByLocked). The mutes other sessions here made of the old name become mutes of the
// new one: a session muted on this clone stays muted. Caller holds mu.
func (d *Daemon) adoptLeftLocked(s *session) {
	old := d.st.NamesLeft[s.key]
	if s.key == "" || old == "" || s.name == "" {
		return
	}
	delete(d.st.NamesLeft, s.key)
	defer d.saveLocked()
	if old == s.name {
		return
	}
	if st := d.st.Tags[old]; st != nil {
		delete(d.st.Tags, old)
		if d.st.Tags[s.name] == nil {
			d.st.Tags[s.name] = st
		}
	}
	if m := d.st.Mutes[old]; m != nil {
		delete(d.st.Mutes, old)
		have := d.st.Mutes[s.name]
		if have == nil {
			d.st.Mutes[s.name], m = m, nil
		}
		for _, name := range sortedKeys(m) {
			if _, ok := have[name]; ok {
				continue
			}
			if len(have) >= bus.MaxMuted {
				d.log.Printf("session %s muted %s as %s, on this clone's old device, and has %d mutes already; not kept",
					bus.Addr(d.device, s.id), name, old, len(have))
				continue
			}
			have[name] = m[name]
		}
	}
	if people, ok := d.st.Explained[old]; ok {
		delete(d.st.Explained, old)
		for _, p := range people {
			d.noteExplainedAtLocked(s.name, p)
		}
	}
	for _, by := range sortedKeys(d.st.Mutes) {
		m := d.st.Mutes[by]
		at, muted := m[old]
		if !muted {
			continue
		}
		delete(m, old)
		// Not a mute of itself, which it could have made of its old name while this one was pending.
		if _, ok := m[s.name]; !ok && by != s.name && by != tagKeyOf("", s.id) {
			m[s.name] = at
		}
		if len(m) == 0 {
			delete(d.st.Mutes, by)
		}
	}
	// The page's own choices for it follow, once nothing holds mu (moveSettings, #836).
	d.st.SettingsMoves = append(d.st.SettingsMoves, [2]string{old, s.name})
	d.settingsMove.Store(true)
	d.log.Printf("session %s, now %s, has what it kept as %s on this clone's old device", bus.Addr(d.device, s.id), s.name, old)
}

// sessionNameKeep is how long the name of a session that is gone is remembered once nothing else
// points at it: long enough that the page's history, and a teammate's agent that kept its address,
// have moved on.
const sessionNameKeep = 30 * 24 * time.Hour

// pruneSessionNamesLocked forgets the name each long-gone session took last (#747), and says
// whether it forgot any. One is kept while its session runs or its inbox is kept, while it is the
// name's holder (NameHolders), and while it is the session the registry has the name down for,
// which forwardLocked starts from. Past that, the name only labels the session's old messages on
// the page and in lookup, and forwards a message sent to its old address: after sessionNameKeep
// those show the address, and such a message is dropped as one to any session that is gone. A
// session with no time noted, from a state.json older than NamesSeen, counts from now. So does one
// kept for any of those reasons, whose time is renewed about once a day while it is: the 30 days
// run from when the last of them ended, not from when a session that then ran for weeks took its
// name. Caller holds mu.
func (d *Daemon) pruneSessionNamesLocked(now time.Time) bool {
	changed := false
	for id := range d.st.NamesSeen {
		if _, ok := d.st.SessionNames[id]; !ok {
			delete(d.st.NamesSeen, id)
			changed = true
		}
	}
	if d.st.NamesSeen == nil {
		d.st.NamesSeen = map[string]time.Time{}
	}
	for id, name := range d.st.SessionNames {
		_, stopped := d.st.Stopped[id]
		kept := d.sessions[id] != nil || stopped || d.st.NameHolders[name] == id || d.st.Used[name] == bus.Addr(d.device, id)
		seen, ok := d.st.NamesSeen[id]
		switch {
		case !ok, kept && now.Sub(seen) > 24*time.Hour:
			d.st.NamesSeen[id] = now.UTC().Truncate(time.Hour)
		case !kept && now.Sub(seen) > sessionNameKeep:
			delete(d.st.SessionNames, id)
			delete(d.st.NamesSeen, id)
		default:
			continue
		}
		changed = true
	}
	for k, ph := range d.st.PeerHolders {
		if now.Sub(ph.At) > sessionNameKeep {
			delete(d.st.PeerHolders, k)
			changed = true
		}
	}
	// A Pi file's ID goes too, once no session runs or is kept at it, nor at the ID the file makes,
	// which a session that left the file may still have: a later server on the file gets a fresh ID
	// if another conversation's session or name still holds that ID (piIDOtherLocked, #1187).
	live := func(id string) bool {
		_, stopped := d.st.Stopped[id]
		return d.sessions[id] != nil || stopped
	}
	for file, f := range d.st.PiFiles {
		if now.Sub(f.At) > sessionNameKeep && !live(f.ID) && !live(proto.NativeID(file)) {
			delete(d.st.PiFiles, file)
			changed = true
		}
	}
	return changed
}

// adoptLocked moves into s's inbox the inboxes kept for sessions stopped within StoppedInbox whose
// last name was name, and says whether there were any. What is sent to a name whose sessions have
// all stopped waits in a stopped session's inbox: the registry's address, or the last holder's,
// to which forwardLocked sends it. But a conversation comes back as whichever session takes its
// name next, which need be neither: the registry's own ID when Claude Code resumes it from the
// command line (the server's ID is derived from the conversation's), or a third session that a
// hook moves to it. Without this, what was forwarded to the last holder would wait for a session
// that never returns. Caller holds mu.
func (d *Daemon) adoptLocked(s *session, name string) bool {
	box := d.st.Inbox[s.id]
	seen := map[string]bool{}
	for _, m := range box {
		seen[m.Event.ID] = true
	}
	var from []string
	for _, id := range sortedKeys(d.st.Stopped) {
		if id == s.id || d.sessions[id] != nil || !d.keptLocked(id) {
			continue
		}
		last := d.keptForLocked(id)
		// A message handed over as a turn has left the inbox, and its turn may start under s.
		if last == name && d.takeAwaitingLocked(s.id, id) {
			d.saveLocked()
		}
		// A message that says which name it was sent to waits for that name, which the session may
		// have left by a /clear since (#45); one that doesn't, for the name the session had last.
		var left []*inMsg
		took := false
		for _, m := range d.st.Inbox[id] {
			if nameOr(m.Event.ToName, last) != name {
				left = append(left, m)
				continue
			}
			took = true
			// It was queued under the mutes of the name the session had last; one for another name
			// is the new session's only if that name hasn't muted its sender (Sol's review). s may
			// not be among the sessions yet, so its mutes are found by the name it takes.
			if last != name && d.mutedHereKeyLocked(tagKeyOf(name, s.id), m.Event) {
				d.log.Printf("message %s is from %s, which %s has muted; dropped", m.Event.ID, m.Event.From, name)
				d.mutedropLocked(s.id, m.Event)
				continue
			}
			if !seen[m.Event.ID] {
				seen[m.Event.ID] = true
				box = append(box, m)
			}
		}
		if !took {
			continue
		}
		if len(left) == 0 {
			delete(d.st.Inbox, id)
		} else {
			d.st.Inbox[id] = left
		}
		from = append(from, bus.Addr(d.device, id))
	}
	if len(from) == 0 {
		return false
	}
	sort.SliceStable(box, func(i, j int) bool { return box[i].Arrived.Before(box[j].Arrived) })
	if len(box) > maxInbox {
		box = box[len(box)-maxInbox:]
	}
	d.st.Inbox[s.id] = box
	d.noteConversationLocked() // messages waiting for a conversation reached its live session
	d.log.Printf("session %s, taking the name %s, took what was kept for it at %v", bus.Addr(d.device, s.id), name, from)
	return true
}

// hookSessionsLocked finds the live sessions a hook speaks for, given the Claude Code session ID it
// reports and, if it has one, the PID of the Claude Code process it runs under.
//
// The sessions whose MCP servers that process started are the hook's, whatever ID they hold: the
// hook's is the live one, so each moves to it (followLocked). The PID is what pairs them, and it
// moves nothing between processes: only a session whose own PID is the hook's is touched. Where no
// session is the process's, because the hook has no PID, the session's server gave none, or a
// wrapper between them made the server's parent another process, the sessions with the hook's
// Claude ID are the hook's, as they were before PIDs were known. A session in its grace is
// neither: it is told of its notices once it is back. Another agent's hook is found by
// agentHookSessionsLocked.
//
// A subagent's hook (req.Subagent) reports the Claude ID the session had when the subagent started,
// which a /clear since may have left behind: its process's sessions are still its own, for what it
// commits, but none follows it, as that would take the session back to the conversation it left,
// with that one's name, tags and holds (#231). Caller holds mu.
func (d *Daemon) hookSessionsLocked(req proto.Request) []*session {
	if req.Child {
		d.noteHookChildLocked(req.Native, req.ParentNative)
	}
	if req.Native != "" && req.ClaudeSession == "" {
		return append(d.nativeSessionsLocked(req.Native), // Pi's, by its session's file (#205)
			d.inGraceLocked(req, req.Native, func(s *session) string {
				if s.claudeSession != "" {
					return ""
				}
				return s.route.Native
			})...)
	}
	if req.Agent != "" {
		return d.agentHookSessionsLocked(req)
	}
	claude, pid, subagent := req.ClaudeSession, req.ClientPID, req.Subagent
	inGrace := d.inGraceLocked(req, claude, func(s *session) string { return s.claudeSession })
	var ofProcess, ofID []*session
	for _, s := range d.sortedSessionsLocked() {
		if !s.dropped.IsZero() {
			continue
		}
		if pid != 0 && s.clientPID == pid {
			ofProcess = append(ofProcess, s)
		}
		if s.claudeSession == claude {
			ofID = append(ofID, s)
		}
	}
	if len(ofProcess) == 0 {
		return append(ofID, inGrace...)
	}
	for _, s := range ofProcess {
		if s.claudeSession != claude && !subagent {
			d.followLocked(s, claude)
		}
	}
	return append(ofProcess, inGrace...)
}

// inGraceLocked finds the sessions a turn-end hook speaks for among those whose MCP server has
// dropped and that are still in their grace (#1506). Without them, a turn that ended while the
// server reconnected left the session marked at work once it was back, and its messages waited for
// another turn to end. A session in its grace has no process to match, so it is matched only by
// its conversation's ID, as id gives it, equal to conv. Never by process or folder, and never by
// an empty ID: waking the wrong session is worse than a late message. Any other hook passes them
// over, as it always has. Caller holds mu.
func (d *Daemon) inGraceLocked(req proto.Request, conv string, id func(*session) string) []*session {
	if req.Op != proto.OpTurnEnd || conv == "" {
		return nil
	}
	var out []*session
	for _, s := range d.sortedSessionsLocked() {
		if !s.dropped.IsZero() && id(s) == conv {
			out = append(out, s)
		}
	}
	return out
}

// nativeSessionsLocked finds the live sessions the hook of an agent other than Claude Code speaks
// for: those whose MCP server registered with native, the client's own ID for its conversation
// (Pi's session file, which Murmur's extension gives both, #205). A Pi session that moves to
// another file (/new, /resume, /fork) starts its server again with the new one, and the server's
// hello follows the move (fromIDLocked). Caller holds mu.
func (d *Daemon) nativeSessionsLocked(native string) []*session {
	if native == "" {
		return nil
	}
	var out []*session
	for _, s := range d.sortedSessionsLocked() {
		if s.dropped.IsZero() && s.claudeSession == "" && s.route.Native == native {
			out = append(out, s)
		}
	}
	return out
}

// followLocked moves s to the Claude Code session ID claude, which a hook of its process reported.
// Its key follows, and with it its name: the name that key has had, if it has had one (a /resume
// back to an earlier conversation), otherwise a new one, taken as any is. Everyone else is told by
// presence. Nothing goes on the bus: the session has not stopped or started. Caller holds mu.
func (d *Daemon) followLocked(s *session, claude string) {
	from := s.name
	s.claudeSession = claude
	s.key = d.uniqueKeyLocked(nameKey(s.route.T3Thread, claude, s.route.Native, s.id), s.id, s.clientPID)
	d.setNameLocked(s, d.nameForKeyLocked(s, s.key))
	if s.name == "" {
		d.kickNames()
	}
	d.kickPresence()
	d.noteFollowedLocked(s, "Claude Code", from)
}

// noteFollowedLocked logs that s followed client to another conversation, where it was called from.
// The log is local, so it can say the names but not the client's IDs, which are never published.
// Caller holds mu.
func (d *Daemon) noteFollowedLocked(s *session, client, from string) {
	addr := bus.Addr(d.device, s.id)
	shown := func(name string) string {
		if name == "" {
			return "(no name yet)"
		}
		return name
	}
	d.noteLocked(time.Now(), fmt.Sprintf("%s followed %s to another conversation: %s -> %s",
		addr, client, shown(from), shown(s.name)))
	d.log.Printf("session %s followed %s to another conversation (%s -> %s)", addr, client, shown(from), shown(s.name))
}

// receivesLocked says whether a message can be put in id's inbox: it is registered here, or it
// stopped within StoppedInbox. Caller holds mu.
func (d *Daemon) receivesLocked(id string) bool {
	if d.sessions[id] != nil {
		return true
	}
	return d.keptLocked(id)
}

// forwardLocked says where a message for the address to goes instead, "" if it stays. The registry
// records a name against the session it was first given to, and a session can later hold the name
// under another ID: a /resume back to an earlier conversation from a session whose ID came from
// another. A message for the first session, retired now, reached nobody once the new one stopped.
// This daemon knows who took the name last, so a message for a session here that isn't running (or
// is in its grace) goes to the session that holds, or last held, the name that session had last,
// if that session can receive it and the name is still the last it took. A holder that has moved
// to another conversation since gets nothing for the name it left (#46): the message stays in the
// kept inbox, which the next session to take the name takes (see adoptLocked). Caller holds mu.
func (d *Daemon) forwardLocked(to string) string { return d.forwardNamedLocked(to, "") }

// forwardNamedLocked is forwardLocked for a message sent to the name name, "" if it wasn't sent to
// one or its sender didn't say (#45). The registry has a name at the address of the session that
// first took it, which may hold another name since, after a /clear: a message sent to a name it has
// left goes by that name, to the session that holds it, rather than by the name the address has
// now, even while the session at the address runs. If no other session has taken the name since,
// the message stays at the address. Caller holds mu.
func (d *Daemon) forwardNamedLocked(to, name string) string {
	dev, id := bus.SplitAddr(to)
	if dev != d.device || id == "" {
		return ""
	}
	if id == bus.PersonSession || id == proto.CLISession {
		name = "" // a person's or the command line's messages are theirs, whatever name they carry
	}
	if name == "" {
		if d.liveLocked(id) {
			return ""
		}
		name = d.keptForLocked(id)
	} else if s := d.sessions[id]; s != nil && s.dropped.IsZero() && s.name == name {
		return "" // it holds the name now, though it may not have saved that yet
	}
	holder := d.st.NameHolders[name]
	if holder == "" || holder == id || d.st.SessionNames[holder] != name || !d.receivesLocked(holder) {
		return ""
	}
	return bus.Addr(d.device, holder)
}

// queuedAtLocked is where a message for the address to is queued: to, or the session it is
// forwarded to. Caller holds mu.
func (d *Daemon) queuedAtLocked(to string) string { return d.queuedAtNamedLocked(to, "") }

// queuedAtNamedLocked is queuedAtLocked for a message sent to the name name (see
// forwardNamedLocked). Caller holds mu.
func (d *Daemon) queuedAtNamedLocked(to, name string) string {
	if f := d.forwardNamedLocked(to, name); f != "" {
		return f
	}
	return to
}

// agentHookSessionsLocked finds the live sessions the hook of an agent other than Claude Code
// speaks for (req.Agent, #225): those whose conversation has the ID the hook reports, as their MCP
// server learned it (the route's Native: Codex's thread ID from its first tool call, Grok's session
// ID and Muse's from their environment) or as an earlier hook of theirs taught the daemon
// (hookNative).
//
// Codex's MCP server learns its thread's ID only from a call to one of Murmur's tools, so a session
// whose agent hasn't called one is found by its process instead: the agent that ran the hook started
// the session's MCP server, and is among the hook's ancestors. Where that process has one session
// of the agent, with no ID yet, it takes the hook's. Where it has several (T3 runs every Codex
// thread in one app server), nothing tells the hook's apart, even when only one has no ID: the hook
// speaks for none of them, but each is marked as having its hook run, which is true of every
// session of that process. An ID the MCP server learns overrides one taken from a hook. Caller
// holds mu.
func (d *Daemon) agentHookSessionsLocked(req proto.Request) []*session {
	sessions := d.sortedSessionsLocked()
	// A turn can end while the MCP server reconnects (Muse's first, #1504): the end is recorded by
	// the conversation ID the session registered, or took from a hook.
	inGrace := d.inGraceLocked(req, req.ClaudeSession, func(s *session) string {
		if !isAgent(s.agent, req.Agent) {
			return ""
		}
		return cmp.Or(s.route.Native, s.hookNative)
	})
	// For Kiro, every hook runs directly under its own Kiro client process. When ancestors are
	// present, restrict both ID and process matching to the nearest matching Kiro client PID so
	// an inner Kiro session never binds to or reads an outer Kiro session's inbox (#910).
	kiroPID := 0
	if req.Agent == "kiro" && len(req.Ancestors) > 0 {
		bestDepth := len(req.Ancestors)
		for _, s := range sessions {
			if !s.dropped.IsZero() || !isAgent(s.agent, req.Agent) || s.clientPID == 0 {
				continue
			}
			if depth := slices.Index(req.Ancestors, s.clientPID); depth >= 0 && depth < bestDepth {
				bestDepth = depth
				kiroPID = s.clientPID
			}
		}
		if kiroPID == 0 {
			return inGrace
		}
	}
	var byID, byProcess []*session
	for _, s := range sessions {
		if !isAgent(s.agent, req.Agent) || !s.dropped.IsZero() {
			continue
		}
		if kiroPID != 0 && s.clientPID != kiroPID {
			continue
		}
		if s.route.Native != "" && s.hookNative != s.route.Native {
			s.hookNative = "" // the session's own ID overrides one taken from a hook, which may be wrong
		}
		switch {
		case s.route.Native == req.ClaudeSession || s.route.Native == "" && s.hookNative == req.ClaudeSession:
			byID = append(byID, s)
		case s.clientPID != 0 && slices.Contains(req.Ancestors, s.clientPID):
			byProcess = append(byProcess, s)
		}
	}
	if len(byID) > 0 || len(inGrace) > 0 {
		return append(byID, inGrace...) // the ID is theirs: no other session takes it by process
	}
	if len(byProcess) == 1 && byProcess[0].route.Native == "" && byProcess[0].hookNative == "" &&
		(!isAgent(byProcess[0].agent, "cursor") || cursorCLI(byProcess[0].clientPID)) {
		s := byProcess[0]
		s.hookNative = req.ClaudeSession
		if isAgent(s.agent, "antigravity") && s.hookNative != "" && s.route.T3CLI != "" && s.route.T3Thread == "" {
			d.kickThreads()
		}
		return byProcess
	}
	for _, s := range byProcess {
		s.hookSeen = true
	}
	return nil
}

// cursorCLI is here.CursorCLI: only Cursor's command line runs one chat per process, so outside it
// (T3 Code or the editor) the daemon must not bind a hook's chat to a server by process. A
// variable, for tests.
var cursorCLI = func(pid int) bool { return here.CursorCLI(pid) }

// isAgent says a session's agent, as its MCP server named it ("codex", or "codex in T3"), is agent.
func isAgent(sessionAgent, agent string) bool {
	return sessionAgent == agent || strings.HasPrefix(sessionAgent, agent+" ")
}

// toolOps are the requests an MCP server makes only when the agent calls one of Murmur's tools.
var toolOps = map[string]bool{proto.OpWho: true, proto.OpLookup: true, proto.OpStatus: true, proto.OpTags: true, proto.OpMute: true,
	proto.OpSend: true, proto.OpInbox: true}

// hookedAgents are the agents Murmur's hook runs in: those join installs it in (#202, #225, #461,
// #922), and Pi, whose extension join writes runs it (#205). OpenCode isn't one, though join's plugin runs the
// hook in OpenCode 2 and, outside T3, OpenCode 1 (#431, #446): join writes no plugin for an
// OpenCode whose version it can't learn, and OpenCode 1's plugin does nothing in T3, so a session
// there would be told to run join again, which changes nothing for it.
var hookedAgents = []string{"claude-code", "codex", "grok", "pi", "antigravity", "muse", "cursor", "kiro"}

// hookOffLocked says Murmur's hook doesn't run for session s (#225): its agent is one join installs
// the hook in, it called one of Murmur's tools more than hookGrace ago, and no hook of it has
// reported since this daemon started. The hook runs after every tool call and at every prompt, so
// one that never reports isn't running: the agent never approved it, its approval broke (Codex's,
// which join writes, if Codex changed how it hashes a hook), or it fails. It is told from this side
// because the trust join writes can break with no error anywhere. Caller holds mu.
func (d *Daemon) hookOffLocked(s *session) bool {
	if s.byCommand || s.hookSeen || s.toolCalled.IsZero() || time.Since(s.toolCalled) < hookGrace {
		return false
	}
	for _, a := range hookedAgents {
		if isAgent(s.agent, a) {
			return true
		}
	}
	return false
}

// hookGrace is how long after a session's first call to one of Murmur's tools its hook may take to
// report before the session counts as having none: the hook runs right after the call, but the
// session's first call may come at the start of a turn whose prompt preceded the hook's install.
const hookGrace = time.Minute

// peerDeliveryLocked reads the hook and turn routes from a local session or another device's
// presence. Caller holds mu.
func (d *Daemon) peerDeliveryLocked(dev, sess string) (off, turnRoute, museRoute bool) {
	if dev == d.device {
		if s := d.sessions[sess]; s != nil {
			via := viaOf(s.route, s.dropped.IsZero())
			return d.hookOffLocked(s), via != "", via == viaMuse
		}
		return false, false, false
	}
	if p := d.peers[dev]; p != nil {
		for _, s := range p.pres.Sessions {
			if s.ID == sess {
				return s.HookOff, s.TurnRoute, s.MuseRoute
			}
		}
	}
	return false, false, false
}
