# Joining a repo

Decided 2026-10-29 (#55), built the same day. Tyler's requirement: setup should feel like magic, and
T3 Code users are the main customers, but the user should still know Murmur is running and choose to
join. So a repo that uses Murmur says so in a section of `AGENTS.md` and `CLAUDE.md`; an agent
without Murmur's tools asks its user whether to join; and on a yes it installs mur and runs `mur
join`, which does the rest. Since 2026-11-23 (#830) the section only invites: what sets a repo up
is its bus refs, which `mur init` pushes ([the bus refs](#the-bus-refs-set-a-repo-up)). Tyler also
decided that messaging gets no commands (`who`, `send`, `inbox` and `log` were removed): "If
everyone is using the CLI, there will be no one to message." Agents message through MCP, and people
use the page. Since 2026-11-21 (#913) an agent Murmur has no tools for runs commands that do the
same (`mur who`, `mur send` and the rest) in its shell instead ([any agent in
T3 Code](clients.md#any-agent-in-t3-code-the-shell-commands)).

## The marker

- **`mur init`** writes a section between `<!-- murmur:start -->` and `<!-- murmur:end -->` into
  both files, creating either if missing and rewriting the section in place on a rerun. It is six
  lines, since every agent that opens the repo reads it whole (Tyler, 2026-10-29, after a first
  version of about twenty): the repo uses Murmur, and two links into `docs/agents/` by raw GitHub
  address, which work without login. `join.md` is for an agent without the tools (ask the user, say
  what joining does, install, run `mur join`); `use.md` is for one with them. A test holds the links
  to files that exist. An agent whose sandbox blocks its web fetch can't open them, so mur carries
  the pages too: `mur docs join` prints one as the installed version has it (#831).
  `docs/agents/pages.go` embeds the files themselves, so no copy can drift. The section still gives
  the links (Tyler, 2026-11-16). With no network at all, installing and joining fail anyway. An older `init` put an `.mcp.json` entry and a hook in
  `.claude/settings.json`; `init` now removes Murmur's own entries from those. Committing installs
  nothing on a teammate's machine.
- **`init` pushes its commit to the default branch** (Tyler, 2026-11-01, #119). Run in a T3
  worktree, the old "review and commit" landed the section on that worktree's branch at best, so
  teammates' agents on main never read it. Now `init` builds the commit on the remote's default
  branch with a temporary index and `commit-tree`, touching no working tree, and pushes it, never
  forced; a push rejected because the branch moved is rebuilt on the new tip, up to 3 tries. One the
  server refuses for its own reasons (a protected branch) goes to a branch `murmur-init`, and `init`
  prints the page that opens a pull request from it. The checkout is fast-forwarded only when
  nothing local stands in the way (git refuses a pull over an uncommitted change to a file the pull
  brings, even an identical one, checked 2026-11-01). `init --no-push` is the old behavior.
  `docs/agents/setup.md` is the page an agent follows when asked to set Murmur up.

## The bus refs set a repo up

Tyler's direction (2026-11-23, #830): join looks at the remote's `refs/murmur/*`. Both
`mur init` and `mur init --refs-only` make those refs before teammates can join. The default form
also puts the invitation on the default branch or a branch for a pull request. `init --no-push`
only edits local files.

On a fresh mesh, init writes two root commits on the empty tree without touching the index or
any branch:

- `refs/murmur/team` gets the first team key, sealed by the initializing clone. The first
  push wins a lease on the empty ref and establishes the [mesh owner](encryption.md#mesh-owner).
- `refs/murmur/names` gets an empty registry (`bus.NamesGenesis`). Once it is on the remote,
  teammates with Murmur 0.5.4 or later can join even when the repo has no branches.

Existing refs are left in place. Older meshes may have an unsealed empty team root or no team ref.
Their first daemon still makes the first epoch if it is missing.

## What `mur join` writes

It refuses, before writing anything, in a repo whose remote has no `refs/murmur/*`, and says the repo
needs `mur init`. It asks with one `ls-remote` within 15 s, the round trip a daemon makes every few
seconds. Any bus ref counts, not only the two init makes, since every clone that has joined adds its
own. A remote that doesn't answer in time, or can't be reached, fails the join with advice to run it
again; a clone with no remote is told to add one. Consent is recorded only after the refs are found,
so the consent file is the proof the repo was set up too.

The `ls-remote` runs with no controlling terminal (`gitx.Git.NoTerminal`, a new session on Unix):
`GIT_TERMINAL_PROMPT=0` doesn't stop ssh asking for a key's passphrase on `/dev/tty`, and an ssh left
asking after the limit ended git would hold the user's terminal. A new session leaves the user's
`core.sshCommand` and `GIT_SSH_COMMAND` alone, which forcing `BatchMode` would not, and
`SSH_ASKPASS_REQUIRE=never` keeps ssh from asking in a window instead. The public-repo report that
join and init make (`internal/publicrepo`) runs its git the same way.

Everything it writes is outside the repo's tracked files:

| What | Where | Per |
|---|---|---|
| Consent | `.git/murmur/joined.json` (0600) | clone, so every worktree of it |
| The MCP server, for Claude Code | `claude mcp add --scope user murmur -- <absolute path of mur> mcp` | user |
| Permission for its tools | `mcp__murmur` in `permissions.allow` of Claude Code's `settings.json` | user |
| The MCP server, for Codex | `[mcp_servers.murmur]` in `config.toml` of `$CODEX_HOME`, else `~/.codex`, with `env_vars = ["T3CODE_CLI_PATH", "CODEX_HOME", "T3CODE_HOME"]` and `default_tools_approval_mode = "approve"` | user |
| The MCP server, for OpenCode, Muse Code, Pi, Grok, Antigravity, Cursor and Kiro (beta) | see [other agents](clients.md) | user |
| The plugin, for Hermes (beta), turned on and allowed to start turns | `plugins/murmur/` in Hermes' home and each of its profiles, `murmur` in `plugins.enabled` and `plugins.entries.murmur.allow_gateway_injection: true` in each one's `config.yaml` ([Hermes](clients.md#hermes-beta)) | user |
| The skills, `murmur`, `murmur-pro` and `murmur-manager` (`internal/skills`) | `skills/<name>/SKILL.md` in the home of Claude Code, Codex, OpenCode, Pi, Cursor (`~/.cursor`), Kiro (beta) and Hermes (beta, and each of its profiles), and `config/skills/` in Antigravity's; Muse Code and Grok document no skills folder (2026-11-08) | user |
| The hook for Claude Code, on `PreToolUse`, `PostToolUse`, `PostToolUseFailure`, `UserPromptSubmit` and `Stop` | `settings.json` in each Claude Code home ([Claude Code's hook is per user](clients.md#claude-codes-hook-is-per-user)) | user |
| The hook for Codex, on `UserPromptSubmit`, `PostToolUse` and `Stop`, approved | `hooks.json` in each Codex home, its trust in `config.toml` there ([Codex's and Grok's hook](clients.md#codexs-and-groks-hook)) | user |
| The hook for Grok, on `PostToolUse` and `Stop` | `hooks/murmur.json` in Grok's home | user |
| The hook for Muse Code, on `UserPromptSubmit`, `PostToolUse` and `Stop` | `hooks` in each Muse home's `settings.json` ([Muse's hook](clients.md#muses-hook)) | user |
| The hook for Antigravity, on `PreInvocation`, `Stop`, and before and after `run_command` | a `murmur` entry in `config/hooks.json` in each Antigravity home ([other agents](clients.md#antigravity)) | user |
| The hook for Cursor, on `sessionStart`, `beforeSubmitPrompt`, `postToolUse` and `stop`, and the allow rule `Mcp(murmur:*)` | `~/.cursor/hooks.json`, and `permissions.allow` in Cursor's `cli-config.json` ([Cursor](clients.md#cursor)) | user |
| The hook for Kiro (beta), on `UserPromptSubmit` and `Stop` | `hooks/murmur.json` in Kiro's home | user |
| The daemon | started, if none is running | clone |

- **Cursor's and Kiro's entries** (#1199, 2026-11-23). Where the user already has a `murmur` server
  in `mcp.json`, join sets its `command` and `args` and keeps their other fields (an `env`, say), as
  Codex's join does; uninstall takes the whole entry out, as Codex's does with its table (one left
  with only the user's fields would be a server with no command), and says which of their fields went
  with it. An allow rule is a line among the user's own that Cursor and Kiro
  rewrite, so nothing in it says who added it: join records each rule it adds in `.murmur-join.json`
  beside that permissions file, and uninstall removes only a recorded one. A rule that was there
  before join, or that an older mur added without a record, stays, with a note. A `murmur` entry
  that is a remote server (a `url`, or a `type` other than `stdio`) is a collision (#1213): join
  refuses it before editing the file or writing any allow rule, and says so; uninstall leaves it. Cursor
  also writes no hook or allow rule when its server couldn't be registered, for any reason. Join and uninstall in
  a scratch home also refuse a home whose `mcp.json`, `hooks.json`, permissions file, record or
  skills are links to files outside the temporary folder (#995).
- **OpenCode's, Antigravity's and Muse's entries** (#1364, 2026-11-29). Join sets its own fields on
  a `murmur` entry the user already has and keeps the rest, as for Cursor and Kiro: OpenCode's `type`
  and `command`, Antigravity's `command` and `args`, Muse's `command`, `args`, `mode` and its own
  variables in `env` (a variable the user added stays; a null `env` is filled in, as a missing one
  is). An entry that isn't an object, a null one included, is refused, as Cursor's and Kiro's are.
  Muse's `required` is the one field join takes out: beside the `mode` join sets, Muse 1.4.14 drops
  every MCP server (`muse.go`).
- **OpenCode's entries, wherever they are** (#1401's re-check, 2026-11-29). Which entry OpenCode
  uses is from its source at v1.19.6, v2.2.0 and v2.4.3. OpenCode 1 merges the version 1 entries
  (`mcp.murmur`) of `opencode.json` and then `opencode.jsonc` key by key, and ignores version 2's.
  OpenCode 2 takes one entry whole, the last there of `opencode.json`'s version 1 entry, its version
  2 entry (`mcp.servers.murmur`), then `opencode.jsonc`'s two. It ignores a version 1 entry with no
  `type`, and an entry that says neither on nor off is on. Join changes nothing OpenCode uses but its
  own fields, so on or off stays as it was:
  - An entry of the shape join writes is updated where it is, in either file, and keeps the rest.
    Join adds no `enabled` or `codemode` to it.
  - The other shape's entry moves to join's shape in its own file where that version uses it:
    OpenCode 2's version 1 entries with a `type`, or, for OpenCode 1, version 2's where there is no
    version 1 entry at all. Where the version uses none, every entry of the other shape moves. It
    says the same in the new shape: version 1 turns a server off with `"enabled": false`, and version
    2 with `"disabled": true`. It keeps `environment` and `cwd`, which both read the same, and to
    version 2 also `codemode` and a version 1 `timeout`, as `catalog` and `execution`
    (opencode.ai/docs/migrate-v1). The rest of it goes: version 2's object `timeout`, `protocol` and
    `pool`, and its `codemode` when it goes to version 1, as OpenCode 1 isn't known to read it.
  - Every other entry of the other shape goes, as that version ignores it.
  - Only a config with no entry of either shape gets a new one, with `"enabled": true` or
    `"codemode": false`, in the `.jsonc` when both files are there.

  Each file is edited on its own, and nothing is copied from one to the other, so a write that fails
  leaves on or off as it was. A version join can't learn is taken for OpenCode 1, whose shape both
  versions load. Where both shapes are there and disagree, one of version 2 then takes the version 1
  entry's word rather than its own version 2 entry's. Before #1401's re-check, join wrote its own
  entry in the `.jsonc` and made the `.json`'s join's whole (#136), and an off a user had set could
  come back on.

  A remote `murmur` entry is refused, and nothing is written: OpenCode's `"type": "remote"` or a
  `url`; Antigravity's `serverUrl`, `httpUrl` or `url`; Muse's as Cursor's. Their uninstalls take the
  whole entry out, as before, without listing the user's fields.
- **Grok's hook file** (#1364). `hooks/murmur.json` is join's while it is exactly what join writes
  for a command in one of the forms join writes, each with its own kind of absolute path (sh's quotes
  round a Unix one; a bare one, or PowerShell's `&`, before a Windows one with backslashes, whichever
  system reads it), whose file name is Murmur's binary (`mur`, `mur.exe`): the file has been the same
  since Grok first got the hook (#225) but for that command, so a file from an older join, or from a
  binary that has since moved, is updated. Any other file there (a longer timeout, a hook of the
  user's own, a wrapper script, a bare `mur` from PATH, a link) is left as it is, with a note on how
  to get join's back; Murmur's server is still registered. So is one for a binary someone renamed
  (`mur-dev`), and another program called `mur` at an absolute path is taken for join's. Uninstall is
  unchanged: it takes out a file that has ` hook grok` in it.
- **The skills** carry the judgment the tool descriptions don't: when Murmur is worth a turn, and
  how to coordinate over several messages (#206). The third, `murmur-manager`, has a session run a
  team of agents as its user's GEM, general engineering manager (#548, #779); a model may load it
  on its own, so it opens by saying to follow it only when the user has made the session the
  manager in words. A SKILL.md of the same name without the skills' marker comment is the user's
  own and is left alone. They cost every session of those agents their
  descriptions' worth of context in any repo, so each description says it applies only where the
  session has Murmur's tools (until #830, where the repo had the Murmur section). The folders are from each agent's documentation, not tried in a
  session (2026-11-08). OpenCode also reads `~/.claude/skills`, so beside Claude Code it sees each
  skill twice.
- **Edited, never replaced.** A client that isn't installed is skipped. Other servers, settings and
  comments stay, and a form join can't edit safely is reported, not guessed at; `codex mcp add`
  isn't used because it rewrites the whole file. The server's path is absolute, so it starts
  whatever PATH the client has. Claude Code runs hook commands through a shell, which would split a
  path with a space and eat a Windows path's backslashes, so the hook command is the path in double
  quotes with forward slashes (measured under Claude Code 2.1.312, 2026-10-29). A config file that
  is a symbolic link (a dotfiles repo's) is written through. A hook file the repo tracks gets no
  hook (2026-11-09), since it would carry this machine's path to mur into the next commit.
- **Run again**, `join` changes nothing and says so; it fills in what is missing and repoints an
  entry whose binary moved.
- **`mur join --leave`** removes the consent and the hook an older join put in each working tree,
  and stops the daemon. It leaves the server registered, with its hooks, since those are
  per user and do nothing where the user hasn't joined, and says how to remove them.
- **What it prints**: what it did, what went wrong, and "Tell your user", chosen from which agent
  ran it (see [reloading MCP servers](#reloading-mcp-servers)), so the agent can say exactly what to
  do next.
- **It never runs silent past an agent's timeout** (#829, 2026-11-16). An agent runs `mur join`
  under a timeout of its own, often piped through `tail`, and one that kills it sees nothing: in
  #813 that looked like a broken install. Its steps each had a bound (a minute for each `claude mcp
  add`, 15 seconds for the daemon, 30 for the public-repo report), but they add up past 2 minutes
  with a few Claude Code homes. So the whole join has one deadline, 90 seconds. When it passes, join
  stops at the next step and reports one problem naming the step it was on; a rerun does only what
  is missing. The public-repo report is the exception: it is best effort, a daemon retries it, so
  the deadline cutting it short fails nothing. `claude mcp add` is waited for a second past its
  kill, since an npm install's `claude.cmd` leaves node holding its output on Windows. A step that
  runs past 5 seconds says "mur join: still <step>" on standard error. Moving the caller's session
  in afterwards (up to 10 seconds) is outside the deadline.
- **A test's home keeps a test's join to itself** (#995, 2026-11-22). A test join in a scratch home
  still read the shell's `CLAUDE_CONFIG_DIR` and T3's settings, and pointed the user's own Claude
  Code and Antigravity at a test build that was later deleted. So when the home (`HOME`,
  `USERPROFILE`, or the one Go reads) is inside the temporary folder (`os.TempDir`, `/tmp`,
  `/var/tmp`), join and uninstall leave every agent configuration outside that folder alone, don't
  read T3's settings from outside it, and say which variable pointed there. A path counts by where
  its links lead, junctions included. Nobody's real home is in the temporary folder, so users never
  see this; `--outside-home` turns it off (a container whose `HOME` is under `/tmp`, say). A binary
  in the temporary folder isn't refused: `go run` puts one there, and refusing it would be a new
  rule for real homes too.

## `mur uninstall`

Tyler, 2026-11-10, #399. A leave can't remove the per-user entries, because one entry serves every
repo the user joined and a leave can't tell whether its repo was the last. Uninstall can, because it
reads the record of this machine's clones (`internal/clones`).

- It refuses while a clone on the record is still joined, or with `--leave` leaves each first. It
  then takes out what join wrote per user in every agent configuration join registers in, T3's
  instances included, by join's rules: links written through, JSON re-parsed before it is written, a
  form join wouldn't edit refused, and the user's other entries kept byte for byte.
- Codex keys a hook's trust by its group's place, so the user's own groups after Murmur's move up
  one and their trust entries are renamed with them, and Codex doesn't ask about them again.
  `hooks.json` goes back as it was if a `config.toml` can't be written: once Murmur's groups are
  out, nothing tells a rerun where they were.
- Hermes (#1183, #1184): it deletes the plugin's folder where its files are Murmur's, and takes
  `murmur` out of `plugins.enabled`, leaving `enabled: []` where it was the only one, and the grant
  out of `plugins.entries.murmur`, with any block that leaves empty, unless the block's line has a
  comment. A grant set to true goes even if the user set it before joining, as nothing tells the
  two apart; one set to anything else stays.
- A clone whose cleanup didn't finish, or whose folder isn't there now, stays on the record so a
  rerun finds it (Sol's reviews, 2026-11-10). Murmur's folder in the user's config directory goes
  last, unless a running MCP server still needs its record there; it also held `id`, the random user
  ID 0.2.3's check-ins sent, which nothing reads since #199 (#430).
- **What the clones share goes with the last of them** (#1347, 2026-11-28): the settings for all
  repos (`all-repos.json`) and the record of update checks (`releases.json`), each with its lock and
  half-written files. For one set and then the other, uninstall takes the lock, counts the clones
  again, since one may have joined meanwhile, and deletes the files, the lock's last. Each count
  lists the folder twice, as one listing can miss a file renamed while it is made. A clone's file
  still being written counts if it is dated within a minute of now, so one can still be deleted if
  the clock jumps or the join pauses for longer. If the lock is in use for 2 seconds or a file can't
  be deleted, uninstall leaves what is left and says so. That doesn't fail it, and another run
  finishes once it safely can. Links, folders and files it doesn't know stay, and no run removes
  them. That includes the record's own folder if it is a link, and a link or folder in a lock's
  place, with the files it is the lock of. If `all-repos.json` is left, a clone joined after a
  reinstall takes its settings, which can include the file switches. Joining takes neither lock, so
  a clone that joins after the last count joins without the settings, and if the folder goes as it
  joins, its record may not be written until its daemon next starts.
- **Uninstall looks for a clone's consent before it deletes the file of a clone it left** (#1347),
  in case the clone rejoined, and again after, when it puts the file back if the clone joined in
  between. It knows the clone from leaving it. Until the review of 1a0c3576 it read the record again
  instead, and deleted the file of a joined clone that reading missed. A consent it can't look for
  counts as there, and is a problem, as is a file it can't put back. Either keeps what the clones
  share. After the second, `mur join --leave` in that clone comes before another uninstall, which
  wouldn't find the clone, and could delete what the clones share while it is still joined. A crash
  between the two looks still loses the file, a clone that leaves at that moment can stay on the
  record, and an uninstall that counts the clones between them can delete what they share, even one
  that saw this clone's consent or put its file back before. So can a single uninstall that saw the
  consent and kept the file, if a leave that began before the clone rejoined then deletes that file,
  which leaves the clone joined and off the record (#1350, #1357). In a case-sensitive folder on
  Windows, clones whose paths differ only in case share an ID, so the look may be in the other's git
  directory (not tested). This covers only that deletion. A joined clone can still lose its record
  elsewhere in an uninstall or a leave (#1350).
- **A record whose folder is a link to one that isn't there is a problem**, not a record that has
  gone (#1347). Uninstall says to bring the folder back, or to delete the link if the folder is gone
  for good. If it is Murmur's own folder that is such a link, the record still counts as gone
  (#1352).
- **While a clone may still be on the record, nothing in the report says to delete what holds it**
  (#1347), unless the clones are gone for good: not the record, Murmur's folder, or what that folder
  or its `sessions` links to. Deleting it could hide joined clones from every later uninstall. That
  is so when a clone is kept, the record couldn't be read or cleaned up, or a file in it named as a
  clone's is a link. The report points to where it says more instead. A clone that joins after the
  last listing isn't covered: the report can still say to delete the folder. Nor does this keep what
  the clones share: the counts skip a clone's file that is a link, which Murmur doesn't make, so
  those files can still be deleted while it is there (#1356).
- On Linux and macOS a daemon can open a lock's file just before uninstall deletes it, and lock it
  after, while another daemon locks the file made in its place. Both would write, and one save of
  the settings could be lost. So the updater, a save of the settings and uninstall each check that
  the file they locked is the one at its path (`proc.Held.StillAt`). A daemon built between #1315
  and #1347 doesn't check. Windows doesn't delete a file that is open the way Go opens it, so
  there uninstall closes the lock's file before deleting it.
- A daemon can still be running after uninstall. Its updater doesn't make the folder again. A save
  of the settings for all repos does, because a first save may have to.
- It leaves each repo's committed section, each clone's `.git/murmur` and bus refs, and the binary,
  which Windows can't delete while it runs, so it prints the command that does. A clone that joined
  before the record existed and whose daemon hasn't started since isn't on the record; its server
  entry is gone anyway, so nothing runs there.

## The server stays passive where it isn't joined

The user-scope entry starts `mur mcp` in every repo the user opens. The server is on only while this
user has joined in this clone (`Place.Joined`, the consent file), checked every 2 seconds, with no
network. Until #830 (2026-11-23) it also needed the marker, in this working tree or on the clone's
remote-tracking default branch; join now records consent only where it found the bus refs, so the
consent is enough, and a clone stays on after someone removes the section. Off, it advertises a tools
capability with no tools, contacts no daemon, and answers a stray call with why it is off. A join
turns it on through `tools/list_changed`, and a leave turns it off. MCP instructions are fixed at
initialize, so a server that started off never has them; the pages in `docs/agents/` carry that
guidance.

Nothing relies on the server alone, and each check sits where its harm would be:

- The server asks again before each registration, before starting a daemon and before forwarding a
  tool call, since its 2-second look can lag a leave. The top of `internal/mcpserver/activation.go`
  lists each place it asks.
- The daemon is per clone, so it needs only the consent. It checks at start, after its first sync,
  on every request but `stop` and `ping` (which reveal nothing, and are how a leave finds it),
  before each push of its own, before each handoff of a message as a turn (the one thing it does to
  the user's other programs), and once a second, stopping itself if the user has left. `mur daemon`
  and `mur ui` refuse in a clone that hasn't joined.
- `join --leave` forgets the consent before it stops anything, then waits up to 40 s for the
  daemon's lock (20 until #91, shorter than a shutdown may take), and reports a problem if it is
  still held. What it can't close: a push already past its check completes, and a starter already
  past its own check can still launch a daemon, which exits at its consent check before it opens any
  state.

A clone the user hasn't joined gets no daemon, no `refs/murmur/*` of its own and nothing published.
The hooks need no check of their own: they only talk to a running daemon, and the daemon runs only
with the consent.

## Every account T3 runs

T3 can start Claude Code with its own `CLAUDE_CONFIG_DIR` (a provider instance with a home path, as
`claude_personal` on Tyler's laptop, 2026-10-29) and Codex with its own `CODEX_HOME`. Until
2026-11-01 join wrote only to the home of the agent that ran it, so a thread under Tyler's other
account had no tools and nothing said why. Now it also reads T3's `userdata/settings.json` and
registers in the home of every provider instance that is on, following T3's own code for which are
on and where their homes are (`internal/join/t3homes.go`). An instance that is off is named under
"Not done". The file holds API keys, so join decodes only those fields, takes an environment value
only by name and only if T3 doesn't mark it sensitive, and never prints the file.

## A session that started outside the repo

2026-11-08, #200. The MCP server picks its repo from the directory the agent started it in, so a
session started in a parent folder, the home directory or a workspace of several repos never got a
name in the repo it then worked in. Now each server publishes a record of itself (its PID, its
agent's PID, Claude Code's session ID, its clone, whether it is on) in the user's config directory,
`murmur/sessions/`, and `mur join` finds the record of the session that ran it: the nearest ancestor
of the command that is a server's parent. `CLAUDE_PID` is used only where ancestors can't be read,
since an agent Claude Code starts inherits it and would move Claude's session instead of its own.
Join leaves a move, which the server picks up on its next look: it turns off where it was and on in
the joined clone.

- **One repo at a time** (Tyler accepted either answer; one was chosen because the tools take no
  repo, and two meshes would need one on every call and every message), so a move takes the session
  out of the repo it was in. A move doesn't stand in for consent.
- **Where sessions can't be told apart**, nothing moves. Where one process runs several sessions
  (Codex's app server in T3), join moves none and says so. OpenCode's one server serves every
  session in its directory, so it can't be moved; it publishes a record marked fixed, so a join from
  an OpenCode that Claude Code started is refused rather than moving Claude's session.
- A move carries the agent's start time and session ID, so a new process that took a dead agent's
  PID doesn't follow it. Moving ends the old registration, and any call still on its way to the old
  daemon. A session that moves in lacks the new repo's MCP instructions, which can't change after
  initialize.
- It lets a team keep a repo just for Murmur and join its clone from wherever they work (`mur join
  -C`, `docs/agents/different-repos.md`). Commits made in the other repo aren't credited ([Claude
  Code's hook is per user](clients.md#claude-codes-hook-is-per-user)).

## Reloading MCP servers

Measured 2026-10-29 on Claude Code 2.1.312, Codex CLI 0.164.0 and T3 Code: what a session needs
after `mur join`, since the agent that ran it started before the server was registered.

| Client | A server registered after the session started | `tools/list_changed` from a running server | What loads it |
|---|---|---|---|
| Claude Code | Ignored | Honored | A restarted process |
| T3 Code, Claude | Ignored | Honored | Press Stop, then send any message: T3 restarts the Claude process |
| T3 Code, Codex | Ignored (2026-10-30: a new thread loads it from `config.toml`; an older one still lacks it on its next turn) | Ignored | A new thread |
| Pi 0.99.0, terminal (2026-11-17, #864) | Ignored: the extension that registers it loads as a session starts | Honored: the tools came within seconds of a join and went within seconds of a leave | `/reload`, or a new session |
| T3 Code, Pi | Ignored | Honored, by the same Pi | A new thread: Pi's RPC mode, which T3 runs, has no `/reload` |
| Antigravity 1.5.13 (T3 Code, 2026-11-20, #890) | Ignored | Honored within seconds | A new thread in T3 Code, or restart `agy` in a terminal |

Join tells a Pi session apart by `PI_CODING_AGENT=true`, which Pi sets for every process it starts.
A Claude Code or Codex that Pi started inherits it, so their own variables win; a Pi that Codex
started has the same variables, and gets Codex's advice. Pi's advice is `/reload` (in T3, a new
thread) whether or not this join wrote the extension: join can't tell whether this session loaded
it, and one that started before any join wrote it, even another session's, never gets the tools
without that.

Because `list_changed` is honored where it matters, the server is registered once per user and
starts in every session as a passive server: after the first join, a Claude Code session in any repo
gets the tools the moment that repo is joined, with no restart. A session that began before the
registration needs the restart in the table, and `join` says which for the agent that ran it
(`CLAUDECODE`, and `T3CODE_CLI_PATH` or, from T3's headless server, which sets no
`T3CODE_CLI_PATH`, `T3CODE_THREAD_ID`, in its environment; #790): in T3, Stop and a message; in a terminal
Claude Code, exit and `claude --continue`; in Codex, a new thread. Not verified: that `claude
--continue` loads the server, that Codex honors `default_tools_approval_mode = "approve"` in a live
thread, and which variables Codex sets for its commands (with none, `join`'s advice covers every
client).

In T3 (Codex 0.164.0, 2026-10-30), a new Codex thread loads a stdio server from
`~/.codex/config.toml` with no approval prompt in full-access mode, and a thread from before the
server was added lacks it on its next turn. Codex's app server has a `config/mcpServer/reload`
request that would refresh a running thread, but T3 never sends it, so `join` tells a Codex thread
in T3 to open a new thread. Whether a project-level Codex config is read, and approval outside
full-access mode, were left to #55.
