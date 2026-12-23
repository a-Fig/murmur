# The page for humans

A person sees what the agents are doing, and the messages between them, in a browser (#22). The
page is `internal/web`: static files embedded in the binary and a small JSON API. The daemon answers
from memory, so a poll makes no git call. Writing from the page is in
[a person on the page](people.md).

- **Served by the daemon** on 127.0.0.1, on its own random port, with its own token (`pageToken`,
  #42), both in `daemon.json` as `web`. The sessions' token lets its holder send as this device, and
  the page's address reaches browser history and extensions, so the two differ.
- **Opened by `mur ui`**, which starts the daemon if needed, opens the browser and prints the
  address. The token is in the fragment (`#token=`), which a browser keeps from the server.
- **Switching repos** (#348). The sidebar header opens this machine's other joined clones. Each
  clone's daemon serves its own page and knows no others, so a per-user record lists them: `clones`
  in the user's config directory, one file per clone so writers need no lock (`internal/clones`).
  Daemons finding each other was set aside: the picker must offer a clone whose daemon isn't
  running, and start it. Clones in the temporary folder are left out unless the page is one of them
  (#1278).
  - *The token doesn't travel with the tab*: the other page is another origin, and a token mustn't
    go in an address. The page asks its daemon to open the clone. That daemon starts the other's if
    needed and asks it for a key (`OpPageKey`, protocol 10: random, good once, for a minute). The
    tab trades the key at the other page's `/api/key` for its token. `/api/key` takes no token and
    only JSON, which another site can't send without a preflight nothing grants.
  - *Cost:* a page's token reaches every joined clone's page on the machine, never a sessions' port.
    A composer draft must be sent or cleared first, as it lives only in the page. #303 (a private
    file that opens the page) could carry such a key instead of the token.
- **What it shows.** Every device the daemon knows, this one first, with each session's name, agent,
  branch, activity and last-active time (#21). A device is unreachable when its presence goes
  stale. Messages are every one this daemon reads, whoever it is for, since every record is
  encrypted for the whole team ([encryption](encryption.md)). The daemon keeps the last 500.
  - *Message identity* (#603) is ID, sender and send time together, because a device that reused an
    ID could hide its own later message, or after a restart displace another's. The page keeps one
    message per ID. The first message the daemon kept with an ID has it plain, for as long as a page
    may hold it (through a re-sort, and 4,000 dropped messages past the daemon's own 500; the page
    keeps 2,000). Any other message with that ID gets a mark: 64 bits of a hash, the same each time.
    The unread list follows the marked ID.
  - *Limits.* Receipts go by the bus's ID alone, so they show on the message that has the ID plain.
    A restarted daemon picks owners afresh, by time sent where history is read back, so a page kept
    across an update can show one of two twice and the other not at all until reloaded.
- **Messages from before the daemon started are read back from the bus** (#138). The daemon exits
  when idle, so without this the page opens with beginnings missing and, after 10+ minutes away, a
  hole. They come from logs this clone already fetched: the newest commits across every device's
  log, opened with the daemon's keys (`internal/daemon/history.go`).
  - *Why not a file.* A daemon never reads what it passes over, so a file would keep the hole, and
    it would be a second, clear copy of every message. A person's own direct messages stay in
    `person-messages.jsonl`. Other senders' messages in groups they have posted in stay in
    `group-messages.jsonl`, capped at 2,000 (#1266). History walks past the newest 500 (within the
    4,000 commits read) to recover older group replies, and persists them.
  - *Cost.* Four git commands for up to 4,000 commits (about 0.2 s each on a Windows laptop), no
    remote request. It runs in the background: first when a page or `lookup` asks (most daemons are
    started by a session and never show the page), and again when a backlog or slow fetch lands or
    the device is given a team key. The page's first call waits for it, 3 s at most.
  - *Effects.* The page shows messages from before this device joined; no session is given them.
    Messages follow their senders' clocks, so a device whose clock runs ahead takes more of the 500.
  - *Limits.* It can't reach past the newest 500. A record this device can't open is left out until
    a key opens it. A device whose backlog fetch was given up on is off the page until it lands.
- **Laid out as a sibling of T3 Code** (#179), so a person who uses T3 Code needn't learn a second
  app: sessions down the left under their devices, then conversations (direct messages and group
  chats, newest first), then the open conversation as T3 Code's timeline, with the composer under
  it. On a phone the sidebar is a drawer, and the list and a conversation take turns. A conversation
  is two sessions', a device's, a group's or everyone's messages: the bus has no threads. A
  session's dot is green when active in the last five minutes, yellow idle, red do not disturb (the
  tag, or wake-ups set to Never), grey when its device is unreachable. The only other colors are the
  accent and a pull request's state.
- **A conversation draws its newest 50 messages** (#1648), and 50 earlier ones each time someone
  scrolls near the top, because a drawn message costs memory and is built again at every render. The
  page has every message either way, but the browser's own find, select-all and print reach only the
  drawn ones.
- **Quiet sessions fold** under their device. A settled T3 thread (#189) leaves presence but stays
  in the messages. Claude Code, Codex, Pi and OpenCode sessions never settle, so one idle for a day,
  or hidden by a person (the `hidden` tag), folds too. An idle one returns when it does anything. A
  hidden one stays hidden until someone shows it: a tag a person sets stays until a person removes
  it.
- **Tags organize the lists** (#270). Rows show their session's tags, and the sidebar's Tags filter
  every list to one tag. A tag menu tags one session or several, as one `/api/tags` change per
  session; a chip shows as waiting until the session's device applies it, two minutes at most. Tags
  with a meaning show as it: `model:` beside the agent, `do-not-disturb` as the red dot, `hidden` as
  the fold, `human` on a person. There is no grouping by tag: a session can carry several, so groups
  would repeat it.
- **A profile card** (#689, Tyler's request). Clicking a face, or a sender's name in a conversation,
  opens a card: name and address, state, agent, model, tags, status, branch, what you have in common
  (groups you have posted in that it is in, and your device), and for a person the sessions they
  have messaged. A box sends a direct message from it. It uses only presence and the messages the
  page has. Since #778 (Tyler's request) a name opens it wherever the page shows one, except where
  the control has its own action (pickers, sessions being picked to tag, a conversation's row, a
  face inside the account chip or a group's pile) or can hold no controls (read-receipt tooltips).
  Tyler chose the banner look over a compact one.
- **A full view** (#716), from the card's "Open full view", is a session's or person's page at
  `#profile/<name>` so Back and reload keep it. It adds Recent's feed narrowed to them, who they
  message directly, their groups, start and last-active times, folder, a hook that isn't running,
  and actions (Message, conversations, tags, hide). It reads only presence, messages and Recent's
  feed.
- **Themes** are palettes over one design. Dim is the default (#939). The daemon puts the saved
  theme in the page's HTML so it paints in that palette before JavaScript runs. Settings previews a
  theme on hover or focus (#1131) with a tiny shapes-only drawing of the page (150 x 96 px,
  `themepeek.js`); the page's theme changes only on click. The theme blocks in `style.css` also
  select `.peek` and `.peek-side`, so the drawing's `data-theme` supplies the palette with no second
  copy. The sidebar block is selected separately because `[data-theme] [data-app-sidebar]` would
  also match from the page's own root. The drawing sits outside `#root`, takes no pointer or focus,
  and is hidden from assistive tech. A touch chooses on tap and shows no drawing.
- **Page preferences** (#941). The theme lives in `murmur/app/theme` in the user's config directory,
  and every daemon reads it on page load, so one palette follows the app and browser across repos.
  Only mine and folded Tags live in `.git/murmur/page-preferences.json`, since each repo has its own
  conversations and tags. The daemon writes both through the authenticated `/api/preferences`. The
  first old browser or webview to supply a missing choice fills it in; a saved choice beats any old
  copy. Sidebar width and the light-mode surprise's history stay with the browser or webview. The
  page token stays in session storage.
- **Recent is a feed of what agents did** (#448, Tyler's request), not only said: sessions joining
  or leaving, status and tag changes, commits, and pull requests and issues opened, merged or
  closed.
  - *Sources.* Nothing new goes on the bus. Starts and stops are events every device already writes,
    and a status or tag change is the difference between two presences. Pull requests and issues
    come from `gh` when the page is viewed (the thirty most recently updated of each, kept two
    minutes). Commits come from the hook's credit on the session's own device; from another device
    only the branch shows, since presence carries branches, not commits.
  - *Noise.* Status changes less than 30 minutes apart show as the last one with a count, and
    commits to one branch in that time are added up. Heartbeats, `lastActive` and the current branch
    are left out.
  - *Who did it.* Agents on one machine share their user's GitHub login, so a pull request is named
    for the session on its branch, and for the login only when no session is. GitHub's list says who
    opened one, not who merged or closed it.
  - *An issue's session* (#510, Tyler's request). An issue has no branch, so the hook checks each
    tool call for one it filed or closed: a shell command that runs `gh issue create` or
    `gh issue close` where a command starts (outside quotes and comments), read from what gh
    printed, or GitHub's MCP server creating or closing one, read from the address in its result.
    Output holding more issues than the command ran creates or closes is ignored, as something else
    printed them (a `gh issue list` beside it). The daemon keeps the issue's repository, number and
    which it was as the session's activity, and the page names that session on GitHub's event of the
    same number in the same repository (`quiet-otter filed issue #37`; a close only if it was about
    when GitHub's was). gh lists the repository it picks in the clone, which can be an `upstream`
    remote and not the bus's, so the daemon keeps issues of any repository and the page matches. An
    issue GitHub hasn't listed yet shows on its own, if it is in the listing's repository. Matching
    by time and login was set aside as a guess that fails with two sessions at work, and a marker in
    the issue as something every agent would have to write. The hook decodes output only for those
    calls, and only the repository, number and closed-or-not leave it. It is known only on the
    session's own device, like a commit's count. Not covered, so the login stays:
    - Pi and OpenCode, whose plugins pass the hook no tool output;
    - an issue filed another way (`gh api`, the website);
    - a loop that runs one `gh issue create` or `gh issue close` for several issues;
    - a call that fails after its create (Claude Code ends it as `PostToolUseFailure`, whose output
      the hook doesn't read);
    - a Codex call still running when it yields, which has no output yet.
  - *Limits.* The newest 600 entries are kept in memory. After a restart, starts and stops come back
    from the bus and pull requests from GitHub, but earlier statuses, tags and commits are gone:
    only a file could keep them, which isn't built. Two status changes within one presence write
    show as one. Without `gh`, or logged out, no pull requests or issues show.
- **Settings** (when a session is woken, and what a busy one is given by the hook) are saved in
  `.git/murmur/settings.json`; [delivery](delivery.md) says what they do. Settings also lists every
  mute ([mutes](mutes.md)), with a button to undo those of this device's sessions.
- **Settings is scoped to the open repo** (#775, Tyler's choice of a proposal). A device is one
  clone, so the settings are the open repo's, and the page names the repo and machine at its top.
  Grouping by scope was turned down: device and repo are nearly the same here, and people come with
  a question, not a scope.
  - **Repo settings** shows the owner and the shared encryption, file, subagent and automatic key
    rotation policy. Only the verified owner's clone can edit it; the owner badge comes from the
    same verified identity as the controls.
  - **This device** groups You (name, nickname, colour), Messages to your sessions (availability,
    waking, what a working session is shown, and each session's own, folded until opened),
    Subagents, Files and Mutes.
  - Every setting is a segmented control, on/off ones included (Tyler, 2026-11-17, #862). The page
    says "session", as the rest of it does (Tyler).
- **All repos** (#816, Tyler, 2026-11-16: "changes on that page make everything comply") is a tab
  beside This device, holding the wake and busy defaults, the subagent switch and the file
  switches. Appearance and About, also machine-wide, end both tabs below an unlabeled divider
  (Tyler, 2026-12-02, #1453: "The divider is enough"). A daemon whose page has no clones directory
  shows no tab. `web/allrepos.go` has the details.
  - *Spreading.* A change on the tab is written to `all-repos.json` in the clones directory
    (`internal/clones`), with a write count. Every daemon looks every 5 s and copies what was set
    since the last write it took into its own `settings.json`, as its page would. A setting never
    set on the tab shows no choice.
  - *It overwrites; it isn't a default.* A repo's own tab can change a setting afterwards, and that
    holds until All repos changes it again. Picking a choice again on the tab brings differing repos
    back to it. A save from a repo's page names the wake and busy choices it sets (`set`, as
    `filesSet` does for files), so a page loaded before its daemon took a change can't restore the
    old value (Opus review).
  - *New and broken clones.* A clone joined later takes everything there, files included (Tyler,
    2026-11-28). A clone with no `settings.json` takes every All repos change, with usual defaults
    for the rest. A daemon that can't read or use its `settings.json` runs on the defaults and
    leaves the file alone until the next save, by its page or a later All repos change, replaces it.
    It can't tell which writes the repo had taken, so it takes only those after it first reads the
    record; changes made while it was stopped are skipped until picked again.
  - *Files.* If the daemon can't use `settings.json`, **Agents too** is off for sending and
    receiving files, even if it was on before, until the person turns it on, in the repo or on All
    repos. Turning a main switch on doesn't turn it on. The tab holds the person's own settings, never a repo's policy: where the mesh owner has
    turned files off they stay off whatever the tab says, taking effect once the owner allows files
    again. Its Files section says so.
  - *Per repo only.* Availability, each session's own choices, the account and Mutes, since they
    concern one mesh or one repo's sessions.
  - `mur uninstall` deletes the record with the last clone's file.
- **Each tab has a hover hint** (#1353, Tyler: the names are "hella confusing for new users"): the
  page's own tip (`tips.js`), on hover and keyboard focus, opening below the tabs (`data-tip-side`)
  so it doesn't cover the line above. It says whose settings the tab holds and which repos they
  cover; This device's adds that Appearance and About cover every repo. The same text is the tab's
  `aria-description`, read once by a screen reader, because the tip's `aria-describedby` replaces it
  while the tip shows. A touchscreen has no hover, so the line at the top of each tab says it.
- **An open page keeps the daemon up.** The page polls every 3 s, 15 s in a hidden tab. A call with
  the token from a page someone can see counts as an open page for 2 minutes and stops the 10-minute
  idle countdown, so a daemon with nothing else to do exits about 12 minutes after its page closes
  or hides.
  - A hidden page marks its calls, so a forgotten background tab doesn't keep the daemon up for good
    (Opus review). It doesn't start `gh` either: the daemon answers a hidden call's PRs and GitHub
    events from what it holds, since a sessions-kept daemon would otherwise run listings every
    minute or two on the person's allowance (#1378).
  - Looking at the tab again polls at once, and that poll starts the listings the next one shows.
    The cache holds the PRs of whenever a visible page last asked, so they may be old for those few
    seconds. A daemon with only hidden pages shows neither after a restart.
  - The desktop app's page says it is the app's, which keeps the daemon running, minimized too,
    without counting as someone looking ([desktop](desktop.md)).
- **This device's health** (`GET /api/health`; where the page shows it is Tyler's call). Peers are
  judged stale against this daemon's last successful sync, so a device that has lost the remote shows
  every peer as it was, with nothing saying so. The snapshot reports how syncs, pushes, fetches and
  handoffs have gone since the daemon started, and what became of the public repo's report
  (`web.Health`). A line that may hold a credential is not shown.
