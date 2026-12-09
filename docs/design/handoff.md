# Handing a message to each client

How the daemon gets a message into each client, once [delivery](delivery.md) has decided to hand it
over.

## T3 Code

- **Finding the thread** (#56, #886). Claude Code's and Antigravity's MCP servers take the thread
  from `T3CODE_THREAD_ID` ([session names](session-names.md#one-address-per-t3-thread)). Every
  other server, and one that didn't get the variable (Antigravity under older T3, where the daemon
  resolves the hook's `conversationId`), looks the provider's session up in T3's database.
  - The file is `statev2.sqlite` in T3's data directory (`T3CODE_HOME`, the directory the CLI's
    `bin` is in, or `~/.t3`), table `orchestration_v2_projection_provider_threads`.
    `payload_json.nativeThreadRef.nativeId` is the Claude Code session ID or Codex thread ID,
    beside `thread_id` (T3 0.1.x).
  - The ID comes from the hook or `CLAUDE_CODE_SESSION_ID` (Claude Code), or a tool call's
    `_meta.threadId` (Codex).
  - The lookup only reads, in SQLite's read-only mode, never immutable (that ignores the
    write-ahead log and misses the newest threads). It waits at most 1.5 s on a lock and 4 s in
    all. Any trouble leaves the session as it was.
- **SQLite in Go.** The reader is `modernc.org/sqlite`, so `mur` stays one binary built without a C
  compiler. It added about 6 MB to the Windows binary. `ncruces/go-sqlite3` (WebAssembly) added
  more.
- **The session is its thread**, so its name survives account switches, `/clear` and restarts
  ([session names](session-names.md)). The daemon keeps the thread, the CLI's path and T3's data
  directory per session in `state.json`, so a message still finds its thread after T3 stops the
  session's MCP server. These, the messaging token and the socket's address stay on the device:
  never on the bus, the page or the log.
- **When T3 restarts a thread's MCP server**, the new session takes the thread's route and the
  old one's unread messages, in arrival order.
  - A message for everyone that arrives before the new session finds its thread goes through the
    old session only (#70). The daemon remembers, by event ID, what it handed each thread in the
    last 30 minutes (up to 200 a thread, in memory). A daemon restart forgets this.
  - If the new session registers before the daemon sees the old connection close, the old one keeps
    its route, so both can be taken for a handoff at once (#99). The daemon tracks what is on its
    way into each thread. The second copy waits, and the hook leaves it alone. It is dropped once
    the first is handed over, and goes in if that handoff failed.
  - Moving the route as soon as the drop is seen can strand a message to the old session's name, so
    it isn't done.
- **Codex under T3** gets its thread from `_meta.threadId`. Its MCP servers start with a bare
  environment, and Codex silently drops a name its own environment lacks
  (`create_env_for_mcp_server` in `codex-rs/rmcp-client`). So Codex's config must forward
  `T3CODE_CLI_PATH` (`env_vars`), which `mur join` writes with `CODEX_HOME` (#88). Without it the
  server doesn't know it is in T3, and the session gets notices only. An older join's config gets
  the new names at the next `mur join`.
  - T3's headless server (`t3 serve`) sets no `T3CODE_CLI_PATH` and gives `T3CODE_THREAD_ID` only
    to commands Codex runs. So join also forwards `T3CODE_HOME`. With that set, no command line and no agent
    above, the server takes Codex's parent only if it is `t3`. npm's `codex` runs the native one under
    `node`, so the guesses the Claude Code case makes would take a `codex` tmux started in a
    thread's shell for the thread (#802).
  - Notices only: a `t3` installed from npm (it runs Codex under `node`), and a `t3 serve` that is
    pid 1 (`proc.Exe` can't read pid 1).
- **A thread that is idle** (#87). T3 stops an idle thread's provider process, and Murmur's MCP
  server with it, after about 30 minutes. This is the normal case, and the thread most worth waking.
  - Its route is kept in `state.json` (`T3Routes`) as long as its inbox is: 24 hours from the stop.
    The daemon stays up while it holds one. A route counts only if the wake setting would let a
    message through.
  - With no session live and no page open, the daemon polls every 30 s (about 2,900 `ls-remote`
    calls a day), so a sleeping thread wakes up to 30 s late. It still pushes presence every 2
    minutes. `mur join --leave` and `mur stop` end this.
  - A sender is told the thread is idle and the message wakes it, or that the wake setting won't
    let it (#669).
  - If the command line takes the conversation over at that session's address, the stored route is
    cleared (#873): messages wait in the inbox rather than waking an old T3 thread whose
    conversation may have changed. T3 registering again restores the route.
- **An official status interface** (#1016). T3 0.1.9 has `t3 thread show --json <thread>`
  (`status`, `activeRunId`, `settled`, `archived`, `parentThreadId`, `model`). Murmur still reads
  the database: the command costs a process start per thread on every 5-second read and needs T3's
  server running. Nobody has checked whether `activeRunId` agrees with the runs table on a run T3
  left queued (#607).
  - `internal/t3db/drift_test.go` shows what each reader does when T3 changes its tables. A read it
    can't make is an error, never a wrong answer, and the daemon takes a failed read as saying
    nothing.

## Claude Code outside T3: the messaging socket

Claude Code sets `CLAUDE_CODE_MESSAGING_SOCKET` (a unix socket, a named pipe on Windows) and
`CLAUDE_CODE_MESSAGING_TOKEN` in every child process. The MCP server passes both to its daemon.
The protocol (seen on 2.1.312) is JSON lines: an auth line `{"type":"auth","token":...}`, then
`{"type":"user","message":{"role":"user","content":...}}`.

- The socket answers nothing. Murmur knows a message was written, not that the session took it.
- The token dies with the session's process, so the socket is used only while the session's MCP
  server is connected. An idle T3 thread can't be woken this way.
- Inside T3 the socket is T3's, and Murmur never writes to it.

Claude Code adds a fixed note of about 135 tokens (2.1.316) to every socket message, saying it came
from another Claude session. It repeats Murmur's header and is wrong for a person writing from the
page. Murmur can't remove it: the socket is the only way to start a turn in an idle Claude Code
session outside T3. anthropics/claude-code#94383 asks for it to be shortened or optional, and
Murmur's case is added there (Tyler, 2026-11-13). A turn through T3 carries no such note.

## Pi's extension

#205. Pi has no hooks of Claude Code's kind, so the extension `mur join` writes
(`extensions/murmur.ts`) does the delivery (#202). The daemon only names a Pi session by its file.

The extension runs `mur hook --agent pi` at these moments:

- `before_agent_start`: a run starts.
- `tool_result`: after each tool call. The notice goes in as a message with `deliverAs: "steer"`,
  after the tool calls and before the next model request.
- `agent_before_settle`: the work ends. A `custom_message` with `continue: true` keeps it going, as
  a blocking Stop does.

Unlike Claude Code, Pi says when the work ended with no chance to go on (an error, or Escape). The
daemon then takes the session as idle and hands over what is unread as a turn.

The extension also opens a socket that takes Claude Code's messaging-socket lines, so the daemon
hands an idle Pi session a turn as it does Claude Code. Pi takes it with `triggerTurn`, or a busy
one with `deliverAs: "followUp"` when it finishes. What Murmur says is a custom message in the
user's role, never `sendUserMessage`, which Pi treats as the user's typing.

- **Only where joined.** The extension is in every Pi session, but runs the hook and opens the
  socket only in a clone the user joined: elsewhere each tool call would wait about 0.1 s on a
  Murmur process. It looks for consent at session start, then each second and at each prompt and
  tool call until it is there, since a user usually joins from inside a running session.
- **Updates.** An update doesn't re-run `mur join`, so Pi's MCP server rewrites an extension an
  older binary wrote. Pi reads extensions at session start, so the first session after an update
  still has the old one.
- **Pi in T3 Code** (#462) needs nothing added. T3 starts `pi --mode rpc`, which loads the
  extension. Pi gives its MCP servers T3's `T3CODE_CLI_PATH`, and T3 records the session's file as
  the thread's native ID. Tried only against a stand-in for T3. T3's Pi adapter has no case for
  Pi's `custom_message` (T3 0.1.x), so the notice and end-of-work message likely reach the model
  without showing in the thread.
- **Commits** (#868). The extension runs the hook's `PreToolUse` from Pi's `tool_call` event before
  a `bash` or `powershell` call, and `PostToolUse` after, paired by `toolCallId`. The daemon
  credits the session with commits made between, as for Claude Code. Other calls aren't bracketed.
  This costs one more `mur hook` before each shell call.
- **A move to another file** (`/new`, `/fork`, `/resume`, #1145). The extension tells the new MCP
  server which file the session left. The session keeps its address and inbox, and a message to its
  old name still reaches it
  ([session names](session-names.md#when-a-session-stays-the-same-session)).
- **Not covered:** a session without a file (`--no-session`) gets turns but no notices and no
  commit credit, as the hook has no ID to name it by.

## Hermes' plugin

#1184. Hermes has no hooks of Claude Code's kind, so Murmur's plugin
([Hermes](clients.md#hermes-beta)) runs `mur hook --agent hermes` from Hermes' plugin hooks, only in
a clone the user joined (checked as Pi's extension does).

- **The moments.**
  - `pre_llm_call` is UserPromptSubmit: the notice goes into the turn's user message.
  - `transform_tool_result` is PostToolUse: the notice goes after the tool's result under a
    `[Murmur]` line. It is the one way into a running turn Hermes gives a plugin (`agent.steer`
    isn't one).
  - `pre_tool_call` and `transform_tool_result` bracket a `terminal` call, for commit credit.
  - The plugin fires Stop at every turn's end, so a session is at work from the first prompt the
    hook sees, before any Stop. A Claude Code session isn't (#1259).
- **A turn's end keeps nothing going.** `on_session_end` is Stop, but Hermes could refuse
  what `ctx.inject_message` is given after the daemon has marked it read. So it stays in the inbox, and the
  daemon hands it over through the socket once the session is idle, as a turn just after.
- **A turn when idle.** Once the plugin has the session's key, it opens a socket that takes Claude
  Code's messaging-socket lines (a named pipe on Windows) and puts each message in with
  `inject_message`, which starts a turn in an idle session.
  - This needs `plugins.entries.murmur.allow_gateway_injection`, which join sets. Without it the
    plugin opens no socket, and the session gets notices only.
  - The plugin reads the grant from Hermes' `_gateway_injection_allowed` (hermes-agent 8da31006). A
    Hermes without that check gets a socket either way, and refuses the first message.
- **Each message is answered** (#1258). The socket replies `{"type":"accepted"}` once
  `inject_message` took the message, else `{"type":"refused"}`.
  - The daemon takes a message out of the inbox only on "accepted". `inject_message` only schedules
    the turn, so the answer comes in milliseconds; the daemon waits 15 seconds
    (`msgsock.SendAwaiting`).
  - A refused message stays in the inbox and the daemon ends the session at once. The message goes
    in through the next socket the plugin opens, or as a notice.
  - No answer, or one the daemon doesn't know, means the turn may have gone in, so the message is
    left to the hook's notices, as for a failed write.
  - Why: taking a message out once the write returned lost messages. While an ACP session closed,
    two or more writes could land before Hermes' first refusal.
- **Old plugins.** A plugin announces replies with `MURMUR_HERMES_SOCKET_REPLIES` in the hook's
  environment, which the route carries as `msgReplies`. The daemon waits for an answer only then.
  `mur` rewrites the plugin on update, but a gateway keeps the plugin it loaded until
  `hermes gateway restart`. A plugin from before loses the first message Hermes refuses, and closes
  its socket, so the rest wait. A newer plugin with an older daemon writes its answer to a
  connection the daemon has already closed, which it ignores.
- **Registration.** The hook registers the session at a turn's start and end, and whenever the
  plugin has a socket the daemon hasn't been told of, so the daemon knows the socket before the
  session calls a tool.
- **How long it stays.** From outside a hook, `inject_message` needs the session's key, which the
  plugin keeps from the hooks. A oneshot session's key was refused once it closed; an ACP
  session's still took a turn after its client went. The plugin closes the socket when the session
  finalizes or is deleted, or Hermes refuses a turn. The daemon holds the session while its socket
  answers and it hasn't been idle for 8 hours (`socketHeld`).
- **Not covered.**
  - A turn Hermes accepted and then failed to run ("accepted" means only that `inject_message`
    scheduled it).
  - A Stop that never comes (the hook timed out after 25 seconds, or Hermes skipped
    `on_session_end`): the session stays at work until its next turn ends, with notices meanwhile.
  - A session whose ACP client went without Hermes finalizing it stays live, and a message to it
    starts a turn nobody watches.
  - How a real model reads a notice after a tool's result. OpenCode's model refused one appended to
    a file it had read.

## Codex and OpenCode 2 outside T3: their command lines

#135. Each has a command that does what `t3 thread send` does, so the daemon runs it. Without it
they get a message only through `inbox` (and Codex a notice, where its hook runs).

- **Codex:** `codex queue --thread <thread> --message <text>`, with the session's `CODEX_HOME`. An
  open thread takes it as its next turn. Codex's hook marks a busy session, which gets the notice
  and its turn's end instead.
- **OpenCode 2:** `opencode api session.prompt --param sessionID=<session>` with
  `{"text": ..., "delivery": "queue"}`.
  - It asks the background server every OpenCode 2 client on the machine shares. The daemon sets
    the `XDG_STATE_HOME` the session's server registered under (#486), because the command looks
    for the server there and the daemon's own may be another session's.
  - `"queue"` waits behind a running turn. The default, `"steer"`, goes into it.
  - `session.synthetic` also starts a turn, but the terminal UI then hides what was asked, so it
    isn't used.
  - OpenCode's plugin runs the hook (#431), so a busy session gets the notice, as Codex does.
- **Which program.** The one that started the session's MCP server, if it is a `codex` or an
  `opencode`. Neither command takes the text on standard input, so it goes on the command line. The
  name on `PATH` won't do: on Windows it is npm's `.cmd` shim, which can't carry a newline. On
  Windows a message whose command line would pass 32,767 characters stays in the inbox.
- **Only while the session's MCP server is connected**, as for the socket. Connected doesn't mean
  watched: Codex's background app server kept a thread and its MCP server after its terminal
  closed, and a queued message ran a turn there with no window open. The wake setting limits that,
  as for an idle T3 thread.
- **OpenCode's shared server only**, the one registered in `service.json` in OpenCode's state
  directory. `opencode api` would start the shared server to ask about a private server's session,
  so a private server's session is left to the inbox. OpenCode 1 has no `api` command; its plugin
  opens a socket instead, as Pi's extension does ([clients](clients.md), "OpenCode 1's plugin").
- **A failure** is handled as `t3 thread send`'s is. A Codex session has no way in until it has
  called a Murmur tool, which is how its server learns the thread.
- **On the command line** the text is visible for the second or so the command runs, to the
  machine's other users (`/proc/<pid>/cmdline` on Linux) and to process auditing. Every other way in
  uses a pipe or a socket. OpenCode's HTTP API and Codex's app server (`thread/queue/add`) would
  avoid this and the Windows length limit, at the cost of relying on more of each client's insides.
- **Whoever runs the client.** Any session whose MCP server a `codex` started can be handed a turn
  its driver didn't start, within the wake setting (the desktop app, `codex exec`, a thread driven
  through `codex app-server`). Not tried. Codex's own subagents are off the mesh
  ([delegates](delegates.md)).
- **Not covered** (#446):
  - Grok outside T3.
  - A T3 Codex session whose config doesn't forward `T3CODE_CLI_PATH` reads as outside T3.
  - T3's headless server (`t3 serve`) sets no `T3CODE_CLI_PATH`. A Claude Code or Antigravity thread
    there is known by `T3CODE_THREAD_ID` and reached through the `t3` that runs it (its parent, else
    the one on PATH). With none found, Claude Code gets no messaging socket, which starts no turn
    under T3. A client whose parent is some other program (tmux, an editor) only inherited the
    variable and keeps its own route (#780, #886).
  - OpenCode has one MCP process per directory, with the environment of whoever started the shared
    server. A T3 thread on a server a terminal started reads as outside T3, and the other way round
    (not tried).
  - Codex's desktop app wasn't looked at. Only Windows was tried with the real programs.

## Muse Code in a Linux terminal

The daemon runs `muse session-message send --target <session-id> --json` with the text on stdin. It
uses the executable that started the MCP server and the session's home, config, data and runtime
directories. The server must be connected, the daemon must see the session as idle, and
[Muse's session messaging](https://dev.meta.ai/docs/muse-code/session-messaging) must be available.

- Only `accepted` takes a message out of the inbox. A refusal, a timeout, or a rendered message over
  8,192 bytes stays in the inbox.
- Muse issues a new message ID on each send, so Murmur can't safely repeat an uncertain send.
- `sender_unverified` and `session_messaging_unavailable` disable the registration that started the
  send. A new registration has its own route, even with the same session ID and executable.

A peer message skips `UserPromptSubmit`, so `PreLLMCall` marks the turn busy. `Interrupt` and
`StopFailure` end that turn without continuing it (neither fires `Stop`; Muse requires the
`Interrupt` handler to run asynchronously). Murmur matches the turn ID so a late interrupt can't end
the next turn.

- Admission confirms delivery. The hook can't match admission to a model read.
- A matching turn end can still reach the daemon while Muse's MCP server is reconnecting.
- The reminder model can still run after `Stop` while Muse shows "Double checking". Murmur ignores
  its model calls.
- A send that races a running turn can queue in Muse. The daemon counts admission once.
- After Escape, Muse may show a peer message in the terminal and wait for the next prompt instead of
  starting a turn.

Seen with Muse 1.4.28 (2026-12-08):

- **Linux.** A real Murmur daemon started a turn in an idle terminal. An oversize message stayed in
  the inbox. A message sent mid-turn was given whole once at `Stop`.
- **macOS Monterey over SSH.** Muse listed both peers but returned `sender_unverified` for the
  daemon, a standalone command and a command from a live sender's hook, though the binary passed
  signature verification and had no quarantine attribute. The cause is unknown. A macOS GUI launch
  wasn't tried.
- **Windows.** Muse returned `session_messaging_unavailable`, and an idle message stayed in the
  inbox.

Muse in T3 Code was last checked on 2026-11-21.
