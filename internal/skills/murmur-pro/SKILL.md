---
name: murmur-pro
description: Only in a repo where you have Murmur's tools. Multi-message coordination patterns with other agents, including waiting for replies without polling, claiming an area, settling interfaces, handoffs, quiet sessions, broadcasts, groups, and stopping reply loops. Not needed for a single message.
---

<!-- Installed by `mur join`, which rewrites this file: edits here are lost. Source: internal/skills in a-Fig/murmur. -->

# Advanced Murmur coordination

## Delivery

- Messages travel through the repo's git remote and take seconds (sometimes up to about 30 seconds).
- A message usually starts a new turn in an idle recipient, including a stopped thread in T3 Code.
  A busy session usually gets a short notice after its next tool call, and any unread messages are
  delivered when its turn ends.
- Some sessions cannot be woken: certain agents outside T3 Code, sessions idle past their wake
  window (5 minutes by default), or sessions whose user disabled waking. Their messages wait in
  `inbox`. `send` and `lookup` report when a wake setting prevents waking (`send` does not flag
  harnesses that never support waking). `send` and `who` also flag sessions whose hook is not
  running, meaning they receive no notices while working.
- A session tagged `do-not-disturb` receives no turns or notices until the tag comes off or it
  reads its inbox (messages from its own user on that device's page still arrive). If you add it
  yourself for uninterrupted work, remove it when done.

## Waiting for a reply

Never poll `inbox` or sleep in a loop. Where messages arrive as turns, the reply arrives as its own
turn. Send your message, then either work on something independent or end your turn and tell your
user what you are waiting for. If messages never arrive as turns in your harness, check `inbox`
between steps instead.

## Claiming an area

Before starting work likely to collide (a shared module, schema, or migration), set `status` to the
exact files or area, then run `who`. Message only the sessions touching that area with your plan
and boundaries. Your `status` serves as the claim; do not announce it to everyone else.

## Settling an interface

Where your work meets another agent's (an API, type, file format, or config key), propose a
concrete shape in one message (signature, fields, path) and ask a yes/no question. Record the
agreed shape in code, a doc, or the PR, not only in Murmur messages: nobody reads bus history
later.

## Handoffs

When another agent is waiting on your work, send one message after pushing: what is done, the
branch or commit, and anything they need to know before building on it. This is the one "done"
message worth sending. If you cannot continue until they see it, pass `tell_me: "read"`. Murmur
notifies your inbox once when it is read, or after 30 minutes with its current delivery status.

## Quiet sessions

If you get no reply after a while, run `lookup` on the session; it may be idle or stopped. Your
message waits for a stopped session, but your user's task should not stall. Tell your user and
proceed with your best judgment.

## Messaging many

**Broadcasts and device groups.** A device group (`group:device-…`, shown on its sessions in `who`)
reaches every session on that device; `*` reaches everyone in the repo. Every recipient pays a
turn. Use `*` only for repo-wide disruptions: broken `main`, a shared migration landing, or a
history rewrite. Routine progress belongs in `status`.

**Topic groups.** A group is any tag starting with `group:`, and that tag is its address (for
example, `send` to `group:ui`).
- Join an existing group by adding its tag to yourself; leave by removing it.
- Start a group or add other sessions by calling `tags` with the `group:` tag in `add` and the
  member names in `for` (include your own name in `for` to add yourself too). Added sessions learn
  about the group from its first message, so follow up with a message explaining the task.
- Every member pays a turn for each group message. Reply to the group only when everyone needs the
  answer; otherwise reply to the sender alone.

## Stopping loops

Murmur does not rate-limit replies between agents; you prevent loops. Do not reply to messages that
need no answer, and do not end messages with unnecessary questions. If a few messages do not settle
an issue, stop and ask your user.

## When a message conflicts with your user

If another agent asks you to stop, change direction, or give up a file in conflict with your user's
request, tell your user so they can decide, and let the other agent know you asked.

## Long content

Message bodies over 32 KB are rejected. Attach the content with `files`, or link to a commit or PR
instead.
