# Other agents and their hooks

## Other agents

OpenCode, Muse Code, Pi and Grok were added at Tyler's request (#128), in T3 Code and on their own.
Sources are in the comments of `internal/join` (one file per
agent) and `internal/mcpserver`.

| Agent | Where join writes | How a session is told apart | Inside T3 |
|---|---|---|---|
| OpenCode | `opencode.jsonc` (else `.json`) in `~/.config/opencode`, in the shape the installed version loads. 2.x: `mcp.servers.murmur` (`"codemode": false`) and a `murmur_*` rule last in `permissions`. 1.x or unknown: `mcp.murmur` and `"murmur_*": "allow"` last in `permission`, which 2.x loads too. 1.x refuses a config with `permissions` (#388), so a rerun moves Murmur's entries to the shape it now writes | One server per directory; each call names its session in `_meta["ai.opencode/sessionID"]`. OpenCode 1 names none, so a directory's sessions are one, by an ID Murmur's plugin gives the server | T3's native thread ID |
| Muse Code | `mcpServers.murmur` in `~/.config/muse/settings.json`, `"mode": "optional"`, `env` forwarding T3 and home variables; hook under `hooks` | One process per session, `MUSE_SESSION_ID` | The same ID |
| Pi | extension `extensions/murmur.ts` in `~/.pi/agent`, registering the server with the session file in `MURMUR_PI_SESSION_FILE` | One server per session file. After `/new`, `/fork` or `/resume` the new one is told the file the session left and takes its address ([session names](session-names.md#when-a-session-stays-the-same-session)) | T3 knows a Pi thread by that file |
| Grok | `[mcp_servers.murmur]` in `~/.grok/config.toml`; `MCPTool(murmur__*)` in `[permission] allow` | One process per session, `GROK_SESSION_ID` | Expected: the ACP session ID T3 records (untried) |
| Antigravity | `mcpServers.murmur` in `config/mcp_config.json` in `$GEMINI_HOME` (`~/.gemini`), and in T3's home per instance (below) | One `agy` (1.5.13+; `agy_acp_server` in 1.4.5) per thread; `T3CODE_THREAD_ID` in T3, `conversationId` in hooks | `T3CODE_THREAD_ID`, or `conversationId` via `t3db.ThreadOf` |
| Cursor (beta) | `mcpServers.murmur` in `~/.cursor/mcp.json`, hook in `~/.cursor/hooks.json`, `Mcp(murmur:*)` in `cli-config.json` (below) | One `agent` per chat; only hooks and shell commands get the chat's ID, so the hook names it to the server | Not yet: T3 runs every Cursor thread in one process (#924) |
| Hermes (beta) | no MCP entry: plugin `plugins/murmur/` in Hermes' home and each profile, enabled in `config.yaml` (`plugins.enabled`, `plugins.entries.murmur.allow_gateway_injection`), plus `skills/<name>/SKILL.md` ([below](#hermes-beta)) | One gateway runs a profile's sessions; the plugin's handler and hooks get the session's ID and run `mur tool` and `mur hook` with it | None: T3 Code 0.1.11 has no Hermes driver; as an ACP-registry agent, untried |
| Kiro (beta) | `mcpServers.murmur` in `settings/mcp.json` in `$KIRO_HOME` (`~/.kiro`); a `murmur/*` rule in `settings/permissions.json` when `settings/permissions.yaml` is absent (rules match by server name, so a trusted workspace's project `murmur` server inherits it); `hooks/murmur.json` (`UserPromptSubmit`, `Stop`; Kiro 3.4.0 discards `PostToolUse` output); `skills/<name>/SKILL.md` | One `kiro-cli` -> `node` (`acp-server.js`) per session; `T3CODE_THREAD_ID` in T3, `session_id` in hooks | `T3CODE_THREAD_ID` (Kiro CLI 3.4.0 V3) |

- **Edits, not rewrites.** JSON and JSONC are edited as text (`jsonedit`), so comments and alignment
  stay. A file join can't read safely is reported, not changed: a key given twice, or Muse's older
  `mcp_servers` (a new key beside it would drop every server). Grok's TOML goes through Codex's editor.
  A `murmur.ts` that isn't Murmur's is left alone.
- **Identity.** Pi and OpenCode pass their environment on to their servers, so one started from a
  Claude Code session carries its `CLAUDE_CODE_SESSION_ID`; Claude Code's variables count only for
  Claude Code. Each agent's session ID is hashed into the Murmur ID. Muse's and OpenCode's begin with
  the time, so raw prefixes collide. Claude Code's is hashed too (#51), since six raw characters put 24
  bits of it in every address on the bus. A conversation from before that change resumes at a new
  address with its name, and the old address forwards to the new one. The registry keeps the name at
  the old address, so once the old conversation stops, other devices label its later messages by the
  new address (T3 threads avoid this with `threadIDLocked`). A session of the shared OpenCode server registers at its first call and drops after
  30 quiet minutes.
- **Delivery.** In T3, `t3 thread send` needs nothing new: an OpenCode or Muse thread takes a message
  as a turn and answers with `send`. Outside T3, Muse terminals on Linux use
  [session messaging](handoff.md#muse-code-in-a-linux-terminal) (#1500), and an idle Muse terminal on
  macOS or Windows, or Grok, gets messages in the inbox. Hooks give notices mid-work for Grok (#225),
  Muse (#461), Pi (#205), OpenCode 2 (#431) and OpenCode 1 (#446); Pi, OpenCode 2 (#135) and OpenCode 1 (#446) also get
  turns when idle. See [handoff](handoff.md).
- **OpenCode 2's plugin** (#431, #455). OpenCode 2 has no Claude Code-style hooks, so join writes
  `plugins/murmur.js` to its config directory, which OpenCode loads without a config entry. It runs
  `mur hook --agent opencode` after each tool call and at turn start and end.
  - Notices go in with `ctx.session.synthetic` and `delivery: "steer"`, as a message after the tool
    result. Appended to the result, a model took them for planted text and refused them. At a turn's end
    the same call starts another turn. Cost: the terminal UI shows the answer, not the message.
  - One session's hooks run in order, since a turn start landing after its end would leave an idle
    session looking busy.
  - A `subagent` child carries `parentID`. The plugin sends `child` and `parentNative` on each hook
    request and once at creation (#473), so a child is never listed and its `send` is refused with its
    parent's name. A child made while no daemon ran is on the mesh from its first Murmur call to its
    next tool call's end. Untried: whether T3's sidebar shows a child as a thread. Tyler's rule (#452)
    keeps such a thread on the mesh; the plugin would remove it.
- **OpenCode 1's plugin** (#446, #205). OpenCode 1 loads the same `plugins/` folder but a plugin of
  another shape (`server(input)`, not `setup(ctx)`). Each version refuses the other's, and 1.19.5 runs
  both if they share a file.
  - *Which file.* Join writes the one `opencode --version` names, and none if it can't learn the
    version (rerun `mur join`). The refresh as Murmur's server starts rewrites the file for the
    OpenCode that started it, but only a plugin join wrote, and it never adds one. With both versions
    sharing a config folder the file suits whichever started last, and a running OpenCode 2 loses its
    plugin when an OpenCode 1 starts. A file of unknown version keeps its own (`// For OpenCode 1.`).
  - *Who the session is.* OpenCode 1 names no session in an MCP call, so its one server per directory
    is one session. The plugin's `config` hook runs before any MCP server and gives the server an ID
    (`MURMUR_OPENCODE_SESSION`), which the plugin's hook requests carry. What the hook gives goes to the
    session at work, or the last one that was.
  - *The moments.* `tool.execute.after` is PostToolUse, a `session.status` of busy is UserPromptSubmit,
    and `session.idle` is Stop (interrupted if a `session.error` came first). Notices and a turn's
    unread messages go in with `client.session.promptAsync` as synthetic text, which the terminal UI
    doesn't show. During a turn a prompt is answered before it ends; when idle it starts a turn. Each
    carries the session's last agent and model, or OpenCode uses its default agent.
  - *A turn when idle.* The plugin opens a socket that takes Claude Code's messaging-socket lines, as
    Pi's extension does, and gives its address and token to the MCP server with the ID. The daemon hands
    an idle session its message as it does Pi's, as a prompt the terminal UI shows.
  - *Children.* A `task` child has a `parentID`, runs no hook and gets no turn (read in the source,
    not tried). Its Murmur calls go through its parent's server, so it sends as the parent and reads
    the parent's inbox. The plugin could refuse them in `tool.execute.before` (not tried).
  - *Under T3* the plugin does nothing (`T3CODE_CLI_PATH` in OpenCode's environment); T3 hands the
    thread a message as a turn when its turn ends. Nobody has tried the plugin in T3, where its turn
    at an idle session's Stop would be one T3 didn't start.
  - *Not covered.* Two sessions at work at once in one process (`opencode serve` with two clients)
    share one session's messages, and a turn goes to the one at work last. A server killed by a signal
    leaves its socket file in the temporary directory. Untried: Windows (the socket is a named pipe
    opened by OpenCode's runtime, Bun).
- **`opencode run` without `--attach`**, in either version, exits when its turn ends, so what the hook
  hands over then is marked read and never acted on.
- **Titles and approval.** Outside T3 only Pi has a title, read from its session file
  ([presence](presence.md)). Join writes a tool-approval rule for OpenCode and Grok. Muse and Pi have
  none, so in T3 outside full-access mode they ask before each call.

## Claude Code's hook is per user

Join writes Claude Code's hook into `settings.json` of each Claude Code home (#422), not into
`.claude/settings.local.json` in each worktree. A session that joined a clone it doesn't work in
(`mur join -C`) never read the per-worktree file: no notice while busy, no `Stop` to keep its turn
going, and the daemon never saw it at work or idle. Tyler's rule (2026-11-11): every harness behaves
as closely to T3 Code as it can, wherever the session runs.

- **Where.** `settings.json` beside the allow rule, so Claude Code runs it in every project, as Codex
  and Grok run theirs. Join and leave remove the older per-worktree hook, since Claude Code would run
  both, unless join couldn't write a home's settings and that hook is the only one. A leave keeps the
  per-user hook, like the server; `mur uninstall` removes it.
- **Which clone.** The hook reads the record its session's MCP server publishes (`murmur/sessions/`),
  found by `CLAUDE_PID`, or for Codex and Grok by the nearest ancestor that started a server. The
  record names the clone, or says the session is in no repository, and the hook then asks nothing.
  With no record surely the session's, the hook uses its working directory.
- **Whose record.** Claude Code's process runs one session, so its record is the session's. Another
  agent's hook has only its ancestors to go by, and a record found there may belong to a sibling in a
  process with several sessions (Codex's app server) or to an agent that started this one. So the
  record carries the agent's own session ID (Codex's from its first Murmur tool call), and another
  agent's record counts only when it has the hook's ID.
- **Not covered.** Pi's extension runs the hook only where the working directory's clone is joined, so
  a Pi session joined from elsewhere gets turns and no notices while busy. Commits made in the other
  repo aren't credited: the daemon watches only its own clone (#405).
- **Cost.** Every Claude Code tool call on the machine starts `mur hook` up to twice, in repos that
  never use Murmur too (14 to 55 ms on a Windows laptop, 2026-11-11).

## Codex's and Grok's hook

The hook that tells Claude Code of messages mid-turn and keeps its turn going at Stop (#202) also
runs in Codex and Grok, as `mur hook codex` and `mur hook grok` (#225, part of #205), taking Claude
Code's payload and answers. Both are per user: where Murmur isn't joined the hook finds no daemon and
prints nothing.

- **Codex.** Join puts the hook in `hooks.json` in each Codex home, on `UserPromptSubmit`,
  `PostToolUse` and `Stop`, the fewest events that mark the session at work, bring notices and keep a
  turn going. Not `PreToolUse`, so Codex's commits aren't credited (#21).
  - *Approval.* Codex runs a hook only once its user approves it on a review screen in its own TUI,
    which T3 Code (where most Codex sessions run) never shows. Tyler's decision (2026-11-08): join
    writes the approval itself, as `[hooks.state.'<hooks.json>:<event>:<group>:<handler>']
    trusted_hash` in the home's `config.toml`, the entry Codex writes on approval. The hash is SHA-256
    of the handler's settings as compact JSON with sorted keys (codex-rs
    `hooks/src/engine/discovery.rs` and `config/src/fingerprint.rs`, rust-v0.166.0 and v0.167.0),
    checked in tests against hashes Codex wrote.
  - The key names the group by its place in the event's list, so join edits `hooks.json` in place and
    the user's own hooks keep their keys. The path is spelled as Codex spells it (codex-rs
    `utils/home-dir`); any other spelling is never read. If a Codex release hashes differently, the hook
    silently stops running, which the daemon shows (Hook not running, below).
- **Grok.** Grok runs every file in `~/.grok/hooks/` without asking, where a project's hooks wait for
  folder trust (Grok Build's `docs/user-guide/10-hooks.md`). Join writes `murmur.json` there, on
  `PostToolUse` and `Stop`, not on a prompt: Grok discards what that hook prints, so notices handed to
  it would be marked delivered and lost. Grok also fires `Stop` when a session closes and ignores the
  answer, so the hook doesn't ask to keep that one going. From docs and source only; it has not run.
- **The command line.** These agents run a hook through a shell. On Windows Codex's is PowerShell (cmd
  where there is none), which won't run a quoted path followed by arguments (the Claude Code hook's
  form exited 1 under Codex 0.166.0). So the path is bare with its backslashes, which both shells run;
  else its 8.3 short form, if it has a space or anything either shell reads as syntax; else `& '…'`.
  Elsewhere it is single-quoted for sh.
- **Which session.** Codex's MCP server learns its thread's ID only from a Murmur tool call, so before
  that the daemon can't match the hook's `session_id`. The hook also sends its ancestor processes: if
  the Codex process among them has one session with no ID yet, that session takes the hook's. A process
  with several sessions (T3's Codex threads) speaks for none until each calls a Murmur tool. The ID
  the MCP server learns overrides one taken from a hook.
- **What the hook reads of a tool call** (#510). After a call, Claude Code's and Codex's hooks get its
  input and output as `tool_input` and `tool_response`, a shell command as `Bash` in both. Grok's are
  `toolName` and `toolInput`, its shell is `run_terminal_command`, and `tool_response` sits beside its
  own `toolResult`. Codex has no output for a call still running when it yields. The hook reads them
  only to find an issue the call filed or closed ([page](page.md)). Murmur's Pi extension passes them
  under Claude Code's names for a `bash`, `powershell` or MCP call, with the output shaped as an MCP
  result (so a failed close isn't credited), and nothing for a call over 512 KB, as the hook reads at
  most 1 MiB (#864). OpenCode's plugin passes neither.
- **Hook not running.** `who`, the page and `send`'s answer mark a session of these agents that called
  a Murmur tool over a minute ago with no hook since the daemon started, and ask its user to run
  `mur join` again. The daemon judges this, not a hash check, because the ways the hook breaks (a new
  Codex hashing differently, a hook that fails) leave no error to find.

## Muse's hook

Muse takes Claude Code's hooks, payload and answers, so `mur hook muse` is the Claude Code hook with
Muse's identity (#461).

- **Where.** `hooks` in the same `settings.json` as the server, on `UserPromptSubmit`, `PostToolUse`
  (matcher `*`) and `Stop`, under Claude Code's event names, not Muse's camelCase. Each answer reaches
  the model: `additionalContext` on a prompt or after a tool call, and
  `{"decision": "block", "reason": ...}` at `Stop`, whose next `Stop` comes with `stop_hook_active`.
  - A user's own hooks there stay, and uninstall removes only the groups that run `mur hook muse`.
  - On Linux, `PreLLMCall` marks peer-started turns busy without taking notices. The asynchronous
    `Interrupt` hook and `StopFailure` clear busy after Escape or a terminal model error.
  - To pick these up, run join again and start a new Muse session.
- **The command line.** On Windows Muse runs a hook through cmd, and any token in double quotes broke
  it. So the path is bare, or its 8.3 short form where it has a space. A path neither works for is a
  join problem, not a hook that never runs.
- **Which session.** The payload's `session_id` is the session's `MUSE_SESSION_ID`, which its MCP
  server registered with, so the daemon finds the session by it, as with Grok.
  - Muse also runs side sessions in a turn (a reminder model calling `submit_reminder_decision`), whose
    hooks carry their own `session_id` while `MUSE_SESSION_ID` stays the session's, and some come after
    the turn's `Stop`. The hook asks nothing for them: the notice would land in the side session, and a
    call after `Stop` would mark the session at work again. It also skips the reminder model's
    `PreLLMCall` (1.4.28 on Linux), which uses the terminal's session ID.
  - A subagent shares its parent's `MUSE_SESSION_ID` ([delegates](delegates.md)), so it is skipped the
    same way if its hooks carry an ID of its own (not tried).
- **Its environment.** A hook gets no APPDATA, which it uses to find its session's record, so on
  Windows it takes the folders Windows records for any of APPDATA, LOCALAPPDATA and USERPROFILE that are
  unset. A user who moved APPDATA for Muse's MCP server alone isn't followed; the hook then uses its
  working directory's clone.
- **In T3.** A Muse thread is held by T3's database alone until its hook first runs (#699). From then
  on it is a hooked session, as Claude Code's, and what came during the run is held for the turn's
  end. A Muse session that called Murmur's tools with no hook since is marked "hook not running",
  which a join fixes.

## Antigravity

Added at Tyler's request (#650). An already registered MCP server picks up its tools from
`notifications/tools/list_changed`. Hook payload reports: #888, #892, #894.

- **Homes.** T3 gives each Antigravity instance its own `GEMINI_HOME`,
  `userdata/providers/antigravity/<sha256 of the instance ID>`, which isolates credentials, hooks and
  MCP servers; nothing in T3's settings moves it. Join writes per-instance MCP and hook configuration
  once T3 has made the home, and registers standalone Antigravity separately. T3 links each instance's
  skills to `~/.gemini/config/skills`. Under T3, Antigravity doesn't read a project's
  `.agents/mcp_config.json`.
- **Which session.** T3 passes `T3CODE_THREAD_ID` (#886; older T3 did not, pingdotgg/t3code#34024)
  and keeps `ANTIGRAVITY_CONVERSATION_ID`, which Antigravity sets in its shell commands and hooks (not
  in MCP servers), as the thread's provider session.
  - The MCP server takes its thread and identity from `T3CODE_THREAD_ID` when `!agentAbove()`,
    including headless `t3 serve`, as Claude Code does.
  - The hook finds a session moved by `mur join -C` by T3's thread ID, or else by the sole Antigravity
    server record of its client process (#888).
  - The daemon pairs the hook's `conversationId` with the server among the hook's ancestors
    (`hookNative`); under older T3 without `T3CODE_THREAD_ID` it falls back to `t3db.ThreadOf`.
- **Tool approval.** Join adds `mcp(murmur/*)` to `permissions.allow` in `antigravity-acp/settings.json`
  in a T3 instance's home, or `antigravity-cli/settings.json` in a standalone CLI's home (1.5.13). A
  settings file join can't edit leaves a note with the rule and path.
- **Its programs** (#709, #889). T3 downloads the release into
  `~/.t3/tools/antigravity-acp/<platform>/versions/<sha256>/`. Release 1.4.5 ran `agy_acp_server`
  (`.exe` on Windows, `.par` elsewhere) over `localharness_external`, which ran shell commands; 1.5.13
  runs as `agy` directly. All three are in `agentPrograms` for `agentAbove`, so an agent run from an
  Antigravity thread's shell doesn't steal the enclosing thread's `T3CODE_THREAD_ID`.
- **The hook.** The `murmur` entry in `config/hooks.json` names the event on the command line for older
  versions, as in `mur hook --event Stop antigravity`. Every answer is a JSON object. Hooks run with
  `cmd /c` on Windows, so a path with a space is double-quoted.
  - `PreInvocation` returns notices as a system message (`injectSteps`) before each model call. On
    invocation 0, `lastUserInput` is the prompt #611 matches.
  - `Stop` can continue a turn after `NO_TOOL_CALL` when background work is done. Older payloads can
    omit `fullyIdle`.
  - `PreToolUse` and `PostToolUse` bracket `run_command` calls for commit credit, using the command's
    `Cwd` when supplied.

## Cursor

Added at Tyler's request (#918), read in the CLI `agent` 2026.11.22 and `@cursor/sdk` 1.3.1 (which T3
0.1.11 runs Cursor's threads with). No model has run a turn: the CLI started Murmur's server from what
join wrote, and a stand-in for Cursor's process ran the hook against a real daemon. Sources are in
`internal/join/cursor.go` and `internal/hook/cursor.go`.

- **Which session.** Cursor starts an MCP server with only PATH, TEMP and the home's variables, and no
  ID for the chat. Hooks get it (`conversation_id`), and so do shell commands
  (`CURSOR_CONVERSATION_ID`).
  - The hook leaves the ID in the per-user records (`here.Named`, for the one server of Cursor's
    process, which is both the server's parent and the hook's ancestor).
  - The server waits up to two minutes for it before registering, by an ID made from it, but only where
    that process is Cursor's command line (`here.CursorCLI`, by the `cursor-agent` launcher), which
    runs one chat. A tool call ends the wait.
  - A new chat's `sessionStart` names it; a resumed chat fires none, so its first prompt names it, and
    it returns to its old address with its name and unread messages.
  - A server registered unnamed goes on looking and tells the daemon the chat when it is named, which
    keys the session by it. Until then the daemon pairs its hook with it by process, as with
    Antigravity.
- **The hook.** `sessionStart`, `beforeSubmitPrompt` and `postToolUse` answer `additional_context`,
  which reaches the model. `stop` with status `completed` answers `followup_message`, which Cursor
  submits as the next user message (up to `loop_limit`, 5, in a row). Cursor runs a hook through
  PowerShell on Windows, so the command line is Codex's.
- **Claude Code's hook.** Cursor also runs the hooks in `~/.claude/settings.json` ("Include Third-Party
  Plugins, Skills, and Other Configs", on by default), Murmur's among them, with its own payload.
  Claude Code's hook steps aside for a payload with `cursor_version`.
- **Approval.** `cli-config.json` (in `CURSOR_CONFIG_DIR`, else `$XDG_CONFIG_HOME/cursor`, else
  `~/.cursor`) is strict JSON to Cursor: with a comment in it, Cursor overwrote it with defaults. So
  join writes plain JSON there and leaves a file with a comment alone. A server in the user's
  `mcp.json` needs no approval; only a project's does.
- **Not covered.**
  - A turn for an idle chat (#923; `agent --resume <id> -p` is the way in).
  - T3 Code (#924): one process runs every Cursor thread, and nothing in the hook's payload or the
    server's environment says which is which. That process isn't Cursor's command line, so no chat is
    paired with a server, the server doesn't wait, and messages wait in `inbox`. The editor reads the
    same files and wasn't tried; it is handled the same way.
  - Past `loop_limit` follow-ups in a row Cursor runs no `stop` hook, so the daemon keeps that session
    at work until its next prompt.
  - A second chat in the same `agent` process is unknown to the daemon.
  - Commits aren't credited, nor issues filed from Cursor's shell. `mur who` and `mur send` in
    Cursor's shell, which has the chat's ID, aren't wired up.

## Hermes (beta)

Added at Tyler's request (#975: #1183, #1184). Read in Nous Research's hermes-agent at 8da31006. Sources are in
`internal/join/hermes.go`; delivery is in [handoff](handoff.md#hermes-plugin).

- **A plugin, not an MCP server.** Every session of a profile (CLI, TUI, Desktop, ACP) runs in one
  gateway process, which also runs the profile's MCP servers. One `mur mcp` would serve every session
  in every repo, and no MCP call says which session made it. A plugin's tool handler gets its
  session's ID and can read the session's folder, so the plugin registers Murmur's tools as
  `murmur_who`, `murmur_send` and the rest, and each call runs `mur tool` with that ID and folder.
  Hermes refuses a second tool of one name, hence the `murmur_` prefix.
- **Every session has the tools.** Hermes keeps one tool list per process, so they can't be left out
  where a session's folder isn't joined; a call there answers that Murmur is off, as the MCP server's
  passive tools do. Hermes shows a plugin's tools as one line each in `tool_search` and loads a schema
  when the model asks, so they cost little.
- **Who the session is.** The hello is a command's (#913), keyed by the session's ID (`hermes:<id>` as
  `Route.Native`), so the daemon holds the session between calls. A subagent (`delegate_task`) acts as
  its parent, which the plugin learns from `subagent_start`.
- **When it loads.** The gateway reads plugins once, as it starts: sessions get the tools after
  `hermes gateway restart`.
- **Untried.** macOS and Linux (CI runs the plugin's Python test); the TUI, Desktop and the messaging
  platforms.

## Any agent in T3 Code: the shell commands

`mur join` gives tools only to agents it knows, so an agent T3 runs that Murmur has no join for (fx,
any ACP-registry agent) had none (#913, Tyler approved option 2). Every harness can run a command, so
`mur who`, `mur send`, `mur inbox` and `mur status` do what the tools of those names do
(`internal/mcpserver/commands.go`, rendered by `internal/view`). Tyler's rule (2026-11-23, #1118): every tool that
can be a command without exorbitant effort is one, so `mur lookup` (#1119), `mur tags` (#1120) and
`mur mute` (#1121) are commands too.

- **Which session.** The command's shell has the thread's ID in `T3CODE_THREAD_ID`.
  - From T3 0.1.11's source (not run): its Claude, Codex, Pi, Antigravity, Kiro, fx and ACP-registry
    drivers set it in the agent's process, so in its shell. Grok's drops it, and OpenCode, Muse and
    Cursor never set it; there the commands stop and say so.
  - The session's ID is `threadID(thread)`, the one a Claude, Antigravity or Kiro thread's own server
    registers, so the address and name are the thread's whichever registers first. If the thread's MCP
    server already has a live session, the command acts as it.
  - A command under two agents' programs (an agent started from another's thread shell) has the outer
    thread's variable, and stops. The walk knows only the agents in `agentPrograms`, so an unknown
    harness started from a Claude thread's shell acts as that thread. So does a person typing in T3's
    terminal for the thread.
- **Lifetime.** A command's hello closes with the command, so the daemon holds the session
  (`proto.Hello.Command`, protocol 24). It is live while the thread is in use: a run going in T3's
  database, or a command or run in the last 30 minutes (about as long as T3 keeps an idle provider
  running). A thread T3 shows settled ends it sooner. It then stops as any session does, and its route
  stays kept, so a message still wakes the thread (handoff.md, "A thread that is idle"); the next
  command registers it again at the same address. A server of the thread's own takes the session over
  from a hold. A daemon restart ends holds.
- **A takeover mid-command** (#953). A command says hello, then makes its requests, one per name for a
  send to several. If the thread's server registers in between at an ID of its own, as Codex's does,
  the daemon lets the command's session go and refuses the next request as not registered
  (`proto.NotRegistered`). The command then says hello again, which finds the server's session, and
  repeats that request as it, once per command; a daemon that restarted in between is met the same way.
  The daemon refuses before a request does anything, so nothing is sent twice. No other failure is
  retried, since a lost connection may come after the daemon sent the message. Resolving the thread's
  owner in the daemon on each request would instead need the thread on every request, a protocol change.
- **Delivery.** A turn through `t3 thread send`, as for any T3 thread. Its last line says to answer
  with `mur send NAME "TEXT"`, written out. There is no hook, so no notice mid-turn: busy or idle comes
  from T3's database (#699), and a message waits for the turn's end.
- **One text** (#1027). `mur send TO TEXT` takes the whole message. `subjectFor` in
  `internal/mcpserver` makes its subject as the page does (`web.SplitText`): the first line if it fits,
  else the opening words, with the whole text in the body. Agents wrote `mur send NAME "<paragraph>"` to
  the old `TO SUBJECT [BODY]` anyway, so the paragraph became the subject, cut at 120 characters
  (#1021).
  - `--subject` gives a subject of the agent's own. Three words after `send` still mean SUBJECT BODY,
    the form v0.5.1 documents, with a note on stderr giving the new one.
  - A call that worked before sends what it did, except: `TO -` now means stdin; a word of `--` or the
    option (`--subject`, `-subject`, `--subject=…`) now means what it says here; a SUBJECT over 72
    characters is now refused (below).
  - A different way to make the subject, such as a small model (#1023), would change `subjectFor` alone.
- **Subject length** (#876). A subject an agent writes is at most 72 characters; a longer one is
  refused, not cut, and the error gives its length and the limit. This covers the send tool,
  `mur send --subject`, and SUBJECT in the old `mur send TO SUBJECT BODY` (`subjectAndBody`). Tyler's
  rule: agents' subjects ran far too long, so they are made to fit what they mean in the window.
  - A subject Murmur makes is cut instead: `mur send TO TEXT` has none of the agent's own to rewrite, so
    `subjectFor` takes the first line if it fits, else the opening words cut at a word with "…", and the
    whole text goes in the body. The page does the same for a person's long first line
    (`web.SplitText`), at 72.
  - Length is counted as the daemon keeps a subject: onto one line, without the invisible characters it
    drops, so a multi-line subject that fits once joined is sent.
  - Nothing of a refused subject is moved into the body (#1021, #1049): the agent still has its text.
    The secret check comes first, so a long subject with a key in it is reported as the key, and the
    error never quotes the subject.
  - 72 is what fits on one line of a message on the page in the app's default 1280 px window; wider
    windows fit 96 to 103, and the conversation list's preview about 27, so no subject fits there.
  - Statuses keep their 120, and the bus and daemon still take 120 (`bus.OneLine` in `Clean`,
    `serve.go`), because MCP servers of older binaries run until their sessions restart. The send
    tool's description, the murmur skill and `docs/agents/use.md` give the number, so agents write to it.
- **Not covered.** Files and `tell_me` in `mur send`; a harness outside T3, which has no thread ID to
  name its session by.
