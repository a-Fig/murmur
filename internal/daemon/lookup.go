package daemon

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/names"
	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/tags"
)

// lookup (#21) gathers what the daemon knows about one session: what presence shows of anyone's,
// and, for a session on this device, what never leaves it. The messages are the ones this daemon
// has read, which is what the page keeps too: the last PageMessages, those from before it started
// read back from the logs (history.go).

const (
	defaultLookupMessages = 10
	maxLookupMessages     = 50
	// lookupCommits is how many of a local session's credited commits lookup lists, newest last.
	lookupCommits = 20
)

// lookup answers OpLookup for the session you, who asked.
func (d *Daemon) lookup(you string, req proto.Request) proto.Response {
	limit := req.Limit
	if limit <= 0 {
		limit = defaultLookupMessages
	}
	limit = min(limit, maxLookupMessages)
	d.settleEnds()
	wake := d.wakeSnapshot() // setMu is taken alone, before mu
	d.mu.Lock()
	defer d.mu.Unlock()
	if why := d.childRefusalLocked(you); why != "" {
		return fail(why)
	}
	addr, err := d.lookupAddrLocked(strings.TrimSpace(req.Name))
	if err != nil {
		return fail(err.Error())
	}
	det := d.detailLocked(addr, you, limit)
	if dev, sess := bus.SplitAddr(addr); det.Running && det.Reachable {
		det.NoWake = d.peerNoWakeLocked(dev, sess, wake)
	} else if det.IdleInT3 {
		det.NoWake = d.noWakeLocked(sess, wake)
	}
	return proto.Response{OK: true, Self: bus.Addr(d.device, you), Lookup: det}
}

// lookupAddrLocked turns what the caller named into the address of a session this daemon knows:
// running here or on another device, stopped here, or only in the registry. An unknown one is an
// error. Caller holds mu.
func (d *Daemon) lookupAddrLocked(target string) (string, error) {
	switch {
	case target == "":
		return "", fmt.Errorf("lookup needs a session's name (who shows them) or its device/session address")
	case strings.Contains(target, "/"):
		dev, sess := bus.SplitAddr(target)
		if !bus.ValidDevice(dev) || !bus.ValidName(sess) || sess == proto.CLISession {
			return "", fmt.Errorf("%q isn't a session's address; lookup takes a name or device/session", target)
		}
		if !d.sessionKnownLocked(dev, sess) {
			return "", fmt.Errorf("no session is known at %q. who shows the names and addresses in use.", target)
		}
		return target, nil
	case names.Valid(target):
		addr, ok := d.resolveNameLocked(target)
		if !ok {
			return "", errors.New(d.noSuchNameLocked(target))
		}
		return addr, nil
	case bus.ValidPerson(target):
		if addr, ok := d.resolvePersonLocked(target); ok {
			return addr, nil
		}
		if devs := d.calledLocked(target); len(devs) > 0 {
			return "", fmt.Errorf("%s lookup takes a session's name from who, or its device/session address.", nickNoAddress(target, devs))
		}
		return "", fmt.Errorf("nobody is named %q. who shows the names in use.", target)
	}
	return "", fmt.Errorf("%q isn't a session's name or address; lookup takes a name like quiet-otter, or device/session", target)
}

// sessionKnownLocked says whether the daemon has anything on the session sess of device dev: it
// is running there, it stopped here, or the registry has its address. Caller holds mu.
func (d *Daemon) sessionKnownLocked(dev, sess string) bool {
	addr := bus.Addr(dev, sess)
	if d.personNameOfLocked(addr) != "" {
		return true
	}
	if dev == d.device {
		_, stopped := d.st.Stopped[sess]
		if d.sessions[sess] != nil || stopped {
			return true
		}
	} else if p := d.peers[dev]; p != nil {
		for _, s := range p.pres.Sessions {
			if s.ID == sess {
				return true
			}
		}
		if slices.Contains(p.pres.Offline, sess) {
			return true // a settled T3 thread's (#189)
		}
	}
	for _, a := range d.st.Used {
		if a == addr {
			return true
		}
	}
	return false
}

// detailLocked describes the session at addr. you is the session asking. Caller holds mu.
func (d *Daemon) detailLocked(addr, you string, limit int) *proto.SessionDetail {
	dev, sess := bus.SplitAddr(addr)
	byAddr := d.namesByAddrLocked()
	det := &proto.SessionDetail{Addr: addr, Device: dev, Nick: d.nickOfLocked(dev), You: dev == d.device && sess == you,
		RepoFilesOff: !d.repoAllowsFiles()}
	if dev == d.device {
		det.Local, det.Host, det.Owner = true, d.host, d.owner
		det.Committed = d.committedLocked(sess)
		if s := d.sessions[sess]; s != nil {
			det.Name, det.Agent, det.Branch, det.Doing, det.Started = s.name, s.agent, s.branch, s.shownDoing(), s.started
			det.Tags = tags.WithDevice(d.tagsOfLocked(s), d.device)
			det.Muted = d.mutesOfLocked(sess)
			det.Running, det.Reachable, det.Dropped = true, s.dropped.IsZero(), !s.dropped.IsZero()
			det.LastActive, det.Worktree, det.ClientSession = s.lastActive, s.worktree, s.claudeSession
		} else if sess == bus.PersonSession && d.st.Person != "" {
			det.Name, det.Agent, det.Started, det.LastActive = d.st.Person, bus.AgentPerson, d.st.PersonSince, d.lastPage
			det.Tags = tags.Person()
			det.Running, det.Reachable = true, true
		} else {
			det.Name = d.st.SessionNames[sess]
			det.StoppedAt = d.st.Stopped[sess]
			// A T3 thread T3 stopped while it was idle is woken by a message through its route, as
			// send says (#669). Its kept tags show, so do not disturb does (#1340).
			if r, ok := d.st.T3Routes[sess]; ok && r.Thread != "" && !det.StoppedAt.IsZero() {
				det.IdleInT3 = true
				var self []string
				var human map[string]tags.Mark
				if st := d.st.Tags[d.tagKeyLocked(sess)]; st != nil {
					self, human = st.Self, st.Human
				}
				det.Tags = tags.WithDevice(d.withForcedTagsLocked(sess, tags.Effective(self, d.derivedTagsLocked(sess), human)), d.device)
				det.Muted = d.mutesOfLocked(sess) // kept by its name too, and send refuses a muted sender
			}
		}
		if d.offMeshLocked(sess) {
			det.Offline, det.Reachable = true, false
			if parent, child := d.parentOfLocked(sess); child && !d.subagentsAllowed() {
				det.DelegateOf = d.parentNameLocked(parent)
			}
		}
		send, recv := d.agentSend.Load(), d.agentRecv.on.Load()
		if sess == bus.PersonSession {
			send, recv = d.pageSend.Load(), d.pageRecv.on.Load()
		}
		allowed := d.repoAllowsFiles()
		det.SendsFiles, det.TakesFiles = onOff(send && allowed), onOff(recv && allowed)
		recs := d.st.Commits[sess]
		det.CommitCount = len(recs)
		for _, r := range recs[max(len(recs)-lookupCommits, 0):] {
			det.Commits = append(det.Commits, proto.CommitView{SHA: r.SHA, Branch: r.Branch, Subject: r.Subject, At: r.At})
		}
	} else if p := d.peers[dev]; p != nil {
		det.Host, det.Owner = p.pres.Host, p.pres.Owner
		det.DeviceSeen, det.Stale = p.lastChange, d.staleLocked(p)
		det.TakesFiles = d.peerFilesLocked(p, addr)
		for _, s := range p.pres.Sessions {
			if s.ID != sess {
				continue
			}
			det.Name, det.Agent, det.Branch, det.Doing, det.Started = s.Name, s.Agent, s.Branch, s.Doing, peerStarted(p, s)
			if sess == bus.PersonSession {
				det.Name = d.listedPersonNameLocked(addr, s.Name) // only a name that reaches them (#350)
			}
			det.Committed, det.LastActive, det.Tags, det.Muted = s.Committed, peerActive(p, s), tags.WithDevice(s.Tags, dev), s.Muted
			det.Running, det.Reachable = true, !det.Stale
		}
		det.Offline = d.offlineLocked(dev, sess)
	}
	if det.Name == "" {
		det.Name = cmp.Or(byAddr[addr], d.personNameOfLocked(addr))
	}
	if bus.IsPerson(addr) {
		// From the address, so a person whose daemon has gone, known only by name, has it too.
		det.Agent, det.Tags = cmp.Or(det.Agent, bus.AgentPerson), tags.Person()
	}
	// A group the session is in now is its conversation too, as on the page's filter (#485, #445):
	// here by the tags delivery goes by (addressedLocked), elsewhere by its device's presence. A
	// stopped session here keeps its tags for its name, so it counts where the page counts none.
	inGroup := func(group string) bool { return tags.Has(det.Tags, group) }
	if dev == d.device {
		inGroup = func(group string) bool { return sess != bus.PersonSession && d.hasTagLocked(sess, group) }
	}
	det.Messages = d.messagesOfLocked(addr, det.Name, byAddr, inGroup, limit)
	return det
}

// messagesOfLocked lists the last limit messages to or from the session at addr, oldest first. A
// conversation that came back under a new session ID keeps its name, so the other addresses with
// that name count as the same session, as the page's filter does. A message to a group counts if
// inGroup says the session is in it: by its tags now, so one it got before it left is passed over,
// as the page does. Caller holds mu.
func (d *Daemon) messagesOfLocked(addr, name string, byAddr map[string]string, inGroup func(string) bool, limit int) []proto.MessageView {
	label := func(a string) string {
		if n, _, _ := d.sessionInfoLocked(a); n != "" {
			return n
		}
		return byAddr[a]
	}
	is := func(a string) bool { return a == addr || name != "" && label(a) == name }
	var out []proto.MessageView
	for i := len(d.msgs) - 1; i >= 0 && len(out) < limit; i-- {
		e := d.msgs[i].e
		toSession := strings.Contains(e.To, "/")
		if !is(e.From) && !(toSession && is(e.To)) && !(bus.IsGroup(e.To) && inGroup(e.To)) {
			continue
		}
		v := proto.MessageView{ID: e.ID, From: e.From, FromName: label(e.From), To: e.To, Subject: e.Subject, At: e.At}
		if toSession {
			v.ToName = label(e.To)
		}
		out = append(out, v)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// onOff is a file switch as SessionDetail gives it.
func onOff(on bool) string {
	if on {
		return proto.FilesOn
	}
	return proto.FilesOff
}
