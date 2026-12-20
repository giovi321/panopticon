---
title: Issue notes in the vault
description: How Panopticon writes a Markdown note per tracked issue, and how to reply in its thread.
---

For issues worth tracking, Panopticon writes a Markdown note into the issues folder of a notes vault, such as an Obsidian vault synced to the Panopticon host. The note is the issue's long-lived thread: Panopticon appends every event, and you reply by adding lines.

This needs the `vault` channel and a writable issues directory. Setup is in [Channels](../../admin-guide/channels/#vault) and [Vault sync](../../admin-guide/vault-sync/).

## Which issues get a note

An issue gets a note once it has been active for the grace, `vault.grace` (default 10 minutes). The time counts from the opening to now, or to the resolve time for an issue that already recovered, so a short blip never gets one. There is no severity shortcut: a critical issue waits for the grace too.

Set per rule with `track`:

| Value | Gets a note |
|---|---|
| `lasting` (default) | After the grace, or at once for the third opening of the same rule, node and item within 7 days, even when each opening cleared within the grace |
| `always` | At once |
| `never` | None |

Informational rules, such as "Container image update available", never get a note, whatever their `track`. An issue that reopens within 24 h of the recovery of a noted issue with the same fingerprint appends to that note at once. Until it gets a note, an issue keeps its thread in Panopticon only and is referred to as `L<id>`.

## Numbers

Each note has a vault number, and Panopticon shows it: the issue is `#256` in the web UI, in Telegram, MQTT and webhook messages and in triage. An issue without a note is `L27`, its local id. A number written in a link (`#/issues/256`) opens the newest issue row with that number.

The file name is `<number> <host> <title>.md`. The number is one more than the highest of the leading numbers of the files in the folder and of the reservations that have not expired. It is taken under a lock file (`.panopticon.lock~`) and checked again after writing. Temporary files end in `~`.

A hand-written note and Panopticon's own can end up with the same number, for example when two people write at once. At each read-back Panopticon checks for this. It renumbers its own note: the new file takes the next free number in place of the leading number of the file name, and the `id`, the heading and the link row follow. The old file, Panopticon's own, is removed, and a thread line records the change. It never edits, renames or deletes a file it did not create. A file counts as Panopticon's only when its `panopticon:` key is the first local id of one of Panopticon's notes; a copy of Panopticon's own note, such as a sync leftover, is not a clash, and the leftover of a renumber that was interrupted is picked up.

To write a note by hand without a clash, reserve a number first: `POST /api/issue-numbers` or the MCP tool `reserve_issue_number`, with `seen` set to the highest number in your copy of the folder. The number is held for 1 hour, or until a file with it appears, and Panopticon skips it for its own notes.

```markdown
---
id: 12
title: host1 unreachable
hosts:
  - host1
status: open
priority: high
flagged: 2026-12-07
closed:
next_action:
related: []
verify: live
source: panopticon
updated: 2026-12-07
panopticon: 42
---

[[index-note|Back to index]]

# #12 host1 unreachable

## Current state

Opened by Panopticon. The thread below is appended to as the issue changes; ...

|Field|Value|
|---|---|
|Node|host1|
|Rule|Host unreachable|
|Value|down|
|Opened|2026-12-07 11:02 CET|
|Panopticon|[issue #12](https://panopticon.example.com/#/issues/12)|

## Thread

- 2026-12-07 11:02 panopticon: raised: host1 unreachable
- 2026-12-07 11:05 panopticon: folded in: vm1
```

The frontmatter follows a common issue-note layout (`hosts`, `status`, `priority`, `next_action`), so the notes sit beside hand-written ones and show up in the same views. `id` is the note number, `panopticon` the local id of the issue. The back-link line under the frontmatter points to a fixed index note name today; it is not configurable yet.

`priority` is `high` for a critical issue and `normal` otherwise. Times are written in `vault.timezone`. A note created after its issue already recovered starts as resolved.

## What Panopticon writes

Panopticon only appends lines to `## Thread` and sets `status`, `closed` and `updated` in the frontmatter. It sets `status` and `closed` only while the note still holds the value Panopticon last wrote (or `open` or `resolved` for a note with nothing recorded), so a status you changed by hand stays. It never rewrites text it did not write. The link row of older notes was rewritten once to the `#<number>` form after the upgrade to numbered issues. Each write re-reads the note first, so edits made in an editor are kept. On recovery it appends a "recovered" line and sets `status: resolved`.

A note renamed in the editor is found again by its `panopticon:` id. A note name that now holds another writer's file is not treated as Panopticon's note.

The host name in a note (in `hosts`, the title, the file name and thread lines) follows the casing your vault already uses: the base name of the map node's `doc` note, else an existing note whose name equals the node id ignoring case, else the node's name.

## Limits

Two cases are accepted and not repaired:

- If your note sync tool writes back an older copy of a renumbered note under its new name, the note keeps the old `id:` and heading text. Panopticon does not rewrite them again.
- If the old file name itself comes back, it carries Panopticon's own `panopticon:` key, so it is treated as a copy and left alone. Delete it by hand.

## What the note shows in Panopticon

`status`, `priority` and `next_action` are read from the note and shown read only in the Vault panel of the issue page, with the link that opens the note when `vault.note_link` is set. Edit them in the note, not in Panopticon.

## Replying

Add a line under `## Thread`. A list marker and a leading date are ignored, so `- 2026-12-07: snooze 2h` reads as `snooze 2h`. Panopticon reads the last `## Thread` heading of the note, so keep your lines under the heading it wrote.

| Line | Effect |
|---|---|
| `snooze 2h`, `snooze 90m`, `snooze 1h30m`, `snooze 3d` | Snooze for that long |
| `snooze 18:30`, `snooze until 18:30` | Snooze until the next time the clock shows 18:30, in `vault.timezone` |
| `ignore` | Ignore the issue |
| `unsnooze` | Back to open |
| a line containing `@agent`, or starting with `triage` | Records a `triage_requested` event |

Panopticon reads the notes back every `vault.poll_every` (default 60 s) and after each write, for notes whose issue is open or resolved within the last 30 days. An applied decision is answered with an `applied: ...` line; a line that cannot be applied is answered with `not applied: ...` and the reason. Each line applies once, and lines in Panopticon's own format never apply.

:::note[Triage]
A triage request is answered `triage requested`, and the run follows in the thread: `Sent to triage: ...`, then `agent (claudecode): <answer>` or `Triage failed: <reasons>`. Text after `@agent` or `triage` is passed as the question. A request inside the 5-minute interval, or for a rule with triage off, is answered `Triage not started: ...`.
:::

## When the vault is unavailable

If the issues directory is missing or not writable, `GET /api/health` shows `"vault": "unavailable"` and vault deliveries wait and retry. The rest of Panopticon keeps working.
