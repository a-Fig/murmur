# Joining a repo

Decided 2026-10-29 (#55). Tyler's requirement: setup should feel like magic, and T3 Code users are
the main customers, but the user should still know Murmur is running and choose to join. So:

- A repo that uses Murmur says so in a section of `AGENTS.md` and `CLAUDE.md`.
- An agent without Murmur's tools asks its user whether to join. On a yes it installs mur and runs
  `mur join`, which does the rest.
- The section only invites (#830). What sets a repo up is its bus refs, which `mur init` pushes
  ([the bus refs](#the-bus-refs-set-a-repo-up)).

Tyler also decided that messaging gets no commands: "If everyone is using the CLI, there will be no
one to message." Agents message through MCP, and people use the page. An agent Murmur has no tools
for runs `mur who`, `mur send` and the rest in its shell (#913, [any agent in
T3 Code](clients.md#any-agent-in-t3-code-the-shell-commands)).

## The marker

- **`mur init`** writes a section between `<!-- murmur:start -->` and `<!-- murmur:end -->` into
  both files, creating either if missing and rewriting it in place on a rerun. It is six lines,
  since every agent that opens the repo reads it whole (Tyler, 2026-10-29): the repo uses Murmur, and
  two links into `docs/agents/` by raw GitHub address, which work without login. `join.md` is for an
  agent without the tools; `use.md` is for one with them. A test holds the links to files that exist.
  - An agent whose sandbox blocks web fetch can't open the links, so `mur docs join` prints the page
    as the installed version has it (#831; `docs/agents/pages.go` embeds the files). The section
    still gives the links (Tyler, 2026-11-16).
  - `init` writes no `.mcp.json` entry or hook. Committing installs nothing on a teammate's machine.
- **`init` pushes its commit to the default branch** (Tyler, 2026-11-01, #119). A commit left for
  review in a T3 worktree lands on that worktree's branch, so teammates' agents on main never read
  it. So `init` builds the commit on the remote's default branch with a temporary index and
  `commit-tree`, touching no working tree, and pushes it, never forced.
  - A push rejected because the branch moved is rebuilt on the new tip, up to 3 tries.
  - A push the server refuses (a protected branch) goes to a branch `murmur-init`, and `init` prints
    the page that opens a pull request from it.
  - The checkout is fast-forwarded only when nothing local stands in the way, since git refuses a
    pull over an uncommitted change to a file the pull brings.
  - `init --no-push` only edits local files. `docs/agents/setup.md` is the page an agent follows when
    asked to set Murmur up.

## The bus refs set a repo up

Tyler's direction (2026-11-23, #830): join looks at the remote's `refs/murmur/*`. Both `mur init`
and `mur init --refs-only` make those refs before teammates can join. The default form also puts the
invitation on the default branch or a branch for a pull request.

On a fresh mesh, init writes two root commits on the empty tree without touching the index or any
branch:

- `refs/murmur/team` gets the first team key, sealed by the initializing clone. The first push wins a
  lease on the empty ref and establishes the [mesh owner](encryption.md#mesh-owner).
- `refs/murmur/names` gets an empty registry (`bus.NamesGenesis`). With it on the remote, teammates
  with Murmur 0.5.4 or later can join even when the repo has no branches.

Existing refs are left in place. An older mesh may lack a team ref or have an unsealed empty one; its
first daemon makes the first epoch.

## What `mur join` writes

Before writing anything, join asks the remote with one `ls-remote` (15 s limit) and refuses, saying
the repo needs `mur init`, if it has no `refs/murmur/*`. Any bus ref counts, since every joined clone
adds its own. A remote that doesn't answer in time fails the join with advice to rerun it; a clone
with no remote is told to add one. Consent is recorded only after the refs are found, so the consent
file is also the proof the repo was set up.

The `ls-remote` runs with no controlling terminal (`gitx.Git.NoTerminal`, a new session on Unix),
because `GIT_TERMINAL_PROMPT=0` doesn't stop ssh asking for a passphrase on `/dev/tty`. Unlike
forcing `BatchMode`, this leaves the user's `core.sshCommand` and `GIT_SSH_COMMAND` alone. The
public-repo report (`internal/publicrepo`) runs its git the same way. `SSH_ASKPASS_REQUIRE=never`
keeps ssh from asking in a window.

Everything join writes is outside the repo's tracked files:

| What | Where | Per |
|---|---|---|
| Consent | `.git/murmur/joined.json` (0600) | clone, so every worktree of it |
| The MCP server, for Claude Code | `claude mcp add --scope user murmur -- <absolute path of mur> mcp` | user |
| Permission for its tools | `mcp__murmur` in `permissions.allow` of Claude Code's `settings.json` | user |
| The MCP server, for Codex | `[mcp_servers.murmur]` in `config.toml` of `$CODEX_HOME`, else `~/.codex`, with `env_vars = ["T3CODE_CLI_PATH", "CODEX_HOME", "T3CODE_HOME"]` and `default_tools_approval_mode = "approve"` | user |
| The MCP server, for OpenCode, Muse Code, Pi, Grok, Antigravity, Cursor and Kiro (beta) | see [other agents](clients.md) | user |
| The plugin, for Hermes (beta) | `plugins/murmur/` in Hermes' home and each profile, enabled, with `plugins.entries.murmur.allow_gateway_injection: true`, in each `config.yaml` ([Hermes](clients.md#hermes-beta)) | user |
| The skills, `murmur`, `murmur-pro` and `murmur-manager` (`internal/skills`) | `skills/<name>/SKILL.md` in each home of every agent above except Muse Code and Grok (none documented), and `config/skills/` in Antigravity's | user |
| The hook for Claude Code, on `PreToolUse`, `PostToolUse`, `PostToolUseFailure`, `UserPromptSubmit` and `Stop` | `settings.json` in each Claude Code home ([per user](clients.md#claude-codes-hook-is-per-user)) | user |
| The hook for Codex, on `UserPromptSubmit`, `PostToolUse` and `Stop`, approved | `hooks.json` in each Codex home, its trust in `config.toml` there ([Codex's and Grok's hook](clients.md#codexs-and-groks-hook)) | user |
| The hook for Grok, on `PostToolUse` and `Stop` | `hooks/murmur.json` in Grok's home | user |
| The hook for Muse Code, on `UserPromptSubmit`, `PostToolUse`, `Stop` and, on Linux, `PreLLMCall`, `Interrupt` and `StopFailure` | `hooks` in each Muse home's `settings.json` ([Muse's hook](clients.md#muses-hook)) | user |
| The hook for Antigravity, on `PreInvocation`, `Stop`, and before and after `run_command` | a `murmur` entry in `config/hooks.json` in each Antigravity home ([other agents](clients.md#antigravity)) | user |
| The hook for Cursor, on `sessionStart`, `beforeSubmitPrompt`, `postToolUse` and `stop`, and the allow rule `Mcp(murmur:*)` | `~/.cursor/hooks.json`, and `permissions.allow` in Cursor's `cli-config.json` ([Cursor](clients.md#cursor)) | user |
| The hook for Kiro (beta), on `UserPromptSubmit` and `Stop` | `hooks/murmur.json` in Kiro's home | user |
| The daemon | started, if none is running | clone |

- **Cursor's and Kiro's entries** (#1199). Where the user already has a `murmur` server in
  `mcp.json`, join sets its `command` and `args` and keeps their other fields (an `env`, say), as
  Codex's join does. Uninstall takes the whole entry out, since one left with only the user's fields
  would be a server with no command, and says which of their fields went with it.
  - An allow rule sits among the user's own, so nothing in it says who added it. Join records each
    rule it adds in `.murmur-join.json` beside that permissions file, and uninstall removes only a
    recorded one. A rule that was there before join, or that an older mur added without a record,
    stays, with a note.
  - A remote `murmur` entry (a `url`, or a `type` other than `stdio`) is a collision (#1213): join
    refuses it before writing anything; uninstall leaves it.
  - Cursor writes no hook or allow rule when its server couldn't be registered.
- **Antigravity's and Muse's entries** (#1364). Join sets its own fields on an existing `murmur`
  entry and keeps the rest, as for Cursor and Kiro: Antigravity's `command` and `args`; Muse's
  `command`, `args`, `mode` and its own `env` variables. It removes Muse's `required`: beside the
  `mode` join sets, Muse 1.4.14 drops every MCP server (`muse.go`). An entry that isn't an object, or
  a remote one, is refused. Their uninstalls take the whole entry out. OpenCode's join replaces its
  entry whole: keeping a user's fields there wasn't safe across its versions and files (#1412).
- **Grok's hook file** (#1364). `hooks/murmur.json` is join's while it is exactly what join writes
  for a command in one of join's forms (quoted for sh, bare or `&`-prefixed for PowerShell) whose
  file name is Murmur's binary (`mur`, `mur.exe`); join repoints such a file. Any other file there (a
  longer timeout, the user's own hook, a wrapper script, a bare `mur` from PATH, a link, a renamed
  binary) is left alone, with a note on how to get join's back, and the server is still registered.
  Uninstall takes out a file that has ` hook grok` in it.
- **The skills** carry the judgment the tool descriptions don't: when Murmur is worth a turn, and how
  to coordinate over several messages (#206). `murmur-manager` has a session run a team of agents as
  its user's GEM, general engineering manager (#548, #779); a model may load it on its own, so it
  opens by saying to follow it only when the user has made the session the manager in words. A
  SKILL.md of the same name without the skills' marker comment is the user's own and is left alone.
  Each description costs every session context in any repo, so each says it applies only where the
  session has Murmur's tools. The folders are from each agent's documentation, not tried in a
  session. OpenCode also reads `~/.claude/skills`, so it sees each skill twice beside Claude Code.
- **Edited, never replaced.** A client that isn't installed is skipped. Other servers, settings and
  comments stay, and a form join can't edit safely is reported, not guessed at. `codex mcp add` isn't
  used because it rewrites the whole file. The server's path is absolute, so it starts whatever PATH
  the client has. A symbolic link (a dotfiles repo's) is written through. A hook file the repo tracks
  gets no hook, since it would carry this machine's path into the next commit. Claude Code runs hook
  commands through a shell, which would split a path with a space and eat a Windows path's
  backslashes, so the hook command is the path in double quotes with forward slashes.
- **Run again**, `join` changes nothing and says so; it fills in what is missing and repoints an
  entry whose binary moved.
- **`mur join --leave`** removes the consent and the hook an older join put in each working tree,
  and stops the daemon. It leaves the server registered, with its hooks, since both are per user and do nothing
  where the user hasn't joined, and says how to remove them.
- **What it prints**: what it did, what went wrong, and "Tell your user", chosen from which agent ran
  it (see [reloading MCP servers](#reloading-mcp-servers)).
- **It never runs silent past an agent's timeout** (#829). An agent runs `mur join` under a timeout
  of its own, and one that kills it sees nothing, which looks like a broken install (#813). The steps
  each have a bound (a minute per `claude mcp add`, 15 seconds for the daemon, 30 for the public-repo
  report) but add up past 2 minutes. So the whole join has one deadline, 90 seconds.
  - When it passes, join stops at the next step and reports one problem naming that step; a rerun
    does only what is missing. The public-repo report is best effort and a daemon retries it, so
    cutting it short fails nothing.
  - `claude mcp add` is waited for a second past its kill, since an npm install's `claude.cmd` leaves
    node holding its output on Windows.
  - A step past 5 seconds says "mur join: still <step>" on standard error. Moving the caller's
    session in afterwards (up to 10 seconds) is outside the deadline.
- **A test's home keeps a test's join to itself** (#995). A test join in a scratch home must not read
  the shell's `CLAUDE_CONFIG_DIR` or T3's settings, or point the user's own agents at a test build.
  So when the home (`HOME`, `USERPROFILE`, or the one Go reads) is inside the temporary folder
  (`os.TempDir`, `/tmp`, `/var/tmp`, by where links lead), join and uninstall leave every agent
  configuration outside it alone, say which variable pointed there, and refuse a home whose files
  are links out of it. `--outside-home` turns the rule off (a container whose `HOME` is under
  `/tmp`). A binary in the temporary folder isn't refused: `go run` puts one there.

## `mur uninstall`

Tyler, 2026-11-10, #399. Uninstall removes the shared per-user entries after checking the record of
this machine's clones (`internal/clones`), since each entry can serve every repo the user joined.

- It refuses while a clone on the record owns its repo's mesh, unless `--owner-ok` is passed
  ([mesh owner](encryption.md#mesh-owner)).
- It refuses while a clone on the record is still joined, or with `--leave` leaves each first. It
  then takes out what join wrote per user in every agent configuration join registers in, T3's
  instances included, by join's rules: links written through, JSON re-parsed before it is written, a
  form join wouldn't edit refused, and the user's other entries kept byte for byte.
- Codex keys a hook's trust by its group's place, so removing Murmur's groups renames the trust
  entries of the user's own groups after them. `hooks.json` goes back as it was if a `config.toml`
  can't be written, since nothing else tells a rerun where Murmur's groups were.
- Hermes (#1183, #1184): it deletes the plugin's folder where its files are Murmur's, and takes
  `murmur` out of `plugins.enabled` and the grant out of `plugins.entries.murmur`. A grant set to
  true goes even if the user set it before joining, as nothing tells the two apart.
- A clone whose cleanup didn't finish, or whose folder is gone, stays on the record so a rerun finds
  it. Murmur's folder in the user's config directory goes last, unless a running MCP server still
  needs its record there.
- **What the clones share goes with the last of them** (#1347): `all-repos.json` (settings for all
  repos) and `releases.json` (update checks), each with its lock and half-written files. For each
  set, uninstall takes the lock, counts the clones again (one may have joined meanwhile), and deletes
  the files, the lock's last. Each count lists the folder twice, as one listing can miss a file
  renamed while it is made.
  - A clone's file still being written counts if it is dated within a minute of now.
  - If the lock is busy for 2 seconds or a file can't be deleted, uninstall leaves the rest and says
    so, without failing; another run finishes. Links, folders and files it doesn't know stay.
  - If `all-repos.json` is left, a clone joined after a reinstall takes its settings, file switches
    included.
  - Known gap: joining takes neither lock, so a clone that joins after the last count joins without
    the settings.
- **Uninstall looks for a clone's consent before it deletes the file of a clone it left** (#1347), in
  case the clone rejoined, and again after, when it puts the file back if the clone joined in
  between. A consent it can't look for counts as there, and is a problem, as is a file it can't put
  back; either keeps what the clones share. After the second, run `mur join --leave` in that clone
  before another uninstall, which wouldn't find the clone. Known gaps: a crash between the two looks
  loses the file, and a clone that leaves at that moment can stay on the record. A clone that
  leaves or rejoins mid-uninstall can make it delete what the clones share or leave a joined clone
  off the record (#1350, #1357). In a case-sensitive folder on Windows, clones whose paths differ
  only in case share an ID, so the look may be in the other's git directory. This covers only that
  deletion. A joined clone can still lose its record elsewhere in an uninstall or a leave (#1350).
- **A record that can't be trusted is a problem, and keeps what the clones share** (#1347, #1356,
  #1352):
  - A record whose folder is a link to one that isn't there is a problem, not a record that has gone.
    If Murmur's own folder is such a link, the record still counts as gone.
  - A clone's file on the record that is a link counts as a clone, wherever it points, since the clone
    may be on a drive that isn't mounted. Uninstall never follows or deletes one.
    Murmur doesn't make these links; a folder named like a clone's file doesn't count.
  - While a clone may still be on the record, the report never says to delete what holds it, unless
    the clones are gone for good, since that could hide joined clones from every later uninstall.
- On Linux and macOS a daemon can open a lock's file just before uninstall deletes it and lock it
  after, while another daemon locks the file made in its place, so a save of the settings could be
  lost. So the updater, a save of the settings and uninstall each check that the file they locked is
  the one at its path (`proc.Held.StillAt`). A daemon built between #1315 and #1347 doesn't. Windows
  can't delete an open file, so uninstall closes the lock's file first.
- A daemon can still be running after uninstall. Its updater doesn't make the folder again, but a
  save of the settings for all repos does, because a first save may have to.
- It leaves each repo's committed section, each clone's `.git/murmur` and bus refs, and the binary,
  which Windows can't delete while it runs, so it prints the command that does. A clone that joined
  before the record existed and whose daemon hasn't started since isn't on the record.

## The server stays passive where it isn't joined

The user-scope entry starts `mur mcp` in every repo the user opens. The server is on only while this
user has joined in this clone (`Place.Joined`, the consent file), checked every 2 seconds, with no
network. Consent is recorded only where join found the bus refs, so it is enough on its own (#830).

- Off, the server advertises a tools capability with no tools, contacts no daemon, and answers a
  stray call with why it is off. A join turns it on through `tools/list_changed`, and a leave turns
  it off.
- MCP instructions are fixed at initialize, so a server that started off never has them; the pages in
  `docs/agents/` carry that guidance.

Nothing relies on the server alone; each check sits where its harm would be:

- The server asks again before each registration, before starting a daemon and before forwarding a
  tool call, since its 2-second look can lag a leave (`internal/mcpserver/activation.go` lists each
  place).
- The daemon needs only the consent. It checks at start, after its first sync, on every request but
  `stop` and `ping` (which reveal nothing, and are how a leave finds it), before each push of its
  own, before each handoff of a message as a turn (the one thing it does to the user's other
  programs), and once a second, stopping itself if the user has left. `mur daemon` and `mur ui`
  refuse in a clone that hasn't joined.
- `join --leave` forgets the consent before it stops anything, then waits up to 40 s for the daemon's
  lock and reports a problem if it is still held. What it can't close: a push already past its check
  completes, and a starter already past its own check can still launch a daemon, which exits at its
  consent check before it opens any state.

A clone the user hasn't joined gets no daemon, no `refs/murmur/*` of its own and nothing published.
The hooks need no check: they only talk to a running daemon.

## Every account T3 runs

T3 can start Claude Code with its own `CLAUDE_CONFIG_DIR` and Codex with its own `CODEX_HOME`, one
per provider instance. Join also reads T3's `userdata/settings.json` and registers in the home of
every provider instance that is on, following T3's own code for which are on and where their homes
are (`internal/join/t3homes.go`). An instance that is off is named under "Not done". The file holds
API keys, so join decodes only those fields, takes an environment value only by name and only if T3
doesn't mark it sensitive, and never prints the file.

## A session that started outside the repo

#200. The MCP server picks its repo from the directory the agent started it in, so a session started
in a parent folder, the home directory or a multi-repo workspace would never get a name in the repo it
then worked in. So each server publishes a record of itself (its PID, its agent's PID, Claude Code's
session ID, its clone, whether it is on) in `murmur/sessions/` in the user's config directory.
`mur join` finds the record of the session that ran it: the nearest ancestor of the command that is a
server's parent (`CLAUDE_PID` only where ancestors can't be read, since an agent Claude Code starts
inherits it). Join leaves a move; the server picks it up on its next look, turning off where it was
and on in the joined clone.

- **One repo at a time**, because the tools take no repo and two meshes would need one on every call
  and message. So a move takes the session out of the repo it was in. A move doesn't stand in for
  consent.
- **Where sessions can't be told apart**, nothing moves. Where one process runs several sessions
  (Codex's app server in T3), join moves none and says so. OpenCode's one server serves every session
  in its directory, so it publishes a record marked fixed; a join from an OpenCode that Claude Code
  started is refused rather than moving Claude's session.
- A move carries the agent's start time and session ID, so a new process that took a dead agent's PID
  doesn't follow it. It ends the old registration and any call still on its way to the old daemon. A
  session that moves in lacks the new repo's MCP instructions.
- A team can keep a repo just for Murmur and join its clone from wherever they work (`mur join -C`,
  `docs/agents/different-repos.md`); commits made in the other repo aren't credited ([Claude Code's
  hook is per user](clients.md#claude-codes-hook-is-per-user)).

## Reloading MCP servers

What a session needs after `mur join`, since the agent that ran it started before the server was
registered:

| Client | A server registered after the session started | `tools/list_changed` from a running server | What loads it |
|---|---|---|---|
| Claude Code | Ignored | Honored | A restarted process |
| T3 Code, Claude | Ignored | Honored | Press Stop, then send any message: T3 restarts the Claude process |
| T3 Code, Codex | Ignored (a new thread loads it from `config.toml`) | Ignored | A new thread |
| Pi, terminal (#864) | Ignored: the extension that registers it loads as a session starts | Honored | `/reload`, or a new session |
| T3 Code, Pi | Ignored | Honored, by the same Pi | A new thread: Pi's RPC mode, which T3 runs, has no `/reload` |
| Antigravity (T3 Code, #890) | Ignored | Honored | A new thread in T3 Code, or restart `agy` in a terminal |

Join tells a Pi session apart by `PI_CODING_AGENT=true`, which Pi sets for every process it starts; a
Claude Code or Codex that Pi started inherits it, so their own variables win. Pi's advice is
`/reload` (in T3, a new thread) whether or not this join wrote the extension, since join can't tell
whether this session loaded it.

Because `list_changed` is honored where it matters, the server is registered once per user and starts
in every session as a passive server: after the first join, a Claude Code session in any repo gets
the tools the moment that repo is joined. A session that began before the registration needs the
restart in the table. `join` says which for the agent that ran it, by `CLAUDECODE`, and
`T3CODE_CLI_PATH` or, from T3's headless server, `T3CODE_THREAD_ID` (#790): in T3, Stop and a
message; in a terminal Claude Code, exit and `claude --continue`; in Codex, a new thread. Codex's app
server has a `config/mcpServer/reload` request that would refresh a running thread, but T3 never
sends it.

Not verified: that `claude --continue` loads the server, that Codex honors
`default_tools_approval_mode = "approve"` in a live thread, which variables Codex sets for its
commands (with none, `join`'s advice covers every client), whether a project-level Codex config is
read, and approval outside full-access mode (#55).
