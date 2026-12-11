---
title: Decisions
description: Snooze, ignore and unsnooze, from the UI, the API or an issue note.
---

A decision changes how an issue is announced, not whether it is recorded. Every decision is an event in the issue's thread.

| Decision | Effect | Ends |
|---|---|---|
| Snooze | Paging channels get only decisions, recovery and close | At the given time, with a "Snooze ended" event; or on unsnooze |
| Ignore | As snooze, with no end time | When the issue resolves, or on unsnooze |
| Unsnooze | Back to open; paging resumes and the 24 h reminder clock restarts | |

Which channels count as paging: Telegram. MQTT, webhook and vault channels keep receiving every routed event so that their copy of the issue stays complete.

An ignored issue keeps its fingerprint. While it is open, the same rule, node and item cannot open a second issue. When the condition clears, the issue resolves as usual.

## From the UI

Decisions sit in the footer of the issue page (`#/issues/<ref>`):

- **Mute until...** is the snooze: 10 min, 30 min, 1 h, 5 h, 1 day, 1 week, until tomorrow 08:00, or a date and time you pick. On a snoozed issue the popover shows "Muted until" with an **Unmute** button, which is the unsnooze. The same button sits at the end of each row in the Issues list
- **Stop ignoring** on an ignored one
- **Ignore**

A resolved issue takes no decisions. A decision that fails shows its error in the footer. "Ask the agent" is disabled until agent triage is built.

## From the API

```sh
curl -u admin:password -X POST https://panopticon.example.com/api/issues/L42/decisions \
  -H 'Content-Type: application/json' \
  -d '{"kind": "snooze", "until": "2026-12-08T09:00:00Z"}'
```

`kind` is `snooze`, `unsnooze` or `ignore`. `until` is required for snooze, as an RFC 3339 time in the future. A resolved issue answers `409`. See [Rules and issues API](../../api-reference/rules-issues/).

## From an issue note

When an issue has a vault issue note, add a line under `## Thread`:

```markdown
- snooze 2h
- snooze 18:30
- ignore
- unsnooze
```

Panopticon applies it within a minute and answers in the thread. See [Issue notes in the vault](../issue-notes/).
