# One daemon per device, a thin MCP server per session

```
GitHub (refs/murmur/*)
        ▲  one poller, one writer per device
  mur daemon  (per device, per repo)
        ▲  local socket
   ┌────┼──────────┬──────────┐
 MCP   MCP        MCP       page
(T3)  (Claude    (Codex)   (humans)
       Code)
```

One device runs many sessions, often across worktrees. The daemon is the only process that writes
the device's refs and the only one polling GitHub. Each session starts its own MCP server process
(how Claude Code runs stdio MCP servers), and the first to start launches the daemon. Under a job
that forbids breakaway, as Codex's MCP servers are on Windows, the daemon is started through WMI so
it outlives that session.

## Sessions that come and go

- **A 60-second grace.** An MCP process restarts while its conversation carries on (T3 Code on
  every interrupt, 30 minutes idle and app restart; Claude Code on `/mcp` reconnect and resume). So
  a dropped connection keeps the session in presence for 60 s, and a hello with the same session ID
  in that time takes it over with its inbox and unread notices, writing nothing to the bus. Only
  when the grace runs out does the daemon announce `session.stopped`, even after a crash.
- **A start or stop that fails to push is written later** (#434). Every device's Recent view and log
  notes need these events, and nothing else would carry a lost one. They wait in the state file
  (`unwritten`, at most 100) and are written again, in order, after the next presence that is
  pushed, in this run or the next. A failed write may have landed, so an event can be on the log
  twice: the Recent view keeps one by its ID, the log notes show both. A late one shows at its own
  time.
- **A send whose push ends unsure is pushed again, not refused** (#781). Tyler: "just keep retrying
  automatically, and dont hand the message back as unsent until we've tried alot and are giving
  up."
  - A push that timed out or lost its connection may land yet. Its commit stays as the tip later
    writes build on, and the sender gets the answer of a send that landed.
  - The daemon re-pushes that tip, waiting 5 s, then doubling up to a minute. That is safe whether or
    not the first push landed, and any later write that lands carries the pending one. (`unwritten`
    makes a new commit per try, which would log a late-landed message twice.)
  - About three minutes after its first push (Tyler, 2026-11-16) it is given up. The sender gets an
    inbox notice with the reason in plain words ("the push kept timing out"), not git's.
  - A stopping daemon gives up what is pending and keeps nothing across a restart. It first asks the
    remote, for 5 s at most and only in the stop's first 5 s, so a send that did land isn't called
    not sent (#857). A stop waits up to 20 s for background work. A send
    whose push ends unsure as it stops says so (`internal/daemon/pending.go`).
- **A stopped session's inbox is kept 24 hours**, across daemon restarts, and given back if the
  session returns.
  - A session still connected when the daemon stops counts as stopped from then (#736).
  - A killed daemon (crash, forced shutdown, dead battery) records nothing. So the state file lists
    the sessions registered with the running daemon, and the next daemon counts any still listed as
    stopped when the last one last wrote that file (#762): at most about a minute before it died if
    it was reaching the remote, earlier if offline. The 24 hours run from that time.
  - A session the last daemon went down with, stopped or killed, keeps what it has for the next
    daemon's first two minutes whatever the stop's age, so a server that reconnects as a laptop is
    opened after a weekend finds its inbox. For its first minute that daemon hands such a session's
    thread nothing while T3 shows a run of it going or its thread is unread, so its server can
    reconnect first.
  - A daemon back after more than 10 minutes skips what it missed, except for sessions stopped
    within the 24 hours: it queues what was sent after they stopped (sender's clock, a minute's
    allowance), device-wide and everyone messages included. One back within 10 minutes also queues
    what it missed for sessions that reconnect within 30 s.
  - A first start skips all of it, and nothing sent before a session first started is replayed.
- **Addresses.** A message is addressed on the bus to `device/session`, which a session's name
  stands for ([session names](session-names.md)). Presence carries enough description (name, agent,
  branch, what it is doing) for an agent to choose a recipient.
- **Exit.** A daemon with no sessions, no open page ([the page](page.md)) and no T3 thread it could
  still wake ("A thread that is idle" in [handoff](handoff.md)) exits after 10 minutes. Any daemon
  that stops deletes its presence, so other devices drop it at their next sync.

## The local connection

Sessions reach the daemon over loopback TCP, on a random port written with a random token to
`.git/murmur/daemon.json`. The token lets its holder name the program the daemon runs to hand a
message to T3, so reading the file is running code as the user.

- **The state directory is private.** `.git/murmur` is 0700. On Windows, where modes do nothing,
  each daemon start gives it an access list of its own that lets in only the user, SYSTEM and
  Administrators, and rewrites the files already in it. Left as they are: a network drive or a
  volume with no access lists (a share checks access as the account its server knows, and a list
  naming the local user could shut them out for good), and a directory an elevated run made, which a
  later run may not be allowed to change (only logged).
- **daemon.json counts only while the clone's lock is held.** A daemon that dies without removing
  the file (crash, SIGKILL, power cut) leaves an address another user's process could listen on, to
  be sent the sessions' hellos and requests and to answer with messages of its own.
  - A daemon takes the lock before it writes the file, removes the file as it begins to stop (before
    it gives up its port), and lets the lock go only when it has gone. So a daemon.json beside a free
    lock is stale and removed.
  - Only a daemon takes the lock exclusively (clients take it shared), so a held lock a client finds
    is a daemon's.
- **Every connection proves the daemon** (#371, protocol 12). A daemon that died after the lock was
  checked left its port to whoever took it, which then got the next request, the token and any
  outgoing message, and could answer with an inbox of its own.
  - Each connection starts with a ping carrying a fresh nonce and no token. The daemon answers with
    an HMAC of its address and the nonce, keyed by its token.
  - The request then goes on the same connection, so nothing can take the port between proof and
    request.
  - What answers without the proof is not the daemon. Until proved, a reply is read only up to 4 KB;
    after, up to 64 MB.
- **Daemons from before the proof** (protocol 11 or older, 0.2) can't prove themselves. A client
  takes one for no daemon and sends it nothing, not even a stop, which could hand the token (also
  the proof's key) to a process that had taken the port. Such a daemon exits 10 minutes after its
  last session (#1414).
- **It answers before its first sync** (#372). The sync can take 10 s, and on Windows a first
  start can pass the 15 s a starter waits. A registration, `who`, `send`
  and `lookup` still wait for the sync, at most 10 s, so what they see includes the backlog.
- **A send doesn't wait out a slow sync** (#738). After its push lands, a write to this device's log
  queues its own event for the sessions on this device, which needs the lock a sync holds through
  its fetches. One slow ref can stretch that past the client's deadline, so the
  agent takes the send for failed.
  - The write now waits 2 s, longer than a sync takes when nothing is slow, then leaves the queueing
    to that sync and answers.
  - Cost: during a slow sync, a message to a session on the same device reaches its inbox when the
    sync ends, not when the send answers, and a session just added to a group isn't yet counted in
    the note a send to that group gets.

## What a daemon keeps of its starter's environment

A daemon keeps the environment of whatever started it, perhaps a git hook or `git rebase --exec`,
which set `GIT_DIR`, `GIT_INDEX_FILE`, `GIT_PREFIX` and others. Kept for days, they would send every
git the daemon runs without `--git-dir` (a session's branch, `worktreeTop`, who a commit is credited
to) to that one repository (#1369).

Every start ends in `mur daemon`, so `runDaemonWith` removes git's repository variables from its own
environment (`gitx.ClearRepoEnv`) once it knows its clone. Cleaning the starter's would miss a
daemon started by hand and an old daemon's restart.

- The clone is settled first. A starter passes `--git-dir`; a `mur daemon` typed without it finds
  the clone as a person's commands do, so a `GIT_DIR` there still names it.
- Removed: `git rev-parse --local-env-vars`, `GIT_NAMESPACE`, `GIT_QUARANTINE_PATH` (a `pre-receive`
  hook's, with which git refuses every ref update) and `GIT_CONFIG_PARAMETERS` (how `git -c` hands
  options to one command).
- Kept, because sign-in can depend on them: `GIT_CONFIG_COUNT` with `GIT_CONFIG_KEY_n` and
  `GIT_CONFIG_VALUE_n`, `GIT_SSH_COMMAND`, `GIT_ASKPASS`, and the proxy and TLS settings.
- Commands a person runs aren't touched. The temp folder a daemon sends files from still comes from
  the starter's `TEMP`, `TMP` or `TMPDIR`.

## Protocol numbers

A manual upgrade replaces the binary, not the daemon already running, which would refuse requests
newer than itself. So the daemon reports a protocol number
in its ping reply (`proto.Protocol`; no number reads as 0), and a client that may start a daemon
(`mur join`, `mur ui`, an MCP server registering a session) stops one with a lower number and starts
its own.

- Only an older daemon is replaced, never a newer one, so binaries of different ages on one machine
  don't stop each other's daemons for ever.
- A number, not the version, because branch builds all say "dev".
- A client replaces a daemon only while the file it would start is still the binary it runs (#1197).
  Otherwise an MCP server that outlived an update would start the installed, older binary, wait for
  a protocol it never gives, and stop it again at every reconnect. It keeps that daemon instead and
  logs why once; so does a client whose replacement came up older.
- The old daemon lets background work finish for up to 20 s, then deletes its presence for up to 15,
  holding the clone's lock throughout. So the client waits 40 s for the lock (`proto.ShutdownMax`),
  then fails with an error naming the old daemon's pid.
- A session whose daemon refuses its route (an older one that couldn't be replaced) works, with its
  messages as notices, and its MCP server logs why once. So does a Pi session's server whose move a
  daemon older than `proto.FromProtocol` couldn't follow: the session is a new one there, under a
  new name (#1214).

The number goes up with any change to a request or reply that an older daemon can't serve.

## The log

`.git/murmur/daemon.log` is the daemon's only record of what it did, so it is what a teammate sends
when their device misbehaves, maybe to someone off the team. So it can be shared.

- It names events by type, ID and address, never by what a message says. It does name the clone's
  paths.
- Each line passes through `internal/logfile`, which strips the user and password, query and
  fragment from any URL and cuts a line at 64 KB.
- The error `mur` prints on exit and a git error's text have their URLs cleaned the same way (for
  the terminal too), but aren't cut.
- Past 4 MB it moves to `daemon.log.old`, at a start and while running (copied and emptied, since
  Windows can't rename an open file).
