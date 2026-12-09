package daemon_test

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/testgit"
	"github.com/a-Fig/murmur/internal/web"
)

// Tests of handing a message over to a session as a turn (#57). `t3` is a stand-in: the test
// binary itself, put in a test's own directory as fakeT3Name and run from there as
// `t3 thread send <thread> -`, which records what it was asked.

// fakeT3Name is the stand-in's file name, less the extension Windows needs: TestMain runs the
// stand-in instead of the tests when the binary was started under this name.
const fakeT3Name = "fake-t3"

// The stand-in is told what to do by files beside it, not by the environment, so that each test
// has its own and can call t.Parallel (#282): an environment variable can't be set in a parallel
// test, and one test's would reach the stand-in another test started. fakeT3Calls is the file it
// appends its calls to; fakeT3Fail, if there, makes it fail; fakeT3Sleep holds a duration it takes,
// as a `t3` that is busy.
const (
	fakeT3Calls = "calls.jsonl"
	fakeT3Fail  = "fail"
	fakeT3Sleep = "sleep"
)

func TestMain(m *testing.M) {
	// By the path it was started at when the executable's can't be read (Linux without /proc), so a
	// stand-in never runs the whole suite instead: the daemon starts it by that path (the route's T3CLI).
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	if strings.TrimSuffix(filepath.Base(exe), filepath.Ext(exe)) == fakeT3Name {
		os.Exit(fakeT3(filepath.Dir(exe)))
	}
	// The daemon reads conversation titles from the clients' state under the user's home (#66): in
	// tests that is an empty directory, so nothing here reads the real ~/.t3, ~/.codex or ~/.claude.
	home, err := os.MkdirTemp("", "daemon-home")
	if err != nil {
		panic(err)
	}
	os.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	os.Setenv("HOME", home)
	os.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	// The daemon's own OpenCode state directory, as if a session that moved it had started the
	// daemon: a command run for another session must not look there (#486).
	os.Setenv("XDG_STATE_HOME", filepath.Join(home, "daemon state"))
	os.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	// The hook looks for its session's MCP server among the records of this user's (#422): none
	// here, so it finds its clone from its working directory, and never a real session's.
	os.Setenv(brand.SessionsDirEnv, filepath.Join(home, "sessions"))
	testgit.Isolate() // HOME keeps out ~/.gitconfig, but not the system's, or a GIT_CONFIG_GLOBAL set already
	capParallel()
	started := time.Now()
	code := m.Run()
	os.RemoveAll(home)
	if path := os.Getenv("MURMUR_GIT_STATS"); path != "" && gitStats.ran() { // not for `go test -list`
		// How git did over the whole run, failing or not, added to the file it names (#513). go test
		// shows a passing package's output only with -v, so CI prints the file in a step of its own.
		if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			// With how many tests ran at once, on how many processors, for a run to be set beside
			// another (scripts/daemon-test-times.sh, #1008).
			fmt.Fprintf(f, "git in a test run of %s, %s tests at once on %d processors: %s\n", time.Since(started).Round(time.Second),
				flag.Lookup("test.parallel").Value, runtime.GOMAXPROCS(0), gitStats.summary(24*time.Hour))
			f.Close()
		}
	}
	os.Exit(code)
}

// maxParallel is how many of this package's parallel tests run at once unless -parallel says
// otherwise. go test's own default is one per processor, and each of these tests runs daemons that
// start git by the hundred: on a 16-processor laptop with 15 GB, 16 at once started some 1,400 git
// a minute and several tests gave up their waits, a different few each run; 6 at once passed
// (#1036, 2026-11-22). CI's runners have 4 processors or fewer, so nothing changes there.
const maxParallel = 6

// parallelGiven says the run named -parallel itself, which capParallel leaves alone; parallelWant is
// how many run at once otherwise, by the processors there were as the run began (-cpu changes them
// for each pass after that).
var (
	parallelGiven bool
	parallelWant  int
)

// capParallel holds the parallel tests to maxParallel at once. It parses the flags, as m.Run would,
// to tell whether -parallel was given.
func capParallel() {
	flag.Parse()
	flag.Visit(func(f *flag.Flag) { parallelGiven = parallelGiven || f.Name == "test.parallel" })
	parallelWant = min(maxParallel, runtime.GOMAXPROCS(0))
	if !parallelGiven && runtime.GOMAXPROCS(0) > maxParallel {
		flag.Set("test.parallel", strconv.Itoa(maxParallel))
	}
}

// The parallel tests are held to maxParallel at once on a machine with more processors, where go
// test's default overloads it (#1036). A run that names -parallel has what it asked for.
func TestTheParallelTestsAreHeldToAFew(t *testing.T) {
	if parallelGiven {
		t.Skip("-parallel was given")
	}
	got, err := strconv.Atoi(flag.Lookup("test.parallel").Value.String())
	if err != nil {
		t.Fatal(err)
	}
	if got != parallelWant {
		t.Errorf("%d tests run in parallel, want %d", got, parallelWant)
	}
}

// t3Call is one run of the stand-in `t3`, which also stands in for `codex` and `opencode` (#135).
type t3Call struct {
	Args      []string `json:"args"`
	Stdin     string   `json:"stdin"`
	Home      string   `json:"home"`
	CodexHome string   `json:"codexHome"`
	State     string   `json:"state"`
}

// fakeT3 is the stand-in `t3`, run from dir: it records its arguments, standard input, T3CODE_HOME,
// CODEX_HOME and XDG_STATE_HOME, and takes its time or fails if told to. It reads what it is told
// before it records the call, as a process reads its environment when it starts, so a test that
// changes the settings once it has seen the call changes only the calls after it.
func fakeT3(dir string) int {
	var sleep time.Duration
	if s, err := os.ReadFile(filepath.Join(dir, fakeT3Sleep)); err == nil {
		sleep, _ = time.ParseDuration(strings.TrimSpace(string(s)))
	}
	failure, err := os.ReadFile(filepath.Join(dir, fakeT3Fail))
	fail := err == nil
	in, _ := io.ReadAll(os.Stdin)
	line, _ := json.Marshal(t3Call{Args: os.Args[1:], Stdin: string(in), Home: os.Getenv("T3CODE_HOME"), CodexHome: os.Getenv("CODEX_HOME"),
		State: os.Getenv("XDG_STATE_HOME")})
	f, err := os.OpenFile(filepath.Join(dir, fakeT3Calls), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 3
	}
	f.Write(append(line, '\n'))
	f.Close()
	time.Sleep(sleep)
	if fail {
		if string(failure) == "sender_unverified" {
			// Let the test replace the registration before this command answers.
			for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
				if _, err := os.Stat(filepath.Join(dir, fakeT3Fail)); os.IsNotExist(err) {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			os.Stdout.WriteString(`{"status":"unavailable","error_code":"sender_unverified"}`)
			return 1
		}
		os.Stdout.WriteString("no thread with that id\nsecond line\n")
		return 1
	}
	if len(os.Args) > 1 && os.Args[1] == "session-message" {
		os.Stdout.WriteString(`{"status":"accepted"}`)
	}
	return 0
}

// useFakeT3 puts a stand-in `t3` in a directory of the test's own. It returns the path to put in a
// route as T3CLI, and what the stand-in has been asked so far.
func useFakeT3(t *testing.T) (exe string, calls func() []t3Call) {
	t.Helper()
	exe, calls = fakeT3Path(t)
	installFakeT3(t, exe)
	return exe, calls
}

// fakeT3Path is where a test's stand-in goes, in a new directory, and what the stand-in there has
// been asked so far. Nothing is there yet: installFakeT3 puts it there.
func fakeT3Path(t *testing.T) (exe string, calls func() []t3Call) {
	t.Helper()
	dir := t.TempDir()
	exe = filepath.Join(dir, fakeT3Name)
	if runtime.GOOS == "windows" {
		exe += ".exe" // the only kind of file Windows runs as a program
	}
	path := filepath.Join(dir, fakeT3Calls)
	return exe, func() []t3Call {
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()
		var out []t3Call
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var c t3Call
			if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
				t.Errorf("a call of the stand-in t3: %v", err)
				continue
			}
			out = append(out, c)
		}
		return out
	}
}

// installFakeT3 puts the test binary at exe, whole or not at all: it is made beside exe and renamed
// into place, so a daemon that runs exe meanwhile never finds half a command. A hard link costs
// nothing where it can be made; elsewhere, as across volumes, the binary is copied. On Windows it
// is always copied: a hard link would be another name of the running test binary, and Windows
// won't remove a program's file while it runs, by any of its names, so the test's directory
// couldn't be cleaned up.
func installFakeT3(t *testing.T, exe string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tmp := exe + ".tmp"
	if runtime.GOOS == "windows" || os.Link(self, tmp) != nil {
		if err := copyFile(self, tmp); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(tmp, exe); err != nil {
		t.Fatal(err)
	}
}

// copyFile copies src to a new file dst that can be run.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// setFakeT3 changes one of the settings (fakeT3Fail, fakeT3Sleep) of the stand-in at exe, for the
// calls that start after it; an empty value takes it away. The file is written whole, by renaming,
// so a stand-in that starts meanwhile reads the old value or the new one.
func setFakeT3(t *testing.T, exe, setting, value string) {
	t.Helper()
	path := filepath.Join(filepath.Dir(exe), setting)
	if value == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return
	}
	if err := os.WriteFile(path+".tmp", []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		t.Fatal(err)
	}
}

// sessionRoute registers a session whose MCP server found out how to reach its client.
func (d *device) sessionRoute(id, claude string, r proto.Route) (string, net.Conn) {
	d.t.Helper()
	conn, resp, err := d.c.Hello(context.Background(), proto.Hello{ID: id, Agent: "test", ClaudeSession: claude, Route: r})
	if err != nil {
		d.t.Fatalf("hello %s: %v", id, err)
	}
	d.t.Cleanup(func() { conn.Close() })
	return resp.Self, conn
}

// send sends a message from session id, and says what the daemon answered.
func (d *device) send(id, to, subject, body string) proto.Response {
	d.t.Helper()
	r := d.do(proto.Request{Op: proto.OpSend, Session: id, To: to, Subject: subject, Body: body})
	if r.Error != "" {
		d.t.Fatalf("send to %s: %s", to, r.Error)
	}
	return r
}

// unread is what a session still has unread: its inbox and what the hook would say, as subjects.
func (d *device) unread(id, claude string) (inbox, notices []string) {
	for _, m := range d.do(proto.Request{Op: proto.OpNotices, ClaudeSession: claude}).Messages {
		notices = append(notices, m.Subject)
	}
	for _, m := range d.do(proto.Request{Op: proto.OpInbox, Session: id}).Messages {
		inbox = append(inbox, m.Subject)
	}
	return inbox, notices
}

// via is one way into a session, as a test of handoffs sees it: the route the session's MCP server
// registers, what has come through it so far (runs of the stand-in, or lines on a socket) and how
// much of that one handoff is, and where the session is reached, which no log may show.
type via struct {
	route   proto.Route
	reached func() int
	one     int
	runs    int // runs of the stand-in t3, codex or opencode a handoff makes
	// turn is the first handoff's turn, read once what this way in wraps it in is checked.
	turn    func(t *testing.T) string
	secrets []string
}

// throughT3 is a session in T3, reached by `t3 thread send <thread> -` with the turn on standard
// input, in its T3 home.
func throughT3(exe string, calls func() []t3Call) via {
	return via{
		route:   proto.Route{T3CLI: exe, T3Home: "/t3/home", T3Thread: "thread-bob"},
		reached: func() int { return len(calls()) }, one: 1, runs: 1,
		turn: func(t *testing.T) string {
			c := calls()[0]
			if strings.Join(c.Args, " ") != "thread send thread-bob -" {
				t.Errorf("t3 was run as %q, want thread send thread-bob -", c.Args)
			}
			if c.Home != "/t3/home" {
				t.Errorf("T3CODE_HOME was %q", c.Home)
			}
			return c.Stdin
		},
	}
}

// throughSocket is a Claude Code session outside T3, reached through its messaging socket: the
// auth line with the token the MCP server passed on, then the user message.
func throughSocket(t *testing.T) via {
	sock := useFakeSocket(t)
	return via{
		route:   proto.Route{MsgSocket: sock.path, MsgToken: "tok-bob-1"},
		reached: func() int { return len(sock.lines()) }, one: 2,
		turn:    func(t *testing.T) string { return socketTurn(t, sock.lines(), "tok-bob-1") },
		secrets: []string{"tok-bob-1", sock.path},
	}
}

// throughCodex is a Codex session outside T3, reached by `codex queue` for its thread, in its Codex
// home.
func throughCodex(t *testing.T, exe string, calls func() []t3Call) via {
	home := filepath.Join(t.TempDir(), "codex home")
	return via{
		route:   proto.Route{CodexCLI: exe, Native: "0199aaaa-thread-bob", CodexHome: home},
		reached: func() int { return len(calls()) }, one: 1, runs: 1,
		turn: func(t *testing.T) string {
			c := calls()[0]
			if len(c.Args) != 4 || strings.Join(c.Args[:3], " ") != "queue --thread 0199aaaa-thread-bob" || !strings.HasPrefix(c.Args[3], "--message=") {
				t.Fatalf("codex was run as %q", c.Args)
			}
			if c.CodexHome != home {
				t.Errorf("CODEX_HOME was %q, want the session's, %q", c.CodexHome, home)
			}
			return strings.TrimPrefix(c.Args[3], "--message=")
		},
	}
}

// throughOpenCode is an OpenCode session outside T3, reached by `opencode api session.prompt` for
// its session, in the state directory its shared server is registered in, with a body that holds
// the turn and asks for it to wait behind a running one.
func throughOpenCode(t *testing.T, exe string, calls func() []t3Call) via {
	state := filepath.Join(t.TempDir(), "opencode state")
	return via{
		route:   proto.Route{OpenCodeCLI: exe, Native: "ses_bob123", OpenCodeState: state},
		reached: func() int { return len(calls()) }, one: 1, runs: 1,
		turn: func(t *testing.T) string {
			c := calls()[0]
			if len(c.Args) != 6 || strings.Join(c.Args[:5], " ") != "api session.prompt --param sessionID=ses_bob123 -d" {
				t.Fatalf("opencode was run as %q", c.Args)
			}
			if c.State != state {
				t.Errorf("XDG_STATE_HOME was %q, want the session's, %q", c.State, state)
			}
			var sent struct{ Text, Delivery string }
			if err := json.Unmarshal([]byte(c.Args[5]), &sent); err != nil {
				t.Fatalf("the body %q: %v", c.Args[5], err)
			}
			if sent.Delivery != "queue" {
				t.Errorf("the body is %+v, want it queued behind a running turn", sent)
			}
			return sent.Text
		},
	}
}

func throughMuse(_ *testing.T, exe string, calls func() []t3Call) via {
	return via{
		route:   proto.Route{MuseCLI: exe, Native: "muse-bob"},
		reached: func() int { return len(calls()) }, one: 1, runs: 1,
		turn: func(t *testing.T) string {
			c := calls()[0]
			if strings.Join(c.Args, " ") != "session-message send --target muse-bob --json" {
				t.Fatalf("Muse was run as %q", c.Args)
			}
			return c.Stdin
		},
	}
}

func TestMuseRefusalFromAnOldRegistrationLeavesTheNewRoute(t *testing.T) {
	t.Parallel()
	exe, calls := useFakeT3(t)
	setFakeT3(t, exe, fakeT3Fail, "sender_unverified")
	var log syncBuf
	d := newDeviceWith(t, newRemote(t), func(d *device) { d.logTo = &log })
	d.session("aaaaaa", "")
	route := proto.Route{MuseCLI: exe, Native: "muse-bob"}
	bob, old := d.agentSession("bbbbbb", "muse", 0, route)
	d.send("aaaaaa", bob, "old attempt", "the first body")
	eventually(t, "old handoff starts", func() bool { return len(calls()) == 1 })
	old.Close()
	d.awaitDrop("bbbbbb")
	d.agentSession("bbbbbb", "muse", 0, route)
	setFakeT3(t, exe, fakeT3Fail, "")
	eventually(t, "the old refusal returns", func() bool { return strings.Contains(log.String(), "sender_unverified") })
	d.send("aaaaaa", bob, "new attempt", "the second body")
	eventually(t, "the new connection still has its route", func() bool {
		return len(calls()) == 2 && logHas(d, `handed "new attempt"`)
	})
	if inbox, _ := d.unread("bbbbbb", ""); len(inbox) != 1 || inbox[0] != "old attempt" {
		t.Fatalf("inbox after the two sends: %v", inbox)
	}
}

func TestMuseTurnEndDuringReconnectGrace(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		turnID    string
		continues bool
	}{
		{name: "Stop", continues: true},
		{name: "interrupted", turnID: "turn-a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exe, calls := useFakeT3(t)
			d := newDevice(t, newRemote(t))
			d.session("aaaaaa", "")
			route := proto.Route{MuseCLI: exe, Native: "muse-bob"}
			bob, conn := d.agentSession("bbbbbb", "muse", 0, route)
			d.do(proto.Request{Op: proto.OpTurnStart, Agent: "muse", ClaudeSession: route.Native, MuseTurn: "turn-a"})
			d.send("aaaaaa", bob, "while busy", "the message body")
			conn.Close()
			d.awaitDrop("bbbbbb")
			end := d.do(proto.Request{Op: proto.OpTurnEnd, Agent: "muse", ClaudeSession: route.Native,
				MuseTurn: tc.turnID, Continues: tc.continues})
			if !end.OK || len(end.Read) != 0 || len(calls()) != 0 {
				t.Fatalf("turn end while disconnected: %+v, %d handoffs", end, len(calls()))
			}
			d.agentSession("bbbbbb", "muse", 0, route)
			eventually(t, "handoff after reconnect", func() bool { return logHas(d, `handed "while busy"`) })
			if got := calls(); len(got) != 1 || !strings.Contains(got[0].Stdin, "the message body") {
				t.Fatalf("handoffs: %+v", got)
			}
		})
	}
}

// handoffCounts checks that the health snapshot counts want on the route that counted points to,
// and nothing tried on the others.
func handoffCounts(t *testing.T, d *device, counted func(*web.DeliveryHealth) *web.HandoffHealth, want web.HandoffHealth) {
	t.Helper()
	h, _ := d.page().health()
	mine := counted(&h.Delivery)
	for _, route := range []*web.HandoffHealth{&h.Delivery.T3, &h.Delivery.Socket, &h.Delivery.CLI} {
		if route == mine && *route != want || route != mine && route.Tried != 0 {
			t.Errorf("the health snapshot counts the handoffs %+v, want %+v on this route alone", h.Delivery, want)
		}
	}
}

// A message for a session is handed over as a turn by the way in its MCP server found (#57, #135):
// T3's command line, Claude Code's messaging socket, Codex's queue or OpenCode's server. It goes
// once, framed alike on every route, and is then no longer unread: not in the inbox, not in the
// hook's notices. The health snapshot counts it on its route alone, and the log has neither the
// message's text nor where the session is reached.
//
// The T3 row's sender is on another device, which keeps a message from another device going in as
// a turn; the other rows' is a session beside bob (#1010), as deliver_repeat_test.go says why that
// is enough.
func TestMessageIsHandedOverAsATurnThroughItsRoute(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		fromAfar bool   // the sender is a session on another device
		claude   string // bob's client session ID; "" is a session with no hook, which has its inbox
		marked   string // what the log says once the message is handed over
		counted  func(*web.DeliveryHealth) *web.HandoffHealth
		via      func(t *testing.T, exe string, calls func() []t3Call) via
	}{
		{"T3", true, "claude-bob", "as a turn", func(h *web.DeliveryHealth) *web.HandoffHealth { return &h.T3 },
			func(_ *testing.T, exe string, calls func() []t3Call) via { return throughT3(exe, calls) }},
		{"a Claude Code session's messaging socket", false, "claude-bob", "through the messaging socket",
			func(h *web.DeliveryHealth) *web.HandoffHealth { return &h.Socket },
			func(t *testing.T, _ string, _ func() []t3Call) via { return throughSocket(t) }},
		{"Codex's queue", false, "", "through Codex's queue", func(h *web.DeliveryHealth) *web.HandoffHealth { return &h.CLI }, throughCodex},
		{"OpenCode's server", false, "", "through OpenCode's server", func(h *web.DeliveryHealth) *web.HandoffHealth { return &h.CLI }, throughOpenCode},
		{"Muse session messaging", false, "", "through Muse session messaging", func(h *web.DeliveryHealth) *web.HandoffHealth { return &h.CLI }, throughMuse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			remote := newRemote(t)
			exe, calls := useFakeT3(t)
			v := tc.via(t, exe, calls)
			var out syncBuf
			b := newDeviceWith(t, remote, func(d *device) { d.logTo = &out })
			a := b
			if tc.fromAfar {
				a = newDevice(t, remote)
			}
			alice, _ := a.session("aaaaaa", "")
			bob, _ := b.sessionRoute("bbbbbb", tc.claude, v.route)
			aliceName := a.named(alice)
			if tc.fromAfar {
				eventually(t, "presence", func() bool { return a.seesSession(bob) && b.seesSession(alice) })
			}

			body := "Are you changing it?\nI say \"yes\" — and 100% über-sure.\n\n  indented"
			a.send("aaaaaa", bob, "auth middleware?", body)
			eventually(t, "the handoff", func() bool { return v.reached() >= v.one })
			turn := v.turn(t)
			for _, want := range []string{
				"Message from " + aliceName + " (test",
				"via " + brand.Product + ":\n\n> auth middleware?\n\n> Are you changing it?\n> I say \"yes\" — and 100% über-sure.\n> \n>   indented\n",
				"Reply with " + brand.Product + "'s `send` to " + aliceName + " if a reply is needed.",
			} {
				if !strings.Contains(turn, want) {
					t.Errorf("the turn lacks %q:\n%s", want, turn)
				}
			}

			eventually(t, "the message to be marked read", func() bool { return strings.Contains(out.String(), tc.marked) })
			handoffCounts(t, b, tc.counted, web.HandoffHealth{Tried: 1, Handed: 1})
			holds(t, "one handoff, and nothing unread", 1500*time.Millisecond, func() bool {
				inbox, notices := b.unread("bbbbbb", tc.claude)
				return len(inbox) == 0 && (tc.claude == "" || len(notices) == 0) && v.reached() == v.one && len(calls()) == v.runs
			})
			if !logHas(b, "handed \"auth middleware?\"") {
				t.Errorf("the log doesn't say the message was handed over: %+v", b.do(proto.Request{Op: proto.OpLog, Limit: 50}).Events)
			}
			for _, secret := range append(v.secrets, "über-sure") {
				if strings.Contains(out.String(), secret) {
					t.Errorf("the log has %q:\n%s", secret, out.String())
				}
			}
		})
	}
}

// A session in T3 is reached through T3, whatever else its route names: a messaging socket in its
// environment is T3's, and T3 may not take a turn it didn't start; a client command line would put
// the message where T3 doesn't show it.
//
// One device (#1010): the sender is a session beside bob, as nothing here turns on where a
// message came from. deliver_repeat_test.go says why that is enough.
func TestSessionInT3IsReachedThroughT3Alone(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		other func(t *testing.T, exe string, calls func() []t3Call) via // the other way in its route names
	}{
		{"a messaging socket", func(t *testing.T, _ string, _ func() []t3Call) via { return throughSocket(t) }},
		// The same stand-in as T3's, so a run of it as codex is a call that isn't thread send.
		{"Codex's command line", throughCodex},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			remote := newRemote(t)
			exe, calls := useFakeT3(t)
			route, other := throughT3(exe, calls).route, tc.other(t, exe, calls)
			route.MsgSocket, route.MsgToken = other.route.MsgSocket, other.route.MsgToken
			route.CodexCLI, route.Native = other.route.CodexCLI, other.route.Native
			b := newDevice(t, remote)
			b.session("aaaaaa", "") // the sender, on the same device
			bob, _ := b.sessionRoute("bbbbbb", "", route)

			b.send("aaaaaa", bob, "hi", "there")
			eventually(t, "the handoff", func() bool { return len(calls()) == 1 })
			if c := calls()[0]; strings.Join(c.Args, " ") != "thread send thread-bob -" {
				t.Errorf("the handoff ran %q, want t3's thread send", c.Args)
			}
			pg := b.page()
			eventually(t, "the handoff counted", func() bool {
				h, _ := pg.health()
				return h.Delivery.T3.Handed == 1
			})
			handoffCounts(t, b, func(h *web.DeliveryHealth) *web.HandoffHealth { return &h.T3 }, web.HandoffHealth{Tried: 1, Handed: 1})
			if other.route.MsgSocket != "" {
				holds(t, "nothing on the socket", 500*time.Millisecond, func() bool { return other.reached() == 0 })
			}
		})
	}
}

// The socket and the client's command line belong to a running session: once its MCP server is
// gone, so is its token, and a Codex thread nobody has open would keep the message in its queue,
// out of the inbox, until it is next resumed, so a message sent then is not handed over. The
// command line is run only for a conversation the client has named: Codex's server learns its
// thread from its first tool call, and until then there is nowhere to queue.
//
// One device (#1010): the sender is a session beside bob, as nothing here turns on where a
// message came from. deliver_repeat_test.go says why that is enough.
func TestHandoffNeedsARunningSession(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		via  func(t *testing.T, exe string, calls func() []t3Call) via
		// unknown, if set, is the route the session has before its client names the conversation.
		unknown func(exe string) proto.Route
	}{
		{"a messaging socket", func(t *testing.T, _ string, _ func() []t3Call) via { return throughSocket(t) }, nil},
		{"Codex's command line", throughCodex, func(exe string) proto.Route { return proto.Route{CodexCLI: exe} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			remote := newRemote(t)
			exe, calls := useFakeT3(t)
			v := tc.via(t, exe, calls)
			b := newTimedDevice(t, remote, 300*time.Millisecond, time.Hour)
			b.session("aaaaaa", "") // the sender, on the same device
			route := v.route
			if tc.unknown != nil {
				route = tc.unknown(exe)
			}
			bob, conn := b.sessionRoute("bbbbbb", "", route)

			if tc.unknown != nil {
				b.send("aaaaaa", bob, "before the thread is known", "hello")
				holds(t, "no handoff without a thread", 700*time.Millisecond, func() bool { return v.reached() == 0 })
				if r := b.do(proto.Request{Op: proto.OpRoute, Session: "bbbbbb", Route: &v.route}); r.Error != "" {
					t.Fatal(r.Error)
				}
			} else {
				b.send("aaaaaa", bob, "while you are here", "hello")
			}
			eventually(t, "the handoff", func() bool { return v.reached() == v.one })

			conn.Close()
			eventually(t, "bob stopped", func() bool { return busLines(b, bob, "stopped") == 1 })
			b.send("aaaaaa", bob, "while you were away", "wake up")
			holds(t, "nothing more handed over", time.Second, func() bool { return v.reached() == v.one })
		})
	}
}

// A handoff that fails leaves the message to the hook's notice, or to the inbox of a session with
// no hook, which still show it, and the log says so once per session however many messages fail,
// with the first line of what the command said but without the message or where the session is
// reached. A call that ran and then failed is not made
// again: it may have come after T3 took the message (see deliver_repeat_test.go). A socket that
// can't be written to is tried once more before that.
//
// One device (#1010): the sender is a session beside bob, as nothing here turns on where a
// message came from. deliver_repeat_test.go says why that is enough.
func TestFailedHandoffFallsBackToTheNotice(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		claude  string // bob's client session ID; "" is a session with no hook, which has its inbox
		failed  string // what the log says, once
		counted func(*web.DeliveryHealth) *web.HandoffHealth
		// via is bob's way in, made to fail, with what the log mustn't have beside the message.
		via  func(t *testing.T, exe string) (proto.Route, []string)
		runs int    // runs of the stand-in for each message
		says string // what of the command's output the log carries
	}{
		{"t3 took the message and failed", "claude-bob", "as a turn through T3 failed",
			func(h *web.DeliveryHealth) *web.HandoffHealth { return &h.T3 },
			func(t *testing.T, exe string) (proto.Route, []string) {
				setFakeT3(t, exe, fakeT3Fail, "1") // the stand-in records the call, which is T3 having it, and then fails
				return proto.Route{T3CLI: exe, T3Thread: "thread-bob"}, []string{"second line"}
			}, 1, "no thread with that id"},
		{"no socket where the route says", "claude-bob", "through the messaging socket failed",
			func(h *web.DeliveryHealth) *web.HandoffHealth { return &h.Socket },
			func(t *testing.T, _ string) (proto.Route, []string) {
				dir, err := os.MkdirTemp("", "murs")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.RemoveAll(dir) })
				return proto.Route{MsgSocket: filepath.Join(dir, "gone-socket-5d2e"), MsgToken: "tok-secret-5d2e"},
					[]string{"tok-secret-5d2e", "gone-socket-5d2e"}
			}, 0, ""},
		{"OpenCode's command failed", "", "handing a message over as a turn through OpenCode's server failed",
			func(h *web.DeliveryHealth) *web.HandoffHealth { return &h.CLI },
			func(t *testing.T, exe string) (proto.Route, []string) {
				setFakeT3(t, exe, fakeT3Fail, "1")
				return proto.Route{OpenCodeCLI: exe, Native: "ses_bob"}, nil
			}, 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			remote := newRemote(t)
			exe, calls := useFakeT3(t)
			route, secrets := tc.via(t, exe)
			var out syncBuf
			// A retry would come within the holds below.
			b := newDeviceWith(t, remote, func(d *device) { d.logTo, d.pushRetry = &out, 300*time.Millisecond })
			b.session("aaaaaa", "") // the sender, on the same device
			bob, _ := b.sessionRoute("bbbbbb", tc.claude, route)

			pg := b.page()
			var heard []string // what bob has been told of, by the hook or in its inbox
			hear := func() {
				if tc.claude != "" {
					heard = append(heard, b.hook(tc.claude, 0)...)
					return
				}
				for _, m := range b.do(proto.Request{Op: proto.OpInbox, Session: "bbbbbb"}).Messages {
					heard = append(heard, m.Subject)
				}
			}
			for i, subject := range []string{"first", "second"} {
				b.send("aaaaaa", bob, subject, "body "+subject+" 7c1e")
				eventually(t, "the failed handoff of "+subject, func() bool {
					h, _ := pg.health()
					return tc.counted(&h.Delivery).Failed == int64(i+1)
				})
				eventually(t, subject+" left to bob", func() bool { hear(); return slices.Contains(heard, subject) })
			}
			holds(t, "one attempt for each message", 2*time.Second, func() bool { return len(calls()) == 2*tc.runs })
			if hear(); strings.Join(heard, ",") != "first,second" {
				t.Errorf("bob was told of %q, want first and second", heard)
			}
			handoffCounts(t, b, tc.counted, web.HandoffHealth{Tried: 2, Failed: 2})
			if n := strings.Count(out.String(), tc.failed); n != 1 {
				t.Errorf("the log says it %d times, want once:\n%s", n, out.String())
			}
			if !strings.Contains(out.String(), tc.says) {
				t.Errorf("the log should carry the first line of the command's output, and only that:\n%s", out.String())
			}
			for _, secret := range append(secrets, "7c1e") {
				if strings.Contains(out.String(), secret) {
					t.Errorf("the log has %q:\n%s", secret, out.String())
				}
			}
		})
	}
}

// Messages for one session go in one at a time, in the order they came, and each once. The first
// says what its sender is, and the ones after name it alone (#216): the daemon's loops run between
// them here, where TestASenderIsDescribedOnlyInItsFirstTurn makes the turns by hand.
func TestMessagesForOneSessionAreHandedOverInOrder(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	exe, calls := useFakeT3(t)
	a, b := newDevice(t, remote), newDevice(t, remote)
	alice, _ := a.session("aaaaaa", "")
	bob, _ := b.sessionRoute("bbbbbb", "", proto.Route{T3CLI: exe, T3Thread: "thread-bob"})
	aliceName := a.named(alice)
	eventually(t, "presence", func() bool { return a.seesSession(bob) && b.seesSession(alice) })

	want := []string{"one", "two", "three"}
	for _, s := range want {
		a.send("aaaaaa", bob, s, "")
	}
	eventually(t, "three handoffs", func() bool { return len(calls()) >= 3 })
	holds(t, "three handoffs, no more", time.Second, func() bool { return len(calls()) == 3 })
	for i, c := range calls() {
		if !strings.Contains(c.Stdin, "via "+brand.Product+":\n\n> "+want[i]+"\n") {
			t.Errorf("handoff %d was %q, want %q", i, c.Stdin, want[i])
		}
		if first, named := "Message from "+aliceName+" (test", "Message from "+aliceName+" via "; i == 0 && !strings.HasPrefix(c.Stdin, first) {
			t.Errorf("the first handoff was %q, want it to start %q", c.Stdin, first)
		} else if i > 0 && !strings.HasPrefix(c.Stdin, named) {
			t.Errorf("handoff %d was %q, want it to start %q", i, c.Stdin, named)
		}
	}
}

// A session of T3 whose MCP server has stopped (T3 stops an idle thread's after 30 minutes) is
// still reached, through its thread, which the daemon remembers; a restart of the daemon doesn't
// forget it.
func TestMessageForAStoppedT3SessionStillReachesItsThread(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	exe, calls := useFakeT3(t)
	a, b := newDevice(t, remote), newTimedDevice(t, remote, 300*time.Millisecond, time.Hour)
	alice, _ := a.session("aaaaaa", "")
	bob, conn := b.sessionRoute("bbbbbb", "", proto.Route{T3CLI: exe, T3Thread: "thread-bob"})
	eventually(t, "presence", func() bool { return a.seesSession(bob) && b.seesSession(alice) })

	conn.Close()
	eventually(t, "bob stopped", func() bool { return busLines(b, bob, "stopped") == 1 && !a.listsSession(bob) })
	a.send("aaaaaa", bob, "while you were away", "wake up")
	eventually(t, "the handoff", func() bool { return len(calls()) == 1 })
	if c := calls()[0]; strings.Join(c.Args, " ") != "thread send thread-bob -" || !strings.Contains(c.Stdin, "wake up") {
		t.Errorf("t3 was run as %q with %q", c.Args, c.Stdin)
	}
	// The stand-in notes its call when it starts; the message leaves the inbox when it has ended. A
	// restart before that would find the message marked Attempted and leave it to the notice, not
	// hand it over again; this test waits for the handoff to end so as not to test that case.
	eventually(t, "the first handoff to finish", func() bool { return logHas(b, `handed "while you were away"`) })

	b.restart()
	a.send("aaaaaa", bob, "and again", "still there?")
	eventually(t, "the handoff after a restart", func() bool { return len(calls()) == 2 })
	if c := calls()[1]; strings.Join(c.Args, " ") != "thread send thread-bob -" || !strings.Contains(c.Stdin, "still there?") {
		t.Errorf("t3 was run as %q with %q", c.Args, c.Stdin)
	}

	// Back, it finds nothing unread: both messages went in as turns.
	if _, err := b.restartedMCP("bbbbbb", ""); err != nil {
		t.Fatal(err)
	}
	if inbox, _ := b.unread("bbbbbb", ""); len(inbox) != 0 {
		t.Errorf("inbox: %q", inbox)
	}
}

// A session's name follows its T3 thread: a new MCP server in the same thread, with another
// Claude session ID (/clear, a restart, another account), has the name the thread had.
func TestNameFollowsTheT3Thread(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	exe, _ := useFakeT3(t)
	b := newTimedDevice(t, remote, 300*time.Millisecond, time.Hour)
	route := proto.Route{T3CLI: exe, T3Thread: "thread-bob"}
	first, conn := b.sessionRoute("bbbbbb", "claude-1", route)
	name := b.named(first)
	conn.Close()
	eventually(t, "the first to stop", func() bool { return busLines(b, first, "stopped") == 1 })

	second, _ := b.sessionRoute("cccccc", "claude-2", route)
	b.nameIs(second, name)

	// Another thread is another name.
	third, _ := b.sessionRoute("dddddd", "claude-3", proto.Route{T3CLI: exe, T3Thread: "thread-carol"})
	if other := b.named(third); other == name {
		t.Errorf("two threads share the name %s", name)
	}
}

// A session that finds its thread after it registered (the MCP server reads T3's database in the
// background) keeps its name, and from then on takes messages as turns, including one that came
// while the thread was unknown.
//
// One device (#1010): the sender is a session beside bob, as nothing here turns on where a
// message came from. deliver_repeat_test.go says why that is enough.
func TestSessionThatFindsItsThreadLaterIsHandedItsMessages(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	exe, calls := useFakeT3(t)
	b := newDevice(t, remote)
	b.session("aaaaaa", "") // the sender, on the same device
	bob, _ := b.sessionRoute("bbbbbb", "claude-bob", proto.Route{T3CLI: exe})
	name := b.named(bob)

	b.send("aaaaaa", bob, "early", "")
	eventually(t, "the message to be queued for bob", func() bool { return logHas(b, "early") })
	holds(t, "no handoff without a thread", 500*time.Millisecond, func() bool { return len(calls()) == 0 })

	r := b.do(proto.Request{Op: proto.OpRoute, Session: "bbbbbb", Route: &proto.Route{T3CLI: exe, T3Thread: "thread-bob"}})
	if r.Error != "" {
		t.Fatalf("route: %s", r.Error)
	}
	eventually(t, "the early message to be handed over", func() bool { return len(calls()) == 1 })
	b.nameIs(bob, name)
	b.send("aaaaaa", bob, "late", "")
	eventually(t, "the late message to be handed over", func() bool { return len(calls()) == 2 })
}

// Where a session can be reached is local: the thread, the T3 path and above all the messaging
// token are in state.json at most (the thread, so that a message can still find it), and never in
// the log, on the page or on the bus.
func TestRouteStaysOnTheDevice(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	exe, calls := useFakeT3(t)
	var out syncBuf
	a, b := newDevice(t, remote), newDeviceWith(t, remote, func(d *device) { d.logTo = &out })
	alice, _ := a.session("aaaaaa", "")
	const token, thread = "TOKEN-do-not-leak-0123", "thread-do-not-leak-4567"
	bob, _ := b.sessionRoute("bbbbbb", "claude-bob", proto.Route{
		T3CLI: exe, T3Thread: thread, MsgSocket: "/run/leak-socket", MsgToken: token})
	eventually(t, "presence", func() bool { return a.seesSession(bob) && b.seesSession(alice) })
	a.send("aaaaaa", bob, "hello", "there")
	b.send("bbbbbb", alice, "reply", "right back")
	eventually(t, "the handoff", func() bool { return len(calls()) == 1 })
	eventually(t, "the reply", func() bool { return logHas(a, "reply") })
	time.Sleep(time.Second) // presence and logs go out on the next syncs

	secrets := []string{token, thread, "leak-socket"}
	pg := b.page()
	_, state := pg.call("GET", "/api/state", pg.token, "")
	_, msgs := pg.call("GET", "/api/messages", pg.token, "")
	bus := git(t, remote, "log", "--all", "--format=%B")
	for what, text := range map[string]string{"the log": out.String(), "the page's state": state, "the page's messages": msgs,
		"the bus": bus, "who": mustJSON(t, b.do(proto.Request{Op: proto.OpWho})), "the daemon's events": mustJSON(t, b.do(proto.Request{Op: proto.OpLog, Limit: 100}))} {
		for _, s := range secrets {
			if strings.Contains(text, s) {
				t.Errorf("%s has %q", what, s)
			}
		}
	}
	if len(bus) == 0 {
		t.Error("the bus is empty, so the check above proved nothing")
	}
	st, err := os.ReadFile(filepath.Join(b.gitDir, brand.StateDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(st), token) {
		t.Errorf("state.json has the messaging token")
	}
	if !strings.Contains(string(st), thread) {
		t.Errorf("state.json doesn't keep the thread, so a stopped session couldn't be reached")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
