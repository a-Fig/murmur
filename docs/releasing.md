# Releasing

A release is a pushed tag. `.github/workflows/release.yml` builds `mur` for macOS, Linux and Windows
(amd64 and arm64) and publishes the binaries as a GitHub release, and `install.sh` and
`install.ps1` download from it.

## Cutting one

From a commit on `main` whose checks passed, macOS's included (below), and which a Codex (Sol)
agent has reviewed whole for
bugs, security holes and anything else that shouldn't ship. That review is Tyler's rule
(2026-11-08): a release reaches every installed daemon within the hour (self-update), so a PR's
review isn't enough on its own; it never sees how the merged PRs fit together. Each finding is
fixed before the tag, filed as an issue if it can wait, or dropped if it isn't worth acting on.

```sh
git tag v0.1.0
git push origin v0.1.0
```

`gh run watch` follows the run; the release appears when it finishes.

- **The version** is the tag without its `v`, built into the binary with `-X main.version=...`, so
  `mur version` prints it. A plain `go build` shows the `0.1.0-dev` in `cmd/mur/main.go` instead.
- **A tag with a `-` in it** (`v0.2.0-pre.1`) is published as a prerelease. GitHub's "latest
  release" skips prereleases, so the installers' default finds only stable releases: while only
  prereleases exist, `install.sh` fails with "not found", and `MURMUR_VERSION=v0.2.0-pre.1` installs
  one.
- **A tag that isn't `vN.N.N` or `vN.N.N-suffix`** fails the run before anything is built.
- **What is published:** `mur-<os>-<arch>` (`.exe` on Windows) for darwin, linux and windows on
  amd64 and arm64, and `SHA256SUMS` listing them. The installers rely on those names.
- **The Go it's built with** is `go.mod`'s `toolchain` line, which `setup-go` installs ahead of
  the `go` line (the oldest Go that builds the source). Until that line (2026-11-09), releases
  were built with go1.26.0, and the rc.1 binary could reach 36 standard-library vulnerabilities
  fixed in go1.26.1 to go1.26.10. The run checks every binary with `govulncheck` before publishing
  and fails on a finding, so a newly announced vulnerability stops releases and nightlies until the
  line is raised to the Go that fixes it. The line is raised by hand. A laptop's
  `govulncheck ./...` judges the standard library by the laptop's Go, not the release's.
- **One of Go's own files is patched** (2026-12-22, Tyler). `scripts/build-release.sh`, which builds
  every release, compiles `crypto/internal/fips140/drbg` with a 32 MB buffer allocated at its first
  use rather than kept as a package variable. Windows charges each process for that variable as it
  starts, so without the patch `mur mcp` reserves 49 MB rather than 17. Linux and macOS charge
  nothing for it and get the same patch.
  - *A new Go whose file differs* fails the build, in the pull request that raises Go. The script's
    header says what to do.
  - *FIPS 140-3 mode* (`GODEBUG=fips140=on`, `only` or `debug`) is what uses the buffer, and it still
    works: the first random read allocates it. No mur binary was ever a validated FIPS build, which
    needs `GOFIPS140` naming a frozen module at build time.
  - *Built on a laptop*, the script needs the Go in `go.mod` installed as itself. Go refuses an
    overlay for a toolchain it downloaded into its module cache. A plain `go build` has no patch.
- **To undo a release** (a bad build, or a test tag): `gh release delete <tag> --cleanup-tag --yes`.
  Re-running a tag's workflow needs its release deleted first, since the run creates the release.
  Installed daemons update hourly and never go back, so deleting stops further updates but doesn't
  undo the ones taken.

## Channels

A stable tag reaches every installed daemon within the hour, so a release runs on the prerelease
channel first (#244).

- **Stable**, the default: a daemon takes GitHub's latest release, which is never a prerelease.
- **Prerelease**: `git config --global murmur.channel prerelease` (or a repo's own config) makes a
  daemon take the highest version among all published releases, prerelease or stable, compared as
  versions rather than by date. Tyler's machines run it. Unsetting it doesn't go back: a daemon on
  a nightly stays there until a stable release is higher.

v0.2.3 and earlier have no updater: it arrived with #196 (2026-11-07), after v0.2.3 was tagged. A
machine on one takes no release, stable or prerelease, until someone runs the installer again, and
a daemon the old `mur` left running is ended by hand or exits 10 minutes after its last session. Every published release that
updates itself also reads `murmur.channel` (#423).

Builds of `main` between #196 and the channel (#246) update but don't read `murmur.channel`, and
keep taking stable releases. The key is separate from `murmur.update` because those builds read
that one as a bool, and an unknown value there reads as "updates on".

## Nightlies

`.github/workflows/nightly.yml` runs at 07:23 UTC. It takes the newest commit on `main` whose `test`
run passed and, if `main` has changed since the last nightly and the latest stable release, tags it
`vX.Y.Z-nightly.YYYYMMDD`, where X.Y.Z is the latest stable release with its patch raised by one: it
sorts above that release and below the next. It publishes the tag by calling `release.yml`, since a
tag created with `GITHUB_TOKEN` starts no workflow, and then deletes all but the newest seven
nightly releases and tags. A nightly tag with no published release (a failed build) doesn't count
as out, so the next night tags its commit again; pruning removes the dead tag later. A rerun the
same day finds the date's tag taken: delete it by hand first. Running the workflow with `dry_run`
prints what it would tag and delete. Nightlies get no pre-release review (Cutting one, above) and
no macOS tests, which a push to `main` doesn't run (#1179): they reach only daemons on the
prerelease channel.

## Cutting a release through the channel

1. Tag a release candidate from `main`: `git tag v0.3.0-rc.1 && git push origin v0.3.0-rc.1`. The
   prerelease channel takes it within the hour. The tag's push also starts `test.yml` with every
   job, the macOS ones included, which run on nothing else but a run by hand (Tyler's rule,
   2026-11-23, #1179). The candidate is published whether that run passes or not.
2. Fix what turns up on `main` and tag `-rc.2`, and so on. Nightlies are still numbered from the
   last stable release (`v0.2.4-nightly.*` after `v0.2.3`) and sort below the candidate, so the
   channel stays on the candidate until the next one.
3. Once a candidate has run for a while without trouble, and its `test` run passed, macOS jobs
   and all, tag the same commit `v0.3.0`. `gh run list --workflow test.yml --branch v0.3.0-rc.1`
   finds that run. Nothing checks this for you: `release.yml` publishes any tag it is given. A
   stable tag on a commit no candidate had needs a green run by hand first:
   `gh workflow run test.yml --ref <branch>`. So does an rc tagged on a commit from before
   2026-11-23 (a hotfix off an older release, say): GitHub reads the workflow at the tagged
   commit, and test.yml ran on no tag then. The cost of testing macOS here rather than on every
   pull request is that a break on macOS alone is found at the rc, perhaps days after it merged,
   beside everything else merged since; a macOS failure there is fixed on `main` and a new rc
   tagged.

## Installing from a release

The README has the one-line installs, and each script's header lists its options. This is what
those don't say:

- **What the checksum proves.** The binaries and `SHA256SUMS` come from the same release, so the
  check catches a damaged or truncated download, not a release someone with write access tampered
  with.
- **Unsigned binaries.** A binary downloaded by a browser is blocked by Gatekeeper on macOS and
  warned about by SmartScreen on Windows, because it isn't signed; a download from the command
  line avoids both (2026-10-29). That is why the installers download from the command line, and why
  the release page isn't the way to install.
- **Dock apps.** On macOS, an app started from the Dock doesn't get the Terminal's PATH, so
  `install.sh`'s PATH edit doesn't reach it; anything that must find mur from there uses the
  absolute path the installer prints.

## Building from source

With Go 1.27.1 or later:

```sh
git clone https://github.com/a-Fig/murmur && cd murmur
go build -o ~/bin/mur ./cmd/mur      # anywhere on PATH; mur.exe on Windows
```

Such a build says `0.1.0-dev` in `mur version`, which is also why it never updates itself.
