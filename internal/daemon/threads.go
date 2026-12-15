package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/t3db"
	"github.com/a-Fig/murmur/internal/web"
)

// T3 threads' own state, read from T3's database, for two things:
//   - the page's "within N minutes" wake setting (#25): a message goes into a thread as a turn only
//     if the thread is busy, or has been idle no longer than that. A thread idle that briefly still
//     has its prompt cache; a turn started after the cache has gone reads the whole conversation
//     again at full price. T3 records when each run of a thread was asked for and when it ended.
//   - settled threads (#189): a thread T3 shows as settled, archived or deleted is offline. It leaves
//     presence, so `who` and the page no longer show it, a message for it is dropped, and `send`
//     refuses one, here and, through presence's Offline list, on other devices. A thread unsettled
//     again (someone typed in it) is back with the next read.
//   - delegates (#188): a thread another thread started (a T3 delegate_task child, a provider's
//     subagent thread; and a session a hook or Codex's state says another started, see codexkids.go) is
//     off the mesh in the same ways, and goes through its parent (Tyler,
//     2026-11-07): it can't send or set a status, and what it commits is credited to the session
//     of its parent thread here, if there is one. A session that wants it messages the parent. A
//     thread is read as its session registers too (readHelloThread, #945), and as a route names it
//     (a Codex session's, #966), so a delegate is one from
//     its first operation; if that read fails, it is one from the next refresh, and the name it
//     took meanwhile is seen by nobody.
//
// The database is read every TitleEvery, outside every lock, batched per T3 database through
// d.t3 (which caches by on-disk SQLite/WAL headers without holding file handles open between
// polls), for the threads of the sessions here and of those stopped whose route is kept. What was
// last read stands while a read fails.

// threadKey is a T3 thread, by T3's data directory and its ID.
type threadKey struct{ home, thread string }

// hookThreadMaxTries bounds how many times the daemon asks T3's database for the thread of a
// session whose native ID came only from a hook (#886): enough to outlast T3 flushing a new
// thread's row, without polling forever for a nested standalone agent whose session isn't in T3.
const hookThreadMaxTries = 10

// hookThreadKey identifies one fallback t3db.ThreadOf lookup.
type hookThreadKey struct{ cli, home, native string }

// hookThreadLookup tracks fallback t3db.ThreadOf retries for one session (#886). Guarded by d.mu.
type hookThreadLookup struct {
	key    hookThreadKey // (cli, home, native) these tries are for
	tries  int           // attempts made without finding a thread
	nextAt time.Time     // earliest time for the next attempt (zero: now)
	warned bool          // a non-ErrNotFound failure has been logged once
}

// hookThreadCand is a session eligible for a fallback t3db.ThreadOf lookup in this pass.
type hookThreadCand struct {
	id        string
	sess      *session
	agent     string
	clientPID int
	key       hookThreadKey
	startedAt time.Time
}

func (c hookThreadCand) matches(s *session) bool {
	return s != nil && s == c.sess && s.dropped.IsZero() &&
		s.agent == c.agent && s.clientPID == c.clientPID &&
		s.route.T3CLI == c.key.cli && s.route.T3Home == c.key.home &&
		s.route.T3Thread == "" && s.route.Native == "" && s.hookNative == c.key.native
}

// hookThreadHit is a resolved fallback lookup waiting to be applied in refreshThreads once the
// thread's state has been read.
type hookThreadHit struct {
	cand   hookThreadCand
	thread string
}

// hookThreadBackoff is the delay after tries failed attempts, scaled by base (TitleEvery): 1x, 2x,
// then 4x. When base <= 0 (a unit test calling refreshThreads directly), it returns 0 so each call
// retries immediately.
func hookThreadBackoff(base time.Duration, tries int) time.Duration {
	if base <= 0 || tries <= 0 {
		return 0
	}
	return base << min(tries-1, 2)
}

// kickThreads wakes threadLoop so a T3 session that just learned hookNative resolves its thread
// without waiting for the next TitleEvery tick. Any lock may be held.
func (d *Daemon) kickThreads() {
	select {
	case d.threadKick <- struct{}{}:
	default:
	}
}

// threadLoop reads the threads' state at once, then every TitleEvery or when kicked.
func (d *Daemon) threadLoop(ctx context.Context) {
	t := time.NewTicker(d.opt.TitleEvery)
	defer t.Stop()
	for {
		d.refreshThreads(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-d.threadKick:
		}
	}
}

// readThreadState reads one T3 thread's state, honoring an Options.ThreadState test stand-in and
// otherwise using the daemon's cached t3db.Reader.
func (d *Daemon) readThreadState(ctx context.Context, cli, home, thread string) (t3db.State, error) {
	if d.opt.ThreadState != nil {
		return d.opt.ThreadState(ctx, cli, home, thread)
	}
	return d.t3.StateOf(ctx, cli, home, thread)
}

// readThreadOf finds the T3 thread of a native session ID, honoring an Options.ThreadOf test
// stand-in and otherwise using the daemon's cached t3db.Reader.
func (d *Daemon) readThreadOf(ctx context.Context, cli, home, native string) (string, error) {
	if d.opt.ThreadOf != nil {
		return d.opt.ThreadOf(ctx, cli, home, native)
	}
	return d.t3.ThreadOf(ctx, cli, home, native)
}

// readThreadStates reads the state of every route in routes. With no test stand-in, routes that
// share a T3 database are batched into one t3db.Reader.StatesOf call, and cached entries for any
// database that no longer has routes are pruned.
func (d *Daemon) readThreadStates(ctx context.Context, routes map[threadKey]t3Route) (
	read map[threadKey]t3db.State, readAt map[threadKey]time.Time, failed map[threadKey]error,
) {
	read = map[threadKey]t3db.State{}
	readAt = map[threadKey]time.Time{}
	failed = map[threadKey]error{}
	if len(routes) == 0 {
		d.t3.Release()
		return read, readAt, failed
	}
	if d.opt.ThreadState != nil {
		for k, r := range routes {
			if ctx.Err() != nil {
				return read, readAt, failed
			}
			readAt[k] = time.Now()
			st, err := d.opt.ThreadState(ctx, r.CLI, r.Home, r.Thread)
			if err != nil {
				failed[k] = err
				continue
			}
			read[k] = st
		}
		return read, readAt, failed
	}
	type dbGroup struct{ cli, home string }
	type item struct {
		key    threadKey
		thread string
	}
	groups := map[dbGroup][]item{}
	for k, r := range routes {
		g := dbGroup{cli: r.CLI, home: r.Home}
		groups[g] = append(groups[g], item{key: k, thread: r.Thread})
	}
	active := make([][2]string, 0, len(groups))
	for g := range groups {
		active = append(active, [2]string{g.cli, g.home})
	}
	d.t3.Keep(active)
	for g, items := range groups {
		if ctx.Err() != nil {
			return read, readAt, failed
		}
		ids := make([]string, len(items))
		for i, it := range items {
			ids[i] = it.thread
		}
		at := time.Now()
		got, errs := d.t3.StatesOf(ctx, g.cli, g.home, ids)
		for _, it := range items {
			readAt[it.key] = at
			if err := errs[it.thread]; err != nil {
				failed[it.key] = err
				continue
			}
			if st, ok := got[it.thread]; ok {
				read[it.key] = st
			}
		}
	}
	return read, readAt, failed
}

// findHookThreads looks up the T3 thread in T3's database for each live Antigravity T3 session
// whose MCP server registered without T3Thread or Native, once a hook has reported its provider
// session ID (hookNative, #886). Limited to Antigravity so a multi-session client like Codex's
// shared app-server cannot bind one thread's hook to another session. Reads run outside d.mu, are
// deduplicated per (cli, home, native) within a pass, retry with bounded backoff, and log
// non-ErrNotFound errors at most once per session.
func (d *Daemon) findHookThreads(ctx context.Context) []hookThreadHit {
	now := time.Now()
	d.mu.Lock()
	var cands []hookThreadCand
	for _, s := range d.sortedSessionsLocked() {
		if !s.dropped.IsZero() || !isAgent(s.agent, "antigravity") || s.route.T3CLI == "" || s.route.T3Thread != "" || s.route.Native != "" || s.hookNative == "" {
			continue
		}
		k := hookThreadKey{cli: s.route.T3CLI, home: s.route.T3Home, native: s.hookNative}
		if s.hookThread.key != k {
			s.hookThread = hookThreadLookup{key: k}
		}
		if s.hookThread.tries >= hookThreadMaxTries {
			continue
		}
		if !s.hookThread.nextAt.IsZero() && now.Before(s.hookThread.nextAt) {
			continue
		}
		cands = append(cands, hookThreadCand{id: s.id, sess: s, agent: s.agent, clientPID: s.clientPID, key: k, startedAt: now})
	}
	d.mu.Unlock()
	if len(cands) == 0 {
		return nil
	}

	type result struct {
		thread string
		err    error
	}
	results := make(map[hookThreadKey]result, len(cands))
	for _, c := range cands {
		if _, done := results[c.key]; done {
			continue
		}
		if ctx.Err() != nil {
			return nil
		}
		thread, err := d.readThreadOf(ctx, c.key.cli, c.key.home, c.key.native)
		if ctx.Err() != nil {
			return nil
		}
		results[c.key] = result{thread: thread, err: err}
	}

	type warning struct {
		addr string
		err  error
	}
	var hits []hookThreadHit
	var warns []warning
	d.mu.Lock()
	for _, c := range cands {
		s := d.sessions[c.id]
		if !c.matches(s) {
			continue
		}
		res := results[c.key]
		if res.err == nil && res.thread != "" {
			hits = append(hits, hookThreadHit{cand: c, thread: res.thread})
			continue
		}
		if s.hookThread.key != c.key {
			s.hookThread = hookThreadLookup{key: c.key}
		}
		s.hookThread.tries++
		if delay := hookThreadBackoff(d.opt.TitleEvery, s.hookThread.tries); delay > 0 {
			s.hookThread.nextAt = c.startedAt.Add(delay)
		} else {
			s.hookThread.nextAt = time.Time{}
		}
		if res.err != nil && !errors.Is(res.err, t3db.ErrNotFound) && !s.hookThread.warned {
			s.hookThread.warned = true
			warns = append(warns, warning{addr: bus.Addr(d.device, c.id), err: res.err})
		}
	}
	d.mu.Unlock()
	for _, w := range warns {
		d.log.Printf("can't find the T3 thread of session %s (%v)", w.addr, w.err)
	}
	return hits
}

// refreshThreads reads the state of every thread a session here is in, or a stopped session whose
// inbox is kept was in. A change to whether a thread is settled is published, as is one to whether
// a message would wake a session (see wakeChangedLocked), and any change lets the handoffs look
// again.
func (d *Daemon) refreshThreads(ctx context.Context) {
	hits := d.findHookThreads(ctx)
	kids := d.refreshKids(ctx) // before the inboxes and commits of delegates are seen to, below
	d.mu.Lock()
	routes := map[threadKey]t3Route{}
	// who names each thread in the log by a session in it: the thread's ID is the route, which
	// stays out of the log (see TestRouteStaysOnTheDevice).
	who := map[threadKey]string{}
	for id, s := range d.sessions {
		if r := s.route; r.T3CLI != "" && r.T3Thread != "" {
			k := threadKey{r.T3Home, r.T3Thread}
			routes[k] = t3Route{CLI: r.T3CLI, Home: r.T3Home, Thread: r.T3Thread}
			who[k] = bus.Addr(d.device, id)
		}
	}
	for _, h := range hits {
		if h.cand.matches(d.sessions[h.cand.id]) {
			k := threadKey{h.cand.key.home, h.thread}
			routes[k] = t3Route{CLI: h.cand.key.cli, Home: h.cand.key.home, Thread: h.thread}
			if who[k] == "" {
				who[k] = bus.Addr(d.device, h.cand.id)
			}
		}
	}
	for id, r := range d.st.T3Routes {
		if d.sessions[id] == nil && d.receivesLocked(id) {
			k := threadKey{r.Home, r.Thread}
			routes[k] = r
			if who[k] == "" {
				who[k] = bus.Addr(d.device, id)
			}
		}
	}
	d.mu.Unlock()

	read, readAt, failed := d.readThreadStates(ctx, routes)
	if ctx.Err() != nil {
		return
	}

	wake := d.wakeSnapshot() // setMu is taken alone, before mu
	d.mu.Lock()
	changed, settled := false, false
	prev := make(map[threadKey]time.Time, len(read))
	for k, st := range read {
		// A read just before a handoff (t3RunGoing) that began later stands. Only one that began
		// strictly later: Windows' clock can give two reads in a row the same time.
		if readAt[k].Before(d.threadRead[k]) {
			continue
		}
		prev[k], d.threadRead[k] = d.threadRead[k], readAt[k]
		if !runGoing(st) {
			// A session the hook has at work may have finished its turn without the Stop hook.
			changed = true
		}
		old, had := d.threads[k]
		if had && old == st {
			continue
		}
		changed = true
		if old.Settled != st.Settled {
			settled = true
			if st.Settled {
				d.log.Printf("the T3 thread of session %s is settled, so it is offline", who[k])
			} else if had {
				d.log.Printf("the T3 thread of session %s is no longer settled; it is online again", who[k])
			}
		}
		if old.Model != st.Model {
			settled = true // the derived model: tag goes out in presence (#198)
		}
		if (old.Parent != "") != (st.Parent != "") {
			settled = true
			if st.Parent != "" {
				if d.subagentsAllowed() {
					d.log.Printf("session %s is in a thread another thread started", who[k])
				} else {
					d.log.Printf("session %s is in a thread another thread started, so it is off the mesh", who[k])
				}
			}
		}
		d.threads[k] = st
		delete(d.threadWarned, k)
	}
	// Apply hookNative-resolved T3 threads only after their thread state is cached above, so a
	// newly resolved delegate, settled thread, or busy run is known before setRouteLocked wakes
	// pushLoop (#886). If ThreadState failed and no prior state is cached, hold the route until a
	// later pass succeeds.
	for _, h := range hits {
		s := d.sessions[h.cand.id]
		if !h.cand.matches(s) {
			continue
		}
		k := threadKey{h.cand.key.home, h.thread}
		if _, ok := d.threads[k]; !ok {
			continue
		}
		r := s.route
		r.T3Thread = h.thread
		s.hookThread = hookThreadLookup{}
		d.setRouteLocked(s, r)
		changed, settled = true, true
	}
	// A turn the hook saw start and no Stop end, as one the user interrupted, is over once a read
	// that began after the hook last ran finds no run (#202). Only a read the loop above kept: one a
	// later read before a handoff stands over (t3RunGoing) may have found the run over while that
	// one found the next going. It would end that turn, and the handoff that follows within
	// closeGrace would take no read as the next turn's start, and queue its message behind the run
	// (#713).
	for _, s := range d.sessions {
		if r := s.route; s.hooked && !s.busyAt.IsZero() && r.T3Thread != "" {
			k := threadKey{r.T3Home, r.T3Thread}
			_, kept := prev[k]
			if st, ok := read[k]; ok && kept && !runGoing(st) && readAt[k].After(s.busyAt) {
				d.endTurnLocked(s, wake)
			}
		}
	}
	d.noteUnseenLocked()
	d.noteHooklessLocked(wake)
	// The first read that began after a handoff ends the hold it put on the session (runUnseen): the
	// next message may go, though nothing else the read found changed.
	for _, s := range d.sessions {
		k := threadKey{s.route.T3Home, s.route.T3Thread}
		p, ok := prev[k]
		if ok && s.handedAt.After(s.endedAt) && !p.After(s.handedAt) && readAt[k].After(s.handedAt) {
			changed = true
		}
	}
	// A delegate's inbox stays empty however a message got in, and its commits go to its parent,
	// those made before its thread was read included.
	for _, id := range sortedKeys(d.st.Inbox) {
		d.clearChildInboxLocked(id)
	}
	if d.moveChildCommitsLocked() {
		settled = true
	}
	for k, err := range failed {
		if !d.threadWarned[k] {
			d.threadWarned[k] = true
			d.log.Printf("can't read the state of the T3 thread of session %s (%v); what was last read stands", who[k], err)
		}
	}
	// A thread no session is in any more is forgotten. That is judged by the sessions now, not by
	// routes, which was read before this pass's reads: a session that registered meanwhile keeps
	// the state its hello read (#945).
	for _, s := range d.sessions {
		if r := s.route; r.T3CLI != "" && r.T3Thread != "" {
			routes[threadKey{r.T3Home, r.T3Thread}] = t3Route{}
		}
	}
	for k, st := range d.threads {
		if _, ok := routes[k]; !ok {
			delete(d.threads, k)
			delete(d.threadRead, k)
			delete(d.threadWarned, k)
			off := st.Settled || st.Parent != ""
			changed = changed || off
			settled = settled || off
		}
	}
	settled = settled || d.wakeChangedLocked(wake)
	d.mu.Unlock()
	if settled || kids {
		d.kickPresence()
	}
	if changed || kids {
		d.kickPush()
	}
}

// helloThread is the state of the T3 thread a hello names, read as the session registers (#945);
// ok is false when nothing was read.
type helloThread struct {
	key threadKey
	st  t3db.State
	at  time.Time
	ok  bool
}

// readHelloThread reads, outside every lock, the state of the T3 thread route names. A refresh reads a thread only after a session is in it, so without this a
// delegate registering would be on the mesh until the next one: its first send would go out, and
// who would list it. That is how the hook's fallback holds a route (findHookThreads, #886), done here
// in the hello. A failed read is left to the refresh, which logs it.
func (d *Daemon) readHelloThread(ctx context.Context, route proto.Route) helloThread {
	if route.T3CLI == "" || route.T3Thread == "" {
		return helloThread{}
	}
	// Read though the thread is known now: the hello may wait seconds for the first sync, and a
	// refresh in that time may forget a thread no session is in any more.
	k := threadKey{route.T3Home, route.T3Thread}
	at := time.Now()
	st, err := d.readThreadState(ctx, route.T3CLI, route.T3Home, route.T3Thread)
	if err != nil {
		return helloThread{}
	}
	return helloThread{key: k, st: st, at: at, ok: true}
}

// noteHelloThreadLocked keeps what readHelloThread read for session id, unless a refresh has read
// the thread since, and logs what a refresh would have: the next one finds nothing changed. Caller
// holds mu.
func (d *Daemon) noteHelloThreadLocked(t helloThread, id string) {
	if !t.ok {
		return
	}
	if _, known := d.threads[t.key]; known {
		return
	}
	d.threads[t.key], d.threadRead[t.key] = t.st, t.at
	delete(d.threadWarned, t.key)
	who := bus.Addr(d.device, id)
	if t.st.Settled {
		d.log.Printf("the T3 thread of session %s is settled, so it is offline", who)
	}
	if t.st.Parent != "" {
		if d.subagentsAllowed() {
			d.log.Printf("session %s is in a thread another thread started", who)
		} else {
			d.log.Printf("session %s is in a thread another thread started, so it is off the mesh", who)
		}
	}
	if t.st.Settled || t.st.Parent != "" || t.st.Model != "" {
		d.kickPresence() // a session back from its grace may be listed, and the model: tag is derived
	}
}

// threadUnreadLocked says route names a T3 thread whose state hasn't been read: neither the read
// as it registered or was routed nor a refresh has managed it, so whether another thread started it
// isn't known (#980). Caller holds mu.
func (d *Daemon) threadUnreadLocked(route proto.Route) bool {
	if route.T3CLI == "" || route.T3Thread == "" {
		return false
	}
	_, known := d.threads[threadKey{route.T3Home, route.T3Thread}]
	return !known
}

// threadStateLocked is what T3's database last said about the thread session id is in, and false
// if the session isn't in T3 or nothing has been read yet. Caller holds mu.
func (d *Daemon) threadStateLocked(id string) (t3db.State, bool) {
	r := d.routeOfLocked(id)
	if r.T3CLI == "" || r.T3Thread == "" {
		return t3db.State{}, false
	}
	st, ok := d.threads[threadKey{r.T3Home, r.T3Thread}]
	return st, ok
}

// subagentPolicyKnownLocked says this clone has verified the repo's subagent policy (either via a
// completed remote sync or a verified cached TeamTip with no pending replay, #1499). Caller holds mu.
func (d *Daemon) subagentPolicyKnownLocked() bool {
	return d.checkOwnerHistoryLocked() == nil && (d.teamReadSeq > 0 || (d.st.TeamOwnerChecked && d.st.TeamTip != ""))
}

// repoAllowsSubagents says the repo's verified policy allows subagents on Murmur (on by default, #1499).
func (d *Daemon) repoAllowsSubagents() bool { return !d.repoSubagentsOff.Load() }

// subagentsAllowed says subagents on this device may join Murmur: this device's setting must be on,
// the repo policy must have been verified, and the repo policy must allow subagents (#1499).
func (d *Daemon) subagentsAllowed() bool {
	return d.deviceSubagents.Load() && d.subagentPolicyKnown.Load() && d.repoAllowsSubagents()
}

// refreshRepoSubagentsLocked applies the verified repo policy for subagents without changing this
// device's own setting. Until team history is verified (for example on a fresh clone before first
// sync or during an upgrade replay), subagentPolicyKnown stays false so subagents stay off without
// misreporting the repo policy as turned off. If a policy was already verified and a live sync is
// mid-page (TeamReplayThrough set), the last verified view stands until the page completes so a
// grant-only or unrelated update never flaps subagents off (#1499). Caller holds mu.
func (d *Daemon) refreshRepoSubagentsLocked() {
	if d.checkOwnerHistoryLocked() != nil && d.subagentPolicyKnown.Load() {
		return
	}
	was := d.subagentsAllowed()
	known := d.subagentPolicyKnownLocked()
	d.subagentPolicyKnown.Store(known)
	off := known && d.st.TeamOwner != nil && d.st.TeamOwner.Policy.SubagentsDisabled()
	d.repoSubagentsOff.Store(off)
	d.applySubagentsLocked(was)
}

// applySubagentsLocked acts on a change in whether subagents may use Murmur on this device.
// Caller holds mu.
func (d *Daemon) applySubagentsLocked(was bool) {
	now := d.subagentsAllowed()
	if now == was {
		return
	}
	if now {
		for _, s := range d.sortedSessionsLocked() {
			if _, child := d.parentOfLocked(s.id); !child || d.offMeshLocked(s.id) {
				continue
			}
			if s.name == "" {
				d.setNameLocked(s, d.nameForKeyLocked(s, s.key))
			}
			if s.unlogged {
				s.unlogged = false
				d.appendSoonLocked(bus.Event{V: bus.Version, ID: bus.NewID(), Type: bus.SessionStarted,
					From: bus.Addr(d.device, s.id), At: time.Now().UTC(), Agent: s.agent, Branch: s.branch})
			}
		}
		d.kickNames()
	} else if !d.deviceSubagents.Load() || (d.subagentPolicyKnown.Load() && d.repoSubagentsOff.Load()) {
		// Only a verified switch-off (device off or verified repo off) clears child inboxes and
		// advances subagentsEpoch. An unverified/pending state must never drop messages or sends (#1499).
		d.subagentsEpoch.Add(1)
		for _, id := range sortedKeys(d.st.Inbox) {
			d.clearChildInboxLocked(id)
		}
	}
	d.kickPresence()
	d.kickPush()
}

// childOffMeshLocked says session id is a subagent/delegate that is kept off the mesh because
// either the repo policy or this device's setting is off (#1499). Caller holds mu.
func (d *Daemon) childOffMeshLocked(id string) bool {
	if d.subagentsAllowed() {
		return false
	}
	_, child := d.parentOfLocked(id)
	return child
}

// offMeshLocked says session id is in a T3 thread that is settled, archived or deleted, or is a
// subagent/delegate kept off the mesh (#188, #452, #1499): it is offline, and takes no messages.
// Caller holds mu.
func (d *Daemon) offMeshLocked(id string) bool {
	if d.childOffMeshLocked(id) {
		return true
	}
	st, ok := d.threadStateLocked(id)
	return ok && st.Settled
}

// parentOfLocked says session id is in a thread another thread started, and which session here is
// in that thread: "" if none is, as when the parent isn't on the mesh here. Caller holds mu.
func (d *Daemon) parentOfLocked(id string) (parent string, child bool) {
	if k, kid := d.kids[id]; kid {
		return d.kidParentLocked(id, k), true
	}
	st, ok := d.threadStateLocked(id)
	if !ok || st.Parent == "" {
		return "", false
	}
	home := d.routeOfLocked(id).T3Home
	var dropped string
	for _, s := range d.sortedSessionsLocked() {
		if s.route.T3Thread == st.Parent && s.route.T3Home == home {
			if s.dropped.IsZero() {
				return s.id, true
			}
			dropped = s.id
		}
	}
	if dropped != "" {
		return dropped, true
	}
	for _, sid := range sortedKeys(d.st.T3Routes) {
		r := d.st.T3Routes[sid]
		if r.Thread == st.Parent && r.Home == home && d.sessions[sid] == nil && d.receivesLocked(sid) {
			return sid, true
		}
	}
	return "", true
}

// parentNameLocked is how a child session's parent is named to an agent: its name, else its
// address, else as the thread that started it. Caller holds mu.
func (d *Daemon) parentNameLocked(parent string) string {
	if parent == "" {
		return "the thread that started it"
	}
	return nameOr(d.sessionNameLocked(parent), bus.Addr(d.device, parent))
}

// clearChildInboxLocked empties session id's inbox if it is a delegate, and says whether it is one.
// What reached it before its thread was read (a message for everyone in the first seconds, or
// before a restarted MCP server found its thread) is not its to read. A message on its way in as a
// turn stays until that handoff ends; it is refused at the handoff (sendTurn), and cleared here or
// at the next read. Caller holds mu.
func (d *Daemon) clearChildInboxLocked(id string) bool {
	if !d.childOffMeshLocked(id) {
		return false
	}
	box := d.st.Inbox[id]
	var left []*inMsg
	for _, m := range box {
		if m.Pushing {
			left = append(left, m)
		}
	}
	if len(left) == len(box) {
		return true
	}
	if len(left) == 0 {
		delete(d.st.Inbox, id)
	} else {
		d.st.Inbox[id] = left
	}
	d.saveLocked()
	return true
}

// moveChildCommitsLocked moves the commits credited to delegates whose parent is on the mesh here
// to the parent: those a delegate made while subagents were off (for example before its thread was
// read). Commits made while subagents were allowed (r.Own) stay on the subagent (#1499). It says
// whether any moved. Caller holds mu.
func (d *Daemon) moveChildCommitsLocked() bool {
	if d.subagentsAllowed() {
		return false
	}
	moved := false
	for _, id := range sortedKeys(d.st.Commits) {
		parent, child := d.parentOfLocked(id)
		if !child || parent == "" {
			continue
		}
		var kept, move []commitRec
		for _, r := range d.st.Commits[id] {
			if r.Own {
				kept = append(kept, r)
			} else {
				move = append(move, r)
			}
		}
		if len(move) == 0 {
			continue
		}
		recs := d.st.Commits[parent]
		for _, r := range move {
			if !slices.ContainsFunc(recs, func(o commitRec) bool { return o.SHA == r.SHA }) {
				recs = append(recs, r)
			}
		}
		sort.SliceStable(recs, func(i, j int) bool { return recs[i].At.Before(recs[j].At) })
		if len(recs) > maxCommits {
			recs = slices.Clone(recs[len(recs)-maxCommits:])
		}
		d.st.Commits[parent] = recs
		if len(kept) == 0 {
			delete(d.st.Commits, id)
		} else {
			d.st.Commits[id] = kept
		}
		d.saveLocked()
		moved = true
	}
	return moved
}

// offlineWhyLocked says why the session at dev/sess, called shown, takes no messages, for a sender
// whose message is refused. Caller holds mu.
func (d *Daemon) offlineWhyLocked(dev, sess, shown string) string {
	if dev == d.device {
		if parent, child := d.parentOfLocked(sess); child && !d.subagentsAllowed() {
			return fmt.Sprintf("%s is a delegate that another thread started, and a delegate is reached through the "+
				"thread that started it. Message %s instead.", shown, d.parentNameLocked(parent))
		}
		return fmt.Sprintf("%s is a T3 thread that is settled, so it is offline and takes no messages. "+
			"It is back once someone opens the thread again.", shown)
	}
	return fmt.Sprintf("%s is offline and takes no messages: its T3 thread is settled, or it is a delegate "+
		"another thread started, which is reached through that thread.", shown)
}

// childRefusal is why session id may not send or set a status, "" if it may: a subagent/delegate
// stays off Murmur unless both the repo policy and this device allow subagents (#188, #1499).
func (d *Daemon) childRefusal(id string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.childRefusalLocked(id)
}

func (d *Daemon) childRefusalLocked(id string) string {
	if d.subagentsAllowed() {
		return ""
	}
	parent, child := d.parentOfLocked(id)
	if !child {
		return ""
	}
	who := d.parentNameLocked(parent)
	if !d.deviceSubagents.Load() {
		return fmt.Sprintf("you are a delegate, and subagents are off on %s for this device: "+
			"report back to %s instead, and let it decide what goes out. Do not keep trying.",
			brand.Product, who)
	}
	if !d.subagentPolicyKnown.Load() {
		return fmt.Sprintf("%s is still syncing this repo's policy to check whether subagents are allowed. Try again in a moment, or report back to %s.",
			brand.Product, who)
	}
	return fmt.Sprintf("you are a delegate, and the mesh owner turned off subagents on %s for this repo: "+
		"report back to %s instead, and let it decide what goes out. Do not keep trying.",
		brand.Product, who)
}

// subagentHookRefusal is what Claude Code's PreToolUse hook shows a subagent whose Murmur tool
// call was denied because subagents are off (#1499).
func (d *Daemon) subagentHookRefusal() string {
	if !d.deviceSubagents.Load() {
		return fmt.Sprintf("Subagents are off on %s for this device. Report back to your parent session instead; do not keep trying to use %s.",
			brand.Product, brand.Product)
	}
	if !d.subagentPolicyKnown.Load() {
		return fmt.Sprintf("%s is still syncing this repo's policy to check whether subagents are allowed. Try again in a moment, or report back to your parent session.",
			brand.Product)
	}
	return fmt.Sprintf("The mesh owner turned off subagents on %s for this repo. Report back to your parent session instead; do not keep trying to use %s.",
		brand.Product, brand.Product)
}

// offlineLocked says the session at dev/sess is off the mesh: here by T3's database (settled, or a
// child), on another device by that device's presence. Caller holds mu.
func (d *Daemon) offlineLocked(dev, sess string) bool {
	if sess == "" {
		return false
	}
	if dev == d.device {
		return d.offMeshLocked(sess)
	}
	p := d.peers[dev]
	return p != nil && !d.staleLocked(p) && slices.Contains(p.pres.Offline, sess)
}

// offlineIDsLocked lists, for presence, the sessions here that are off the mesh: running, or
// stopped with their inbox kept, and the earlier IDs of their names that a message is forwarded
// from (see forwardLocked). Another device may still know a name by such an ID: one a thread had
// before its MCP server restarted under a new one. Caller holds mu.
func (d *Daemon) offlineIDsLocked() []string {
	set := map[string]bool{}
	for id := range d.sessions {
		if d.offMeshLocked(id) {
			set[id] = true
		}
	}
	for id := range d.st.T3Routes {
		if d.sessions[id] == nil && d.receivesLocked(id) && d.offMeshLocked(id) {
			set[id] = true
		}
	}
	for id := range d.st.SessionNames {
		if f := d.forwardLocked(bus.Addr(d.device, id)); f != "" {
			if _, holder := bus.SplitAddr(f); d.offMeshLocked(holder) {
				set[id] = true
			}
		}
	}
	return sortedKeys(set)
}

// touchLocked notes that session s is at work now. A message held back because s had been idle
// longer than its wake setting allows may go in as a turn now, so the handoffs look again; the
// hook's notice leaves alone what they will hand over (see queuedForPushLocked). Caller holds mu.
func (d *Daemon) touchLocked(s *session, now time.Time) {
	s.lastActive = now
	if len(d.st.Inbox[s.id]) > 0 {
		d.kickPush()
	}
}

// idleSinceLocked is when session id was last at work, as far as is known, and whether it is at
// work now. A session the hook has at work is (see hookBusyLocked). A session in T3 goes by T3's
// database: busy while a run is going (runGoing), else
// idle since its latest run. Any other session, or one in T3 whose thread hasn't been read, goes
// by the session: its start, its last request or tool call, or when it stopped. A message
// handed over as a turn counts too. Zero if nothing says. Caller holds mu.
func (d *Daemon) idleSinceLocked(id string) (since time.Time, busy bool) {
	if d.hookBusyLocked(id) {
		return time.Time{}, true
	}
	since = d.pushedAt[id]
	if st, ok := d.threadStateLocked(id); ok {
		if runGoing(st) {
			return time.Time{}, true
		}
		return later(since, st.LastRun), false
	}
	if s := d.sessions[id]; s != nil {
		since = later(since, s.started, s.lastActive)
	}
	if at, ok := d.st.Stopped[id]; ok && d.sessions[id] == nil {
		since = later(since, at)
	}
	return since, false
}

// later is the latest of ts.
func later(ts ...time.Time) time.Time {
	var out time.Time
	for _, t := range ts {
		if t.After(out) {
			out = t
		}
	}
	return out
}

// choice is the page's wake setting for the session called name: its own, if it has one, else the
// device's.
func (p pageSettings) choice(name string) web.Wake {
	if o, ok := p.SessionWake[name]; ok && name != "" {
		return o
	}
	return p.Wake
}

// busyChoice is the page's setting for what session name is given by the hook while it is busy
// (#204): its own, if it has one, else the device's, else the subject only.
func (p pageSettings) busyChoice(name string) string {
	if o, ok := p.SessionBusy[name]; ok && name != "" {
		return o
	}
	return cmp.Or(p.Busy, web.BusySubject)
}

// mayWakeLocked says whether a message may go into session id as a turn now, as far as the session
// goes: do not disturb is asked of each message (heldLocked). Not if it is off the mesh, nor if the
// page says never. Always: yes. Within N minutes (the default, and what an unset choice means): if
// the session is busy, which needs no waking, or was last at work no more than N minutes ago, 0
// standing for defaultWakeMinutes. A session nothing is known of yet waits; the read of its thread
// lets the handoffs look again. A session on do not disturb could be woken once the tag comes off. The daemon stays up for a thread it may wake so (see holdsRouteLocked): it is
// the one to read the tag's removal from another device's page, and to hand over what waited.
// Caller holds mu.
func (d *Daemon) mayWakeLocked(id string, wake pageSettings) bool {
	if d.offMeshLocked(id) {
		return false
	}
	w := wake.choice(d.settingsNameLocked(id))
	switch w.When {
	case web.WakeNever:
		return false
	case web.WakeAlways:
		return true
	}
	since, busy := d.idleSinceLocked(id)
	if busy {
		return true
	}
	limit := time.Duration(cmp.Or(w.Minutes, defaultWakeMinutes)) * time.Minute
	return !since.IsZero() && time.Since(since) <= limit
}
