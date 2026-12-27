# Settled threads and delegates

Some sessions stay off the mesh: T3 threads that are settled, and threads that another thread
started unless both the repo and this device allow subagents (#1499).

- **Subagent settings** (2026-12-08, #1499). Subagents stay off the mesh unless two switches are
  both on:
  - *Per repo:* **Subagents can use Murmur** (`RepoPolicy.SubagentsOff`, on by default). Set by
    the mesh owner in Repo settings or `mur owner subagents [on|off]`.
  - *Per device:* **Let subagents on this device use Murmur** (`settings.json`'s `allowSubagents`,
    off by default). Set per repo in This device, across repos in All repos, or with
    `mur subagents [on|off]`.
  - With either off, a recognized subagent does not join the mesh, takes no new name from the pool,
    is not listed in `who` (even to itself), cannot send, set status, tag, mute or `lookup`, and
    receives a refusal naming which switch is off and its parent so it stops trying. New commits
    are credited to its parent when its parent is known (past commits made while allowed stay on
    the subagent); turning a switch off clears queued child inboxes and drops in-flight/pending
    subagent sends. Until this clone has verified the repo's policy (such as on a fresh clone
    before first sync or during an upgrade/rollback replay), both the daemon's child gate and the
    Claude hook gate fail closed with a retryable message. `RepoPolicy.SubagentsOff` is `*bool`
    so an older owner omitting the field preserves the last explicit setting, and `state.json`
    records `subagentPolicyCached` so a v0.5.7 rollback forces replay on re-upgrade.
  - With both on, independent subagent sessions (T3 delegates, Codex, OpenCode, Pi and Hermes)
    join the mesh as their own sessions, automatically carry the reserved `subagent` tag
    (`internal/tags.Subagent`, which no session or human can add, remove or crowd out of the tag
    limit), keep their own commits and inbox, and can send and receive like any session.
  - *Claude Code's `Agent` tool* runs inside its parent's process sharing one MCP server, so it
    never registers a session of its own; when subagents are off, Murmur's `PreToolUse` hook sees
    `agent_id` on `mcp__murmur__*` calls, asks the daemon (`OpSubagents`), and denies the call
    (failing closed if the daemon cannot confirm both switches are on). When both switches are on,
    the tool call goes through its parent's session rather than a separate `subagent`-tagged
    session. Shared-server subagents in Cursor, Grok and Muse are not gated by the hook, and shell
    commands run by a subagent still see the user's `mur` CLI.
- **Settled T3 threads are offline** (Tyler, 2026-11-07, #189). A thread T3 shows as settled
  (`settledOverride` in the thread's payload), archived or deleted leaves presence, so `who`,
  `lookup` and the page show it gone. Its device lists it in presence's `offline`, and a daemon that
  reads that refuses a `send` to it; a message that reaches the device anyway, from a daemon that
  hadn't read it yet or is older than the field, is dropped. Typing in the thread unsettles it, and
  it is back with the next read. T3 settles many threads by itself, often the moment a turn ends, so
  this takes most finished T3 threads off the mesh.
- **A sender is told that a settled thread won't answer its message** (Tyler, 2026-12-27, #1738),
  once, from Murmur, for a direct message to a session in T3 that it hasn't answered. The notice
  says whether the session read it, was sent it as a turn, never read it, or had it dropped on
  arrival. Several messages from one sender to one session that got as far, found at once, share a
  notice.
  - *The recipient's device decides*, as it alone knows what its session read and sent. It lists the
    message in presence (`unanswered`, at most 50, for a day), and the sender's device tells the
    sender. A message between two sessions of one device is told of there and stays out of presence.
    A run that is sending an answer holds the notice back, and the answer is noted there as it goes
    out, so it wins even when the presence comes first. `offline` can't carry this: it names
    subagents kept off the mesh too, whose senders are told nothing.
  - *Any message from the session to the sender since counts as the answer*, one to everyone or to a
    group the sender is in too: Murmur can't tell what a message answers.
  - *The thread has to have been settled for a minute with no run going*, so one opened again soon
    leaves nobody told. A message dropped on arrival is told of at once, as it is gone either way.
  - *A notice of a message that was read or handed over has no body.* It never starts a turn or
    keeps one going. T3 settles many threads as their turn ends, so these are the common ones, and
    the sender has nothing to do about them.
  - *"Was sent it as a turn" is as much as Murmur knows* of a handoff, unless the sender asked for
    receipts: it doesn't see the turn read, and a send that timed out, or that a restart cut short,
    may have got through.
  - *What it costs:* a record of each such message in `state.json` for a day (at most 200), about
    50 bytes of presence for each one listed, and a presence push when one is added.
  - *Not covered:* sessions outside T3, which have no settled state, messages from before the
    daemon had this, and a sender or recipient whose daemon doesn't.
- **Delegates** (Tyler, 2026-11-07, #188) are threads another thread started: a T3 `delegate_task`
  child or a provider's subagent thread. T3 marks one with `lineage.parentThreadId`. With subagents
  off, a refusal names its parent's session and tells it to ask the thread that started it.
  - *When it is known.* The daemon reads a thread's state as its session registers, so a delegate's
    first `send` is refused and it is never listed (#945). A Codex server in T3 learns its thread
    from its first tool call, so a Codex delegate is listed until then; its first `send`, `status`,
    `tags` or `mute` waits for the thread to be looked up (#966).
  - *When the lookup fails*, or T3 hasn't written the thread's row yet, it is tried once more (#980,
    #1000) and then the call goes on: it fails open (Tyler, 2026-11-22, #993), as a delegate's message
    going out is awkward, not harmful, and a T3 database Murmur can't read mustn't stop T3's sessions
    sending. The policy check above fails closed.
- **Pi** (2026-11-11, #457; updated #1499) has no subagents of its own; packages add them.
  `pi-subagents` (0.31.0) runs each as a child `pi` that loads the user's extensions, Murmur's
  among them, and sets `PI_SUBAGENT_CHILD=1`. When `allowSubagents` is off in `.git/murmur/settings.json`
  (the default, checked when the child `pi` starts), Murmur's extension does nothing; when on, it
  registers with `MURMUR_PI_SUBAGENT=1` so the daemon marks the session as a child (`Route.Child`),
  enforces repo policy (even if `T3CODE_CLI_PATH` was inherited without a T3 thread), and adds the
  `subagent` tag. Because `pi-subagents` exposes no parent session ID, a Pi child carries no parent
  name and its commits are not redirected when kept off. Not covered: `@gotgenes/pi-subagents` (16.6.0) makes its subagents inside the
  parent's process, where nothing tells them apart; nobody has run one to see whether it registers.
- **Hermes** (#1499): Murmur's plugin learns `parent_session_id` from `subagent_start` and passes
  `MURMUR_HERMES_PARENT` and `MURMUR_HERMES_PLUGIN_V=2` to `mur tool`, which marks the session as
  a child (`Route.Child`, `Route.ParentNative`), so the daemon keeps it off when subagents are off
  and lists it with the `subagent` tag when allowed. An already-running Hermes gateway using the
  older pre-#1499 plugin (which rewrote child calls to the parent's session ID and omits
  `MURMUR_HERMES_PLUGIN_V`) is refused after refreshing the plugin on disk, telling the user to
  restart Hermes; the subagent switches apply to Hermes once the gateway reloads the updated
  plugin. Child sessions skip the plugin's delivery socket and hooks, so an enabled Hermes child
  registers when it calls a Murmur tool and polls `inbox` manually.
- **Muse Code** (2026-11-15, #458): a subagent shares its parent's `MUSE_SESSION_ID` and `mur mcp`,
  so it stays off the mesh and speaks as its parent (seen with Muse 1.4.14 in T3).
- **The subagents Codex spawns are delegates too** (Tyler, 2026-11-12, #454), outside T3 Code, where
  T3's database knows nothing of them. Since #447 such a thread could otherwise be handed a turn
  nobody asked for ([handoff](handoff.md)).
  - *The mark is Codex's own.* Its state database (`state_N.sqlite`, `threads.source`) holds a JSON
    object with a `subagent` key, naming the parent, for a thread Codex made for another (one a
    thread spawned, a review, a guardian), and a plain word for one a person's client started.
  - *The call says so too* (#487, protocol 20). A subagent's tool calls carry `thread_source`
    "subagent" and `parent_thread_id` in `_meta`'s `x-codex-turn-metadata`. Codex starts a
    subagent's MCP server only for its first call to that server's tools, which follows within about
    15 ms, while a person's thread gets its servers when it starts (Codex 0.164 and 0.167, `codex
    exec` and `codex app-server`, with a scratch MCP server, 2026-11-12). So a Codex server outside
    T3 holds its first hello for up to a second for a call, and tells the daemon what the call said:
    a subagent registers as a child, is never listed, has no start or stop logged, and its first
    `send` is refused. The cost: `codex exec` fires its first prompt's hook before the held hello,
    so that hook finds no session.
  - *The thread's ID* comes only from a Murmur tool call. Codex's hook reports one earlier, but a
    hook is paired with a session by process, and a subagent runs in its parent's process, so a
    hook's ID marks nobody.
  - *Inside T3* nothing is read from Codex. Tyler's rule (2026-11-12, #452): a thread shown in the
    user's list of sessions is on the mesh, and for T3's threads T3's database says which those are.
  - *No handling for subagent tools* (Tyler, 2026-11-12, #481). A tool that runs Codex as another
    agent's subagents, such as Tyler's own Claude Code plugin codex-sub, gets threads that Codex
    records as a terminal's, so such a thread is on the mesh like any Codex session. Recognising one
    would be special handling in a shared tool for one person's plugin.
  - *What is left.* A parent is named only if the thread that spawned it has called a Murmur tool
    too. Nothing is saved: after a daemon restart a Codex child is marked again at the first read. A
    Codex subagent of a thread in T3 is left to T3. Murmur's own server wasn't run under a live
    Codex subagent: Codex's side was seen with the scratch server, and Murmur's with stand-ins.
- **A hook can say its session is a child** (2026-11-12, #452, protocol 19). Where the client knows
  a session's parent and Murmur has a hook in it (OpenCode's plugin, #455), the hook's request
  carries `child` and, if it knows, `parentNative`, the client's own ID of the session that started
  it. The daemon keeps that by the session's own ID, so it holds for a session whose MCP server
  registers after the hook spoke. Nothing takes the mark off: a session started by another doesn't
  stop being so.
