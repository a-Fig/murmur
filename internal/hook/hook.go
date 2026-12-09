// Package hook is the Claude Code hook. After each tool call and each prompt it asks the daemon
// for messages this session hasn't been told about, and adds one line per message (sender and
// subject) to the agent's context, with how many are unread; or, where the page's setting says to,
// each message whole, as its turn would read (#204). Before and after each
// tool call that could run a command it also tells the daemon, which finds the commits the call
// made (#21); after any call, it tells the daemon of a GitHub issue the call filed or closed
// (#510). Those calls and prompts tell the daemon the session is at work. At the end of a turn
// (Stop) the hook asks for what the session was told of and hasn't read, and anything that came
// during the turn, and if there is any it keeps the turn going with it, as each message's turn
// would read; if not, the session is idle (#202).
//
// The agents run it in every project, whatever repo the session works in, so it first finds the
// clone the session is in Murmur in (sessionClone), and does nothing where there is none (#422).
//
// Pi has no hooks of this kind, so Murmur's Pi extension runs this one (`mur hook --agent pi`) at
// the same moments, with a payload of Claude Code's shape whose session_id is the Pi session's
// file, and reads its answer as Claude Code would (internal/join/pi.go, #205).
//
// OpenCode has none either, and Murmur's plugin there does the same (`mur hook --agent opencode`):
// in OpenCode 2 with OpenCode's session ID, saying which sessions another session started (#431,
// #455), and in OpenCode 1 with the ID the plugin gave the MCP server for the process's sessions,
// which OpenCode 1 doesn't tell apart (#446; internal/join/opencodeplugin.go).
//
// Hermes has hooks of its own, which run in its gateway; Murmur's Hermes plugin runs this one there
// (`mur hook --agent hermes`) with Hermes' session ID, and `mur hook` first registers the session as
// `mur tool` does (internal/mcpserver, #975, #1184).
//
// It never blocks or fails the agent: any problem, including no daemon running, means it
// gives no instructions to the agent and exits 0. The time it can hold a tool call up is bounded
// by BracketTimeout. Antigravity's hook returns an event-specific JSON response.
package hook

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/client"
	"github.com/a-Fig/murmur/internal/gitx"
	"github.com/a-Fig/murmur/internal/here"
	"github.com/a-Fig/murmur/internal/proc"
	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/t3"
	"github.com/a-Fig/murmur/internal/view"
)

// input is the part of Claude Code's hook payload the hook reads.
type input struct {
	SessionID string `json:"session_id"`
	// SessionIDCamel is Grok's spelling of it, read only from Grok's hook (xai-org/grok-build,
	// docs/user-guide/10-hooks.md, read 2026-11-09). Codex uses session_id, its thread ID.
	SessionIDCamel string `json:"sessionId"`
	// Reason is, on Grok's Stop, why: "end_turn" at the end of a turn, and something else for the
	// Stop it also fires when the session closes, whose answer it ignores.
	Reason string `json:"reason"`
	// SubagentType is set where Grok runs the hook inside a subagent.
	SubagentType string `json:"subagentType"`
	// TranscriptPath is the file Claude Code keeps the session's conversation in, which also holds
	// its title.
	TranscriptPath string `json:"transcript_path"`
	Event          string `json:"hook_event_name"`
	Cwd            string `json:"cwd"`
	ToolName       string `json:"tool_name"`
	MuseTurn       string `json:"turn_id"`
	// Tools names the tools available to Muse's model on PreLLMCall.
	Tools json.RawMessage `json:"tools"`
	// ToolInput and ToolResponse are what a tool call was given and gave back, on PostToolUse. The
	// hook reads them only for a call that may have filed or closed a GitHub issue (issues.go).
	// ToolNameCamel and ToolInputCamel are Grok's spellings; it gives tool_response under Claude
	// Code's name as well as its own toolResult.
	ToolInput      json.RawMessage `json:"tool_input"`
	ToolResponse   json.RawMessage `json:"tool_response"`
	ToolNameCamel  string          `json:"toolName"`
	ToolInputCamel json.RawMessage `json:"toolInput"`
	ToolResult     json.RawMessage `json:"toolResult"`
	// ToolUseID is on PreToolUse, PostToolUse and PostToolUseFailure alike, and the same for one
	// call: it is what pairs the two ends (measured on Claude Code 2.1.312, 2026-10-29).
	ToolUseID string `json:"tool_use_id"`
	// AgentID is set on the hooks of a subagent's tool calls, which carry the parent's session_id
	// (Claude Code 2.1.312, 2026-10-29). What the hook prints for one goes to the subagent.
	AgentID string `json:"agent_id"`
	// Interrupted is Murmur's own, on a Stop from Pi's extension: the work ended without a chance
	// to go on (Escape, an error), so the hook tells the daemon the turn ended and keeps nothing
	// going. Claude Code fires no Stop then.
	Interrupted bool `json:"interrupted"`
	// Child and ParentNative are Murmur's own, from its OpenCode plugin: another session started
	// this one, whose OpenCode session ID ParentNative is (#455).
	Child        bool   `json:"child"`
	ParentNative string `json:"parent_native"`
	// Prompt is, on UserPromptSubmit, what the turn begins with (Claude Code, and Codex, whose
	// payload takes Claude Code's shape). Pi's and OpenCode's extensions send none.
	Prompt string `json:"prompt"`
	// Antigravity's camelCase payload (#650). Older versions supplied workspace paths in place of
	// cwd. At an ordinary turn end, Stop supplies NO_TOOL_CALL.
	ConversationID    string               `json:"conversationId"`
	WorkspacePaths    []string             `json:"workspacePaths"`
	LastUserInput     string               `json:"lastUserInput"`
	TerminationReason string               `json:"terminationReason"`
	InvocationNum     int                  `json:"invocationNum"`
	FullyIdle         *bool                `json:"fullyIdle"`
	ToolCall          *antigravityToolCall `json:"toolCall"`
	StepIdx           *int                 `json:"stepIdx"`
	Error             string               `json:"error"`
	toolCallCwd       string
	// Cursor's payload (cursor.go). Status is stop's: "completed" at a turn's ordinary end.
	// CursorVersion is on every event of Cursor's, which is how Claude Code's hook knows Cursor ran
	// it from Claude Code's settings.
	ConversationIDSnake string   `json:"conversation_id"`
	Status              string   `json:"status"`
	WorkspaceRoots      []string `json:"workspace_roots"`
	CursorVersion       string   `json:"cursor_version"`
	ParentToolCallID    string   `json:"parent_tool_call_id"`
}

type output struct {
	HookSpecificOutput struct {
		HookEventName     string `json:"hookEventName"`
		AdditionalContext string `json:"additionalContext"`
	} `json:"hookSpecificOutput"`
}

// stopOutput is a Stop hook's answer that keeps the turn going: Claude Code doesn't stop, and gives
// the agent reason as what to do next.
type stopOutput struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

// denyOutput is a Claude Code PreToolUse hook's answer denying a tool call (#1499).
type denyOutput struct {
	HookSpecificOutput struct {
		HookEventName            string `json:"hookEventName"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason"`
	} `json:"hookSpecificOutput"`
}

func isMurmurTool(name string) bool {
	return strings.HasPrefix(name, "mcp__"+brand.MCPServer+"__")
}

// Events the hook answers.
const (
	preTool     = "PreToolUse"
	postTool    = "PostToolUse"
	postFailure = "PostToolUseFailure"
	stop        = "Stop"
	preLLM      = "PreLLMCall"
)

// events are those the hook acts on. A failing tool call fires PostToolUseFailure, not
// PostToolUse, so a `git commit && git push` whose push failed still has its end seen.
var events = map[string]bool{preTool: true, postTool: true, postFailure: true, stop: true, "UserPromptSubmit": true, "SessionStart": true}

// NoticeTimeout bounds the hook when it only fetches notices: it runs after the call, and a daemon
// that answers slowly is not worth waiting on.
//
// NoticeTimeout and BracketTimeout are variables so that tests on a loaded machine can raise them.
var NoticeTimeout = 3 * time.Second

// BracketTimeout bounds a hook that brackets a tool call. The snapshot at the start has to be taken
// before the call runs, so PreToolUse waits for it; this is the most a call can be held up, and a
// snapshot that misses it just means no commits are credited for that call. The daemon's own limit
// on a snapshot (Options.SnapshotTimeout) is a little shorter.
var BracketTimeout = 5 * time.Second

// cannotRun are the tools that can't run a command, and so can't make a commit. The hook skips
// bracketing them: a snapshot costs git processes, and these are the commonest calls. A tool not
// named here is bracketed, which is the safe way round for one this list has never heard of.
var cannotRun = map[string]bool{
	"Read": true, "Glob": true, "Grep": true, "LS": true,
	"Edit": true, "MultiEdit": true, "Write": true, "NotebookEdit": true,
	"WebFetch": true, "WebSearch": true,
	"TodoWrite": true, "ToolSearch": true, "AskUserQuestion": true,
	"EnterPlanMode": true, "ExitPlanMode": true,
}

// claudePID is the Claude Code process this hook runs under, which Claude Code gives hooks as
// CLAUDE_PID; 0 where it isn't set. The MCP server's parent is the same process, which is how the
// daemon knows the hook's session ID is the one that server's session now has.
func claudePID() int {
	pid, err := strconv.Atoi(os.Getenv("CLAUDE_PID"))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

func normalizeGrok(in *input) {
	if in.SessionID == "" {
		in.SessionID = in.SessionIDCamel
	}
	if in.ToolName == "" {
		in.ToolName = in.ToolNameCamel
	}
	if rawEmpty(in.ToolInput) {
		in.ToolInput = in.ToolInputCamel
	}
	if rawEmpty(in.ToolResponse) {
		in.ToolResponse = in.ToolResult
	}
}

func rawEmpty(b json.RawMessage) bool {
	s := strings.TrimSpace(string(b))
	return s == "" || s == "null"
}

// bracketOp is the daemon op that tells it about the call this event is the start or end of, or ""
// if the event isn't one, or the call is of a tool that can't commit.
func bracketOp(in input) string {
	if in.ToolUseID == "" || cannotRun[in.ToolName] {
		return ""
	}
	switch in.Event {
	case preTool:
		return proto.OpToolStart
	case postTool, postFailure:
		return proto.OpToolEnd
	}
	return ""
}

// findClone is the git common dir of the repository the hook runs in. It is read from the
// repository's files where it can be (gitx.Discover): a git process here would add a tenth of a
// second or more to every tool call on Windows. Git is asked where it can't.
func findClone(ctx context.Context, cwd string) (string, error) {
	if _, common, ok := gitx.Discover(cwd); ok {
		return common, nil
	}
	return client.FindGitDir(ctx, cwd)
}

// sessionClone is the git common dir of the clone the hook's session is in Murmur in, which names
// its daemon; "" where there is none, and the hook does nothing. placed says it came from the
// session's own record, and so may not be the repository the hook runs in.
//
// The session's MCP server publishes where it is (package here), and `mur join -C` can have moved
// it to a clone the session doesn't work in (#200), so the working directory doesn't say. The
// record is found by the agent's process: Claude Code's CLAUDE_PID, or for another agent the
// nearest of the hook's ancestors that started a server (ownRecord). It settles it with no git
// process and no daemon asked: its clone, or nothing for a server outside any repository, which is
// every tool call in a folder that isn't one. A server in a repo that hasn't joined names its
// clone, and the hook stops at the daemon that isn't there.
//
// Where no record is surely the session's, the working directory answers, as it did before #422:
// no directory for records, a server from before they were written or one that isn't running, or
// a process whose sessions can't be told apart. Pi's extension and OpenCode's plugin run the hook
// only in a clone their user joined, by its working directory.
func sessionClone(ctx context.Context, agent string, in input, who proto.Request) (gitDir string, placed bool) {
	if !byExtension(agent) {
		if dir, err := here.DefaultDir(); err == nil {
			pids := who.Ancestors
			if agent == "" {
				pids = nil
				if who.ClientPID != 0 {
					pids = []int{who.ClientPID}
				}
			}
			if rec, ok := ownRecord(agent, in.SessionID, os.Getenv(t3.ThreadEnv), here.Of(dir, pids)); ok {
				return rec.GitDir, true
			}
		}
	}
	gitDir, err := findClone(ctx, in.Cwd)
	if err != nil {
		return "", false
	}
	return gitDir, false
}

// ownRecord picks the hook's session from the records of the nearest ancestor with live servers.
//
// Claude Code names its own process (CLAUDE_PID), which runs one session, so its one record is the
// session's. Another agent's hook has only its ancestors to go by, and a record found among them
// doesn't say whose it is. The nearest may be the process of an agent that started this one (a
// Codex run from Claude Code's shell, whose own server has published nothing); or the agent's own
// process with several sessions, each with a server (Codex's app server, in T3 and outside it), of
// which this session's hasn't published. Taking such a record would send the hook to the wrong
// clone's daemon, where it could be taken for the record's session and given its messages
// (internal/daemon, agentHookSessionsLocked), or stop it where that session is in no repository.
// Matching the agent and the native or T3 thread ID identifies the record even in a shared client.
func ownRecord(agent, native, t3Thread string, recs []here.Session) (here.Session, bool) {
	if agent == "" {
		if len(recs) == 1 {
			return recs[0], true
		}
		return here.Session{}, false
	}
	var nativeRec, threadRec here.Session
	var nativeMatches, threadMatches int
	for _, r := range recs {
		if r.Agent != "" && r.Agent != agent && !strings.HasPrefix(r.Agent, agent+" ") {
			continue
		}
		if native != "" && r.Native == native {
			nativeRec, nativeMatches = r, nativeMatches+1
		}
		if t3Thread != "" && r.T3Thread == t3Thread && (r.Native == "" || r.Native == native) {
			threadRec, threadMatches = r, threadMatches+1
		}
	}
	if nativeMatches == 1 {
		return nativeRec, true
	}
	if threadMatches == 1 {
		return threadRec, true
	}
	// Each agy or kiro-cli V3 client process runs one conversation and starts its own MCP server,
	// as a Cursor process does outside T3 (a server takes Cursor's conversation from the hook a
	// moment after it runs: cursor.go). Only accept the sole record for that PID with neither ID
	// known and the agent's label. The label rules out a parent Claude Code or Codex whose record
	// was the nearest one.
	if (agent == Antigravity || agent == Cursor || agent == Kiro) && len(recs) == 1 {
		r := recs[0]
		if r.Native == "" && r.T3Thread == "" && (r.Agent == agent || strings.HasPrefix(r.Agent, agent+" ")) {
			return r, true
		}
	}
	return here.Session{}, false
}

// Run reads a hook payload from stdin and writes the hook's answer, if any, to stdout. It is
// Claude Code's hook.
func Run(stdin io.Reader, stdout io.Writer) { RunFor("", stdin, stdout) }

// Agents other than Claude Code that join installs the hook in, by the name their hook's command
// line gives (`mur hook codex`). Their hooks take Claude Code's payload and answers, Grok's with
// some fields of its own (#225) and Muse's with side sessions of its own (muse.go, #461), except
// Antigravity's and Cursor's, which have their own (antigravity.go, cursor.go). Pi's is
// run by Murmur's own extension, which gives the session's file for its ID (#205), and OpenCode's
// by Murmur's plugin, with OpenCode's session ID (#431).
const (
	Codex       = "codex"
	Grok        = "grok"
	Pi          = "pi"
	OpenCode    = "opencode"
	Antigravity = "antigravity"
	Muse        = "muse"
	Cursor      = "cursor"
	Kiro        = "kiro"
	Hermes      = "hermes"
)

// HermesNative is the Native a Hermes session is registered and named by: `mur tool` and this hook
// key it by Hermes' own session ID.
func HermesNative(sessionID string) string { return "hermes:" + sessionID }

// KnownAgent says RunFor knows the agent named: "" (Claude Code), codex, grok, pi, opencode,
// antigravity, muse, cursor, kiro or hermes.
func KnownAgent(agent string) bool {
	return agent == "" || agent == Codex || agent == Grok || agent == Pi || agent == OpenCode || agent == Antigravity || agent == Muse ||
		agent == Cursor || agent == Kiro || agent == Hermes
}

// byExtension says agent's hook is run by code of Murmur's inside the agent, not by the agent's
// own hooks: Pi's extension and OpenCode's and Hermes' plugins. Their payload names the session by
// the ID it registered with (Hermes' as HermesNative makes it), and may say the work was
// interrupted.
func byExtension(agent string) bool { return agent == Pi || agent == OpenCode || agent == Hermes }

// RunFor is Run for agent, "" for Claude Code. It does nothing for an agent it doesn't know, rather
// than take another agent's hook for Claude Code's. Claude Code's hook sends its transcript.
func RunFor(agent string, stdin io.Reader, stdout io.Writer) { RunForEvent(agent, "", stdin, stdout) }

// RunForEvent is RunFor with the event its command line names. Antigravity's and Cursor's hooks
// answer every event with a JSON object.
func RunForEvent(agent, event string, stdin io.Reader, stdout io.Writer) {
	if stdout == nil {
		stdout = io.Discard
	}
	if agent == Antigravity || agent == Cursor {
		w := &written{w: stdout}
		stdout = w
		defer func() {
			if !w.any {
				answer := "{}\n"
				if event == preTool {
					// Antigravity delegates to its next hook or default policy on "allow".
					answer = "{\"decision\":\"allow\"}\n"
				}
				io.WriteString(w.w, answer)
			}
		}()
	}
	defer func() { recover() }()
	if !KnownAgent(agent) || stdin == nil {
		return
	}
	var in input
	if err := json.NewDecoder(io.LimitReader(stdin, 1<<20)).Decode(&in); err != nil {
		return
	}
	if agent == Grok {
		normalizeGrok(&in)
	}
	if agent == Antigravity && !fromAntigravity(&in, event) {
		return
	}
	if agent == "" && in.CursorVersion != "" {
		return // Cursor running Claude Code's hooks (cursor.go): its own hook speaks for the session
	}
	if agent == Cursor && !fromCursor(&in) {
		return
	}
	if agent == Muse {
		if museSideSession(in) {
			return
		}
		fillUserDirs()
	}
	musePreLLM := agent == Muse && in.Event == preLLM
	museInterrupted := agent == Muse && (in.Event == "Interrupt" || in.Event == "StopFailure")
	if in.SessionID == "" || !events[in.Event] && !musePreLLM && !museInterrupted {
		return
	}
	if !byExtension(agent) {
		in.Interrupted = museInterrupted // other agents set this only in Murmur's extensions
	}
	if agent != OpenCode {
		in.Child, in.ParentNative = false, ""
	}
	who := identify(agent, in)
	if musePreLLM || agent == Muse && in.Event == "UserPromptSubmit" || museInterrupted {
		who.MuseTurn = in.MuseTurn
	}
	if agent == Cursor {
		nameServer(in, who.Ancestors)
	}
	if in.Event == stop || museInterrupted {
		if museInterrupted && who.MuseTurn == "" {
			return // an asynchronous end must name the turn it ended
		}
		turnEnd(agent, in, who, stdout)
		return
	}
	// A Claude Code Agent subagent shares its parent's MCP server, so PreToolUse is where Murmur
	// stops its Murmur tool calls when subagents are kept off (#1499).
	if agent == "" && in.Event == preTool && in.AgentID != "" && isMurmurTool(in.ToolName) {
		checkSubagentTool(in, who, stdout)
		return
	}
	var op string
	if agent == "" || agent == Pi || agent == Hermes || agent == Antigravity && in.ToolName == antigravityCommand {
		// Pi's extension and Hermes' plugin give a tool_use_id only for a shell call, the one kind
		// of call they bracket.
		op = bracketOp(in)
	}
	// Neither PreToolUse nor PostToolUseFailure gives notices: the next PostToolUse or prompt
	// does. Antigravity receives its notices in PreInvocation. Kiro 3.4.0 discards PostToolUse
	// command stdout/stderr, so skip fetching notices on PostToolUse there to avoid losing messages.
	wantNotices := in.Event != preTool && in.Event != postFailure && (agent != Antigravity || in.Event != postTool) && (agent != Kiro || in.Event != postTool)
	if !wantNotices && op == "" {
		return
	}
	timeout := NoticeTimeout
	if op != "" {
		timeout = BracketTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	gitDir, placed := sessionClone(ctx, agent, in, who)
	if gitDir == "" {
		return
	}
	c, err := client.Connect(ctx, gitDir, false)
	if err != nil {
		return
	}
	if musePreLLM {
		// A peer message starts without UserPromptSubmit. Record the turn without taking notices
		// that Muse might not print from this event.
		who.Op = proto.OpTurnStart
		c.Do(ctx, who)
		return
	}
	// A bracket names the repository the call ran in, which the daemon watches only if it is its
	// own: a session moved into this clone works in another, and its commits there aren't credited.
	callDir, callCwd := gitDir, in.Cwd
	if op != "" {
		if agent == Antigravity && in.toolCallCwd != "" {
			callCwd = in.toolCallCwd
		}
		if placed || callCwd != in.Cwd {
			callDir, _ = findClone(ctx, callCwd)
		}
	}
	// The end of a call is sent alongside the notices request. The daemon answers it at once and
	// finds the call's commits after, so neither holds up the notices or the agent.
	var wg sync.WaitGroup
	if op != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { recover() }()
			r := who
			r.Op, r.ToolUseID, r.Cwd, r.GitDir = op, in.ToolUseID, callCwd, callDir
			c.Do(ctx, r)
		}()
	}
	var resp proto.Response
	if wantNotices {
		nctx, ncancel := context.WithTimeout(ctx, NoticeTimeout)
		r := who
		r.Op, r.Whole = proto.OpNotices, true
		if in.Event == "UserPromptSubmit" {
			// What the turn began with, so a message handed over as a turn is marked read once
			// the turn holding it starts (#611).
			r.Prompt = promptStart(in.Prompt)
		}
		if agent == "" {
			r.Transcript = in.TranscriptPath
		}
		if in.Event == postTool {
			r.Issues = issuesOf(in)
		}
		resp, err = c.Do(nctx, r)
		ncancel()
	}
	wg.Wait()
	if !wantNotices || err != nil {
		return
	}
	inbox := view.InboxTool
	switch agent {
	case Antigravity:
		inbox = view.AntigravityInboxTool
	case Cursor:
		inbox = view.CursorInboxTool
	case Kiro:
		inbox = view.KiroInboxTool
	case Hermes:
		inbox = view.HermesInboxTool
	}
	text := view.HookWithInbox(resp.Read, resp.Messages, resp.Unread, inbox)
	if text == "" {
		return
	}
	if agent == Antigravity {
		json.NewEncoder(stdout).Encode(antigravitySteps(text))
		return
	}
	if agent == Cursor {
		json.NewEncoder(stdout).Encode(cursorAnswer{AdditionalContext: text})
		return
	}
	if agent == Kiro {
		// Kiro 3.4.0 injects raw stdout on UserPromptSubmit / SessionStart directly into the turn.
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		io.WriteString(stdout, text)
		return
	}
	var out output
	out.HookSpecificOutput.HookEventName = in.Event
	out.HookSpecificOutput.AdditionalContext = text
	json.NewEncoder(stdout).Encode(out)
}

// checkSubagentTool asks the daemon whether subagents may use Murmur here, and denies a Claude
// Code Agent subagent's Murmur tool call unless the daemon explicitly confirms both switches are
// on (#1499). It fails closed when clone resolution, daemon connection, or the RPC fails so the
// parent's MCP server cannot auto-start the daemon or run the call under the parent's identity
// while subagents are off (or before the repo policy has synced).
func checkSubagentTool(in input, who proto.Request, stdout io.Writer) {
	deny := func(reason string) {
		var out denyOutput
		out.HookSpecificOutput.HookEventName = preTool
		out.HookSpecificOutput.PermissionDecision = "deny"
		out.HookSpecificOutput.PermissionDecisionReason = reason
		json.NewEncoder(stdout).Encode(out)
	}
	fallback := brand.Product + " could not verify whether subagents are allowed right now (the daemon may be starting or syncing). Try again in a moment, or report back to your parent session."
	ctx, cancel := context.WithTimeout(context.Background(), NoticeTimeout)
	defer cancel()
	gitDir, _ := sessionClone(ctx, "", in, who)
	if gitDir == "" {
		deny(fallback)
		return
	}
	c, err := client.Connect(ctx, gitDir, false)
	if err != nil {
		deny(fallback)
		return
	}
	resp, err := c.Do(ctx, proto.Request{Op: proto.OpSubagents, Subagent: true})
	if err != nil || !resp.OK {
		deny(fallback)
		return
	}
	if resp.SubagentsAllowed {
		return
	}
	deny(cmp.Or(resp.Note,
		"Subagents are off on "+brand.Product+". Report back to your parent session instead; do not keep trying to use "+brand.Product+"."))
}

// turnEnd tells the daemon the turn ended, and keeps it going with the messages the daemon gives
// back, if any, unless it was interrupted: then the daemon gives none back. They are read once
// the daemon answers: a hook that gave up waiting (NoticeTimeout) just before the answer came loses
// them, the risk #204's whole messages take too.
func turnEnd(agent string, in input, who proto.Request, stdout io.Writer) {
	ctx, cancel := context.WithTimeout(context.Background(), NoticeTimeout)
	defer cancel()
	gitDir, _ := sessionClone(ctx, agent, in, who)
	if gitDir == "" {
		return
	}
	c, err := client.Connect(ctx, gitDir, false)
	if err != nil {
		return
	}
	// Grok's Stop at the session's close can't keep anything going, nor can Pi's or OpenCode's after
	// Escape or an error: the messages are left to be handed over as a turn, as after a turn the user interrupted.
	// Hermes' plugin keeps nothing going either: it would have to put the messages in with
	// inject_message, which Hermes may refuse after the daemon has marked them all read. Left in the
	// inbox, they go to the idle session through the plugin's socket, where a refusal loses the one
	// message the socket took, and the socket closes, so the rest wait (#1184).
	who.Op, who.Continues = proto.OpTurnEnd, (in.Reason == "" || in.Reason == "end_turn") && !in.Interrupted && agent != Hermes
	resp, err := c.Do(ctx, who)
	if err != nil || len(resp.Read) == 0 || !who.Continues {
		return
	}
	if agent == Cursor {
		json.NewEncoder(stdout).Encode(cursorAnswer{FollowupMessage: view.Hook(resp.Read, nil, 0)})
		return
	}
	decision := "block"
	if agent == Antigravity {
		decision = "continue" // its word for not stopping
	}
	json.NewEncoder(stdout).Encode(stopOutput{Decision: decision, Reason: view.Hook(resp.Read, nil, 0)})
}

// identify is what every request of the hook carries to say whose it is: the conversation's ID and,
// for Claude Code, its process (CLAUDE_PID); for another agent, the agent's name and the hook's
// ancestors, among which is the agent's process (proc.Ancestors).
func identify(agent string, in input) proto.Request {
	if byExtension(agent) {
		// The session is named by its file (Pi) or its session ID (OpenCode), which its MCP server
		// registered with too, never by a Claude Code ID or process: a Pi started from a Claude Code
		// session's shell inherits that session's CLAUDE_PID. Nothing of theirs is a transcript of
		// Claude Code's form. Pi's extension brackets a shell call with a tool_use_id of its own; no
		// OpenCode call is bracketed, so its commits aren't credited to it.
		if agent == Hermes {
			return proto.Request{Native: HermesNative(in.SessionID)}
		}
		return proto.Request{Native: in.SessionID, Child: in.Child, ParentNative: in.ParentNative}
	}
	r := proto.Request{ClaudeSession: in.SessionID, Subagent: in.AgentID != "" || in.SubagentType != ""}
	if agent == "" {
		r.ClientPID = claudePID()
	} else {
		anc := proc.Ancestors(os.Getppid(), maxAncestors)
		if agent == Kiro {
			anc = kiroHookAncestors(anc, func(pid int) (string, string, bool) {
				exe, err := proc.Exe(pid)
				return exe, procComm(pid), err == nil
			})
		}
		r.Agent, r.Ancestors = agent, anc
	}
	return r
}

// kiroHookAncestors scopes a Kiro hook's ancestor list to the hook's own Kiro client process so a
// nested kiro-cli started from an outer Kiro session's shell can never reach the outer Kiro's
// client PID (#910). Walking outward through any immediate hook shells:
//   - If node sits directly under kiro-cli, only that node PID is returned.
//   - If kiro-cli appears without node below it, stop at that kiro-cli (pids[:i+1]).
//   - On any other non-shell process (e.g. a renamed inner launcher), stop at pids[:i+1] so
//     nothing above it can match an outer Kiro session.
//   - On an unidentified PID, stop at pids[:i+1] (or pids[:2] if the immediate parent at i==0
//     couldn't be read, so an unreadable hook shell can still reach its direct client at pids[1]
//     without ever reaching an outer Kiro client at depth >= 3).
func kiroHookAncestors(pids []int, exeAt func(pid int) (exe, comm string, ok bool)) []int {
	nameOf := func(pid int) (string, bool) {
		exe, comm, ok := exeAt(pid)
		if ok {
			if n := exeBaseName(exe); n != "" {
				return n, true
			}
		}
		if comm != "" {
			return comm, true
		}
		return "", false
	}
	for i, pid := range pids {
		name, known := nameOf(pid)
		if !known {
			if i == 0 && len(pids) >= 2 {
				return pids[:2]
			}
			return pids[:i+1]
		}
		if name == "node" && i+1 < len(pids) {
			if next, ok := nameOf(pids[i+1]); ok && next == "kiro-cli" {
				return []int{pid}
			}
		}
		if name == "kiro-cli" {
			return pids[:i+1]
		}
		if !isHookShell(name) {
			return pids[:i+1]
		}
	}
	return pids
}

func isHookShell(name string) bool {
	switch name {
	case "cmd", "sh", "bash", "zsh", "dash", "ash", "ksh", "fish", "pwsh", "powershell":
		return true
	}
	return false
}

func exeBaseName(exe string) string {
	exe = strings.TrimSuffix(exe, " (deleted)")
	if i := strings.LastIndexAny(exe, `/\`); i >= 0 {
		exe = exe[i+1:]
	}
	return strings.TrimSuffix(strings.ToLower(exe), ".exe")
}

func procComm(pid int) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// maxAncestors bounds how far up identify looks: the agent is the hook's grandparent where it runs
// the hook through a shell, and a wrapper or two (a login shell, T3's launcher) may come between.
const maxAncestors = 6

// promptStart is the start of a prompt, proto.MaxPrompt bytes at most, cut at a character's start.
func promptStart(p string) string {
	if len(p) <= proto.MaxPrompt {
		return p
	}
	cut := proto.MaxPrompt
	for cut > 0 && !utf8.RuneStart(p[cut]) {
		cut--
	}
	return p[:cut]
}
