# Who is on, and what they have done

## Who is on, and what they are doing

Tyler's decisions, 2026-10-29 (#66).

- **A cap.** `who` lists at most 20 sessions, most recently active first (`view.WhoLimit`), then
  says how many more there are and that `lookup` shows any one. Sessions are ranked across devices
  and shown under them. The caller's own session and device are always shown. A stale device is one
  line: name, owner, last seen, session count. The cap is in the rendered text; the daemon's reply
  holds every session.
- **Held to what a device can say** (2026-11-09). Anyone who can push can make any number of device
  refs with any dates, so `who` lists at most 5 devices with no session
  (`view.WhoQuiet`) and counts the rest in one line, stale devices that still have sessions first.
  Another device's session start is dated on the reader's clock, no later than its presence, so a
  start dated ahead can't rank its sessions first.
- **Last active on every line**, as `active 2m ago`.
- **The conversation's title is the default status line.** An agent with no status shows its
  conversation's title in `who`, `lookup` and the page. A `status` it sets wins, and clearing it
  brings the title back. The client owns the title's source, so readers open it read-only, wait
  only a moment for a lock, and treat anything unexpected as a failed read that keeps the current
  title. Where each client keeps it:

  - **In T3:** `orchestration_v2_projection_threads.title` for the thread, in T3's
    `statev2.sqlite`, not the client's own name for it (T3 doesn't copy its title there, so the two
    would take turns).
  - **Codex outside T3:** `threads.name` in `state_N.sqlite` (highest N) of the `CODEX_HOME` the
    session's MCP server names (#88), else `thread_name` in `session_index.jsonl`. Not
    `threads.title` or `threads.preview`, which hold the opening message.
  - **Claude Code outside T3:** the last `custom-title` line in the transcript (the user's name),
    else the last `ai-title` (Claude Code's own). Never the first prompt.
  - **Pi outside T3 (#1146):** the `name` of the last `session_info` line in the session file; an
    empty one clears it, as in Pi.

  The Claude Code transcript is the hook's `transcript_path`; its title lines sit near the end, so
  the last 128 KB is read. A new path, as after `/clear`, is a new conversation. `title.Pi` reads a
  Pi file whole once, then only what was appended; a shorter file, or one whose earlier bytes
  changed (Pi rewrites a file to migrate it), is read again from the start.
- **It goes out as presence**, in the session's `doing` field, where a status goes. The bus format
  is unchanged, and an older daemon shows the title as a status. **A conversation's title is
  therefore shown to every teammate who can read the bus, unless the agent sets a status.** It is
  cut to 120 characters, and one that `scrub` would stop in a status is not shown.
- **When it is read.** Every 5 seconds (`Options.TitleEvery`) a daemon reads each source once,
  outside its lock. A session with a status is not read. A changed title writes presence.

## What a session has done

#21. `lookup` adds to `who` the branches a session has committed to, when it was last active,
whether a message would reach it, and its latest messages. A session on this device also gives its
worktree folder, commits and client session ID, which stay on the device. Git doesn't record which
session made a commit, so the daemon watches tool calls.

- **Bracketing a call.** On `PreToolUse` the daemon snapshots the worktree where the call will run
  (`attrib.Head`: HEAD, branch, every ref tip, every worktree's detached HEAD). At the call's end it
  looks where HEAD is (`attrib.Position`) and credits the commits between the two to the sessions
  the hook speaks for. A commit made there meanwhile by someone else is credited too: git can't say
  who made it, and this is accepted. A tip that isn't an object in the clone is skipped (#540).
- **Pairing.** The two ends of a call share an ID. Claude Code reports a failure in
  `PostToolUseFailure`; Antigravity puts an error in `PostToolUse`. Commits made before a failed
  push still count. A snapshot expires after an hour; the oldest is dropped past 128.
- **Which worktree.** The one the call started in, and the one it ended in if Claude Code itself
  moved (#60). A `cd` inside a Bash call leaves the hook's working directory where it was, so
  `cd ../other && git commit` and `git -C ../other commit` aren't credited. A subagent's hooks carry
  the parent's session ID, so its commits are the parent's.
- **What it costs.** A call that cannot run a command (`Read`, `Edit` and the like, named in
  `internal/hook`) isn't bracketed. The call must wait for its start, or a commit made before the
  snapshot would count as old history; the end is answered at once. Both read git's own files, and
  `git` runs only where HEAD moved to a commit no ref had: in a clone with 3,972 refs, 1,937 of them
  loose, a start takes 45 ms where `git for-each-ref` took 290 (Windows, 2026-12-22). A reftable
  repository, or a ref file that isn't what git writes, is left to `git`.
- **It never stops a call.** `PreToolUse` waits at most 5 s for the daemon. Claude Code's hook
  prints nothing and Antigravity's returns `{"decision":"allow"}`.
- **Where it is kept.** Each session's latest 100 credited commits are in `state.json` only, for 24
  hours after it stops. Presence carries only the branches, most recent first, at most 5.
- **Last active** is the time of the session's last request to the daemon: any hook event or MCP
  call. It goes out with the next presence write and never causes one, so another device sees it up
  to two minutes late. A reader dates it on its own clock, from how long before the presence it was.
  An agent without the hook moves it by MCP calls only.
- **Messages in `lookup`** are the page's: the last 500, read back from the bus past a restart
  (#138). A group's messages count for the sessions in it now, by their tags (#485, #445), so one
  received before leaving the group isn't listed. For a stopped session the page counts none, and
  lookup on its own device counts them by the tags kept for its name.

## Device nicknames

A device's ID (`device-3f2a9c1e`; `tyler-laptop-3f2a` for a clone made before #330) says nothing of
whose it is, so a device can have a nickname, such as its owner's name (#190).

- **A label, not a new ID, and not an address.** The ID names the device's refs and is in every
  address on the bus, so changing it would orphan the device's log. `who`, `lookup` and the page
  show the nickname beside the ID. Addressing by nickname (`tyler/bd0102`) could reach the wrong
  device, and agents use session names anyway, so it was cut (Tyler, 2026-11-11) rather than
  guarded.
- **Shared, and set by the device's own user**, with `mur nickname <name>` or on the page's Settings
  (#533), or offered alongside a name copied from another joined clone on this machine (#1277). It
  is kept in `state.json` and travels in presence, inside the box, so every teammate sees the same
  name. There are no private labels for others' devices.
- **The default is the person's name**, the one chosen on the page ([a person on the
  page](people.md)), worked out by readers from presence. If another repo on this machine had no
  explicit nickname (`""`), accepting its name in a new repo keeps this default. If its nickname
  conflicts with a person or device ID in the new repo, only the person's name is offered. Git
  `user.name` isn't used: it is the same on all of one person's clones.
- **Not unique.** One person may want both machines called `tyler`. A nickname is refused only when
  it is a device's ID or another device's person's name, which would read as someone else. Any
  device can still say any nickname, so it proves nothing about whose a device is.
- **Its form is a person's name's** (`bus.ValidNick`), so it never reads as a session's name.
- **Shown after the ID, in words**: `who` and `lookup` print `tyler-laptop-3f2a, called tyler`.
  Shown first, where a session's name goes, an agent read it as an address and sent to it (#542).
  A send or a lookup
  to a name that is only a nickname is refused with the device's ID. A person's name stays the
  person's address, and a device's ID stands before any nickname, even for a device whose presence
  has gone but whose log is on the bus.
- Not built: the nickname in a message's header.

## Device colours

The page fills a device's faces with its colour (#560), one of 12. Its person can pick one on
Settings (#573).

- **Shared and settled the same everywhere.** The pick and its time (`Color`, `ColorAt`) travel in
  presence, inside the box. Every daemon applies one rule, `bus.DeviceColors`, and the page shows
  its daemon's result.
- **One device per picked colour.** A colour another device holds is refused. In a race, the
  earlier pick by its own clock wins, and a tie goes to the lower ID. The loser goes back to Auto,
  and its Settings names the holder.
- **Coming back.** An idle daemon takes its presence off the remote, and so does a device that goes
  invisible (#1084), so its colour looks free. A returning daemon leaves its pick out of presence
  until it has synced with every live presence, then gives the pick up if a peer took it. Keeping a
  lost pick to reclaim later made two devices swap colours each time one went idle (#577).
- **Stale devices keep their colours**, since staleness is each reader's own clock and pages
  would disagree. After a week with no change in its presence,
  a device lets its colour go (#581), so a killed daemon or abandoned clone can't hold one for good.
  It shows as having picked none, and anyone can pick the colour.
  - If it comes back, it gives the pick up to whoever took it. A daemon that never stopped but
    couldn't push for the week holds its pick out of presence until it has synced.
  - The week is by each reader's wall clock, so pages can disagree about a gone device's colour
    while their clocks differ. A presence fetched only after the reader slept through the week is
    judged by its commit's time (#1165).
- **Auto** is the colour the ID hashes to, or the next one nobody picked.
- **No protocol bump.** An older device ignores the fields and shows in its automatic colour, and
  the pick is a page call to the page's own daemon.
