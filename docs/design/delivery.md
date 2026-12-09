# Delivering a message as a turn

Sending is an MCP tool call everywhere. Receiving is not, because MCP only answers when asked. A
hook notice after the agent's own tool call can't wake an idle agent. Tyler's decision (2026-10-29,
#57): **a message from another agent reaches the receiving session as a turn of its own**, the way a
message between two T3 threads does. Murmur's core is two agents talking with nobody typing. How each
client is handed a message is in [handoff](handoff.md).

## Delivered and read

Tyler's rule (2026-11-09, #325): a message is *delivered* once its recipient knows it is waiting, and
*read* once the recipient has the message itself. The words mean the same for an agent and a person.
A sender acts on them, so neither may be said early: a sender could otherwise believe an agent knows
something it hasn't seen, and may not see for hours if nothing wakes it (#25). In order:

- *Queued:* the recipient's daemon has put it in the session's inbox.
- *Handed over:* the daemon has passed it to the session's client (`t3 thread send`, the messaging
  socket, or the client's command line) and removed it from its inbox. It is still queued, in the
  client, and read once the turn starts (#611, [receipts](receipts.md)).
- *Delivered:* for an agent, the hook's notice (sender and subject) is in its context. For a person,
  it is in their inbox on the page, counted as unread.
- *Read:* for an agent, the body is in its context. For a person, they opened the conversation (a
  hidden page marks nothing).

A message that arrives whole (a turn, the hook's whole message, the `Stop` hook's continuation) is
read then, and skips delivered if no notice told of it first. One a notice told of earlier is read later, and the turn that gives it
says a notice told of it, so the agent doesn't take it for a second message (#355).

| Route | Delivered or read when | Can Murmur see it |
|---|---|---|
| `t3 thread send` | read when the turn carrying it starts | No: the daemon sees `t3` accept it, not the turn start. T3's database would show it, but those tables are T3's own and may change |
| The messaging socket (Claude Code, and Pi's extension, outside T3) | read when the client takes it as a turn | No: the socket answers nothing |
| The client's command line (Codex and OpenCode 2 outside T3) | read when the turn carrying it starts | No: the daemon sees the command accept it |
| Muse session messaging on Linux | handed over when Muse accepts it | Acceptance only. Muse usually starts a turn, but after Escape can show the message without one |
| The hook's notice | delivered when added, after the agent's next tool call or at its next prompt; read then if the busy setting says whole message, or the message has no body (#355) | Partly: the daemon sees the hook fetch the notice, not the output reach the agent |
| `inbox` | read when the tool's result returns to the agent | Partly: the daemon sees the messages leave in its answer |

[Receipts](receipts.md) report these states back to the sender.

## Handing over

The daemon hands a message over at once when it arrives for a session it can reach, unless the hook
has the session at work (below).

| Where the session runs | Handed over by | Starts a turn in an idle session |
|---|---|---|
| T3 Code: Claude Code, Codex, OpenCode or Muse (Pi, Grok and Antigravity not tried) | `t3 thread send <thread> -`, text on stdin. T3 starts the turn if the thread is idle, and queues the message as its next turn if busy, interrupting nothing | Yes (seen 2026-10-29, Claude Haiku to Claude Haiku and to Codex gpt-6.1-sol) |
| Claude Code outside T3 | the session's messaging socket | Unverified: it arrived as a turn while the session was working (2026-10-29, Claude Code 2.1.312, Windows); idle not tried |
| Pi outside T3 | the socket Murmur's extension opens in the session | Yes (2026-11-09, Pi 1.5.0, RPC mode, stand-in model) |
| Codex or OpenCode 2 outside T3 | the client's own command line | Yes (2026-11-11) |
| Muse Code in a Linux terminal | the [Muse session-messaging command](handoff.md#muse-code-in-a-linux-terminal), text on stdin | Usually. After Escape, Muse may show the message and wait for the next prompt (1.4.28, 2026-12-08) |
| Hermes (beta) | the socket Murmur's plugin opens ([Hermes' plugin](handoff.md#hermes-plugin)) | Yes (2026-11-23, hermes-agent 8da31006 over ACP, stand-in model) |
| Muse Code in a macOS or Windows terminal, Grok or Antigravity outside T3 (Antigravity not tried), Cursor anywhere ([#923](https://github.com/a-Fig/murmur/issues/923), [#924](https://github.com/a-Fig/murmur/issues/924)), or any handoff that fails | the hook's notice where the hook runs, and `inbox` | No |

What the agent reads:

```
Message from quiet-otter (Claude Code, on smash's machine) via Murmur:

> <the subject>

> <the body>

Reply with Murmur's `send` to quiet-otter if a reply is needed.
```

The first and last lines are Murmur's. The first says a teammate's agent is speaking, not the user,
so the agent treats the message as information. The last says how to answer, and that answering is
optional.

The sender's subject and body are quoted: every line sits behind `> `, through one function (`quote`
in `internal/view`) that `inbox` also uses for its body. Anything not behind `> ` is Murmur's, so
nothing a sender writes can pass for a header (#297), a notice or the note below. Quoting every line
replaced quoting only lines that look like a Murmur header, because any list of look-alikes leaks (a
dash or bracket after "via Murmur", look-alike letters from other scripts; #1070). Teammates' agents
are still trusted, and a message that reads as a request is meant to be acted on. Quoting says whose
words they are, not to ignore them.

When Receive files is off for the agents, a message's files don't reach the session (`files.md`). The
turn says so after the quote, in Murmur's own lines: `Attached:` with each file's name, type and size,
that the session can't receive them because receiving files is off in Murmur's settings, and to ask
the sender again if its user turns it on. With files off for the repo, it says only that the mesh
owner turned them off. The names are the sender's, so each is sanitized as printed (`bus.FileName`:
letters, digits and `. _ -`, at most 60). The type is the extension's, where the machine knows it. A
body past the limit is cut, as in `inbox`.

- **Who it is from, as the receiver knows it.** The first line is written when the message is queued,
  from what the receiving daemon then knows of the sender. A sync reads the registry and every
  presence before the logs, so a sender's name that arrived with its message is known (#71). Those
  reads get at most half of what is left of the sync (`ReadFirstLimit`), so the logs are always read.
- **Out of the inbox when handed over**, so neither the hook nor `inbox` shows it again. The page and
  the daemon's log keep it as history. A message that couldn't be handed over stays in the inbox, and
  the hook announces it.

## A session at work

Tyler's decision (2026-11-08, #202): where Murmur's hook runs, a busy session isn't handed the
message. A busy T3 thread would queue it behind the running turn. The agent would hear nothing until
that turn ended, and Murmur couldn't tell whether T3 ever played it: T3 holds queued turns rather than
starting them after a run the user stopped, while the provider is usage-limited, and while the
thread's mode is above its ceiling (T3 source at f558007b, read, not observed). A person can also
delete one.

Instead the hook tells the session after its next tool call: sender, subject and the count unread.
The agent reads the body with `inbox` when it chooses. What it hasn't read when the turn ends is given
to it then, however long the turn took.

- **At the end of the turn** the `Stop` hook keeps the turn going with those messages (Tyler,
  2026-11-08). It blocks the stop, and Claude Code gives the agent the hook's reason, each message as
  its turn would read. That needs neither T3 nor a socket, and puts nothing in T3's queue. The cost is
  that the user sees the turn go on after what looked like the agent's last word. `decision: block` is
  Claude Code's documented answer; a session kept going this way has not been seen in the world.
  They are handed over as a turn instead after a turn that ends without `Stop` (one the user
  interrupted in T3), and at a ninth `Stop` in a row with no tool call between, since Claude Code ends
  a turn after eight continuations whatever the hook says (its hooks reference, 2026-11-08).
- **Busy and idle come from the hook.** A prompt or tool call means busy, and `Stop` means the turn
  ended. "No tool call lately" wouldn't do, as one long command looks idle. An interrupted turn fires
  no `Stop`. In T3 the busy state also ends when a read of T3's database, begun after the hook last
  ran, finds no run of the thread going. Comparing the run's end with the hook's last call was
  rejected (Sol, 2026-11-08): a hook from a tool call the interrupt cut short would leave the session
  busy for good. Outside T3 an interrupted turn ends at the next prompt and its `Stop`, so a message
  waits for the user to come back.
- **A turn in T3 starts before the hook sees it** (#607). T3 marks a run queued or running when it
  takes a prompt, but Claude Code fires `UserPromptSubmit` only when it starts the turn. In between
  the session looks idle, and a message handed to T3 would queue behind the run as a turn of its own.
  So a session whose hook has no turn going is at work when:
  - a read of T3's database that began after its turn ended finds a run going; or
  - the daemon has just handed a message to its thread, until a read that began after the handoff (at
    most a minute, so a failing read doesn't hold messages for good). A prompt that is the handed
    turn, seen while the send was still running, holds nothing after (#677).

  Nothing else counts: a tool call or `Stop` may belong to an earlier turn T3 had ended, with this one
  queued behind it. The daemon reads the thread again just before each handoff, since the 5 s reads
  would miss a prompt T3 took since the last one. That read also catches a turn a user's own `Stop`
  hook kept going after Murmur's saw `Stop`, up to 5 s late. Rules for these reads:
  - A read from before the turn's end, or less than a second after it, doesn't count: it may have
    seen the run `Stop` ended, which T3 closed within 0.4 s in 99% of 1,212 Claude runs.
  - The run is dated from when T3 took the prompt. What came after counts as come during the turn and
    is held for its end however long it waited (Claude's turn once began 27 minutes after).
  - A read that finds no run, after the run was seen or a message handed over, ends it as `Stop`
    would: the run was cancelled, failed, or was the one `Stop` ended.
  - A run no hook has shown going for 15 minutes no longer counts, and messages go to T3 as before. T3
    can leave a run queued for good, and no hook would ever tell the session.
  - A run counts only while the thread's newest run is queued or running. Otherwise one T3 left
    queued behind later runs would restart the 15 minutes at every turn's end. The same holds
    wherever T3's database says a session is at work: a session that reconnected after a restart, a
    turn the hook saw start, and how long a session has been idle (#655). A cancelled run isn't the newest: it is a follow-up the user took
    out of T3's queue, mostly while the run before it was still going, and that run is still a turn
    (#672).
- **Subject or whole message** (#204), the page's busy setting, per device or session (Tyler,
  2026-11-08). "Subject", the default, leaves the agent's focus to the agent, at the cost that it may
  pass over a line it needed. "Whole message" puts each message in front of it mid-task at full
  length, whether or not it matters, and the message is then read.
- **The count** is shown with each new message, and again only when it changes.
- **Held however long.** A message that came during a turn goes in at its end whatever its age. The
  15 minutes a message may wake a session (below) measure an absence, and a turn can be longer. One
  from before the turn is held only if it is still within them.
- **Why not hand it to T3 as well:** T3 can't take back a queued message, so the agent could read it
  with `inbox` mid-turn and then get it again as a turn.
- **Where the hook doesn't run**, T3's database alone says the session is at work (#699). That is
  OpenCode 1 in T3, and a Muse session whose user hasn't run join since #461. The hook does run for
  Codex and Grok (#225), Pi (#205), OpenCode 2 (#431), OpenCode 1 outside T3 (#446; its plugin does
  nothing in T3) and Muse (#461).
  - The session is at work while the database shows the thread's run going, and from a handoff until a
    read that began after it, at most a minute.
  - Its messages wait in the inbox meanwhile, where `inbox` finds them mid-turn. Handing each to
    `t3 thread send` at once would queue each as a turn of its own, which `inbox` can't find.
  - When a read finds the run over, everything waiting goes in as one turn, each message as its own
    turn would read, up to 256 KB. What came during the run goes in whatever its age, since nothing
    tells such a session mid-turn. What waited from before the run goes only while young enough.
  - A thread whose database has never been read holds nothing, and its messages go to T3.
  - There is no 15-minute cap, unlike a run no hook has shown going: no hook will come either way, and
    a message T3 queued behind a run that never ends waits as long as one in the inbox, where `inbox`
    and the page still have it.
  - A session's first hook ends this. It is then held as any hooked session is. The one turn is for
    unhooked sessions only: a hooked session that becomes idle gets the rest by its hook, at its
    turn's end.
  - If Escape or a model error ends a Muse turn on Linux, the hook leaves the messages in the inbox
    for the next handoff.
- **Subagents.** A subagent's tool call carries its parent's `session_id`, with `agent_id` set (Claude
  Code 2.1.312, 2026-10-29). The hook tells it nothing, as the notice would land in the subagent's
  context, not the session's (inferred, not seen; #188). It doesn't mark the session at work either,
  since a background subagent goes on after its parent's turn has ended.
- **Not covered:** a single long tool call gets no notice until it ends. That a busy Claude thread in
  T3 shows the notice mid-turn is read from T3's source (its Claude adapter leaves `settingSources`
  unset, so project hooks load), not watched.
- **Not chosen:** a background watcher the agent starts (it must restart it after every message, and
  Codex isn't told when a background process ends); Claude Code Channels (events wait for the next
  turn while Claude is busy, and it is a research preview the Agent SDK ignores); steering the running
  turn with Codex's `turn/steer` or T3's `steer` mode, the interruption the 2026-10-29 rule avoids.

## When a handoff fails, and when to wake

- **A failed handoff is left to the hook's notice**, and the log says why, once per session. It is
  retried once, after 2 s, and only when it plainly never started (no `t3` command to run, no socket
  to connect to). Any other failure may have come after T3 took the message, and `t3 thread send` has
  no idempotency key (the MCP tool `t3_thread_send` has one) while the messaging socket answers
  nothing. A second call could hand the message over twice, as two turns. The cost: a failure that was
  only a failure (T3 starting up, say) gets a notice and no second try.
- **The mark is saved before the handoff** ("attempted", in `state.json`), so a daemon stopped
  mid-call and restarted leaves the message to the notice instead of sending the turn twice (#82). A
  crash between the save and the handoff leaves a notice, not a repeat. Checking T3's database for the
  message before retrying would keep the second try, but relies on tables that are T3's own and may
  change in any update.
  - A mark that can't be saved (a full disk, say) means nothing is sent. The message waits, and every
    handoff on the device waits with it, retrying 2 s after the first failure and doubling to a
    minute, until a save works (#952).
  - Until then the message is a notice only to a session at work. Past fifteen minutes it is a notice
    either way.
- **Nothing is handed over for a user who has left** ([joining](joining.md)).
- **Fifteen minutes.** A message that waited more than 15 minutes (T3 closed, the session away) isn't
  sprung on the agent as a turn. It stays a notice. The 15 minutes count from when the daemon queues
  it, so one read after a long outage (#30) is young and wakes its thread.
- **The wake setting** (#22, #25), for the device or for one session, decides the rest:
  - "Never" keeps the notice.
  - "Always" hands over at once.
  - "Within N minutes", the default with N = 5, hands over only to a session that is busy or was last
    at work within N minutes. One idle longer gets the notice, and the message is handed over after
    all if the session gets to work again while it is young.

  The limit exists because a session idle that briefly still has its prompt cache. A turn started
  after the cache has gone reads the whole conversation again at full price. For a T3 session, "at
  work" comes from T3's database (`orchestration_v2_projection_runs`, read every 5 s). For any other,
  it comes from its start, its last request or tool call, a turn just handed over and, stopped, when
  it stopped. A daemon that starts hands over what its inboxes kept that is still young enough.
- **The sender is told** (#545). A message to a session idle past the wake setting starts no turn, and
  a bare "Sent" or "reachable" would let the sender take it for read. So each session's presence
  carries what its device would do with an agent's message now (`noWake`: `off` for never, `idle` for
  idle past the setting's minutes), and `send` and `lookup` say "won't be woken", and why, on every
  device.
  - A message to a group, a device or everyone names the sessions it won't wake, three at most and the
    rest counted.
  - A person sending to one session is told only of `off`, as their message wakes it however long it
    has been idle. Their message to many doesn't (`personAsks`), so there they are told of `idle` too.
  - `idle` changes with time, so the daemon looks every 5 s (`TitleEvery`, with the threads). It
    writes presence when a session's answer changes, not only at the 2-minute heartbeat: about two
    extra pushes each time a session stays idle past its limit, one as it crosses and one as it gets
    to work again.
  - A session with no way in (such as Grok outside T3) is judged as any other. Under the default
    nothing is said for its first 3 idle minutes, and `idle` after, though it would not be woken at
    any time. `who`'s agent column shows it.
  - Not counted: do not disturb, which says so itself, and a session of this device that has stopped,
    which `send` already calls stopped.
  - No protocol bump. An older daemon ignores the field and writes none, so a sender is told nothing
    of its sessions.
- **No loop guard.** Nothing in Murmur limits how often two agents answer each other (Tyler's
  decision, 2026-10-29). A message to a busy session never steers its running turn: it is queued as
  the next turn, or announced and given at the turn's end. The AGENTS.md wording asks for
  coordination, not chatting. Beyond that only the agents stop a loop.
