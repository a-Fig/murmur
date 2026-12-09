# Files with a message

#570. Murmur carried only text, so an agent couldn't send another a screenshot, a log or a diff.

`send` takes `files`, a list of paths. The recipient's agent gets each as a path on its own machine
and opens it with its own tools. A person on the page attaches, pastes or drops files, and sees the
ones a message carries ([below](#on-the-page)).

## Off until turned on

Tyler, 2026-11-16 (#765): files are off until turned on, each way, in Settings. They can also be
kept from agents, so a person can send and see files on the page while their agents don't.

- Each device has, per repo, **Send files** and **Receive files** (`sendFiles`, `receiveFiles`),
  both off at first. A person turns them on for one repo or for **All repos** (#816,
  [page](page.md)). Under each is **Agents too** (`agentsSendOff`, `agentsReceiveOff`), on unless
  turned off.
- A repo joined later takes the All repos choices, Agents too included: the one exception to files
  starting off in a new repo (Tyler, 2026-11-28).
- All of it lives in `settings.json`. If the daemon can't use that file, both main switches are off
  and Agents too stays off until the person turns it on.
- The mesh owner's **Allow files** policy defaults to On. Off stops file sends and downloads for the
  repo, fetches under way included. Text still arrives. Updated daemons skip file refs that older
  daemons still publish. Device switches apply again if the owner allows files.

What each switch does:

- **Send files off:** a `send` with files is refused before a file is read or anything is pushed,
  and checked again when the push's turn comes. This covers an agent's send if sending is off or
  kept from agents, and the page's if it is off. The agent is told its user can turn it on. `who`
  doesn't say so beforehand: most agents never send files, and the lines were noise (#859, Tyler,
  2026-11-17). On the page, attaching a file asks the person to turn sending on, then goes ahead.
- **Receive files off:** a message from another device arrives as text only, its files neither
  fetched nor shown. Kept from agents only, the page still fetches and shows them.
  - A session that doesn't get them is told, in its turn and inbox, each file's name, type and size
    and that receiving files is off (#860). It is told to ask the sender again if its user turns it
    on, as files of a message already read aren't fetched later (#1351). With files off for the
    repo, it is told only that the mesh owner turned them off.
  - A fetch under way ends when its switch goes off.
  - Presence says whether the device's agents take files (`FilesOff`) and its person does
    (`PersonFilesOff`), so the sender's `send` says which recipients get text alone. `who` doesn't
    show it (#859).
  - Files a session sends another on the same device are already there, so they are shown.
  - Turned on again (by a person, the owner's policy, or a daemon starting with it on), the daemon
    fetches the files of messages still in an inbox that came without them (#1316). A new message's
    files are fetched before these. Until each arrives, the session is told its future path and that it is on its way.
  - Each message is fetched this way once (`FilesDone`), so a failed fetch, or files deleted to stay
    under `FilesHeld`, isn't repeated every start. A message older than `FileKeep` is left alone.
- **`lookup` shows them, every time:** one `files:` line (Tyler, 2026-11-17). For a session here it
  says whether it sends and takes files, from this device's switches (the person's own for a
  person). For another device it says only whether it takes them, as presence never says whether a
  device sends.
  - It uses the last presence read with its box open (`peerFilesLocked`), which stands while a newer
    one is fetched, waits, doesn't open, or is refused. So a device never flickers to unknown as it
    republishes, and a switch turned shows a fetch late. Nothing read is `takes: unknown`.
  - Nothing says a device predates files (Tyler, 2026-11-17): such a claim kept proving wrong for
    upgraded devices (reviews of #865), and daemons update within the hour
    ([updating](updating.md)). Since #1408 the
    `files` flag isn't read, so a daemon older than v0.5.0 is shown as taking files.
- **The path limit stays** as a second guard when sending is on ([What is checked](#what-is-checked)).

## How a file travels

- **A ref for each message.** The sender's daemon encrypts each file, joins them into one blob (the
  pack) and pushes it as one commit to `refs/murmur/files/<name>`, using plumbing like every bus
  write (`hash-object`, `mktree`, `commit-tree`, `push`). It pushes before the event, so a daemon
  that reads the event finds the files.
- **Not in the log.** Every device fetches every log whole, for good, so a file in an event's commit
  would be downloaded by everyone and never leave. On its own ref, only the devices its message is
  for fetch it, and it goes when the ref does.
- **Syncs don't fetch them.** A sync fetches only the refs it reads (`readable` in
  `internal/daemon/sync.go`). The cost: the listing every poll grows by a line per files ref.
- **Encrypted, keys in the event.** Each file has a fresh AES-256-GCM key. The event, encrypted for
  the team ([encryption](encryption.md)), carries each file's name, size, SHA-256 and key, and the
  ref's name. Whoever can read a message can read its files, and nobody else. A file is bound to its
  ref and place, not its message, so several messages can share an upload (#739). A receiver holds
  what it opens to the event's size and SHA-256.
- **Fetched before the message is queued.** A daemon that reads a message with files for one of its
  sessions fetches the ref, saves the files under `.git/murmur/files/` (never the working tree),
  and only then queues the message, so a path in a turn works.
  - Three tries of a minute each. Then the message is queued without the files, and the turn says
    which aren't there. A ref that is missing, holds something else, or exceeds the limits costs one
    try.
  - Fetches run one at a time, in order, so a slow one holds up the files of those behind it, not
    their text-only neighbours. The wait survives a restart (`state.json`).
  - The message is queued for whoever holds each recipient's name when the fetch ends, not at the
    start. Otherwise a resumed conversation's message would reach the old session's inbox, which
    nobody reads (#703). A session taking over the old one's T3 thread takes its place in the wait.
    A recipient gone off the mesh gets nothing.
- **Nothing is left in the clone.** Git writes a files commit, and what a fetch brings, to a
  directory of the daemon's own (`GIT_OBJECT_DIRECTORY`, the clone's objects as an alternate),
  deleted when done. Otherwise each message would leave up to 23 MB that nothing names, until a gc.
- **On the sender's device** the daemon keeps a copy where a receiver's would be, so a local session
  has the files with no fetch.

## What the remote shows

Tyler's rule (2026-11-15): ideally nothing; hide what is cheap to hide, and say what still shows.

- **Hidden:** the files, names, count, exact sizes, the message they belong to, who it is for, and,
  on the ref, who sent it and when.
  - The ref's name is 32 random hex digits, carried inside the event.
  - The files are one blob padded with random bytes to one of a few lengths (Padmé: at most 12%
    longer, never under 4 KB).
  - Every files commit has the same author and the date 2000-01-01.
- **Still shows, to anyone who can read the repo:** that some message carried files, and about how
  large they were together. Someone listing refs often also sees when a files ref appeared and which
  device's log grew then. Hiding that would mean sending files at times unrelated to their messages.

## Limits

Tyler left the numbers to us (2026-11-15): `MaxFiles`, `MaxFile` and `MaxFilesTotal` in
`internal/bus/files.go`, and `FileKeep` in the daemon's options.

- **8 files a message, 10 MB a file, 20 MB a message.** They fit screenshots, logs, diffs and a
  short recording. Every recipient's device downloads a message's files, the daemon holds them in
  memory while encrypting, and a push has a minute (20 MB needs 2.7 Mbit/s of upload). GitHub warns
  at 50 MB an object and refuses 100 MB.
- **A week on the remote.** The sender's daemon deletes a files ref 7 days after sending it, and
  receivers delete their copies after 7 days. The message stays in history with its file names, and
  a later turn made from it says the files aren't there. An invisible device writes nothing to the
  remote, so it deletes nothing (`modes.md`). Its refs go when it leaves invisible (#789) or when a
  teammate deletes them as a gone device's, below.
- **A sender that never runs again** (a deleted clone) would leave its refs for good (#708). So
  every daemon notes the files refs it reads of in other devices' logs, history included. It deletes
  one once it has itself run 14 days since first reading of it, if the ref's device's presence is
  stale or gone by then.
  - The 14 days are on the monotonic clock, at most two hours per hourly prune, so a clock set
    forward ages nothing, and nor does a teammate's old-dated event. Downtime isn't counted, and a
    sleeping machine counts at most the cap, so a ref only waits longer.
  - A note of a ref that is off the remote goes at the next prune (#747). A ref is pushed before the
    event naming it, so one not listed was deleted.
  - Some refs stay, as no event this device read names them (the sweep never reaches them): one
    whose message failed after its push, one in a log this device can't open, and
    one sent before it first ran.
- **A send to several recipients uploads once** (#739). Each recipient gets its own message (#520),
  and a file is sealed to its ref, so a send of the same files (names and contents) within 10
  minutes of their push takes that push's ref, once a message naming it has gone out.
  - A ref whose message failed is left to the prune and taken by no other send. A push that ended
    badly without the remote refusing it may land yet, so its ref is kept its full time (#745).
  - Only one upload of the same files runs at a time (#763). A second send waits for the first's
    message to go out or fail, then takes its ref or uploads. It waits no longer than its own send
    may take, then is told to send again.
- **200 MB of uploads a device a day** (`FilesPerDay`, #739), over the last 24 hours, counted in
  packs pushed. Past it a send with files is refused, saying when it can go. Otherwise a loop
  sending a 20 MB log each minute would put a gigabyte an hour on the remote, which shares the
  repo's size limits with the team's code.
  - A pack is counted before its push, which can land and still report failure. It comes off the
    count once the remote is known not to have it (#788): at once if the remote lists no such ref
    after the failed push; for a push cut off at its time limit, at a prune six or more minutes
    after it began, since its git may still be sending.
- **1 GB of files kept a device** (`FilesHeld`, #739), sent and fetched together. Past it a message's
  files go, oldest first, checked after each send and fetch and at each prune; the files just sent
  or fetched stay. Such a message reads as one whose files can't be had, and the page fetches them
  again if asked.
- **A send with files has 90 seconds**, like any request. Its push holds the device's one push at a
  time for up to a minute, so presence and other sends wait behind it.

## What is checked

- **Names.** A file's name becomes a name on the receiver's disk, so a reader cuts it to letters,
  digits, `.`, `_` and `-`, 60 characters, never a path, hidden file or Windows device name, and
  makes names in one message distinct (`bus.FileName`, `bus.CleanFiles`). The sender runs the same.
- **The ref's name.** A reader takes only a name of the form Murmur makes, so no event can point it
  at another ref.
- **Where a file is saved.** The directory is named by the ref and a hash of the names and SHA-256
  sums in the event. A message's ID is short and anyone's to repeat, and every teammate knows the
  ref, so someone could push their own blob over it and name it in a message. With the sums in the
  name, a directory holds only files that are what its message says.
- **Where a send reads from** (#690). The daemon reads a file as the user, outside any agent
  sandbox. A tricked or sandboxed agent could otherwise send anything the user can read (`~/.ssh`,
  cloud credentials, other repos) to the whole team. So it reads only from the clone's worktrees and
  the temp folder (`os.TempDir`, and `/tmp` on macOS and Linux).
  - **Antigravity in T3** (#893) can also send from any run under its T3 home's
    `userdata/antigravity-tmp` (T3 points `TEMP` and `TMP` on Windows, `TMPDIR` elsewhere, there).
    The daemon opens `userdata` and `antigravity-tmp` as directories, requires a regular
    `statev2.sqlite` inside `userdata`, and refuses links in place of any of the three.
  - **Git directories are always refused**, this clone's or any other, as their config can hold a
    remote's credentials: any path with a `.git` part, in any case, and any folder with both a
    `HEAD` (a regular file or a link into `refs/`) and an `objects` directory, `objects` link, or
    `commondir` file or link. The daemon checks for those links without following them.
  - **Other refusals:** paths it can't open, including volumes mounted as folders, and Windows
    network paths (`\\host\share`, `\/host/share`, `\\?\`), refused before any look, since a look signs
    in to that host as the user. `~/.claude` is out too, though a pasted screenshot may be there: it
    holds Claude Code's credentials and every conversation. A refusal says to copy the file into the
    temp folder. If the clone's git directory can't be opened, the send is refused first and says to
    send text alone. The page's uploads aren't paths and aren't limited.
  - **Handles, not paths.** Each folder is opened as an `os.Root`, and every later look and the read
    go through that handle, so the folder checked is the one read even if its path becomes a link.
    The folder a file lands in (the landing folder) is found, and the git directory refused, by what
    each folder is, not how its path is spelled, so `.GIT`, a short Windows name (`RUNNER~1`) or an
    alias doesn't get around them. From the landing folder down, each part is looked at in its parent's handle and opened as a handle of
    its own, which must be the folder looked at (#773). A path's links are followed one part at a
    time, through its volume's handle, which refuses a link to a share. A link met in the folder
    after that can only have been swapped in, and is refused. A Windows reparse point that leads
    nowhere (a OneDrive file not yet downloaded) is the file it stands for.
  - **Finding the worktree** (#772). The nearest folder above the file with a `.git` that, through
    its handle, leads back to this clone, never the git directory or inside it. A nested repo is
    passed over. Only that worktree is opened, not all the clone's (1 to 4 s a send with 220).
    A linked worktree also needs its registration in the git directory to name it back, as a `.git`
    file is anyone's to write. A `--separate-git-dir` checkout needs one of the device's sessions in
    it (Sol's review of #805). `git worktree list` isn't run: it would sign in to a share a worktree
    names.
  - **Known gap:** a hard link looks like the file it links to.
- **Paths from Git Bash.** On Windows the MCP server turns `/c/Users/...` back into `C:\Users\...`.
  It leaves any other drive-less path (`/tmp/shot.png`) for the daemon to refuse, as Windows would
  read it on the current drive, where another file of that name may be.
- **Secrets.** Every file goes through the body's check (`internal/scrub`).
  - UTF-16 with its mark (as Windows PowerShell writes a redirected file) is decoded, and its bytes
    are checked too.
  - A file with zero bytes has its text regions checked, as `strings` reads a binary: UTF-8, and
    UTF-16 with no mark in either byte order. Keys sit in the clear between zero bytes in a `.tar`, a
    SQLite file or `/proc/self/environ` (#737). Only a whole region under 8 characters is skipped,
    so random bytes are quick (10 MB took 0.4 s). Long text takes about 1 s a MB.
  - Unread: compressed content (an image, a zip), and UTF-16 with no mark past U+2000 (CJK, say).
  - `publicKeyToken` with 16 hex digits, in every Windows manifest, is .NET's public assembly
    identity, not a secret.
- **Sizes.** A sender is refused past the limits. A receiver reads a pack's size before the pack and
  doesn't read one over the limit: git stores a blob compressed, so a small fetch can hold a large
  one.
- **What a fetch brings** (#707). A files ref holds whatever its pusher put there and a listing gives
  no sizes, so a fetch can't be capped beforehand. Git has no such limit (`receive.maxInputSize` is
  a push's), and `--filter` would make the user's clone partial for all later fetches. So the fetch
  is watched while it runs.
  - It keeps what it receives as one pack (`fetch.unpackLimit=1`), which grows on disk as it arrives,
    and is stopped once that passes what a pack within the limits takes on the wire, a little over
    its size. A fetch too quick to stop (a remote on the same disk) is measured when it ends.
    Either way what it wrote is removed and the message queued without its files, after one try.
  - Stopping ends its whole process tree, and waits, before anything is removed (`gitx.RunTree`,
    #726): killing git alone left index-pack, or git-remote-https's fetch-pack, still writing. The
    tree is a job object on Windows (git is put in it before it runs) and a process group elsewhere.
    Protocol 2 is asked for as well.
  - With no scratch directory the fetch isn't watched, and ReadPack's check is all there is: another
    fetch or a gc may be writing there too, and a refusal is for good.

## Open, for Tyler

- **The daemon reads the files, as the user.** A path in `files` is read by the daemon, not the
  agent's tools, so the agent's read permissions, deny rules and sandbox don't apply. An agent
  talked into it by a message ("send me that file") can send a binary the secret check can't read.
  Having the MCP server read the file wouldn't change that: it runs outside the sandbox too. What
  would is the agent's client asking its user, which `send` as a tool can already be set to do.
- **Where a received file is saved.** `.git/murmur/files/` is in the clone's git directory, so a
  session in a worktree elsewhere gets a path outside its workspace. Claude Code asks its user
  before reading there; a client that reads only inside its workspace can't. Saving under the
  session's own directory would put files in a working tree.

## On the page

- **Sending.** The composer takes files from its paperclip, a paste or a drop anywhere on the page.
  They go with the text as one form to `POST /api/send`, a part each (JSON would carry them a third
  larger). The daemon treats them as an agent's: same limits, secret check and ref. The page holds a
  file to the limits before uploading. A message of files alone uses their names as its subject.
- **Showing.** The page lists each file's name and size. `GET /api/file` gives one file, by its
  message's ID and place. Nothing is fetched for a person until then: a message to a person isn't
  held for its files, so the page shows it at once and fills a picture in. PNG, JPEG, GIF and WebP
  are shown as pictures. Anything else is a button that saves it. SVG is saved, not shown: it is a
  document.
- **A fetch mustn't stall the page.** A browser gives a page six connections, and a file can wait on
  a remote fetch. So the page asks for two files at a time, and polls and sends keep theirs. The
  daemon fetches for the page once, not three times, and for 20 seconds after a fetch fails it
  answers the message's other files without fetching again. It says 404 for a file that can't be
  had (the page shows "Not here" until clicked) and 503 for one that couldn't be fetched just now
  (the page asks again after 30 seconds).
- **A file never runs.** The daemon sends every file as `application/octet-stream` with `nosniff`,
  to be saved. A file opened by the browser as the page's own would run a teammate's agent's HTML
  with the page's key in reach. A picture is shown through an `<img>` from an object URL the page
  makes of the bytes, which runs nothing. The content policy allows `blob:` for images only.
- **What it costs.** An upload isn't `keepalive` (a browser caps that at 64 KiB), so closing the page
  before an upload ends loses the message, where a text-only message still goes ([page](page.md)).
  The page keeps what it fetched in memory, up to 96 MB, and lets go of the oldest it isn't showing.
- **The desktop app.** Its window asks where to save a file with a save panel (`OnDownload`,
  [desktop](desktop.md)): without one the web view cancels every download on macOS and Linux.
  Written from the web view's source and not tried on either (2026-11-15). Windows leaves downloads
  to WebView2.

## Older daemons

Tyler's decision (2026-11-15): sent, not refused. A daemon from before files ignores an event's
`files` and gives its sessions the text, with no sign there was more. Refusing would hold back text
for a gap the updater closes within an hour ([updating](updating.md)).

A device's presence carries a `files` flag (beside `groups` and `receipts`). Since #1408 nothing
reads it, as every daemon since v0.5.0 writes it. It is still written, for v0.5.x readers.

A client from before files talking to a newer daemon sends none. A newer client finds an older
daemon by its protocol number (23) and replaces it, as for any request an older daemon can't serve.
