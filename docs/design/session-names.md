# Session names

## Session names

Tyler's decisions, 2026-10-28 (#20). Every session has a two-word name (`quiet-otter`), unique in the
repo and never reused, even after its session ends. The name is the address: `send` takes it, `who`
shows it, and notices and `inbox` name the sender. A message still carries `device/session` on the
bus, so the event format is unchanged and a daemon that knows no names routes by it.

- **Taking a name.** A daemon picks a random free name and commits it on `refs/murmur/names`, one
  commit per record: the name, the device, Murmur's session ID (none for a name set aside), and the
  writing clone's commit fingerprint for the census ([counting](counting.md)). It pushes with a lease
  on the registry tip it last read. The name is the device's only if the push lands. Otherwise the
  daemon fetches, reads what it missed and picks again, backing off after 5 refusals in a row, up to
  5 minutes.
- **Names set aside** (#141). Landing a name took 2-16 s, so sessions showed as pending. So a daemon
  keeps 10 names registered ahead (`NamePool`; 10 since #145). A new session takes the oldest at
  once, without the remote, and the daemon records the assignment and sets another aside in the same
  push.
  - A later assignment of a reserved name counts only from the device that reserved it. A reservation
    of a name already in use counts for nothing. So a reader of the whole history and one that reads
    only what is new agree.
  - Until the assignment lands, other devices find the session by the name in its device's presence.
  - A daemon from before reservations reads one as a name in use, so it never hands it out.
  - Sending to a reserved name nobody has taken fails, saying that device has set it aside.
  - A device that never comes back, or a daemon that loses its state file, strands its names: at most
    10 per device, out of 1.25 million.
  - A first start with no network has no pool. Its sessions are pending, at `device/session`, and
    the daemon retries, at once when the remote is back.
- **A name follows the client's session ID** ([below](#when-a-session-stays-the-same-session)). The
  key is the T3 thread when the session has found one, else Claude Code's session ID, else the Codex
  thread ID, else the ID Murmur gave the session. The same key keeps its name across an MCP server
  restart, a daemon restart and a resume; different keys never share one. The key-to-name map is in
  the daemon's state file, so the client's ID is never published. A resume on another device is a new
  session there.
  - Two live sessions with one key would share a name, so the later gets a name of its own.
  - Two MCP servers of one client process (#38) each keep their own name while the inbox is kept
    (`later` in the state file), whichever reconnects first.
  - A second program on the same conversation takes the conversation's name once the first has gone.
  - A client that doesn't say which process it is counts as one process.
  - A restarted server process has a new ID, so a new name.
  - A key that comes back under another ID while its old session is in its grace takes the name with
    it, so messages aren't left in an inbox about to stop.
- **A Codex session outside T3 follows its thread** (#36). Codex's MCP server learns the thread ID at
  its first tool call (`_meta.threadId`), and the key is then `codex:<threadId>`. Codex keeps the ID
  across resume and compaction and renews it on `/new`, `/clear` and a fork, the life a name should
  have. A Codex CLI session whose server restarts has a new name until its first tool call, then takes the thread's name back, as a T3 thread does.
- **A Codex thread that moves between programs keeps its name** (#568). When another program resumes
  a thread (as the app does one begun in the command line; read in openai/codex at 5cb38e7, the app
  wasn't run), Codex keeps the thread ID, and each program starts its own MCP server. Once the first
  server has stopped, the name returns at the next tool call. While it runs (possibly after its
  terminal closed, [handoff](handoff.md)), two live sessions share one key. The session whose tool
  call showed the thread last takes the key and name, with what the other had unread. The other gets
  a new name and keeps it (`ThreadLeft` in the state file, so a daemon restart doesn't hand the name
  back).
  - Only a server's first registration, or its first word of the thread, does this, not one coming
    back from its grace. Only between client processes, and only outside T3.
  - The registry still has the name at the first session's address. What arrives there after that
    session has stopped is forwarded to the name's holder, or kept for the next session that takes it.
  - Cost: a person who returns to the first program talks to a session with the new name. Its server
    said the thread once and says nothing more; a Codex hook reports the thread with its process, but
    nothing acts on that yet. The first session's status stays with it, so `who` shows none under the
    thread's name until the agent sets one.
  - Not covered: until its first Murmur tool call, the second program's session shows the name it
    registered with. Whether a turn can be started in the app's session wasn't tried; the
    command-line route is taken only by a server whose parent program is named `codex`.
- **A Claude Code conversation that moves between the command line and T3 keeps its name** (#643). T3
  imports a command-line conversation and resumes its Claude session, and `claude --resume` continues
  one T3 had, so the Claude session ID is the same. The name key differs: the T3 thread's in T3, the
  Claude session's outside it. So a Claude Code session in a T3 thread gives its two keys one name:
  where one has a name and the other none, the other takes it (`shareNameLocked`). T3 wasn't run; its
  import and resume were read in its code.
  - With the other program's session still open, the Codex rule above applies, keyed by the Claude
    session ID: the session that registered last takes the name. A T3 session keeps its ID across
    server restarts (#642), so its `ThreadLeft` record goes at its next first registration.
  - A thread whose name came from the command line keeps its own address (`NamedFromCLI`): the
    registry has that name at the command line's session, which goes on using it, so taking the name's
    address (#642) would make both ask for one ID.
  - A T3 session that registers before it knows its thread has an ID made from its Claude session, as
    the command line's is, so the name's address can't say which the name was given to. A name given
    first to such a T3 session is recorded (`NamedInT3`), and only such a name lets the thread take
    that address. A session from before #643 that registered before it knew its thread has no record, so if it finds its thread after the
    upgrade it gets an address made from the thread; its name doesn't change.
  - Cost: after `/clear` in T3 the thread keeps the old conversation's name, but its Claude session
    is new, so the rule no longer matches the two. Whichever registers while the other runs gets a
    name of its own, and keeps it after the other stops, until the daemon works out its key again (its
    server registers again, a hook moves it, or it finds its thread). A command-line session whose
    server restarts after its grace, as `/mcp` can make it, takes the name back from a T3 session open
    on the same conversation.
- **Never reused, whatever happens to the registry.** A daemon keeps every name it has seen, in the
  registry's history or any presence, and the set never shrinks. A deleted, overwritten or
  force-pushed registry frees nothing. When the tip isn't readable, or its history no longer holds
  what was read before, the daemon at once writes a new root holding a snapshot of every name it has
  seen, leased on the tip it found, so a later-joining device learns what was taken. A listing with
  no registry, when one was read before, is checked again before it counts as a deletion, because a
  sync lists the remote before it takes the lock that records the daemon's own pushes (#80).
  - *What one record can add.* A snapshot counts only on the root of a history read from its start. A
    merge that brings in another root is damage to repair. A presence listing more than 200 sessions
    (`bus.MaxSessions`) is unreadable. Push access can still mark names used, more slowly; once 1,000
    random picks have all been in use, a daemon walks the lists for a free name.
  - *A name only a presence shows* (#40). The registry can lose a name while the device that holds it
    can't push, so a daemon that never read the name sees it only in that presence. A presence showing
    an unseen name has the next sync (not the same one: its fetch can be newer than the registry it
    listed) read the registry from its start and write the snapshot if the name isn't there. A push
    clears a repair only if it is a new root holding every name in use when it lands, since a sync can
    find a name lost while the push is out.
  - *Trust.* This lets a presence cause a rewrite of the registry, but gives no one more than push access already does. Whatever a presence names, fresh
    or stale, is used for good on every daemon that reads it and goes into any later snapshot. A seal
    shows a presence is its device's, not that the device is real ([encryption](encryption.md)).
- **Sending to a name.** A name is looked up in this device's sessions, then in this device's record
  of its last holder (below), then in the presence of the device the name is saved for, then at the
  saved address, so a message to a stopped session is kept for it. A device ID shaped like a name is
  read as a device if no session has that name.
  - *Which device a name is for* (#604). A presence and a registry record are whatever their device
    wrote. A daemon saves a name for the first device it reads it for. Once a name is set aside, only
    that device can give it an address, and only its presence answers for the name, up or not. If no
    session there shows it, the message waits at the saved address. A name only set aside has none, so
    the send fails and says which device set it aside. `who`, `lookup` and the page still show a name
    on each device that claims it.
  - Before #604, another device's presence could answer for a name while its device was away: a clone
    that lost its keys before #617 returned under a new device ID with its names. Sends to those names
    can now go to the old device ID, or, for a name the clone took from those set aside after losing
    its keys, be refused, live session or not.
  - *Cost.* A daemon keeps the first address or reservation it saves for a name, even if it's wrong.
    Sends to that name can then fail or go to another device, including in Private mode, even while
    the right device is online. Someone with push access can cause this if a daemon reads their record
    or presence before the right one; new and long-away daemons are most at risk. Restoring the
    registry doesn't clear what was saved, a repair can spread it, and wrong addresses saved by older
    versions stay. Nothing clears it automatically, a restart included. Sending to the full
    `device/session` address skips the name lookup.
- **A name a session has left.** A session that followed Claude Code (#9) or Pi (#1145) to another
  conversation isn't called its old name any more, but the registry still has that name down for its
  Murmur ID. A send to the old name reaches the session and says it is called something else now. An
  error saying the conversation ended would drop messages to a live session.
- **A session that has left presence is shown by one name** (#502), the same in the inbox, activity,
  `lookup` and the mute checks, so the name an agent replies to or mutes is the one it was shown.
  - This device's sessions go by the name they took last, which the device records.
  - Another device's goes by the name its presence last showed it by (#602). A session waiting on a
    new name lists the one it went by last (`was`), so every device shows it as its own device does.
    The device keeps that name a month after it was last seen (`peerNames`).
  - One never seen in presence goes by the first, by spelling, of the names the registry gave its
    address, since the registry keeps no order and a record's time is its writer's clock. That can be
    an older name; a send to it reaches the same session.
  - A session still listed without a name, whose name has moved to another session on the same device
    (as after a handoff with no name set aside), is shown by its address (#875).
- **A name held by another session** (#37, #46). A `/resume` back to an earlier conversation can put
  its name on a session whose Murmur ID isn't the one the registry has. The daemon records in its
  state file the last session to hold each name and the last name each session held.
  - A message for a session of this device that isn't running goes to the session that holds the name
    it last had, if that one is registered or stopped within `StoppedInbox` and the name is still the
    last it took: one hop.
  - A session that takes a name also takes the kept inboxes of stopped sessions whose last name it
    was. So a conversation comes back as whichever session takes its name next.
  - One ID can hold several names over time (after `/clear`), so a message sent by name also carries
    it, as `toName` (#45). The receiving daemon forwards by that name, not the address's last name,
    even while the session at the address runs. A message in a kept inbox goes to the next session to
    take the name it carries. A daemon from before that ignores the field and goes by the address. It stays at the address when
    no other session has taken the name since.
  - The sending device's mute, offline and do-not-disturb checks still look at the address's session.
  - A session that comes back under its own ID still takes its whole inbox, including messages for a
    name it left (#847).
- **A long-gone session's name is forgotten after 30 days** (#747). The daemon keeps the name each
  session took last, to label a stopped session and to pass a message for an old address on to the
  name's holder. T3 makes a new session for a thread at each MCP server restart, and all of
  `state.json` is written at every save, so the record is pruned: an entry goes 30 days after its
  session last took the name, unless the session runs, its inbox is kept, it holds the name, or the
  registry has the name down for it. After that, the session's old messages show its address on the
  page and in `lookup`, and a message sent to that address is dropped, as to any gone session.
- **V1 daemons** don't read the registry, and their presence has no names. Their sessions show
  without one and are reached at `device/session`.

## When a session stays the same session

A session's name lasts as long as its client treats it as the same conversation, so it follows the
client's own ID: a resume keeps the name, and `/clear` or a fork gets a new one (Tyler, 2026-10-28).
Researched 2026-10-28 on Claude Code 2.1.310 and 2.1.312, T3 Code 0.1.2 and Codex CLI 0.164.0; the
evidence is in #19.

| Client | The ID | Kept across | New on | Where Murmur can read it |
|---|---|---|---|---|
| Claude Code | session ID | compaction, every kind of resume, a killed process resumed | `/clear`, `--fork-session`, `/branch`, switching with `/resume` | A hook's `session_id` on stdin, always current |
| T3 Code | thread ID | everything, for good | a fork, which is a new thread | `T3CODE_THREAD_ID`, for Claude Code; else T3's database ([handoff](handoff.md)) |
| Codex | `threadId` | compaction, every kind of resume | `/new`, `/clear`, a fork | `_meta.threadId` on every MCP `tools/call`, and a hook's `session_id` |
| Pi | the session's file | `/reload`, its MCP server restarting | `/new`, `/fork`, switching with `/resume` | `MURMUR_PI_SESSION_FILE`, which Murmur's extension gives the server, and after a move the file it left (below) |
| Cursor | chat ID (`conversation_id`) | `agent --resume <id>`, `agent resume` | a new chat | A hook's `conversation_id`, and `CURSOR_CONVERSATION_ID` in its shell commands; none in an MCP server's environment, so the hook names it to the server ([Cursor](clients.md#cursor)) |

- **Claude Code's MCP servers can't be trusted with the ID.** `CLAUDE_CODE_SESSION_ID` is set once per
  server process and never updates. It goes stale after `/clear`, `/branch` or `/resume`, and under
  `claude -p --continue` it is wrong from the start. Hooks see the live ID and get `CLAUDE_PID`, the
  server's parent process. So the daemon learns the live ID from a hook and matches it to a session by
  that PID (#9). The session takes the name its new key has had, or a new one, and keeps its Murmur
  ID, inbox and place on the bus. Nothing is written to the bus, and the daemon's log names each
  switch by names only, since Claude IDs are never published. A PID moves only the sessions that
  registered with it. Where no session has the hook's PID (a wrapper between Claude Code and the
  server), the sessions with the hook's Claude ID are the hook's.
  - *Reconnecting.* Every response carries the Claude ID the daemon holds, and the server sends it in
    later hellos instead of its stale environment's. A daemon that restarts between a switch and the
    server's next call can bring the stale ID back until the next hook corrects it.
  - *The parent PID.* `mur join` registers mur itself with Claude Code, so the server's parent is the
    Claude Code process unless the user wraps it (`cmd /c` puts a `cmd.exe` between, on Windows). A
    wrapper means no PID match, so that session falls back to its Claude ID and doesn't follow.
  - *When it happens.* The hook isn't on `SessionStart`, so a session moves at its first tool call or
    prompt after the switch. Until then it shows its old name, and what is sent to that reaches it.
  - *Subagents.* A subagent's hooks carry its parent's `session_id` and `CLAUDE_PID`, with `agent_id`
    set (2.1.312). One started before a `/clear` may still report the conversation the session left
    (inferred, not seen; #231). So a subagent's hooks never move a session.
- **Under T3 the session is the thread**, not the provider's session under it. The Claude session ID
  under one thread changes when the user switches Claude accounts, and can return to an earlier one.
  Name and address both follow the thread ([below](#one-address-per-t3-thread)).
- **Codex's MCP servers get a bare environment**: about 20 Windows core variables, no `CODEX_*` or
  `T3CODE_CLI_PATH` unless the Codex config forwards them, as `join` does. So the server learns its
  thread at its first tool call. Hooks under Codex inherit the `CLAUDE_CODE_SESSION_ID` of any Claude
  Code session that started Codex, so that variable doesn't prove a hook runs under Claude Code.
- **A Pi session follows its moves** (#1145). Pi runs one session per process and moves it to another
  file on `/new`, `/fork` and `/resume`, and Murmur's extension restarts the MCP server on the new
  file. The server's ID is made from the file, so without the follow a move would make a new session
  with a new name, and messages to the old name would sit in an inbox nobody reads.
  - The extension passes on the file the session left, which Pi's `session_start` names
    (`previousSessionFile`, in Pi 0.99.0's types), and the server's hello says it (`From`).
  - The daemon gives the server the address of the session of the same Pi process that had that file,
    and the hello takes that session over, as a server back from its grace does. Its key, and so its
    name, follow the new file. Its address, inbox and place on the bus stay, so a message to the old
    name still reaches it ("A name a session has left", above), and `who` shows it once.
  - A `/resume` back to a file that had a name takes that name. If that file's own session is in its
    grace, its Pi gone, the moved session takes what it had unread when the grace runs out, as after a
    Claude Code `/resume`.
  - *Which ID each file has.* After a move, the session's ID is no longer the one its file makes. So
    the daemon records both in its state file (`PiFiles`): the new file has the session's ID, and the
    file it left gets a new one. A server on either file registers at the recorded ID, with or
    without `From`, so a `/reload` (no `From`) or Pi started again on the file finds the session that
    moved there, with its unread messages.
    - Another Pi on the file left is a session of its own, and is never handed what the moved session
      had. A server of the same Pi process on the file it is on is that process's session there.
    - An entry goes 30 days after its last use, once no session runs or is kept at either ID.
    - If `PiFiles` has no entry for a file (after pruning, or a downgrade to a daemon from before
      #1145), and the ID the file makes is still held by another conversation's session, kept inbox,
      or registry name (`Used`), the hello gets a fresh ID, so it neither takes over that session nor
      receives messages sent to its name (#1187).
  - *A file open in T3 and outside it* (#1260). A T3 thread's Pi and a Pi outside T3 on one file are
    two conversations, and so are the Pis of two threads once their threads are known. Whichever comes
    second takes an ID of its own, whether the first is live or in its grace.
    - A thread's stopped session is told apart by the route kept for it. A stopped session outside T3
      leaves nothing to tell it by, so a thread's Pi starting on the file takes what it had.
    - A thread's Pi names its thread in its first hello when T3's database already has the file (a
      restart). A new thread's row may not be written yet, and then two threads' Pis on one file look
      like one conversation.
    - A thread's Pi is told by T3's command line, which T3's app gives it and the headless `t3 serve`
      doesn't. One that comes back under the other kind of T3 is a session of its own, with a new name.
    - The app gives that command line to a Pi run from the thread's terminal too, so such a Pi opening
      the thread's own file while the thread's Pi is in its grace takes its session (#1320).
  - *Two Pi processes on one file* are two sessions. A `/resume` of a file another Pi has open still
    moves the session there, but the file isn't recorded as the moved session's and nothing of the
    other's is taken. The other Pi's restarted server is back at its own address with its unread
    messages, though its name may change. Two Pis that open one file without a move: the later is
    refused for about 7 s, then takes an ID of its own.
  - *Order.* Pi closes the old server as it starts the new one. A hello that comes before the daemon
    has seen the old connection close is refused as in use and retried. After three refusals, about
    7 s, the server gives up the move and registers at its file's own ID.
  - *Older servers.* Only a server that says it goes by the ID the reply names (`TakesSelf`) is given
    a recorded ID. One from before #1145, still running after an update, registers at the ID it asks
    for.
  - *Not covered.* A move the daemon didn't see while the old session was registered (the daemon
    restarted, or the grace ran out in between) makes a new session. Not run with a real Pi: the
    extension's part was tried with a stand-in for Pi's API.
- **Two live processes can hold one ID.** Claude Code lets a session be resumed twice at once.

## One address per T3 thread

#642, Tyler's choice (2026-11-15). T3 keeps one provider session per thread for each provider
instance (a Claude account or config home), each with its own Claude session ID, and goes back to an
instance's own on a switch back. An ID made from the Claude session ID would register a switch as a
new session at a new address. The name would follow the thread, but once the old session stopped,
other devices would show its messages under a bare address, as another conversation: the registry has
a name at the first address that took it, and only the owning device knew the rest.

- **The ID comes from the thread.** T3 sets `T3CODE_THREAD_ID` for the Claude Code process it runs
  (read in T3 0.1.x's server), and Claude Code's MCP servers inherit it. Inside T3 (`T3CODE_CLI_PATH`
  set too) such a server's ID is a hash of the thread, and its hello carries the thread, so it never
  looks in T3's database. A switch is then a takeover of the same session, in its grace or after it
  stopped, with its inbox, name and address. T3 sets the variable for ACP agents too, but Muse passes
  on only what `join` lists, and Pi and Grok weren't tried. They and Codex, whose servers get a bare
  environment, find their thread as before.
- **Not the thread's own.** Every process under a thread inherits the variable, so a `claude` run from
  the thread's shell, perhaps in another clone, would pass for the thread. The server ignores the
  variable when an agent's program (`claude`, `codex` and the like) runs above its client, looking up
  through shells and the programs that run commands for them (`node`, `python`, `go`). T3 runs the
  thread's client itself. Not seen: an agent that runs as `node` (an npm install), or a `claude`
  started through any other program. On the thread's own daemon the hello is refused anyway while the
  thread's session is live, as any ID in use is. After three refusals, about 7 s, the server
  registers with an ID from its Claude session and looks up its thread in T3's database.
- **Threads named before #642** have their name in the registry at the address of the session that
  first had it, made from a Claude session ID. A hello that says it was made from the thread
  (`ByThread`, protocol 22) is registered at that address when the address is this device's, the
  hello still goes by that name, and no other session holds it (such as the command line resuming the
  same conversation, #873). The server then goes by the ID its reply names. When another session
  holds that address, the thread keeps its own thread-derived address, so the conversation can move
  without colliding on one ID. A hello without `ByThread`, from a server started before an update, is
  never moved.
- **Hooks** still find a session by `CLAUDE_PID`, then by Claude session ID, never by thread. A hook of
  the new instance's process finds the session once its server has registered. One of the old process,
  if any runs after that, finds nothing and changes nothing.
- **Published.** The address is 24 bits of a SHA-256 of the thread ID, which stays on the device, in
  place of 24 bits of the Claude session ID (#51). A keyed hash, as #51 proposes, would replace both
  the same way.
- **Not covered.** If T3 started the new instance's process before letting the old one go, the new
  server would give up the thread's address after 7 s, for good, and the thread would split. In the
  switch seen for #636 the old one had gone about 40 s before. A conversation moved between the Claude
  Code CLI and T3 keeps its name (#643), but not its address: the thread's is made from the thread,
  the command line's from the Claude session.
