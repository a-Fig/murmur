# Bus encryption

Every mesh starts in Team mode, on public and private repos (#156). Teammates can join and read
shared Team history without exchanging keys by hand. The mesh owner can change the mode (#1264).

## Repo encryption modes

- **Team.** Messages use the shared team key. Devices that receive grants can read history written
  with the team keys they received, including earlier conversations between other teammates.
- **Private.** Each message and its attachments are readable by the sender's device and the
  recipient devices selected when the message is sent. Group messages and broadcasts use the
  devices addressed at that moment. A later join gives a device no extra access to earlier Private
  messages. Receipts are encrypted for the original sender and the device writing the receipt.
  Presence, session tags and group membership remain readable by teammates so they can discover
  and address each other.
- **Off.** Daemons write plaintext events and signed plaintext presence without a team-key grant.
  Anyone who can read the remote can read this traffic, including anyone on the internet for a
  public repo.

`mur owner mode` shows this clone's verified setting. The owner can change it with
`mur owner mode team`, `mur owner mode private`, or `mur owner --allow-plaintext mode off`.
Active peers must support encryption modes before the owner can switch. A daemon applies a mode
after it syncs the signed policy. Upgrade offline daemons before they reconnect, since older
versions continue using Team. Existing history keeps the protection it had when written.
Returning to Team creates a fresh team key for new traffic.

## Team keys and records

Tyler's decision (2026-11-10), made before there were other modes: **every device that can push,
and has published its key, reads everything ever sent on the bus**, direct messages and history
included. In Team mode now, a device whose signed presence names the current epoch is granted the
keys it lacks by a device that holds that epoch's key, and the grant opens what was written with the
team keys in it; earlier Private and Off records stay [as written](#repo-encryption-modes).
#257's first design
encrypted each record for the devices seen in the last 6 minutes, so a laptop closed overnight came
back to a gap it could never fill, and a new device could read nothing from before it joined. A team
key replaced it.

- **Device keys.** Each daemon makes an Ed25519 signing key and an X25519 box key, in
  `.git/murmur/keys` (0600). It publishes the box key in its presence and seals the presence: a
  signature over the record's JSON, bound to the ref (`internal/bus/seal.go`, from #159).
- **Push access is the key directory.** Only what can write `refs/murmur/*` can publish a key and be
  granted the team key, so GitHub's access control decides who is on the team. **That is every way
  to push, not only collaborators** (#397, 2026-11-10): a deploy key with write access, an org team
  or default permission, a GitHub App that can write contents, and a workflow that runs untrusted
  code with a write token (a `pull_request_target` workflow that runs a pull request's code). Git
  records what a ref points at, not who pushed it. An outsider who gets one push through such a
  workflow is granted every team key, history included, and a rotation changes nothing while the
  workflow is there; such a workflow can already push code. Opening a pull request can't do it: that
  writes only `refs/pull/*`. Checking who pushed, through GitHub's activity API, is open in #397.
- **Pinning.** A reader pins a device's signing key in `state.json` the first time it reads a sealed
  presence from it, and from then on takes a presence as that device's only if it is sealed with
  that key (`internal/daemon/keys.go`); one that fails is refused and logged, and nobody is asked
  anything. A real device never changes keys under its ID (see key loss), so a mismatch means a
  forgery or a copied `.git`. Pinning can't stop someone with push access who seals a presence for a
  device before a new reader has seen the real one, but the trust model already trusts push access
  with code. A reader takes a presence as new only if it was signed later than every other it has
  taken from that device, so a presence put back on its ref is never new (Sol's reviews of #257). A
  device rolled back to a binary from before encryption writes unsealed presence, which pinned
  teammates refuse until the updater brings it forward.
- **Signed events** (#1430, `internal/daemon/signed.go`). A daemon seals every event it writes to
  its log with its signing key, bound to the log and to the commit it is written on, whatever the
  policy says. What the seal signs opens with another context than a record's, so an event's seal
  never passes for a presence's. Versions from before this write no seal and ignore one.
  - *The setting.* "Require signed messages" is a field of the owner's signed policy
    (`requireSigned`), changed where `autoRotate` is: the page's repo settings, and
    `mur owner signed on|off`. The command requires a daemon that supports the setting.
    A new mesh starts with it on. A policy written before the field
    existed has none, and an owner's daemon that knows the field turns it on by itself, once, the
    first time it signs a policy, so an existing mesh switches on when its owner updates. Turned
    off, it stays off.
  - *What readers take.* Turning it on records, in the same policy, each device's log tip as the
    owner last fetched it (`signedTips`): for itself and the devices whose keys it has pinned, at
    most 1,000, those whose presence it saw change most recently. While it is on, a reader takes an
    event from a device's log only if the device sealed it there with the key the reader pinned for
    it, or it has no seal and is that tip or before it on the tip's first-parent chain. A merge is
    refused, as Murmur never writes one. A sync's read finds the tip in the listing it already
    makes; one that doesn't list it is wholly after it, or on a log rewritten since, and takes none
    unsealed. The page's history lists each log's first parents once per read
    (`Repo.FirstParents`). Turning it off and on again records the tips again. With it off, readers
    take what they did before this, but a seal that doesn't hold, or one with another key, is
    refused either way. Encrypted or not, an event is judged before it is opened. Refusals are
    logged at most once a minute for each log. Delivery waits for the team history to be fully
    read. A log waiting for its sender's signing key keeps its delivery mode. After three minutes
    without the key, delivery resumes and events that still need the key are passed over.
  - *A log that seals stays sealed.* Whatever the policy says, once a reader has taken an event a
    device sealed on its log with the pinned key, it refuses an unsealed event after it there
    (`state.json`'s `signs`, so a restart keeps it). A log it passes over unread (its first sync, a
    rewrite) while the device's presence, sealed with the pinned key, says it is on this version
    counts as sealed from the tip passed over to: a version that seals seals everything it writes.
    Otherwise, and for a log read before the reader had the key, as after a lost `state.json`, the
    reader looks along the log, outside the syncs: newest first, 500 commits to a git call, a page
    of each log looked along in turn. The oldest sealed commit of the first page that holds one
    counts as taken; a log with none is read to its root. Where a look has got is saved
    (`signsLook`), so a restart goes on from there, and one that fails is tried again after the
    next sync. Until it is done, that log's unsealed events wait, and the page doesn't show them:
    delivered if it finds nothing sealed, refused if it finds a seal. Every other log is read as
    usual meanwhile. This covers a reader that hasn't read the policy that turns the setting on:
    one that was away, joins later, or is held on an older copy of the team ref by someone who can
    push, for each device whose key it holds.
  - *Telling a refused sender.* A device on a version from before this (`teamAdmin` below 5) whose
    message is refused is told, by a message from `<device>/murmur` to the session that sent it:
    "Your message to X wasn't delivered: this repo needs Murmur vN or newer. Run `mur update`."
    vN is `daemon.SignedVersion`, which the release sets. Only a device whose presence is sealed
    with its pinned key, or whose log the policy recorded, is told. The online device on this
    version with a sealed presence whose ID sorts first among those that can read the message sends
    it: every device holding the team key in Team and Off, and only the devices it is encrypted for
    in Private, whose recipients the box lists. A device sends at most one notice an hour to each
    older device, 20 an hour in all, and only for a message under an hour old; in Private, where
    messages to different devices have different senders of the notice, each of those can send one.
    The counts are kept in memory. v0.5.6 delivers it as it delivers any message from another
    device, as a turn where it can (checked against v0.5.6's own daemon, 2026-12-02); a message from
    `<device>/receipts`, Murmur's other notices' sender, would reach the inbox but never start a
    turn. A device on this version takes no notice. `mur who` and the page mark an older device
    while the setting is on.
  - *Limits.* A repo whose owner never updates, or has left, isn't protected. A reader that hasn't
    read the policy that turns the setting on, and has no key for a device yet, reads that device's
    log unchecked: anyone who can push and holds the team ref back can have a device that joins
    while another is away, its presence gone, take fakes on the absent device's log until it is
    back. A reader reading the team history again from its root (after an upgrade, or a lost
    `state.json`) judges logs by the policy as far as it has read, if that read is cut short. An
    owner back on an older version drops the setting when it signs a policy, and turns it on again,
    with new tips, once it updates, even if it had turned it off. Unsealed events written before
    the setting went on stay readable, whoever wrote them. A log rewound or rewritten after that
    loses its unsealed history. A device that goes back to an older version after sealing isn't
    heard by readers that took its sealed events, or passed over its log while its presence said it
    seals, whatever the setting. A reader shows a device's sealed events only once it has its key,
    which it pins from the device's presence; a device that joins while another is away, its
    presence gone, shows that device's messages once it is back. A new device with push access is a
    new device to everyone (#397). The policy records at most 1,000 logs, so 1,000 made-up devices
    with fresh presences push out the logs of real devices that are offline, whose history from
    before the switch then goes unread. Anyone who can push can make up a device with a sealed
    presence that says it is on this version and sorts first, so that no notice is sent, or older
    ones that use up a sender's 20 notices an hour, so that real older devices go untold. A look
    along a log costs a git call for each 500 commits, once for each reader that passes the log
    over or lost its `state.json`: anyone who can push can make up a device whose sealed presence
    says it is on an older version and give it a log of a million commits with no seal, or put them
    on a real older device's log, whose look is as long, and each such reader then spends a minute
    or so of git on it in the background (400,000 took under half a minute on a Linux box,
    2026-12-03; Windows starts git more slowly). Only that log's unsealed events wait meanwhile. A
    reader that passes over a log (when it joins, or after a rewrite of that log) before it has
    taken one of that device's sealed events shows on its page and in `lookup` any unsealed events
    at or before the tip it passed over, while the setting is off. They aren't delivered to agents.
    With the setting off, a reader whose look found nothing sealed while the device was on an older
    version still delivers an unsealed event appended (not rewritten) after that device updates but
    before it sends a sealed event: protection with the setting off starts once a sealed event is
    taken.
- **The team key.** One shared ref, `refs/murmur/team`, holds a chain of sealed records, pushed with
  a lease as the name registry is, so two devices can't both make the first key
  (`internal/daemon/team.go`).
  - An *epoch* publishes a team X25519 public key in the clear, its private half wrapped for its
    writer. On a new mesh, `mur init` writes the first epoch. In older meshes, the first daemon
    to find the team ref empty makes it ([the bus refs](joining.md#the-bus-refs-set-a-repo-up)).
  - A *grant* wraps every team private key its writer holds for one device. Each device's encrypted
    presence names the newest epoch it has read and the team keys it holds, and a holder of the
    current key grants to each pinned device whose presence names the current epoch and lists fewer
    keys than it could give (Tyler, 2026-11-10).
    - **Naming the epoch is the proof of push access.** An epoch's ID is the hash of a random key,
      so a presence naming it was signed after the epoch was made, and it sits on the device's own
      ref, so it was pushed after too. A collaborator removed before a rotation can read the new ID
      on a public repo but can't push a presence naming it. No time is trusted.
    - **Nobody has to be online together.** A device that joins while nobody is around pushes its
      presence and can go; the first key holder to sync grants it. An earlier rule granted only on a
      presence a daemon watched arrive, and such a device got nothing.
    - **By what a device holds, not by what the ref shows**, so a grant that doesn't open is made
      again. A device away isn't granted over and over: it is granted again only on a presence
      signed after the one it had when the grant was read (`GrantMark`).
  - A *roster* lists the people who can push, encrypted for one epoch's team key; `mur rotate`
    writes it.
  - Granted keys are kept in `.git/murmur/team-keys` (0600), which only grows, so a rewritten team
    ref takes nothing away. If that file is lost and `state.json` stays, the daemon reads the team
    ref again and gets its keys back with no teammate around.
- **Records.** An encrypted event or presence is encrypted once, with a fresh content key wrapped
  the way age does it (an ephemeral X25519 key, HKDF-SHA256 and AES-256-GCM, all Go standard
  library; `internal/bus/box.go`). In Team mode a presence is encrypted for the current team key,
  or before the first epoch for its own device alone; an event is encrypted for the team key and
  its writer's device, which reads its own log to queue a message between two of its sessions and
  would otherwise stop there until granted. Private encrypts messages, group adds and receipts for
  devices instead ([the modes](#repo-encryption-modes)) and everything else as Team does; Off
  encrypts neither events nor presence. The team public key is readable by anyone, so a device can
  write before it holds any private half. An encrypted event's whole content goes inside the box.
  An encrypted presence keeps readable its device ID, time, box key, format version, admin
  capability (`teamAdmin`) and its sessions' names and IDs (see "The name registry stays in the
  clear" below). Commit subjects are `event` and `presence`; they used to repeat the
  content.
- **A device waiting for a grant** can send at once. Reading a log stops at the first record for an
  epoch it hasn't been granted, and goes on from there once it is, so nothing is missed. A box for a
  key the team ref doesn't show waits one full read of the team ref, since a rotation's first
  records can be fetched before its epoch; after that it is junk, so junk holds a log up for one
  sync. While it waits, teammates show with no sessions. **The grant comes when a key holder next
  syncs**, the floor for any scheme where only devices hold keys.
- **Rotation.** A new epoch is a new team key, which every other device gets by a grant, so a
  collaborator removed from the repo never gets it, **unless something else of theirs can still
  push**: a deploy key they added, an org team, an App (#397). Removing someone means removing each.
  A device that joins later is still granted every old key, so history stays readable. Only a device
  holding every team key may rotate. `mur rotate` lists who can push with `gh` and makes a new epoch
  if anyone on the current roster is gone (read access counts as gone) or it can read no roster;
  `--force` always does. When someone has only joined, it rewrites the roster with no new key.
  **Someone who joined and left between two runs was never on a roster, so their leaving isn't
  seen**; only `--force` covers that. The owner can also have rotation run by itself
  ([automatic rotation](#automatic-rotation)).
- **Missing keys.** In Team and Private a daemon refuses a message that needs an unavailable
  recipient key. A device can publish plaintext when the owner has chosen Off.
- **Older daemons.** A daemon from before encryption passes over `box` events and sees an updated
  device with no sessions. An updated daemon reads unsealed events from any device unless the repo
  requires signed messages, and plaintext presence only from a device it hasn't pinned. So for a while
  older devices can't hear updated ones; the updater ([updating](updating.md)) closes that gap
  within an hour of a release. **Until it updates, an older daemon writes in the clear, and nothing
  can stop it.**
- **A collaborator removed from the repo** keeps every team key they were granted. On a public repo
  they can still fetch the bus, so **they read everything written until someone rotates**, and
  everything before. On a private repo, removal takes their read access. #257's first design dropped
  them within 6 minutes with nothing to run; the team key trades that for history and for devices
  that come back.
- **No forward secrecy.** A leaked device's keys read everything up to the last epoch it was
  granted.
- **Key loss.** A deleted clone comes back as a new device and is granted like any. If only the keys
  file is gone and `state.json` (or, failing that, the local copy of its presence ref) shows the
  device had keys, the daemon takes a new device ID, because teammates would refuse a new key under
  the old one; the old ID goes stale and its names stay taken, and the new ID's sessions get new
  names: the registry never moves a name between devices (#617). That local copy is read only for
  its seal, so the daemon writes it with the first presence of a run, and again after a fetch has
  brought the ref or a broken copy was removed, not with every heartbeat (2026-11-22): any
  presence of the device's answers the question. A session that comes back with
  its session key takes its tags, mutes and explained list to its new name ([tags](tags.md), #827). The
  person's name stays with the old device, and the page asks them for another: nothing shows the
  new device is the same person's (#834).
- **The name registry stays in the clear, and unsealed.** It holds random names, device IDs and
  random session IDs, and a device must read it before it can name a session, which may be before it
  holds the team key. For the same reason an encrypted presence carries its sessions' names and IDs
  beside the box. That is what the registry shows, except that a session that took a name set aside
  shows in presence before its assignment lands ([session names](session-names.md)).
- **What anyone who can read a public repo still sees:** device IDs (since #330 a new one says
  nothing of the machine, but one made before begins with a slug of its hostname); when each device
  writes, how many records and how large; the team key IDs each record is encrypted for; which
  devices each team key was granted to, and when; each device's public keys; the name registry,
  with each clone's commit fingerprint ([counting](counting.md), #1244), which shows which devices
  commit as one email;
  `refs/murmur/reported`; and that some message carried files, with about how large they were
  together ([files](files.md)). Not messages, subjects, who sent what to whom, statuses, branches,
  tags, hosts, owners, agents, rosters, or a file's name, size or contents.
- **Open, for Tyler** (#156): whether the census (#199) should keep anything readable, such as
  `owner` or an event's kind (since #550 it estimates messages and sessions instead; [counting
  use](counting.md)).

## Mesh owner

For a new mesh (#1263), the clone that runs `mur init` signs the first epoch and its repo policy.
That clone's worktrees share `.git/murmur/keys` and have the same authority. The owner must join
and come online to grant the first key. After any teammate has the current key, that teammate
can grant it too.

A daemon pins the owner when it reads the root of the team ref for the first time. Until then, it
trusts the remote to show the original root. Afterward, it keeps its verified history if the ref
is deleted or rewound. The owner's epochs, rosters and policy records share a signed sequence.
Teammates accept those records only from the pinned signing key and in sequence. Grants still
come from devices that hold the current key. Older daemons can read an owned mesh's team key.
They need the owner-aware update to verify who can rotate.

`mur owner` shows the owner this clone has verified. `mur rotate` requires that owner's signing
key as well as the team's key history. To hand over ownership, run `mur owner transfer DEVICE`
with the new owner's device ID from `mur who`. That device must have published its keys.
The current owner signs the new device's key and the next admin sequence into the team ref.
The new owner can rotate once its clone has all the team keys.
Before transferring, update Murmur on every device. The command checks the recipient and
other devices it sees online, and the recipient must also follow the automatic rotation setting
(below). A device that was offline needs the update before returning
to the mesh so it can follow the new owner's rotations.

For a mesh created before ownership, the device that signed the first team epoch becomes owner.
Git authors and presence labels were recorded independently, so a name match can't prove which
device ran init. Existing epochs and rosters stay readable. The owner writes a signed policy
checkpoint on its next sync, after which daemons require its signature and sequence on new
admin records. A daemon that makes a mesh's first epoch itself, with no `mur init`, pushes the
checkpoint with the epoch. On its own it was a second push at startup, which could reach the
remote ahead of a starting session's presence. Ownership stays with the current owner's device ID and signing key. If that clone
loses either before a transfer, it loses the ability to administer the mesh.

Nothing stops someone deleting that clone by hand, so Murmur says so where people look (#1287).
`mur owner` in the owning clone and the page's repo settings say what deleting it costs.
`mur join --leave` there warns, since a leave keeps the keys and a join again restores
everything. `mur uninstall` refuses while a clone on the machine's record of clones owns its mesh (a leave
takes a clone off the record, after its warning), unless
`--owner-ok` is passed: its report says the daemon's folder is no longer read, and it removes the
command a transfer needs. The check reads the clone's saved state and keys, so it works with the
daemon stopped.

### Automatic rotation

Automatic rotation is off unless the mesh owner turns it on, under **Rotate the team key
automatically** in the page's repo settings (#1285, Tyler, 2026-11-27). It is a field of the signed
repo policy, `autoRotate`, so only the owner can change it and every device shows the same value.
A policy written before the field existed reads as off, so existing meshes stay off after an
update. Off, the owner's daemon makes no collaborator lookups and no rotations of its own; `mur
rotate` and `mur rotate --force` work as before.

It was on by default in nightlies (#412, #1271), and was turned off before a release because each
rotation pauses reading for every other device until a key holder grants the new key ("A device
waiting for a grant" above). On by default, every existing Team mesh would have rotated once, all at once,
when its owner updated, because none had a roster yet. It also needs `gh` credentials that can
list collaborators, and what it guards against is narrow: someone who lost push access reading
new traffic.

On, the owner's daemon checks the GitHub collaborator roster at startup, about once a day, and
right after the setting is turned on. If the current key has no roster, the check records who
can push and keeps the key: nobody is known to have left, and a rotation would pause the whole
team for nothing. Someone who lost access before that first check keeps reading until the next
rotation; `mur rotate --force` covers that case. On later checks, a collaborator who is missing
or now has read-only access triggers a new key. Successful checks also record new collaborators
so their later departure can be detected. A check that fails leaves the recorded roster in place
and is retried after an hour while the daemon is running.

The check runs only while the owner's daemon is online and the repo uses team encryption. A
collaborator who joins and leaves between checks won't appear in the roster. The owner can still
run `mur rotate --force`.

A check acts only on what allowed it to start (Sol's review of #1289, 2026-11-27). It carries the
owner, a count of changes to the owner, the mode and the setting, and once it has decided, the key
and roster it decided on. Every write it makes is checked against them under `teamMu`, so the lease
on the team ref refuses whatever lands after. If the owner turns the setting off, leaves Team mode
or hands the mesh to another device during the lookup, the lookup is stopped and nothing is
written. If the key changed, as a switch out of Team mode and back or a `mur rotate` changes it,
the check starts again with a new lookup. The sample taken for the old key says nothing about the
new one, so the check notes the key before it lists collaborators. Comparing an older sample with
the roster of a key made by hand during the lookup rotated a second time (Sol's re-review).

A new owner can be a grant behind: handed the mesh just after a key it hasn't been granted yet, it
can't read that key's roster. Its check would rotate, which needs every key, so it waits for the
grant and runs when the grant comes rather than at the hour's retry.

Off holds only on an owner whose Murmur knows the setting. `v0.5.6-nightly.20261127` has #1271
and not this setting, so it checks whenever the owner is in Team mode, and any older owner that
signs a policy drops `autoRotate`. So ownership goes only to a device whose presence says it follows
the setting (`teamAdmin` 4), and an owner running that nightly has to update for Off to take
effect. Released daemons publish `teamAdmin` 0 (v0.5.5 and older) or 4 (v0.5.6); 1 to 3 were in
nightlies only, so since #1408 a mode switch asks for 4; since #1430 a transfer asks for 5, which also says the device knows "require signed messages", and an owner on 4 drops it when it signs a policy. A daemon that saves `state.json` without knowing a field drops it from its cached policy.
The cache records its policy schema in `teamPolicyCacheV`. If the marker is missing or older, the
daemon reads the team history again from its root, where the signed values are. The read goes at least
to the cached tip, from the clone's own objects, so it finishes even while the remote has no team
ref; writes, presence included, wait for it. It reads every record, grants included, and saves
`state.json` after each page of 500 records (`bus.LogPage`), so an interrupted read resumes. That
cost comes back each time a downgrade and upgrade drops the field; it hasn't been measured on a long
history (2026-11-27).

A transfer also goes by the recipient's latest listed presence. If a newer one is listed and not yet
read, after a failed fetch say, the transfer is refused until it syncs: the newer one may come from
a downgrade that no longer follows the setting.
