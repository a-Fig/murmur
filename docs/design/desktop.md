# The desktop app

Added 2026-11-15 (#23). Tyler: "murmur, desktop app. I want it. I want it to be blazingly fast &
performant & light weight." `mur app` shows [the page](page.md) in a window of its own: the same
page, from the same daemon, so the app and the browser can't drift apart. The code is
`internal/desktop` and `cmd/mur/app.go`.

## What the window adds

Only what a browser tab can't do:

- **Its own window and icon**, with a dark title bar when the page's theme is dark. `mur app` reads
  the daemon's `murmur/app/theme` in the user's config directory before creating the window; the
  page takes over when it loads.
- **The unread count**: a taskbar dot and tooltip count on Windows, a Dock badge on macOS, and
  "(3) Murmur" in the title everywhere.
- **A notification for each message to the person** that arrives while the window isn't in front,
  three at most at once. Windows shows a balloon from the notification-area icon (a toast on 10 and
  11, none under Do not disturb); clicking it brings the window up. macOS uses `osascript`, so the
  banner is Script Editor's: a binary outside an app bundle has no bundle identifier, which
  `UNUserNotificationCenter` needs. Linux uses `notify-send` where it is installed.
- **Links to other sites open in the browser**, never in the window. A window that ends up on
  another page anyway (a file dropped on it) goes back to the clone's page within 10 seconds.

## How the page and the window talk

The window gives the page three functions. `murmurApp` takes what the page shows (host, unread
count, theme) and the messages to the person; the page calls it only when one changes (`tellApp` in
`sync.js`). `murmurOpen` and `murmurHere` are called by a script the window runs in every document:
`murmurOpen` opens every cross-origin link in the browser, `murmurHere` records the document's host.
Any page in the window could call them, so they can only set a title and a count, show a
notification, open an http or https address in the browser, or record a host (which can take the
window only to a joined clone's page).

On Windows two more let the page go while nobody can see it (Asleep, below): the window calls the
page's `murmurSleep`, and the page answers with `murmurSleeps` if it can go. The window takes that
only as an answer to its own question, and only for a page on this machine.

The page decides what is news. The window decides whether the person is looking, from the system:

- Windows: whether it is the window in front.
- macOS: whether the app is active with its window on the screen (after Cmd-M or a swipe to another
  Space it often stays active out of sight, #711).
- Linux: the page's own guess (`document.hasFocus()`), which is unreliable in a minimized WebView2,
  so it is used only here.

## Asleep, on Windows

Added 2026-12-23. Nearly all of the app's memory is the browser engine's, whatever page it shows, so
the app keeps an engine only while someone could be looking at it.

- *When:* once no part of the window has been in sight for a minute: minimized, on another virtual
  desktop, or wholly under other windows. A window that shows at the edge stays awake, and one under
  an overlay, which can be clear where it draws nothing, counts as in sight.
- *What goes:* the web view and its five processes. The window is the app's own (`hostWindow`), with
  the web view embedded, because glaze's own window goes with its web view. Asleep, it shows a
  picture of what it last showed.
- *What the page has to say first:* it holds nothing that would be lost, such as a draft, a choice
  half made, a change the daemon hasn't answered, a failure it shows or a file on its way. If it
  does, the window asks again a minute later. Otherwise it writes down where it was (view,
  conversation, filters, scroll), which the window gives the next page in its address, after the
  `#`, so it never reaches a server or a log.
- *Meanwhile* the app asks the daemon `GET /api/unread` every 15 seconds, as often as a hidden page
  polls, and keeps the count and the notifications going itself. The call counts as the app's, so
  the daemon stays (Keeping its daemon, below).
- *Waking:* the picture is there within 50 ms of the window coming back, and the live page takes its
  place, with nothing to see if nothing has changed, about 0.8 seconds after a restore and 1.1 after
  another window leaves it. Starting the engine is about 0.35 seconds of that and the page the rest;
  preloading the page's modules made no difference. The picture takes no clicks, and the pointer
  says the app is starting. Waking starts at once when the window is restored, when another one
  comes to the front, is moved or is minimized, and when the pointer is over it; otherwise within a
  second.
- *The switch to the live page:* a small window with the picture goes on before the web view is made
  and comes off once the engine says its first frame is on the screen (`largest-contentful-paint`).
  Each end was a visible flicker otherwise: the engine's own blank for 20 ms, then 60 ms of nothing.
- *The picture* is only ever in memory and costs about 0.7 MB, compressed. Until the window has been
  behind for half a minute it isn't compressed: 4 MB, or 33 MB for a whole 4K screen. It is taken as the
  window goes to sleep. A minimized window has none to take, so one is taken just before it is
  minimized, and as the person goes to another window. Win+D minimizes it with no command first, so
  that picture is taken as Windows moves it off the screen (`WM_WINDOWPOSCHANGING`), when it already
  counts as minimized but can still be printed (#1664).
  With none, as when the window has changed size since, it is the plain colour of the page's
  background. A window that wakes on another repo is that colour too.
- *A theme changed elsewhere* (#1663): the theme is one file for every page on the machine, so the
  browser can change it while the app has no page, and a page out of sight doesn't take it up either.
  The page says its theme as it is let go, and each check reads the file; if they differ, the picture
  goes and the window is the new theme's background (`web.ThemeGround`, held to `style.css` by a
  test). The window is painted then, unseen: one coming out from under others isn't painted again,
  as Windows keeps what it last drew. It reads the file again as the window comes into sight and as
  it is painted, for a change in the last second.
- *Messages in the meantime:* the new page is given the ids of the unread messages the person has
  been told of, and notifies of any others its first poll finds.
- *A page that never comes up* (#1669, #1671): once in about 3,000 wakes the new page drew nothing
  and never answered again, so the window stayed blank until the app was closed, and twice in tests
  the app opened that way. One cause is known: the machine's network addresses changing, even once,
  while the page's files load, a fifth of a second or so. The engine drops requests still waiting,
  loopback's too, and a page that loses a file of its script never runs. Made to happen then, it left
  59 of 60 starts empty. Whether that is what happened in those three isn't known, so there are two
  ways back:
  - A page whose script couldn't be loaded is loaded again within about 2 seconds, up to 5 times in a
    row. The window's own script hears the script element's `error`.
  - A page that says nothing is loaded again once. It says nothing to the window until the daemon has
    answered it or a call has failed. A woken page does so within 2 seconds of being made, in 2,214
    wakes measured, so it has 10 checks; the page the window opens with has 30, as a first start takes
    6 to 9 seconds on a cold machine.

  Each starts afresh when the window comes back into sight, and neither goes on for ever. A page being
  left can still speak, as the reload cuts its call off, so what it says carries its address and isn't
  taken for the new page's. Being drawn doesn't count as saying something: a page whose call hangs
  still draws where it was, composer and all. A page that has said anything is left alone, and so is
  one typed in, which the window's own script says even when the page's never ran. A page whose daemon
  goes down after it loaded says so, as its calls fail, and one that can't be loaded at all is opened again every 10 seconds (Keeping its
  daemon, below). One that is refused stays silent, and is loaded again once, which loses nothing. The
  address gets a query of its own (`?again=N`), as a navigation that only changes what follows the `#`
  stays within the page.
- *When the daemon is down* as the window comes back, the picture goes after about 3 seconds, as one that
  takes no clicks looks broken, and the window is plain until the daemon answers, for up to 15: the
  engine would show its own error page and lose the place.
- *Not taking the focus:* glaze moves the focus into each web view it makes, which brought the
  window in front of the one the person was typing in. So a window that isn't in front is disabled
  until its web view is made; a click on it in that time brings it up. The page in it reads nothing
  until the window is in front.

macOS and Linux keep their page. There the engine belongs to the system, and none of this has been
measured.

## The web view: glaze

The window is the system's web view: WebView2 on Windows, WKWebView on macOS, WebKitGTK on Linux.
It comes through [glaze](https://github.com/crgimenes/glaze), which loads it at run time with
purego, so there is no cgo.

- *Why not Electron:* it ships its own browser engine, about 100 MB, with each app.
- *Why not Wails v2 or webview/webview_go:* both need cgo (webview on every platform, plus a C++
  compiler on Windows). Wails also brings its own build tool and a layout built around bundled
  assets, when the daemon serves the page here.
- *What no cgo keeps:* the release job still cross-compiles every target from one Linux runner
  (`CGO_ENABLED=0`, `docs/releasing.md`).
- *What glaze costs:* it is young, with one maintainer. On Windows it calls
  `CreateWebViewEnvironmentWithOptionsInternal`, an undocumented export of the WebView2 runtime, so
  it ships no `WebView2Loader.dll`; a runtime that drops it makes `mur app` fail with an error that
  names it. It needs Go 1.27.1 (`go.mod`).
- *Tray and notifications aren't glaze's:* its author's `native` module has both, but its tray runs
  its own event loop, which can't share a process with the window's. `native_*.go` does them with a
  few system calls instead.

## In `mur`, except on Linux

The app is a command of `mur`, not a second binary, so the installers, the self-update and the
release stay as they are, and the app is always the daemon's version. What that costs other commands:

- **Windows:** nothing. purego makes plain system calls, and glaze does nothing until a window is
  made.
- **macOS:** without cgo, as releases are built, purego puts a shim (`fakecgo`) under the Go runtime
  for every command. Startup doesn't change. But `-race`, which every macOS CI test uses, turns cgo
  on and leaves the shim out, so the macOS job also runs the commands' packages without cgo and
  starts a release-built `mur` and its hook. Only `mur app` keeps its main goroutine on the
  process's first thread, which AppKit needs.
- **Linux:** left out unless `mur` is built with `-tags desktop`, which a CI job vets. The shim makes
  the Go runtime link glibc dynamically, so the binary is no longer static and would fail to start,
  for every command, where glibc isn't at the usual path (Alpine, NixOS, distroless).
- **Elsewhere** (FreeBSD and the like): left out, and `mur app` says so.

## Which repo

A daemon serves one clone's page, so the app picks one:

1. the clone it was started in, as `mur ui` does, if that clone joined;
2. else the clone it showed last (`last.json` in `murmur/app` in the user's config directory);
3. else a joined clone whose daemon is running, else any joined clone (`internal/clones`).

The page's repo menu moves the window to another clone: the page tells the window its host, and the
window remembers the clone whose `daemon.json` names it.

## Keeping its daemon

The app is someone waiting for messages, so its page marks every call as the app's (`X-Page-App`),
and the daemon doesn't exit while the window is open, minimized or not. That is all the mark does.
A minimized app's calls are still marked hidden, as a background tab's are, so the person isn't shown
as active, a daemon still restarts onto an update, and it polls the remote at the quiet rate. A
notification then takes up to about 45 seconds.

A window under another window counts as hidden too (#638): the window checks each second whether it
is in front and tells the page when that changes. Back in front, the page polls at once. Linux has
no such check, so an app under another window still counts as looked at.

A daemon can still go: a crash, `mur stop`. Every 10 seconds the window asks for its clone's page,
starting the daemon if it isn't running, and follows it if the port changed. So `mur stop` with the
app open is undone within 10 seconds, and says so (#639). Leaving the repo isn't undone, as a clone
that left is never started again. A daemon that keeps failing to start is logged once, not every
10 seconds.

## Starting it

`mur app` starts the window as a process of its own, watches it for 2 seconds and prints
"Opened.", so the terminal can be closed. A window that can't be made (no WebView2 runtime, no
screen) ends in that time, and `mur app` prints the reason. Output goes to `app.log` beside
`last.json` (rotated to `app.log.old` past 4 MB). `--wait` stays in the foreground, `--devtools`
opens the developer tools, and `--page ADDR` shows that address instead of a clone's, for working
against the devserver (`go run ./internal/web/devserver`).

`--wait` and `--page` are the window's process itself, so a window started with them hasn't been
through what starts it for everyone else (`Detach`). v0.5.10 passed every test on real windows that
way, and never showed its window when started normally on Windows (#1672). `TestTheWindowIsVisible`
starts it as `mur app` does, in CI.

## The launcher

Added 2026-11-15 (#616). Each time `mur app` runs from a terminal and finds a repo to show, it adds
a launcher, or moves it onto this `mur` if `mur` has moved (`launcher.json` records it). `mur
uninstall` takes it out, then the app's folder, unless the window is open; an uninstall that refuses
(a repo still joined) leaves both (#746). `mur join` doesn't add it: an agent runs join, and a
person's Start menu is theirs to change.

It touches only what is Murmur's: a launcher of the same name that no record of ours names (another
bundle identifier, another `.desktop` file, a stray `Murmur.lnk`) is neither replaced nor taken out.
A launcher the person deleted stays deleted until `mur` moves. A `mur` in a temporary directory
(`go run`, test builds) puts none in place.

- **Windows:** `Murmur.lnk` in the user's Start menu (found through `APPDATA`), with the app's icon
  as an `.ico` beside `last.json`. It runs `conhost.exe --headless mur.exe app`, because a shortcut
  straight to the console program `mur` would flash a console window. The shortcut and the window's
  process share the app's AppUserModelID (`brand.AppID`), so the taskbar button is the shortcut's and
  pinning it pins the app.
- **macOS:** `Murmur.app` in `~/Applications`. Its executable is a symbolic link to the installed
  `mur`, so the self-update, which replaces the binary in place, updates the app too; a copy
  wouldn't. LaunchServices starts the link with the bundle's path as `argv[0]` and no arguments,
  which is how `mur` knows to run the window in that process (`FromBundle`), so the Dock's icon is
  the bundle's.
- **Linux:** `dev.afig.murmur.desktop` in the user's applications and the icon in their hicolor
  theme, under `XDG_DATA_HOME`, in a build with the app (`-tags desktop`).

**One window.** A launcher clicked twice, or `mur app` typed while the app is open, brings the open
window forward rather than opening a second.

- The window's process listens on a loopback port and records it, with its process and a random key,
  in `window.json`. A later `mur app` that reaches it asks it to come forward and stops, moving it to
  its repo if it ran in a joined repo or with `-C`.
- The process claims the port as it starts, so a click during the daemon's start-up finds it. Two
  clicks at once claim under `window.json.lock`.
- A click while the window is being made waits up to 30 s, and is told it came forward only once it
  has, so a window that fails while starting leaves the next click to open one.
- A window that crashes leaves its record; the next launch can't reach it and opens a new window.

**What it leaves for later:**

- Notifications are still a balloon on Windows and Script Editor's on macOS. A toast of its own needs
  the AppUserModelID, and macOS's own needs the bundle.
- A `mur app` typed in a terminal on macOS runs the plain binary, not the bundle, so its Dock icon is
  `mur`'s.
- A launcher started where no repo has joined fails without saying so. A taskbar pin of the shortcut
  outlives `mur uninstall`, and stops working.
- Untested on macOS: the window opening from the bundle, and the privacy prompts a bundle that
  starts git and a daemon on repos in `~/Documents` or `~/Desktop` brings.

## What it costs

- **Size.** `mur` grows by under 1 MB. Linux's is unchanged.
- **Memory.** On Windows the app is lighter than a browser started for the page, heavier than a tab.
  Physical and reserved memory of all its processes, with the devserver's page (2026-12-23):

  | | without sleep | with it |
  |---|---|---|
  | in use | 105 / 163 MB | 106 / 164 MB |
  | minimized for two minutes | 62 / 154 MB | 7 / 20 MB |

  Asleep it also uses no CPU to speak of, against 2 to 3% of a core for a minimized page.
  - *In use* it can't get much lighter with a web view in it: the engine with an empty page takes
    about 60 MB. Going below that means drawing the interface without a browser engine.
  - *Not the window in use* (#1650, 2026-12-22): after 30 seconds without the focus, covered or not,
    the app sets WebView2's memory target to low, and back to normal within a second of having it
    again. With a short conversation open, physical memory went from 104 to 72 MB within about 75
    seconds; reserved memory stayed at 192 MB. The page goes on running, so notifications still come.
    glaze gives no way to ask for the web view this is set on, so it is read from a field glaze
    doesn't export; a glaze that has moved it fails a test, and at worst the memory stays held.
- **Two flags.** The app runs WebView2's GPU work in its browser process (`--in-process-gpu`, unless
  `WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS` is already set), since a page of text needs no GPU process
  of its own. The variable is set only while the web view is made, so the daemons and browsers the
  app starts don't inherit it.
  - *Software compositing* (`--disable-gpu-compositing`, #1272). With GPU compositing in the browser
    process, the right-click menu took keys but never reached the screen, so Copy, Paste and
    spelling suggestions were out of reach.

## Unsigned

The binaries aren't signed, as `mur`'s never were. The installers download from the command line,
which Gatekeeper and SmartScreen don't check (`docs/releasing.md`), and `mur app` is that same
binary. A downloaded app bundle or installer would be blocked or warned about. Signing would take an
Apple Developer ID and notarization on macOS, and a code-signing certificate on Windows.

## What it doesn't do

- A notification brings the window up, on Windows, but doesn't open its conversation.
- WebView2 keeps its data in `%APPDATA%\mur.exe`, which `mur uninstall` doesn't remove.
