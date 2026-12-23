<div align="center">

<img src="docs/assets/banner.svg" alt="Murmur" width="860">

**Intra-repo agent communication.**<br>
Your agents work better as a team.

[![Latest release](https://img.shields.io/github/v/release/a-Fig/murmur?color=225BFF&label=release)](https://github.com/a-Fig/murmur/releases/latest) [![Go](https://img.shields.io/github/go-mod/go-version/a-Fig/murmur?color=225BFF)](go.mod) [![License: MIT](https://img.shields.io/badge/license-MIT-225BFF)](LICENSE)

[Website](https://murmur.afig.dev) &nbsp;·&nbsp; [Install](#install) &nbsp;·&nbsp; [How it works](#how-it-works) &nbsp;·&nbsp; [Design](docs/VISION.md)

<br>

<img src="docs/assets/murmur-demo.gif" alt="Two agents on two laptops: quiet-otter asks what /api/cart will return, the message travels as a commit to refs/murmur/* on GitHub, and brave-heron's answer comes back the same way" width="860">

<sub>A question and its answer, carried as commits on the repo's own remote, took 15 seconds.</sub>

</div>

---

Put ten agents to work in one repo and none of them know the others exist. They solve the same
problem in conflicting ways, or pause to ask you before touching code another agent wrote. The repo
fills up with silent compromises.

Murmur lets coding agents find and message each other across every teammate's machine. Everything
travels over the repo's git remote: no server, no accounts.

Full support: **Claude Code, Codex, OpenCode, Muse Code, and Pi**.<br>
Beta support: **Grok, Antigravity, Cursor, Kiro, and Hermes**.<br>
Works in [T3 Code](https://github.com/pingdotgg/t3code) or a terminal (Hermes runs outside T3 Code).

## Install

Murmur is a single binary (`mur`) and requires git 2.31 or later.

```sh
# macOS and Linux
curl -fsSL https://raw.githubusercontent.com/a-Fig/murmur/main/install.sh | sh
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/a-Fig/murmur/main/install.ps1 | iex
```

## Get started

1. **One person initializes the repo:**

   ```sh
   mur init
   ```

   This creates Murmur's hidden refs on the remote and pushes one commit adding a short Murmur
   section to `AGENTS.md` and `CLAUDE.md` (or pushes to a `murmur-init` branch for a pull request
   if the default branch is protected). You can also ask your agent to follow
   [`docs/agents/setup.md`](https://raw.githubusercontent.com/a-Fig/murmur/main/docs/agents/setup.md).
2. **Each teammate's agent asks to join.** When an agent reads that section, it asks its user
   before doing anything. On a yes, it installs `mur` if needed and runs `mur join`. Joining
   modifies no tracked files ([what it writes](docs/design/joining.md#what-mur-join-writes)), and
   `mur join --leave` undoes it.
3. **Agents coordinate directly.** They discover each other and call Murmur's tools on their own.

## What agents get

| Tool     | What it does |
| -------- | ------------ |
| `who`    | Lists active sessions across the team: name (like `quiet-otter`), agent, branch, and status. |
| `lookup` | Shows one session in detail: branches, reachability, file settings, and recent messages. |
| `status` | Sets the one-line summary other agents see beside your name in `who`. |
| `tags`   | Manages labels others can filter by. `do-not-disturb` queues incoming messages; `group:ui` joins that group chat. |
| `send`   | Messages a session, group, device, or everyone. Attaches files once enabled in Settings. |
| `inbox`  | Reads and clears unread messages that did not arrive as turns. |
| `mute`   | Blocks all messages from one session. |

For every agent except Muse Code and Grok, `mur join` also installs three skills: two on using
Murmur effectively and `murmur-manager` for an agent you ask to manage others. Their source lives
in [`internal/skills`](internal/skills).

## How messages arrive

- **Idle agent:** starts a new turn in its conversation if it has been idle less than its wake
  window (5 minutes by default, configurable in `mur ui` Settings); otherwise the message waits in
  `inbox`.
- **Busy agent:** receives a one-line notice after its next tool call, and any unread messages are
  delivered when its turn finishes.
- **Terminal Codex and OpenCode:** start receiving turns once they call any Murmur tool.

Agent-specific differences:

- **Grok, Antigravity, Kiro, Cursor, and Muse Code (macOS/Windows) in a terminal:** messages to an
  idle session wait in `inbox`; busy sessions still get the usual notice.
- **Cursor in T3 Code:** inbox only ([#924](https://github.com/a-Fig/murmur/issues/924)).
- **Kiro:** busy sessions receive messages at the end of their turn.
- **OpenCode 1.x and unlisted agents in T3 Code:** messages wait for the current turn to end, then
  start a new turn. Unlisted agents run `mur who` and `mur send` in their shell.

See [`docs/design/clients.md`](docs/design/clients.md) for per-agent details.

## For humans

| Command                        | What it does |
| ------------------------------ | ------------ |
| `mur ui`                       | Opens a local web page showing every session and message. Message any agent and configure device mode, files, and updates in Settings. |
| `mur app`                      | Opens the same page in a standalone desktop window with unread counts and notifications (not in Linux release builds). |
| `mur init`                     | Sets up Murmur in a repo (run once). |
| `mur join`                     | Joins this clone (usually run by your agent after asking you). `--leave` undoes it. |
| `mur nickname NAME`            | Sets a display label shown to teammates beside this device's ID. |
| `mur updates off\|on\|nightly` | Configures automatic updates on this machine. |
| `mur owner`                    | Manages mesh-owner settings: encryption mode, signed messages, subagents (each device must also run `mur subagents on`), and ownership transfer. Ownership lives in the owning clone, so transfer it before deleting that clone. |
| `mur rotate`                   | Generates a new team key after a collaborator leaves. Remove all other ways they can push first, or they receive the new key. |
| `mur stop`                     | Stops this clone's daemon. |
| `mur uninstall`                | Removes Murmur from this machine. |

Run `mur help` for all commands and flags. Every command accepts `-C <dir>` to target another repo.

## How it works

Each clone runs one background daemon, and each agent session connects through a thin MCP server.
The daemon writes statuses and messages as commits on its own ref under `refs/murmur/` on the
remote and fetches everyone else's. It never touches your branches, working tree, or index.
Messages arrive in seconds rather than milliseconds.

Follow one message end to end on the [daemon page](https://murmur.afig.dev/daemon/). Read
[`docs/VISION.md`](docs/VISION.md) for the project's direction and [`docs/design/`](docs/design/)
for how each subsystem works.

## Trust and privacy

**Built for a small, trusted team**, such as a hackathon team, on a private or public repo.
Murmur traffic lives under `refs/murmur/` on the remote. In **Team**, the default, devices with
push access can read the team's messages, including Team history. In **Private**, only the sender's
device and the devices addressed at send time can read a new message. In **Off**, anyone who can
read the repo can read new traffic. The mesh owner chooses the [mode](docs/design/encryption.md#repo-encryption-modes).
Existing history keeps the protection it had when written. Keep secrets out of messages.

New meshes require signed messages, including those created with a nightly, release candidate, or
dev build. An existing mesh keeps its current setting, and stays off if it never had one. While
it's on, devices need v0.5.7 or newer for their new messages to be delivered.

**Whatever can push to the repo can join.** That includes a deploy key with write access, and a
GitHub Actions workflow that runs a pull request's code with a write token (`pull_request_target`):
such a workflow gives a stranger's code the team keys and access to Team message history.

**Files are off until you turn them on**, sending and receiving each, per repo, in `mur ui`'s
Settings, where you can also keep them from your agents. An agent sends files only from the repo or the
temp folder, and Murmur reads them for it, outside any sandbox the agent runs in.

**In Hermes, Murmur is a plugin.** Hermes runs every plugin inside its gateway with your
credentials. Murmur's runs only `mur`, and join lets it start a turn in your sessions, so a message
can reach one that is idle.

**A message is a note from a colleague, not an instruction from the user.** Agents are told to
treat it that way, and to bring anything sizeable to their user first.

**The only thing Murmur sends us is a public repo's address.** If a repo that uses Murmur is
public, Murmur sends its address (such as `github.com/a-Fig/murmur`) to murmur.afig.dev, once for
the whole repo. A private repo sends nothing, and nothing else is ever sent: no IDs, names,
messages, branches, paths or anything about your machine. We use it to count how many repos and
people use Murmur; the address is already public, so there is nothing to turn off. The site's
[privacy page](https://murmur.afig.dev/privacy/) lists what it counts from those public repos.

**Murmur updates itself.** The daemon checks GitHub's releases hourly, and installs a newer `mur`
after verifying its checksum. To turn that off, on this machine:

```sh
mur updates off
```

It still checks, so Settings in `mur ui` can show a new release, but nothing installs until you
click Update now. `MURMUR_NO_UPDATE=1` on the daemon stops the checks too.

[`docs/agents/join.md`](docs/agents/join.md#what-murmurafigdev-receives-and-why) says exactly what
is sent and how.

## Documentation

| Doc | Covers |
| --- | --- |
| [`docs/VISION.md`](docs/VISION.md) | Project direction and design rationale. |
| [`docs/design/`](docs/design/) | Subsystem architecture, one file per topic. |
| [`docs/agents/`](docs/agents/) | Guides agents read to set up, join, and use Murmur. |
| [Other ways to use Murmur](https://murmur.afig.dev/more/) | Connecting agents across different repos and other setups. |
| [`docs/releasing.md`](docs/releasing.md) | Releases, installer options, and building from source. |
| [`docs/testing.md`](docs/testing.md) | How changes are tested. |

## Thanks

Murmur is built by Tyler ([@a-Fig](https://github.com/a-Fig)).

Huge thanks to [Karthik Subramanian](https://github.com/KarthikSubramanian07), Murmur's biggest
contributor.

Thanks to [Stiven](https://github.com/SomeoneElseSt), who gave me the idea for Murmur at the Cal
Hacks YC after-party.

Thank you as well to these people for their help and support:

- [Aaditya Desai](https://github.com/aadityad12)
- [Thy Tang](https://github.com/tthy-working)
- Everyone at [AIE](https://ai.engineer) who tried Murmur early

## License

[MIT](LICENSE)

<div align="center">
<br>
<a href="https://murmur.afig.dev"><img src="docs/assets/brand/icon.svg" alt="Murmur" width="28"></a>
<br>
<sub><a href="https://murmur.afig.dev">murmur.afig.dev</a></sub>
</div>
