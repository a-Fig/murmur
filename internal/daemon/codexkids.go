package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/title"
)

// Sessions another session started, where T3's database doesn't say so (#452). They are children as
// a T3 delegate is (#188, threads.go): offMeshLocked and parentOfLocked ask kids first.
// docs/design/delegates.md has the rules and what each client reports.
//
// A hook marks one by the client's own ID (proto's Child and ParentNative), kept by that ID so that
// a session whose MCP server registers after the hook spoke is a child from its first refresh. For
// Codex outside T3, a subagent's tool call says so (the route's Child, routeChildLocked, #487), and
// Codex's database does for a server or a Codex that doesn't mark its calls (title.CodexLineage,
// #454). Inside T3, whether a thread is a delegate is T3's to say (Tyler's rule, #452).
//
// The ID Codex's hook reports isn't used: a hook is paired with a session by process, and a
// subagent runs in its parent's process, so its hook can be paired with the session that spawned
// it.
//
// Once a child, always, while stopped with its inbox kept too. Nothing is saved, so a daemon that
// restarts learns it again.

// kid is a session another started: the client's ID of the session that started it, "" if
// nothing named one.
type kid struct{ parentNative string }

// codexThread is a Codex thread, by Codex's state directory and its ID.
type codexThread struct{ dir, thread string }

// maxKidNatives is how many hook-declared children are remembered by their client's ID.
const maxKidNatives = 2000

// codexDir is the Codex state directory a route's session uses: its own, as its MCP server gave
// it, else the daemon's CODEX_HOME, else Codex's default (#88; see readTitle).
func codexDir(r proto.Route) string {
	dir := r.CodexHome
	if !filepath.IsAbs(dir) {
		if dir = os.Getenv("CODEX_HOME"); !filepath.IsAbs(dir) {
			dir = title.DefaultCodexDir()
		}
	}
	return dir
}

// noteHookChildLocked keeps what a hook said of the session whose client's ID is native: that
// another session started it, and that one's client's ID, "" if the hook doesn't know. The
// sessions here with that ID are children at once. A parent once named isn't forgotten by a
// later request that names none. Caller holds mu.
func (d *Daemon) noteHookChildLocked(native, parentNative string) {
	if native == "" {
		return
	}
	if d.kidNative == nil {
		d.kidNative = map[string]string{}
	}
	if old, known := d.kidNative[native]; !known && len(d.kidNative) >= maxKidNatives {
		clear(d.kidNative) // a daemon that old relearns the live ones from their next hook
	} else if known && parentNative == "" {
		parentNative = old
	}
	d.kidNative[native] = parentNative
	marked := false
	for _, s := range d.nativeSessionsLocked(native) {
		marked = d.markKidLocked(s.id, parentNative) || marked
	}
	if marked {
		d.kickPresence()
		d.kickPush()
	}
}

// routeChildLocked makes s a child where its client says another session started it: Codex marks a
// subagent's tool calls (proto.Route's Child, #487), Pi's extension marks pi-subagents (#457,
// #1499), and Hermes' plugin marks delegate_task children (#1499). For Codex, T3's database decides
// whenever T3CLI is set (#452); for Pi and Hermes, only an actual T3Thread defers to T3's database
// so a child that inherited T3CODE_CLI_PATH without a thread of its own cannot bypass the repo
// switch. It says whether s became one. Caller holds mu.
func (d *Daemon) routeChildLocked(s *session) bool {
	r := s.route
	if !r.Child {
		return false
	}
	if isAgent(s.agent, "codex") {
		if r.T3CLI != "" || r.Native == "" {
			return false
		}
	} else if isAgent(s.agent, "pi") || isAgent(s.agent, "hermes") {
		if r.T3Thread != "" {
			return false
		}
	} else {
		return false
	}
	return d.markKidLocked(s.id, r.ParentNative)
}

// markKidLocked makes session id a child, and says whether it wasn't one. Caller holds mu.
func (d *Daemon) markKidLocked(id, parentNative string) bool {
	if d.kids == nil {
		d.kids = map[string]kid{}
	}
	k, was := d.kids[id]
	if parentNative != "" {
		k.parentNative = parentNative
	}
	d.kids[id] = k
	if !was {
		if d.subagentsAllowed() {
			d.log.Printf("session %s was started by another session", bus.Addr(d.device, id))
		} else {
			d.log.Printf("session %s was started by another session, so it is off the mesh", bus.Addr(d.device, id))
		}
	}
	return !was
}

// refreshKids finds the sessions another session started: those a hook named, whose MCP server
// has since registered, and the Codex sessions outside T3 whose thread Codex's state says is a
// subagent's. It says whether any session became a child. A lineage read once stands, since
// Codex doesn't change who started a thread. Codex's database is read outside the lock.
func (d *Daemon) refreshKids(ctx context.Context) (changed bool) {
	type cand struct {
		id     string
		thread codexThread
	}
	d.mu.Lock()
	var cands []cand
	var need []codexThread
	for _, s := range d.sortedSessionsLocked() {
		if !s.dropped.IsZero() || !isAgent(s.agent, "codex") || s.route.T3CLI != "" || s.route.Native == "" {
			continue
		}
		c := cand{s.id, codexThread{codexDir(s.route), s.route.Native}}
		if _, known := d.codexLin[c.thread]; !known {
			need = append(need, c.thread)
		}
		cands = append(cands, c)
	}
	d.mu.Unlock()

	read := map[codexThread]title.Lineage{}
	failed := map[codexThread]error{}
	for _, k := range need {
		if ctx.Err() != nil {
			return false
		}
		l, err := d.opt.CodexLineage(ctx, k.dir, k.thread)
		switch {
		case err == nil:
			read[k] = l
		case !errors.Is(err, title.ErrNoThread): // Codex writes the row a moment after the thread starts, or never
			failed[k] = err
		}
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if d.codexLin == nil {
		d.codexLin, d.codexWarned = map[codexThread]title.Lineage{}, map[codexThread]bool{}
	}
	for k, l := range read {
		d.codexLin[k] = l
		delete(d.codexWarned, k)
	}
	used := map[codexThread]bool{}
	for _, c := range cands {
		used[c.thread] = true
		if l, known := d.codexLin[c.thread]; known && l.Subagent {
			changed = d.markKidLocked(c.id, l.Parent) || changed
		}
		if err := failed[c.thread]; err != nil && !d.codexWarned[c.thread] {
			d.codexWarned[c.thread] = true
			d.log.Printf("can't read who started the Codex thread of session %s (%v); it stays on the mesh until that is read",
				bus.Addr(d.device, c.id), err)
		}
	}
	for k := range d.codexLin {
		if !used[k] {
			delete(d.codexLin, k)
		}
	}
	for k := range d.codexWarned {
		if !used[k] {
			delete(d.codexWarned, k)
		}
	}
	// A session a hook named before its MCP server registered.
	for _, s := range d.sessions {
		if parent, ok := d.kidNative[s.route.Native]; ok && s.route.Native != "" && s.claudeSession == "" {
			changed = d.markKidLocked(s.id, parent) || changed
		}
	}
	for id := range d.kids {
		if d.sessions[id] == nil && !d.receivesLocked(id) {
			delete(d.kids, id)
		}
	}
	return changed
}

// kidParentLocked is the session here that the child id answers to: the live one whose client's
// ID is the one named as its parent, "" if nothing named one or no such session is here. Caller
// holds mu.
func (d *Daemon) kidParentLocked(id string, k kid) string {
	if k.parentNative == "" {
		return ""
	}
	for _, s := range d.sortedSessionsLocked() {
		if s.id != id && s.dropped.IsZero() && s.route.Native == k.parentNative {
			return s.id
		}
	}
	return ""
}
