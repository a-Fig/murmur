# Testing

`go test ./...` runs every Go test, including those that run two devices against a local bare remote.
A change is checked with `gofmt -l .` (empty), `go vet ./...` and `go test -race -count=1 ./...`.
The site has its own tests, of its Worker and of the files machines read on it (sitemap,
robots.txt, llms.txt, the pages' metadata): `node --test --import ./site/test/register.mjs
site/test/*.test.mjs`, with Node 20.6 or later and nothing to install. `test-linux` runs them.
The `daemon` package is most of the time. Its tests that share nothing with the others call
`t.Parallel()`.

Go runs a package's serial tests first, one at a time, and the parallel ones after them, so the
two never overlap. A daemon test stays serial if it sets the environment (`t.Setenv` panics in a
parallel test), replaces a package variable, writes into the `HOME` or
`CODEX_HOME` that `TestMain` sets, or counts on timing or a port number that the other tests' load
could upset; those last say why in a comment. The stand-in `t3` is no reason to: `useFakeT3` puts
the test binary in the test's own directory, as a hard link or, on Windows, a copy, and the stand-in
reads its calls file and its fail and sleep settings from files beside it, not from the environment
(#282). Three that use the stand-in stay serial:
`TestASessionWhoseMessageDidntFitGoesOnWithTheTurn` replaces a package variable, and
`TestDaemonLeavesOnceTheThreadIsNoLongerKept` and `TestDaemonWithAThreadToWakeStaysUpAndHandsOver`
time the daemon's own exit, which the first of them missed once when run in parallel.

A serial test costs the run all of its time, and a parallel one about a sixth of it, so a test
with no reason to be serial is a cost (#1323).

A device a test starts waits, before the test goes on, until it holds the team key, for up to a
minute (`awaitTeamKey`). A test whose device can't get one, such as one that deleted the team ref,
or one started while no other device is running to grant it, waits the whole minute for nothing,
and says `noKey` to skip it. `MURMUR_TEST_NOKEY_LOG=<file>` writes the name of each test that waited
the minute out; after #1323 a full run writes none.

The package runs at most 6 of its parallel tests at once (`maxParallel` in `deliver_test.go`, #1036):
at one per processor, a 16-processor laptop started so many git processes that a few tests gave up
their waits, different ones each run. `-parallel N` on the command line overrides it.

A parallel test meets more load than it did alone, so a wait it took for granted may come late. A
call's end, for one, is answered before its after-snapshot is taken: a test that commits right
after an end looks the session up first, since a lookup waits for the ends still being judged. And
a heartbeat can come later than the tests' 3 s stale limit: `who` still lists a stale device, but a
send to its sessions says nobody may read it. `seesSession` and `nameIs` wait for the device to be
fresh as well as listed, and `listsSession` is for waiting until a session is gone (#387).

A package whose tests can reach Murmur's `murmur.*` git config calls `testgit.Isolate` in `TestMain`,
so a developer's own settings don't change what they see (#262). As of 2026-11-09 those are `update`,
`publicrepo`, `setup`, `daemon` and `cmd/mur`; the others that reach it passed with all three keys
set.

## Where the daemon tests' time goes

On macOS and Windows the time is git's, and a git takes far longer on Windows than on Linux (#1008).
Most of it is the git behind a write to the bus (`commit-tree`, `push`, `update-ref`) and a poll
(`ls-remote`, `fetch`, `for-each-ref`), so those helpers are what to make cheaper, not any one test.

Some tests stood up two or three devices and a remote to check a decision that reads only the
daemon's state: what a Stop hook gives, whether a person's message explains them. Those can build
a `Daemon` by hand in an `_internal_test.go` file and call the handler or the `...Locked` method
straight, as `threadsDaemon`, `tagsDaemon` and `stopRig` do, with no git and in milliseconds
(#1010). Each says in its comment what it keeps, why that needs no git, and which test still runs the
path end to end. A test whose point is the bus (ref writes, the registry, presence across devices, a
restart against the remote, a git that is slow or refused) stays on real git.

## Testing `mur join` by hand

A throwaway `HOME` isn't enough. Join also follows the variables that move an agent's settings,
and an agent's shell in T3 has several: on 2026-11-21 a test join in a scratch home followed them
and pointed the real `~/.claude_personal` and T3's Antigravity configurations at a test build that
was deleted afterwards, so every new session failed to join (#995). Alongside `HOME`, set
`USERPROFILE` (on Windows it is the home), `APPDATA` and `LOCALAPPDATA` (Hermes' home on Windows is in it), and unset `CLAUDE_CONFIG_DIR`,
`CODEX_HOME`, `GEMINI_HOME`, `GROK_HOME`, `HERMES_HOME`, `KIRO_HOME`, `PI_CODING_AGENT_DIR`, `XDG_CONFIG_HOME` and every
`T3CODE_*` variable (`env | grep ^T3CODE_` lists them).

Since #995, join and uninstall in a home inside the temporary folder leave alone every agent
configuration outside that folder, and name the variable that pointed there
([joining.md](design/joining.md#what-mur-join-writes)). That is a backstop, not the setup: a scratch
home outside the temporary folder isn't recognized. The Go tests are isolated already: `cmd/mur`'s
`box.env` and `internal/join`'s `TestMain` clear these variables, and the stand-in `claude` refuses
to write outside the temporary folder.

## On every pull request

`.github/workflows/test.yml` runs those checks on every pull request, on a push to `main`, on an rc
tag (`v*-rc.*`), and by hand. Its jobs run at once, on GitHub's own runners, which are free for a
public repo and start fresh for every job. A pull request from a fork runs on them the same way. A
self-hosted runner would run whatever code a pull request brings and isn't wiped between jobs, and
GitHub advises keeping them off public repositories.

**macOS runs at an rc tag and by hand, not on a pull request or a push to `main`** (Tyler's rule,
2026-11-23, #1179), because GitHub's macOS runners were scarce and held up merges and nightlies. So
`test-macos` and the `test-macos-daemon (N)` shards run only when `changes` says `macos: true`, and
the nightly takes a commit whose Linux and Windows jobs passed. The cost: a change that breaks only
on macOS merges green and is found at the next rc, perhaps days later, beside everything else merged
since. A stable tag waits for a green macOS run on its rc ([releasing.md](releasing.md)). To run macOS
on a branch before merging it: `gh workflow run test.yml --ref <branch>`.

**A pull request runs only the jobs its files need** (2026-11-12, #512). The `changes` job gives
the names of the files changed to `scripts/ci-level.sh`, which answers with one word:

| Level | The change touches only | What runs |
|---|---|---|
| `none` | Markdown and images at the top of the repo, in `docs/` and in `.github/`, other than `README.md` and `docs/agents/` | nothing |
| `site` | `site/` and `.github/workflows/site.yml`, and the above | `test-linux`, the site's tests alone |
| `page` | `internal/web/static`, and the above | `test-linux`, whole |
| `go` | `internal/`, `cmd/`, `README.md` and `docs/agents/`, and the above | every job but the daemon shards and macOS's |
| `full` | anything else; Go that differs per OS: a file named for one (`_windows.go`, `_darwin_arm64.go`, `_unix.go`, `_other.go`, ...), one with a `//go:build` line before or after the change, a change that adds or removes a `runtime.GOOS` line; `go.mod`, `go.sum`, the other workflows and `scripts/` | every job but macOS's |

The page's files are built into the binary, so they need the Go tests, but CSS and JS don't behave
differently per OS.

**A pull request runs `internal/daemon` on Windows only at `full`** (2026-11-19, #879), since those
shards were most of a full run's runner time. Linux runs the package on every Go change, and Windows
runs every other package, so what a pull request alone misses on Windows is a daemon test that fails
there only, from code that isn't marked as per-OS: an edit inside a `runtime.GOOS` branch that was
already there, say. Counting every file that mentions `runtime.GOOS` would have caught that, but
those include the daemon's most-changed files (`sync.go`, `files.go`, `daemon_test.go`), so most
pull requests would be `full` again. The push to `main` runs every job but macOS's, and the nightly
takes only a commit whose push run passed, so such a failure still shows before a release.

`changes` reads what a change did against the merge's first parent (`CI_LEVEL_BASE`), so a deleted or
renamed file is read as it was. A file no rule names is `full`, and so is a list of files GitHub
couldn't give, so a mistake runs too much. `scripts/ci-level-test.sh` checks the rules, and `changes`
runs it before it uses their answer. A push to `main`, an rc tag and a run by hand are always `full`.
On a pull request that isn't `full`, the Windows daemon shards show as one skipped check with its name
unfilled (`test-${{ matrix.os }}-daemon ...`): GitHub doesn't expand a matrix it skips. Every pull
request shows `test-macos` and `test-macos-daemon (${{ matrix.shard }})` skipped the same way.

**A test that fails is run once more** (`scripts/go-test-retry.sh`). Daemon tests give up a wait on
a slow runner, a different one each run (#513). The job passes if the retry does, and says what it
retried in an annotation and in the run's summary, which is where a test that needs the retry often
shows. A build failure, a data race, a test binary that panics, exits early or reaches `-timeout`,
a `go test` stopped before its end, a failed example, and more than five failures at once are not
retried. What the retry does hide is a test that fails only beside another: alone, it passes.

One run's page shows only that run's retries. `scripts/retried-tests.sh [runs]` reads the
annotations of main's last runs (20 unless told otherwise) through `gh` and counts them by test, so
one that keeps needing the retry stands out (#1011). An annotation names the test, its package, the
runner's OS and the daemon shard. A retry still never fails a run.

`internal/daemon` is most of the Windows time, too much for one job's `-timeout` (#496). So
`test-windows` runs every other package, and the `test-daemon` job, whose checks are named
`test-windows-daemon (N)`, runs the daemon's tests on four runners at once, each taking the tests whose
position in the sorted `go test -list` output is its shard number modulo 4. A test added later falls
into some shard by itself. macOS does the same on two runners, `test-macos-daemon (N)`. Its shards are
a job of their own, with test-daemon's steps: a matrix can't leave out some of its entries by a
condition, and a skipped macOS shard must not ask for a runner. Linux runs the package whole.

**A test that hangs fails with its stack** (#727). It should end in Go's `-timeout` panic, which names
it and prints every goroutine, not in the job's cancellation, which keeps no log. A hang is never
retried, so a job's limit must fit its longest run that doesn't hang, a retry of what failed (which
may hang), and setup; `-timeout` counts the test binary alone. The daemon shards run with 45 minutes,
the retry with its own 10 (`RETRY_TIMEOUT`, as it runs a few tests alone), within 75. The other jobs'
tests run with 25 minutes in 60, and macOS's release-built step, which shares its job, with 20.

- **To test a pushed branch without a pull request:** `gh workflow run test.yml --ref <branch>`.
  Then `gh run watch` follows it, and `gh run view --log-failed` shows what failed.
- **gofmt doesn't run on Windows.** Its answer is the same on every OS, since `.gitattributes` checks
  files out with LF.
- **A newer push to the same pull request** cancels the run in progress. A push to `main` never
  cancels another's, so merges made close together each finish a run: the nightly takes the newest
  commit whose run passed.
- **A daemon test that gives up waiting** prints every goroutine's stack, as the daemons run in the
  test's process; `MURMUR_TEST_LOG=1` prints their logs too. That is how a `git` whose start never
  came back on a macOS runner was found (#217).

## Pull requests from forks

A fork's pull request runs the workflow file as the fork changed it, so its code runs on GitHub's
runners with a read-only token and no secrets. The repository setting "Approval for running fork
pull request workflows from contributors" is set to "Require approval for all external
contributors" (Settings > Actions > General), so a fork's run waits for a maintainer first; read
what it changes under `.github/` before approving.
