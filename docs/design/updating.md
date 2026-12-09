# Updating

Murmur updates itself by default (#192, Tyler, 2026-11-07), so fixes reach an installed daemon
without reinstalling. `internal/update` checks GitHub's `a-Fig/murmur` releases/latest at daemon
start and hourly, sending no repo information. It checks even with updates off (it then installs
nothing). A network failure waits for the next hour. A development build (`-dev`) never updates.

- **One check per machine** (#1177). The first daemon to check in an hour asks GitHub, under a lock
  in the clone-record directory (`internal/clones`), and records the answer in `releases.json`: the
  release on its channel with its assets, or why the ask failed. Other daemons take that answer
  while it is under an hour old, so the machine asks once an hour and every page agrees.
  - A failed ask is taken for 5 minutes only.
  - A daemon that finds the lock held waits up to 30 s for the answer, then takes what is recorded
    or asks GitHub itself, unrecorded. After `mur uninstall` removes the directory, it asks at once
    and doesn't recreate it (#1347, [joining.md](joining.md#mur-uninstall)).
  - A check a person asks for (a changed setting, Update now) always asks GitHub.
  - A daemon that sees another's write to the record checks within seconds, so the hours fall
    together.
  - Whoever can write the record (`MURMUR_CLONES_DIR` moves it) could name other download URLs, so
    a release whose assets aren't `https://github.com/a-Fig/murmur/releases/download/<tag>/<name>`
    is no answer.
  - A failed install isn't shared. It shows on the page of the daemon that tried, and the next
    daemon to check tries again.
- **Download and install.** The daemon downloads its `mur-<os>-<arch>[.exe]` asset and the
  release's `SHA256SUMS`, checks the hash, and stages the file beside the running binary's resolved
  target.
  - Downloads never leave https, since whoever could serve the binary over plain http could serve
    its checksum too. Hosts aren't limited: GitHub has moved its asset host before, and a daemon
    refusing the next one could never update past it.
  - The new file is renamed over the old in one step, so a kill at any moment leaves a whole binary
    (#944).
  - Windows allows that rename over a running exe only while the exe has a second name. So the
    updater first hard-links it to a backup (`mur.exe.old-.mur-update-*`), which goes once nothing
    runs it. Where links fail (FAT), it doesn't update.
  - `install.ps1` swaps the same way (#959). It renames the old exe aside only where a running
    `mur.exe` can't be linked, or the PowerShell can't make the call, and puts the old one back if
    the new can't be moved in (#1171).
  - **Cleanup.** Every check, even with updates off, removes staged files a kill left behind and
    backups nothing runs any more (`mur.exe.old-1a2b3c4d` is `install.ps1`'s; Windows only). A
    backup a process still runs (an MCP server may, for days) stays until a check after it ends
    (#1171). An installer backup that is still a second name of the binary in place stays, and so do
    all while no binary is in place: that is a half-stopped install. The next `install.ps1`
    restores the newest as `mur.exe` first, and removes none until the new `mur.exe` is in place
    (#1198).
  - **Locking.** `mur.exe.update.lock`, beside the executable, is held for a whole update, downloads
    included, and serializes clones sharing an install. `install.ps1` takes it for its swap: it
    waits ten seconds, then says so and changes nothing (#1198).
  - **Recheck before the swap** (#1197). The setting and channel are read again just before it.
    Updates turned off during the download install nothing, unless a person asked (*Update now*,
    below). A prerelease isn't installed after a move to stable, nor one a return to stable has held
    back since the check picked it, Update now included (#1212).
  - An install the daemon can't write (a package manager's, another user's, or a read-only file
    system such as a Nix store, `EROFS`, #1407) is logged once, left alone, and looked up hourly
    (*Another binary in place*, below).
- **Restart.** After installing, the daemon waits until no handoff is in flight and no page counts
  as open, or until the page asks for the restart (#240). It also waits until no key to its page
  that another clone's page handed out is still good (#348), since the next daemon's page wouldn't
  know it. It then shuts down normally and starts the installed binary with its own flags, and
  sessions reconnect through the grace. Running MCP servers keep their loaded binary until their
  sessions restart. The protocol number ([daemon](daemon.md)) handles clients and daemons that
  can't talk; release versions are not a second protocol.
  - *Another binary in place* (#1177, Tyler, 2026-11-23: the daemons on a machine behave as one
    application). One binary serves every clone, and each clone's daemon has its own updater. Each
    looks at its executable every 5 s (`Options.Watch`). Once another file is there (another
    clone's update, `install.ps1`, `install.sh`) it restarts onto it the same way, even with
    updates off, and its page offers the restart with the version `<binary> version` prints. It
    waits until the file answers `version`: one that doesn't run yet, as while an installer writes
    it, is no daemon to restart onto.
  - **A stopped updater keeps watching.** If the updater has stopped installing (a binary it can't
    replace), the daemon goes on watching, since there, after a sudo install to `/usr/local/bin`
    say, only an installer puts a new binary in place. Its report says so (`Status.Stopped`).
  - **The stopped lookup** (#1344). A stopped daemon also looks for a newer release as it stops and
    then hourly, so About can say how to install it. Without it, where the update lock can't be
    taken, the install fails before it looks, and About would say "Up to date".
    - `lookStopped` never tries the install or the lock, and doesn't clear `Failed` or `Stopped`.
    - It uses the machine's shared answers, timed from the age of the answer it took (`nextCheck`),
      so each endpoint is asked about once an hour: on stable one request; on nightly one per 100
      releases, plus one for the latest stable when a nightly is held back. A failed request is
      retried after 5 minutes (`sharedFailLife`).
    - It ignores changed settings and other daemons' answers. With updates off it looks all the
      same; with `MURMUR_NO_UPDATE` it asks nothing.
    - It records what it finds in the clone's `latest.json`, making `.git/murmur` if needed. A
      daemon still running after `mur join --leave` or `mur uninstall` stops within about a second,
      when it finds `joined.json` gone.
    - It covers an unwritable binary folder (permission error, `EROFS`, or on Windows a binary
      marked read-only, #1545) and a file system with no hard links.
  - **What the watch misses.** An update at another path, as where Homebrew or Nix points a link at
    a new one, and one written over the same file. Restart each clone's daemon by hand. A
    development build doesn't watch.
  - **Contention.** Daemons that start together check together, and one takes the update lock. The
    others find it held, report nothing failed, and check again 10 s later, by when the watch has
    usually restarted them. Windows refuses a rename over a file any process has open, and each
    watch (and antivirus) opens the binary briefly, so the rename into place is retried for up to
    5 s.
- **The page's socket is handed over** (#255, decided 2026-11-09 from Sol's pre-release review). The
  old daemon passes its listening socket to the new one (descriptor 3 on Unix, the same handle on
  Windows, named by `MURMUR_PAGE_LISTENER`), with the page's address and token beside it in
  `page.json`. The port stays bound throughout, so a tab's requests wait in the socket's queue and
  the new daemon answers them. The tab then reloads onto the new version, unless a person has text
  in a composer or a failed message, which live only in the page.
  - *Why.* Rebinding the old port and keeping the token would let another user's process take the
    port in the gap and receive one of the tab's requests with its token. Checking that the port is
    free can't prove it stayed free, so the token goes only with the socket. A daemon that gets
    `page.json` without the socket (a start through WMI, which can't hand handles over) serves the
    page on a new port with a new token, and the tab needs `mur ui` again. Rotating the token on
    every restart was set aside: a page served on the port in the gap could read whatever the tab
    holds.
  - On Windows a socket stays tied to the I/O completion port of the process that served it, so the
    new daemon detaches it before taking it up.
- **On the page**, a newer release shows above Settings: "Restart to update" while an installed
  update waits on the open page, "Updating to X" while the daemon will install it, and "X is out"
  when updates are off here or the last check failed (it says which). The page learns the latest
  release from the updater, else from the `latest.json` a daemon in this clone recorded, and never
  asks GitHub itself; `mur version` does the same and prints the install command.
- **About's version row** (#1114, Tyler, 2026-11-23, from the v3 design of #1018) shows `mur
  <version>` with the daemon's protocol and when it last learned of a release ("Checked 5 minutes
  ago"), and on the right "Up to date", or "X available" with Update now or Restart now when they
  apply. Protocol and time come from `GET /api/health` (`Daemon.Protocol`, `UpdateChecked`), read
  when Settings opens and every half minute. The time is that of `latest.json`, so none shows until
  a check has found a release. The row says what is happening to the newer release, not the choice,
  which the Updates row below it shows.
- **Update now** (#1045, Tyler, 2026-11-22). When "X is out" and updates won't install it, because
  they are off here or the last attempt failed, About offers "Update now". It asks the updater for
  one check that installs even while updates are off (`Options.Install`), through the same verified
  download, rename and restart as an automatic update, and leaves the setting as it was.
  - The page sends the version it showed, and the updater installs only that one. If GitHub now has
    another (a newer release, or a stable one where a nightly was shown before the channel
    changed), it installs nothing, and the row shows the release it found, or no "X is out" if that
    one isn't newer than the one running. With updates on, a newer one installs on its own at the
    next check, 10 s later.
  - The request returns at once; the row says "Installing it", then "Installed" with Restart now,
    or why it failed.
  - *Not offered* while updates are on and working (they install it within the hour, or at once
    after a change), while an update waits for its restart, once this daemon's updater has stopped
    installing (nothing would act on it), or while `MURMUR_NO_UPDATE` is set, which may mean
    something else manages the binary.
  - *When the updater has stopped installing*, About says how to install by hand (#1217), and the
    sidebar's "X is out" and Settings point there.
    - Binary in `~/.local/bin`, where both installers write: the installer's one line with a copy
      button (`Version.Install`). Nothing to run follows: each clone's daemon sees the new binary
      (*Another binary in place*, above) and its page offers Restart now.
    - Anywhere else the installer would only add a second copy beside the one that runs. So About
      names the binary (`Version.Stuck`) and says to update it there. Deleting it for the
      installer's copy isn't offered: `mur join` wrote its path into each agent's MCP entry and
      hooks, which the installer doesn't rewrite.
    - With `MURMUR_NO_UPDATE` it says neither; `mur version` follows the same rule.
  - *With updates off* (#1099), the updater still checks on the same schedule (start, hourly, when
    the page asks; at least 10 s apart). An Off check reads which release a check with updates on
    would install, records it (`latest.json`) and reports it, then stops: it downloads nothing,
    takes no lock and writes no config (`look`). So a clone with updates off still shows "X is out"
    and the button. Off means "don't install on your own", not "no network".
    `TestOffChecksButNeverInstalls` fails if an Off check downloads a release or replaces the
    binary. `MURMUR_NO_UPDATE` means no checks at all.
- **The setting** (#1045, Tyler, 2026-11-22) is one per machine: Off, On (stable releases, the
  default) or On, nightly (prereleases and nightlies too), in Settings' About and as `mur updates
  [off|on|nightly]`. It is the global git config, since one binary serves every clone: Off is
  `murmur.update false`, nightly is `murmur.channel prerelease` (#244, so a release runs on our own
  machines before a stable tag sends it to everyone, `docs/releasing.md`), and On is neither.
  - Both are read on each check, so a change needs no restart. The page's change also asks its
    daemon for a check within seconds (at least 10 s apart, against GitHub's hourly allowance per
    address), and that check's recorded answer has every other clone's daemon check too (#1177).
    `mur updates` waits for the hourly one.
  - *Overrides.* A repo's own git config, the system's, and `MURMUR_NO_UPDATE=1` on the daemon
    still win, as git's order has them. The page and `mur updates` show the machine's choice and,
    under it, what applies here and why ("Off here: this repo's git config sets murmur.update"), so
    a choice that isn't in effect never shows as if it were. `/api/updates` takes the page's token
    and only the three choices.
  - *Shared binaries.* A binary shared across clones shares their update settings too, so to keep
    every clone from updating it, use the global setting without local overrides.
  - *From nightly to On* doesn't go back to an older stable release: the updater installs only a
    version newer than the one running, so a nightly stays until a stable release passes it.
- **Going back to stable** (#1045, Tyler, 2026-11-22), for a prerelease that misbehaves. "Go back to
  stable" in Settings, or `mur updates back`, is offered only while a prerelease runs and updates
  are on here, and not while an update waits for its restart. It writes the prerelease's version to
  the global `murmur.updateSkip`, and the next check installs GitHub's latest stable release in its
  place, older or not, through the same verified download, rename and restart.
  - From then on no prerelease installs that isn't newer than the one gone back from, and the page
    says so ("On stable until the next nightly after X").
  - Stable releases still install as they come out, on either channel, so the machine never stays
    below the latest stable one.
  - The key is taken off once a newer version is in place, or found running.
  - *Legacy keys* (#1197, #1212, #1413). v0.5.4 to v0.5.6 also wrote the global `murmur.channel`
    `prerelease-held` and `murmur.updateBack`. Nothing writes them now; a config that has them
    reads as before, and the updater takes both off with the hold.
- **What the checksum proves.** It catches corruption or a download inconsistent with the release,
  not who published it: a compromised GitHub account, or a release with a replaced checksum file,
  gets through. Release signing is #193.
