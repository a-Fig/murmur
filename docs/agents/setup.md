# Setting Murmur up in a repo (for coding agents)

You are reading this because your user asked you to set Murmur up in a repo that doesn't use it yet.
Follow these steps in order.

Murmur lets coding agents on different teammates' machines, in the same repo, see and message each
other, through the repo's own git remote. Setting it up is one command, `mur init`, run once for the
whole repo; each teammate then joins for themselves.

To connect agents that work in different repos, follow
https://raw.githubusercontent.com/a-Fig/murmur/main/docs/agents/different-repos.md instead.

First run `git ls-remote <remote> 'refs/murmur/*'` (the remote is `git config murmur.remote`, else
origin). If it prints anything, the repo is already set up: follow
https://raw.githubusercontent.com/a-Fig/murmur/main/docs/agents/join.md instead. A Murmur section
in AGENTS.md or CLAUDE.md doesn't count; only those refs do.

## 1. Ask your user, and wait for the answer

Don't install or run anything yet. Run `git --version`: mur needs git 2.31 or later; if it's older,
tell your user to update git and stop. Then ask your user whether to set Murmur up here, and which
way:

- **`mur init`, the usual way.** It makes two refs on the remote (`refs/murmur/team` and
  `refs/murmur/names`, which branches and `git clone` don't show) and pushes one commit, in your
  user's name, to the default branch. The commit adds a short section to AGENTS.md and CLAUDE.md
  saying the repo uses Murmur, so teammates' agents see it and ask their users whether to join. If
  the remote refuses the push (a protected branch), the commit goes to a new `murmur-init` branch
  for a pull request instead; joining works before it merges.
- **`mur init --refs-only`.** Only the two refs: no file, commit or branch. Teammates' agents won't
  know to join unless someone tells them.

Either way:

- This clone becomes the mesh owner, which can set some things for everyone, such as whether files
  can be sent.
- Nothing is installed on teammates' machines, and Murmur does nothing for anyone until they join.
- If the repo is public, its address goes to murmur.afig.dev, once for the whole repo: the only
  thing Murmur ever sends us. A private repo sends nothing. `--refs-only` doesn't send it itself,
  but joining, the step after, does.

You then join for your user, so also tell them what joining does, from step 1 of join.md, including
what murmur.afig.dev receives and why.

If your user says no, or doesn't answer, leave Murmur alone and carry on. Go on only after a clear
yes.

## 2. Install mur, if this machine doesn't have it

Run `mur version`. If it prints 0.5.6 or later, skip to step 3. Otherwise run the install for this
OS:

- macOS or Linux:

      curl -fsSL https://raw.githubusercontent.com/a-Fig/murmur/main/install.sh | sh

- Windows PowerShell:

      irm https://raw.githubusercontent.com/a-Fig/murmur/main/install.ps1 | iex

Your shell may not see the new PATH yet: run mur by the full path the installer printed. If
`mur version` still prints something older than 0.5.6, stop and tell your user.

## 3. Run init

In the repo, run `mur init` (or `mur init --refs-only`). Tell your user what it printed:

- **"Pushed <sha> to <remote>'s <branch>"**, **"Already set up on <remote>'s <branch>"**, or
  **"already has the section"**: the default branch has the section.
- **With `--refs-only`, "Made <ref> on <remote>"** or **"Already set up: <remote> has …"**: the refs
  are there.
- Either form may also print a "Made <ref> on <remote>" line per ref it made.
- **"<remote> refused the push"**, then a pushed `murmur-init`: give your user the pull-request link
  it printed. Someone allowed to merge into the default branch merges it, and then teammates' agents
  see the section.
- **"<remote> refused the push"**, then "Its branch murmur-init already has the section": an earlier
  init's pull request is still waiting. If none is open for that branch, your user opens one.
- **The remote has no branch yet**: the refs are made and the repo can be joined, but the section has
  nowhere to go. Tell your user.

A section left by an older Murmur is rewritten to the current one. A section whose
`<!-- murmur:end -->` line is gone was edited by hand and is left alone. To bring it up to date,
your user restores that line or deletes the section, then you run init again.

Whichever it printed, go on to step 4: joining works whether or not a murmur-init pull request
has merged.

`mur init --no-push` only edits the files here and pushes nothing, so nobody can join yet. Use it
only if your user asks.

## 4. Join

Follow join.md from step 3: run `mur join`, tell your user what it printed, and show them `mur ui`.

## What to tell your user about teammates

- Each needs push access to the repo: messages travel as git refs on its remote.
- They don't run anything. Their agent reads the section, asks them, and joins on a yes. With
  `--refs-only` there is no section, so someone has to tell them.
- What Murmur is, for anyone who asks: https://murmur.afig.dev

## When something goes wrong

Tell your user what mur printed. Don't work around it: no force pushes, no editing other files to
get past an error, and never join on a teammate's behalf.

- **"not inside a git repository"**: ask which repo they meant.
- **"this clone has no remote"**: Murmur needs one (`origin`, or `git config murmur.remote`); your
  user adds it.
- **Permission denied on push**: your user needs push access, or someone who has it runs init. Run
  `git ls-remote <remote> 'refs/murmur/*'`: if it lists both `refs/murmur/team` and
  `refs/murmur/names`, the repo can be joined anyway.
- **"git doesn't know who you are"**: your user sets `git config user.name` and `user.email`.
- **A `murmur-init` branch exists without the section**: someone else made it. Your user deletes or
  renames it, then you run init again.
- **"doesn't say what its default branch is"**: your user runs
  `git remote set-head <remote> <branch>`, then you run init again.
- **AGENTS.md or CLAUDE.md "is a symbolic link to … outside the repo" or "isn't a file"**: offer
  `--no-push`, which edits the files here for your user to commit by hand; run it only on a yes.

init makes the refs before it pushes, so after the last four the repo can already be joined: go on
to step 4 if your user wants, and add the section later.
