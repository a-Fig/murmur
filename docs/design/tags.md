# Tags, groups and lists

## Session tags

#198. Rules in a tag file and subscriptions are put off, perhaps for good (#441). Tyler had an
availability state (#186) removed (2026-11-08), so no tag carries behavior except `do-not-disturb`.

- **A tag** is up to 40 lowercase letters, digits and `. _ : / -`; a session has at most 12
  (`internal/tags`). A `model:` tag names the session's model; a session has at most one.
- **`do-not-disturb`** keeps a session's messages queued in its inbox.
  - No message becomes a turn; the hook gives no notice, whole message or turn extension (#204,
    #202, #213). `inbox` gives them as usual. `send` isn't refused; the sender is told it is queued.
  - When the tag comes off, each queued message goes out once, counted as arriving then, so one past
    the 15-minute turn limit still becomes a turn.
  - A message from the device's own person, sent from its page, isn't held (#777). Tyler,
    2026-11-16: "I don't see when I would want DND to block my own messages". Nothing ties a
    person's devices together, so a message from another device is held like anyone's.
- **Sources**, highest first: a person on the page; the session (the `tags` tool); the daemon. The
  daemon derives a T3 session's model from the thread's `modelSelection.model` in T3's database
  (`claude-opus-5-5` shows as `model:opus-5.5`), and adds `subagent` for a recognized subagent
  allowed onto the mesh (#1499). A person adding a tag pins it on; removing one pins it off. The
  session can't undo either, except that it can always leave a group (#539).
- **The session's own device decides its tags** and publishes them in presence with their source
  (Tyler, 2026-11-08, over #198's first design of one shared ref with a lease). One writer per
  session needs no ordering across devices. A person tagging a session on another device sends that
  device a `tags` event on their own log, so a change for a device that is down waits until it is back.
- **Tags are kept by the session's name**, in `state.json`, across restarts, resumes and the session
  finding its T3 thread. Nothing expires.
  - A skipped backlog still reads its `tags` events, so a change waits however long the daemon was
    down (#230, #237).
  - Each tag follows a person's latest choice about it; a change more than a minute older does
    nothing (#251). This uses the senders' clocks, so a clock over a minute behind can lose a change.
  - At the cap, a person's tags are kept first, then the session's, then derived ones.
- **A clone that loses its keys** becomes a new device, and its sessions get new names
  ([encryption](encryption.md)). Tags, mutes and the explained list are kept by name, so
  `state.json` records which name each session key had (`namesLeft`, #827). A returning session
  takes what its old name kept: its tags unless it has some, and the old mutes added to its own.
  - Until its new name lands it goes by the old name's, so it is never off do-not-disturb. Then they
    move to the new name, and other sessions' mutes of the old name become mutes of the new one.
  - Matching is by key, not ID: a session that moves to another conversation before its name lands
    leaves them with the conversation they were for.
  - The page's wake and busy choices per session follow the same way, in `settings.json` (#836).
    The name lands under the daemon's lock and the settings' lock is never taken inside it, so the
    pair of names waits in `state.json` (`settingsMoves`) for the next read of the settings, and
    the session is looked up by its old name meanwhile. A page that read before the move would undo
    it on save, so the moves made are kept (`settingsMoved`) and a save's old names are read as new.
- **A session with no name yet** keeps its tags and mutes by its ID.
  - If it stops before its name lands, they go with its inbox (#503). A session whose daemon stopped
    or was killed with it counts as stopped from about then (#736, #762).
  - After a restart, a person's change to the tags of a session the daemon doesn't know, and an
    agent's add of such a session to a group, read in the first 30 s, wait in memory for 30 s for a
    session of that ID to reconnect, as a message does (#524). It is applied before the messages
    that waited, so the group's message read with an add reaches the session, and a held add is
    checked again as one read in a catch-up. Nothing is written to disk, as the daemon can't tell the ID
    from a made-up one, so a session that reconnects later, or whose daemon restarts again within the
    30 s, loses what waited.
  - A daemon back after more than 10 minutes refuses such an add, as it does any add from history it
    can't show was sent since the session started. A person's change still waits, unless the daemon
    has nothing the log could be for (no session, kept inbox, person's account, name or tags).
- **Search.** `who` takes tags and lists sessions with all of them. `-tag` excludes, and a trailing
  `*` matches a prefix (`model:opus*`).
- **`human`** marks a person's account (#267, Tyler, 2026-11-09). Every daemon works it out from the
  address (only `device/human` is a person) and drops it from anything else's tags. Nobody can set or
  remove it. `who human` lists the people; `who -human` the agents.

## Groups

#184. With tags free-form, Tyler chose the smaller thing over a "group" type declared in a tag file:
any tag that starts with `group:` is a group.

- **A group is a tag**, such as `group:ui`, with no slash. Its members are the sessions that have
  it, and it exists while it has members. Nothing declares it.
- **The tag is the address.** `send` to `group:ui` reaches every member but the sender.
  - No session name, device ID or `*` has a colon, so a group shadows none of them.
  - Only `group:` tags are addresses: a chat has members who know they are in it, which `reviewing`
    doesn't promise (Tyler, 2026-11-11).
  - `send` takes one tag, not `who`'s filter, because a filter has no name to answer to.
- **A session joins by setting the tag and leaves by removing it**, and can be in several groups.
  - This holds for a group a person put it in too (#539). Every group message says that removing the
    tag leaves, and a member that couldn't leave would get a turn for every message. A daemon from
    before #539 still can't leave such a group.
  - The removal takes the person's pin off and counts as a choice made then, so a person's add made
    more than a minute earlier, read late, doesn't put the session back.
  - A group can stand for a topic: sessions that want to hear of changes to `main` join
    `group:main-changes`, and whoever lands one sends to it (Tyler, 2026-11-11).
- **An agent can add other sessions to a group**, with `tags` and their names in `for`. It can't
  take one out. This is the only tag one agent can give another: otherwise any agent could put
  `do-not-disturb` on another or change its `model:`.
  - The add is a `group.add` event on the adder's log, and the session's device makes the tag the
    session's own so the session can remove it. A `tags` event wouldn't do, as every daemon applies
    one as a person's choice.
  - An add over an hour old when read isn't applied, nor is one from history a daemon passes over
    unless it was sent since the session started. An add has no order against the session's own
    changes, so an old one read late could put back a member who has left.
  - The session's device leaves out a group a person took the session out of, and logs it.
- **The adder refuses what it can tell will fail** (#524, #543).
  - *Session on the adder's device:* it applies the device's own rule, so it refuses every add the
    device would refuse or trim: past 12 of the session's own tags (those a person took off still
    count), or a group a person took the session out of. An add of several groups is refused whole,
    and the reply names the group.
  - *Session on another device:* the adder has only presence, which lacks tags a person took off and
    a person's marks on groups. So it refuses only past 12 tags presence shows as the session's own,
    and the reply says that device can still refuse and that `who` with the group shows who is in.
    The count can be one too many when a person took a session out of a group and the session then
    dropped the tag itself.
  - *Clock skew:* it refuses an add to a device whose clock runs over an hour ahead, as that device
    would take the add as too old. It uses the earlier of the presence's own time and its commit's
    (git's), since the presence time alone can be pinned ahead after a clock went back.
  - Publishing a person's marks in presence would let the adder see more, but it would put the names
    of removed tags back on the bus and change presence's format.
- **Each receiving device decides who is in.** A group message goes on the bus addressed to the tag,
  and each daemon gives it to those of its sessions that have the tag. A device is the only authority
  on its sessions' tags, so no sender's view can be stale, and an add followed at once by a message,
  both on the adder's log, reaches the session added. The sender is told who it reaches as far as
  presence shows.
- **How a member learns it is in a group.** Murmur has no notice of its own, only messages, so the
  group's message says it. First line: "Message sent in group:ui from quiet-otter" (Tyler,
  2026-11-12). Last line, the first time (#345): "You are in group:ui. Reply with Murmur's `send` to
  group:ui, or to quiet-otter alone, if a reply is needed. Remove the tag group:ui from yourself to
  leave the group." (Tyler, 2026-11-13). Later ones say only "Reply with Murmur's `send` to group:ui
  or quiet-otter, if a reply is needed." A person writing in a group gets the group's line too
  (#484); a reply to them alone would hide the answer from the group.
- **No loop guard**, as for any message (Tyler, 2026-10-29), though an answer to a group gives every
  member a turn. If groups prove noisy, the next step is a group message that never extends a
  running turn.
- **Older daemons** don't know groups (presence says so). They pass over group messages and
  `group.add`, so a sender is told which members won't get the message, and an add to them is refused.
- **On the page** a group is a conversation a person can write to. A mute covers a group (#27;
  [mutes](mutes.md)).
- **A person is in a group chat they have written in** (#1267). A person holds no tags but `human`
  and gets no group message as unread, so nothing on the bus says they are in one. The page counts
  them a member, and the chat theirs, by their posts. Leave group, at the foot of the members, stops
  that: their daemon keeps the groups they left (`state.json`, at most 100) and the page hides their
  posts there until they write in it again. Others' pages still count them, as nothing on the bus
  carries the leave. Leaving takes the chat out of "Only conversations you're in"; it and every
  sender's past messages stay in All conversations, even once every member has left (#1266).
- **A device is a group** (#463, Tyler, 2026-11-12): every agent's session on a device has
  `group:device-<its ID>`, so there is one way to name several sessions. `who` lists and searches by
  it, `lookup` shows it, and `send` to it is a send to the device. On the bus the message is written
  to the device's ID, so every daemon, older ones too, delivers it as before, to that device's
  sessions only.
  - *Nobody sets it or takes it off.* Each reader adds it from the device the session runs on. It is
    never kept or carried in presence (a presence that claims one has it dropped on reading, so no
    device can put its sessions in another's group), doesn't count toward the 12, and can be longer
    than 40 (a device ID can be 40).
  - An ID that already starts with `device-` (as those made since #330 do) gives `group:<its ID>`, so
    two devices can share one tag (`laptop-1a2b` and `device-laptop-1a2b`). A send to such a tag is
    refused, and the sender is told to use the ID.
  - *Team groups under the prefix are refused* (#705), so a session can't put itself in another
    device's group. The refusal says what to use if it was a team's group (`group:lab`), with "if"
    because the name may be a device's ID, mistyped or of a gone device. Such a tag already kept is
    dropped, as an old `human` is.
  - A person's account isn't in it, as a device's messages don't reach a person.
  - *Not done yet:* the page doesn't list the tag and shows a device's conversation as before.

## Sending to a list

#520. An agent can send one message to several sessions without making a group: `send`'s `to` takes
names or addresses separated by commas.

- **A list is not a group.** Each recipient gets an ordinary one-to-one message, which doesn't say
  who else got it, and a reply goes to the sender alone (Tyler, 2026-11-13). So a group or `*` can't
  be in a list.
- **The MCP server expands it**, sending to each recipient as a single `send` would, so the daemon
  needs nothing new and an older daemon takes a list too. It costs one push per recipient, in turn,
  so a list holds at most 10: twenty pushes could outlast a client's wait for the tool call, leaving
  the sender with no result and some recipients with the message.
- **Each recipient once.** Names are sent before addresses, and the daemon's answer gives the address
  a name reached, so the same session named again by address is skipped. Two names for one session,
  and a device beside one of its sessions, still each send; a device's ID looks like a person's name,
  so a list can't tell one apart to refuse it.
- **One recipient's refusal doesn't stop the rest; a refusal of the message does** (#541). The
  daemon's reply says which kind it is (`Refused`).
  - *Recipient only:* a name that isn't one or that nobody has, a group that isn't one, offline,
    muted the sender, a device with no key to encrypt to.
  - *The message or the sender,* the same for every recipient, so the rest aren't tried: no subject,
    too long, a key, not registered, a delegate, no team key yet, a push that failed. A call no
    daemon answered counts here too.
  - *Mixed versions.* An older MCP server beside a newer daemon is the common pairing, since running
    servers keep their binary until their sessions end. Such a server goes by whether the refusal
    quotes the recipient. The daemon's recipient refusals all do, as given, except a mute or an
    offline session at an address that forwards to another session (named by that one) and a device
    with no key (named by its device). A newer server beside an older daemon goes by the words too.
    There is no new protocol number.
