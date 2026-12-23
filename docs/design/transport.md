# Git as the transport

Every teammate already has credentials and push access to the repo, so the repo carries the
messages: no server, no accounts, no extra auth. Whoever can push is in. Outside the repo, Murmur
checks GitHub for updates ([updating](updating.md)) and, for a public repo only, sends us the repo's
address once ([counting use](counting.md)).

## Refs

- **One ref per device for events**, `refs/murmur/mesh/<deviceId>`: one empty commit per event, the
  payload in the commit message (a readable subject, a JSON body). One writer per ref means pushes
  never race. A message to another session sits in the sender's log, addressed to it.
- **One shared ref where a race must be settled.** Per-device logs can't settle one: two devices
  could each take the same session name (#20) within one sync. A push with `--force-with-lease` is
  refused unless the ref still holds what the pusher last fetched, so the ref is a compare-and-swap;
  a refused pusher fetches and decides again. Session names use this on `refs/murmur/names`
  ([session names](session-names.md)), and the team key on `refs/murmur/team`
  ([encryption](encryption.md)).
- **Presence is separate**: `refs/murmur/presence/<deviceId>`, force-pushed when the device's state
  changes and on a heartbeat about every 2 minutes, which would flood the event log. A presence unchanged for 6 minutes is stale: its device's sessions may not get what is
  sent to them, and `who` and `send` say so.
- **Staleness is measured on the reader's clock**, from when it saw a presence change, and only up
  to its own last successful sync, so a reader that was itself asleep or offline doesn't take
  everyone else for gone. Only a presence it has never seen change is dated by the writer's clock
  (the tip commit's time, never later than now); dating it from now would show long-dead devices as
  alive for a new daemon's first 6 minutes. A writer whose clock runs more than 6 minutes slow looks
  stale until its next heartbeat, at most 2.4 minutes.
- **Custom refs, not branches**, so CI and preview deploys don't fire on every message, and `git
  clone` and `git pull` never fetch them. A push to a custom ref sends no `push` webhook and starts
  no Actions run. Vercel and Netlify deploy from push webhooks, so they have nothing to react to
  (inferred, not tested).
- **Plumbing only.** Writes use `commit-tree` and `push <sha>:<ref>` and never touch the working
  tree or index, where people and agents are working at the same moment. Bus commits carry git's
  empty tree, so fetching them brings nothing else. They are pushed with `--no-verify` and unsigned:
  a `pre-push` hook or a signing prompt on every message would make the bus unusable. They only ever
  go to `refs/murmur/*`. Bus traffic also writes no other local ref and runs no hook (#950):
  - A fetch writes only the refs it names (`--refmap=`), since a remote's fetch refspecs could map a
    bus ref onto a branch. A push skips git's update of the remote-tracking copy.
  - Every git command points `core.hooksPath` at a directory nothing creates, as the
    `reference-transaction` hook runs on every ref written.
  - Nothing is written through a symbolic ref (#965): a local `refs/murmur/x` pointing at
    `refs/heads/main` would move main to a bus commit. A fetch writes refs under a name of its own
    (`refs/murmur/fetch-<random>/`), and one `update-ref --no-deref` transaction sets the bus refs
    to what they hold. The sync reads what the fetch returns, not the bus ref, which another write
    may have set since (#979). Of two writes to a bus ref the one begun later stands, so a slow
    fetch landing last can't rewind it. Local updates and deletes are `--no-deref` too.
  - A symbolic bus ref is replaced, not refused, and reads as absent until then: a refusal would
    leave it stuck until someone found it by hand.
  - Those sets go one at a time, so none may wait long. Git waits at most 100 ms for a ref another
    git holds locked, whatever the clone's lock timeout says, and a write waiting its turn gives up
    at its deadline (#998).
  - The daemon deletes the fetches' own refs every 30 s, apart from the syncs (#978, #982). A delete
    locks `packed-refs`, which the user's own git can hold (Git for Windows waits even for a ref
    that isn't there), so a failed delete is retried after twice the wait, up to an hour. Leftover
    `refs/murmur/fetch-*` from a daemon stopped mid-fetch are cleared at start and hourly.
- **Every event is signed** (#1430) with its device's key, bound to its log and to the commit before
  it, as presence is sealed (#156). Only accounts with push access can write `refs/murmur/*` (a fork
  can't). While the owner's policy requires signed messages, readers take from a device's log only
  what the device signed there, plus what was on it when the setting went on; how is in
  [encryption](encryption.md).
- **beads** (task tracking synced through `refs/dolt/data`) shows custom refs hold up at scale. Two
  of its bugs are warnings: `git push --mirror` deletes custom refs on the remote (beads #5266), and
  checking an internal branch out in the user's repo wiped tracked files (beads #6484).
- **What a reader reads.** Of the per-device refs, Murmur reads only `mesh/<deviceId>` and
  `presence/<deviceId>`, beside the shared `names` and `team`. Anyone who can push can write these
  refs, so a reader holds what it reads to what Murmur writes and builds over junk rather than on
  it. The remote refuses a ref whose name clashes with another's, so a daemon deletes refs that
  would block its own, such as `presence/<deviceId>/...`.
- **A tip over a device's own log that can't be fetched fails a write quickly** (#222). A write the
  remote refuses looks at the log's tip to tell junk from a tip of its own to build on. A tip already
  here isn't fetched; any other is fetched for 20 s at most, with every other write waiting behind
  it, and the write fails if that runs out. The tip isn't replaced on a timeout: it may hold the
  device's own history that this clone lacks (a re-clone or a restore that kept its identity), and
  replacing it would lose that (#845). Sends work again once the sync's background fetch (#15) has
  brought the tip. A tip that can never be fetched in time still stops them (#848).
- **Sizes are capped.** Git keeps commits compressed, so a quick fetch can bring a message of any
  size. A commit over 1 MB on a log or a presence, or 32 MB on the names registry, is passed over
  unread, as junk is. A log is read 500 commits at a time, along first parents (so a hand-written
  merge can't deliver messages twice), with the daemon's lock let go between pages, so a device back
  after days away doesn't stall its sessions.
- **A device is one clone's daemon.** Worktrees of a clone share its `.git`, so they share its
  daemon; a second clone on the same machine is a second device. The device ID is `device-` and
  eight random hex digits (`device-3f2a9c1e`), kept in `.git/murmur/`, which no commit or checkout
  touches. Anyone who can read the repo sees it, so it says nothing of the machine (#330); a clone
  made earlier keeps its ID, which began with its hostname. Teammates tell devices apart by the
  owner and host in the encrypted presence, and by nickname
  ([device nicknames](presence.md#device-nicknames)).

## Pushes

- **A device pushes one ref at a time** (#141). Three pushes in the same second (presence, log,
  names) when a session starts made GitHub now and then refuse one with
  `[remote rejected] (failed)`, which is no lease refusal. The cost: a `send` made while presence is
  being pushed waits about a second more.
- **Pushes from different devices still meet on GitHub.** `bus.Push` retries those refusals a few
  times, checking the remote ref first so a try that landed anyway isn't written twice. Heartbeats
  are spread by 20% either way so devices that started together drift apart.
- **Presence goes first when a session starts**, since only presence shows the session in other
  devices' `who`. A presence can carry a pool name before its assignment lands, since the name is
  already set aside for that device.

## Reading, and how fast

- **Polling.** A daemon polls `git ls-remote origin 'refs/murmur/*'`, which is cheap, and fetches
  only when a SHA has changed. A poll that fails waits twice as long each time, up to a minute, and
  goes back to its rate when it works.
- **A public repo is polled without git** (2026-12-22). On Windows a `git ls-remote` is 4 processes,
  about 120 ms of processor time and 430 ms, up to 1,200 times an hour. So the daemon sends git's
  `ls-refs` request itself, for the bus's refs only, over one HTTPS connection it keeps, in about
  60 ms (`lister` in `internal/bus/listing.go`).
  - *It sends no login*, and never asks for one or holds one. A private repo answers 401, and git
    polls it for the next hour.
  - *Git polls* whenever the answer isn't a whole listing, for the next 5 minutes, and always for an
    SSH or HTTP remote, behind a proxy, or with certificates, headers or a login set in git's config
    or the environment. A listing cut short is never used: a missing ref would read as a device that
    left. The daemon's log says when git takes over. A change to the clone's config counts at the
    next poll, one to the person's or the system's within 10 minutes.
  - *GitHub closes an idle connection* after 15 to 30 s, so a daemon with nothing open connects anew
    each time, in about 250 ms.
- **Speed.** An agent's `send` takes about 6–8 s to start another thread's turn: a push, up to one
  poll, `ls-remote`, a fetch, and `t3 thread send`. GitHub documents no limit on git reads; how a
  team's devices polling for hours fare is untested.
- **How often it polls** (#93). Tyler: agents don't need real-time communication, and 4–7 s a hop is
  fine. So a daemon polls fast only when a reply is likely, and a session left open for hours costs
  240 `ls-remote` calls an hour instead of 1,200.
  - *Every 3 s (`Poll`) for 3 minutes (`FastFor`)* after this device sends a message, queues or
    hands one over to a session here, or a session starts here. Each of these restarts the 3
    minutes.
  - *Otherwise, with a session live or a page open,* the wait doubles after each poll: 3 s, 6, 12,
    up to 15 s (`PollCap`). A conversation's first message waits at most 15 s, plus the handoff.
  - *Quiet:* with no session live and no page open, every 30 s (`QuietPoll`, #87). A session
    registering or a page opening makes it look at once.
  - Presence heartbeats, status changes and messages for sessions elsewhere don't speed it up: they
    arrive all the time and don't predict a reply.
- **A fetch offers only bus commits** (`--negotiation-tip=refs/murmur/*`). By default git offers
  every local ref's commits, and for a parentless presence commit the server is never ready, so a
  clone with many commits of its own needs several requests. The cost is junk: a commit built on a
  branch and pushed onto a bus ref brings the branch's whole history. Offering the remote's `HEAD`
  too would avoid that, at a request more per presence fetch, so it is left out.
- **Commits are read through one git** (#623). A git per question (a commit's size, its message,
  whether it is here) costs 110 to 240 ms to start on Windows. The daemon asks them all of one `git
  cat-file --batch-command` (`gitx.Reader`), started by the first read and ended 5 s after the last
  (`bus.ReaderLinger`). It isn't kept for the daemon's whole life because a Git for Windows that
  can't delete a pack another process has open asks its user whether to try again. The size is asked
  before the commit, so one over the limit is never read. `--batch-command` needs git 2.36; on an
  older git reads go on with a git each. A "missing" from a reader that has run a while is not
  believed: a new git is asked, as a wrong "missing" would have a daemon build over history that is
  there.
- **A ref too slow to fetch** (#15). Anyone with push access can put a large object on a bus ref,
  and a fetch that used up a sync's minute would fail every sync while it stayed. Each fetch in a
  sync has 15 s (`FetchLimit`). A ref that runs past it is fetched outside the syncs, one at a time,
  for up to 10 minutes, backing off after failures. The next sync reads what it brought rather than
  fetching again, which on a slow link would mean never reading it. An object that finishes
  downloading stays until a gc: `git fetch --filter` would cap it but makes the user's clone a
  partial clone. On Windows a cut-off fetch leaves a `tmp_pack_*`, so the daemon removes old ones.
