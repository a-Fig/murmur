package daemon_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/proto"
)

// graceHarness is one agent's session as a turn-end test needs it: how its MCP server registers,
// and the hook request that starts and ends its turn.
type graceHarness struct {
	name  string
	hello func(d *device, route proto.Route) (string, func()) // registers bob; the func drops it
	route func(t *testing.T, exe string) proto.Route
	hook  proto.Request // a turn hook for bob's conversation; Op is set by the test
	inT3  bool          // reached through T3, which needs no live connection to take a turn
}

func graceHarnesses() []graceHarness {
	agent := func(name string) func(d *device, r proto.Route) (string, func()) {
		return func(d *device, r proto.Route) (string, func()) {
			addr, conn := d.agentSession("bbbbbb", name, 0, r)
			return addr, func() { conn.Close() }
		}
	}
	t3 := func(native string) func(*testing.T, string) proto.Route {
		return func(_ *testing.T, exe string) proto.Route {
			return proto.Route{T3CLI: exe, T3Home: "/t3/home", T3Thread: "thread-bob", Native: native}
		}
	}
	pi := filepath.Join("pi", "sessions", "bob.jsonl")
	return []graceHarness{
		{
			name: "Claude Code",
			hello: func(d *device, r proto.Route) (string, func()) {
				addr, conn := d.sessionRoute("bbbbbb", "claude-bob", r)
				return addr, func() { conn.Close() }
			},
			route: func(t *testing.T, _ string) proto.Route { return throughSocket(t).route },
			hook:  proto.Request{ClaudeSession: "claude-bob"},
		},
		{
			name:  "Codex",
			hello: agent("codex"),
			route: func(t *testing.T, exe string) proto.Route {
				return proto.Route{CodexCLI: exe, Native: "0199aaaa-thread-bob", CodexHome: t.TempDir()}
			},
			hook: proto.Request{Agent: "codex", ClaudeSession: "0199aaaa-thread-bob"},
		},
		{
			name:  "OpenCode",
			hello: agent("opencode"),
			route: func(t *testing.T, exe string) proto.Route {
				return proto.Route{OpenCodeCLI: exe, Native: "ses_bob123", OpenCodeState: t.TempDir()}
			},
			hook: proto.Request{Agent: "opencode", ClaudeSession: "ses_bob123"},
		},
		{name: "Pi in T3", hello: agent("pi in T3"), route: t3(pi), hook: proto.Request{Native: pi}, inT3: true},
		{name: "Grok in T3", hello: agent("grok in T3"), route: t3("grok-bob"), hook: proto.Request{Agent: "grok", ClaudeSession: "grok-bob"}, inT3: true},
	}
}

// A turn that ends while the session's MCP server reconnects ends for the session (#1506): it is
// matched, in its grace, by its conversation's ID, so once it is back it isn't marked at work, and
// what waited during the turn is handed over. Before, the hook passed over a session in its grace,
// and the reconnect kept the old mark, so the message waited for another turn to end. Muse's
// harness has its own test (TestMuseTurnEndDuringReconnectGrace).
func TestATurnThatEndsDuringReconnectGraceEndsForTheSession(t *testing.T) {
	t.Parallel()
	for _, h := range graceHarnesses() {
		t.Run(h.name, func(t *testing.T) {
			t.Parallel()
			exe, calls := useFakeT3(t)
			d := newTimedDevice(t, newRemote(t), 30*time.Second, time.Hour)
			d.session("aaaaaa", "")
			route := h.route(t, exe)
			bob, drop := h.hello(d, route)
			hook := func(op string) proto.Response {
				req := h.hook
				req.Op = op
				return d.do(req)
			}
			// A first turn, whole: before its first Stop a session isn't held at work by its hook
			// (hookBusyLocked), so a message would go in at once.
			hook(proto.OpTurnStart)
			hook(proto.OpTurnEnd)
			hook(proto.OpTurnStart)
			d.send("aaaaaa", bob, "while busy", "the message body")
			holds(t, "nothing handed over while bob is at work", time.Second, func() bool { return len(calls()) == 0 })

			drop()
			d.awaitDrop("bbbbbb")
			if r := hook(proto.OpTurnEnd); !r.OK {
				t.Fatalf("turn end during the grace: %+v", r)
			}
			h.hello(d, route)
			eventually(t, "the handoff once bob is back", func() bool { return logHas(d, `handed "while busy"`) })
			if got := calls(); !h.inT3 && h.name != "Claude Code" && (len(got) != 1 || !strings.Contains(strings.Join(got[0].Args, " ")+got[0].Stdin, "the message body")) {
				t.Errorf("handoffs: %+v", got)
			}
		})
	}
}

// Only the session whose conversation the hook names is matched in its grace: another of the same
// agent, in the same folder and dropped at the same time, stays at work, and what waits for it waits
// (#1506). Nothing but the ID ties a hook to a session in its grace.
func TestATurnEndDuringGraceMatchesOnlyItsOwnConversation(t *testing.T) {
	t.Parallel()
	exe, calls := useFakeT3(t)
	d := newTimedDevice(t, newRemote(t), 30*time.Second, time.Hour)
	d.session("aaaaaa", "")
	cwd := t.TempDir()
	type agentSession struct {
		id, thread string
		route      proto.Route
		addr       string
	}
	hello := func(s *agentSession) func() {
		conn, resp, err := d.c.Hello(context.Background(), proto.Hello{ID: s.id, Agent: "codex", Cwd: cwd, Route: s.route})
		if err != nil {
			t.Fatalf("hello %s: %v", s.id, err)
		}
		t.Cleanup(func() { conn.Close() })
		s.addr = resp.Self
		return func() { conn.Close() }
	}
	bob := &agentSession{id: "bbbbbb", thread: "0199aaaa-thread-bob"}
	carol := &agentSession{id: "cccccc", thread: "0199aaaa-thread-carol"}
	var drops []func()
	for _, s := range []*agentSession{bob, carol} {
		s.route = proto.Route{CodexCLI: exe, Native: s.thread, CodexHome: t.TempDir()}
		drops = append(drops, hello(s))
		for _, op := range []string{proto.OpTurnStart, proto.OpTurnEnd, proto.OpTurnStart} { // see above
			d.do(proto.Request{Op: op, Agent: "codex", ClaudeSession: s.thread})
		}
		d.send("aaaaaa", s.addr, "for "+s.id, "the body")
	}
	for i, s := range []*agentSession{bob, carol} {
		drops[i]()
		d.awaitDrop(s.id)
	}
	d.do(proto.Request{Op: proto.OpTurnEnd, Agent: "codex", ClaudeSession: bob.thread, Cwd: cwd}) // from the folder carol shares
	hello(bob)
	hello(carol)
	eventually(t, "bob's handoff", func() bool { return logHas(d, `handed "for bbbbbb"`) })
	holds(t, "carol still at work", 1500*time.Millisecond, func() bool {
		for _, c := range calls() {
			if strings.Contains(strings.Join(c.Args, " "), carol.thread) {
				return false
			}
		}
		return !logHas(d, `handed "for cccccc"`)
	})
}
