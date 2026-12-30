---
title: Rules and hysteresis
description: How rules select items, when they raise and clear, and how to set limits that do not flap.
---

A rule decides when a value or a node state becomes an issue. Rules are data, not code: a selector, conditions and durations. Edit them on the Rules screen (`#/rules`) or through `/api/rules`.

![The Rules screen with a rule test against history](/panopticon/screenshots/rules.png)

## Two rule types

| Type | Watches | Raises when | Clears when |
|---|---|---|---|
| `threshold` | Items selected by node and key | `raise` holds for `raiseFor` | `clear` holds for `clearFor` |
| `availability` | The state of the selected nodes | The node is down or stale for `raiseFor` (default 2 min) | The node is up for `clearFor` (default 1 min) |

An availability rule ignores the item key and conditions. It selects nodes of kind `host` unless you pick other kinds. The seeded rule "Machine unreachable" picks `host` and `vm`.

## Selector

| Field | Meaning |
|---|---|
| `node` | Glob on the node id. `*` matches any run of characters, slashes included; `?` matches one. Empty or `*` matches every node |
| `key` | Glob on the item key, for example `fs_usage/*`. Required for a threshold rule |
| `kinds` | Optional list of node kinds: `site`, `host`, `vm`, `lxc`, `container`, `stack`, `service`, `device` or `network`. A node matches when its kind is any of them. Empty means every kind |
| `tags` | Optional list of node tags. A node matches when it carries all of them. Empty means no tag is required |

In the editor, node kinds and node tags are rows of toggle chips: press a chip to add the kind or tag, press it again to remove it. The kind chips always offer the known kinds, plus any other kind a node has. The tag chips are the tags found on nodes. A rule saved with the older single `kind` field is read as a list of one.

Item keys from server-status are the topic path after the host name, such as `fs_usage/root`, `memory_used` or `md0/raid_failed_devices`. The Status screen and `GET /api/items` show the keys you have.

## Conditions

Conditions use the Gatus form: `[VALUE]`, an operator, and a number, `true` or `false`.

```
[VALUE] > 90
[VALUE] <= 10
[VALUE] == 0
[VALUE] != true
```

Operators: `>`, `>=`, `<`, `<=`, `==`, `!=`. For yes/no items, `true` is 1 and `false` is 0.

## Hysteresis

A rule has two levels, not one. The raise level opens the issue; the clear level closes it. The gap between them is the hysteresis band.

Take the seeded Disk usage rule: raise at `[VALUE] > 90` for 5 min, clear at `[VALUE] < 85` for 5 min. A disk that moves between 88 % and 92 % opens one issue the first time it stays above 90 for 5 minutes, and that issue stays open until the disk stays under 85 for 5 minutes. Without the band, every crossing of 90 would open and close an issue.

Set the levels with these in mind:

- Put the clear level far enough from the raise level that normal noise does not cross both
- Use `raiseFor` to ignore short spikes; a backup that fills a disk for two minutes should not page
- Use `clearFor` so an issue does not close during a brief dip and reopen a minute later

The rule editor draws the levels on a gauge: the raise level in the severity colour, the clear level in ink, an optional worse level dashed, and the band between raise and clear hatched and labelled "hysteresis". Each item the rule matches today is a tick with its current value, so you see at once which items would raise.

## Durations

`raiseFor`, `clearFor`, `worseFor` and `staleAfter` are Go durations: `30s`, `5m`, `2h`, `1h30m`. A condition has to hold continuously for the whole duration; one sample that breaks it restarts the clock.

The hold clocks live in memory. After a restart a condition has to hold again for its full duration, which delays a raise but never duplicates one.

## Worse

A threshold rule can have a second, higher condition, `worse`, with its own `worseFor` (default: `raiseFor`). When a warning issue's worse condition holds, the issue becomes critical and a `worse` event is sent, which pages again by default.

## Staleness

Every item has a time after which it counts as stale. The default is the global `stale_after` (5 min); a rule can set its own `staleAfter`. A stale item satisfies neither condition, so it neither raises nor clears a threshold issue. A node with nothing received for `stale_after` shows as stale, which the availability rule treats like down.

## Severity, routing and tracking

| Field | Values |
|---|---|
| `severity` | `warning` (default for threshold) or `critical` (default for availability) |
| `routes` | Per event kind, the channel ids that get it. Kinds left out use each channel's defaults. See [Channels](../../admin-guide/channels/) |
| `track` | `lasting` (default), `always` or `never`: which issues get a vault issue note. See [Issue notes in the vault](../issue-notes/) |
| `gate` | How the [notification gate](../../admin-guide/notification-gate/) treats the rule's events: `ai` (default, the AI decides whether to page), `always` (page without asking) or `never` (hold without asking). The rule editor shows it as "AI decides", "Always page" and "Never page" |
| `enabled` | Switch a rule off without deleting it |

## On the screen

The Rules list orders enabled rules first, critical before warning, then by name. Each row says what the rule watches, its raise and clear levels with their durations, its severity, how many items it matches now, and its switch. Selecting a row opens the editor beside it. See [Folders and filters](../folders-and-filters/) for the folders, search, saved views and attention strip. Field errors from the server appear under the field they name. Delete asks for confirmation in the editor footer.

Not built yet: exclusions.

## Limits per node

A rule can give one node, or one item on a node, its own limits. An override sets only the fields it names (raise, clear, worse and their durations); the rest follow the rule. Evaluation uses the item's override first, then the node's, then the rule. An item's override does not inherit from the node's: a field it leaves out follows the rule. An open issue continues under the new limits. If a change of the raise limit of a rule or an override means the raise condition no longer holds on the item's current value, the issue resolves at once with a `recovered` event and the reason "rule changed" and does not wait for the clear level; an item with no current value stays open, and a change of the clear level, a duration or the severity alone never resolves an issue.

Most overrides are made on the issue page (see [Issues](../issues/)). The Rules screen shows them: a row says "2 nodes with their own limits", and the editor has a "Per-node limits" list with the node, the item key when set, the fields that differ ("raise > 95 (rule > 90)"), who set it and when. An override whose node the rule no longer selects is marked "node not selected" and has no effect until the node is selected again. Edit opens the issue page of that node when the rule has an open issue there, else a small form; Remove asks first, then the node follows the rule again. Changing the rule so that an override would no longer hold is refused until the override is changed or removed.

## When a rule changes

Saving a change to a rule re-checks its open issues at once. An issue ends at once with a `recovered` event, the same kind as a normal recovery, so channels that take `recovered` receive it and the vault note is updated as for a recovery. The reason is "rule changed" when the new raise condition no longer holds on the item's current value, whether the rule or one node's own limit changed. It also ends, with the reasons "rule deleted", "rule disabled" and "rule no longer applies to <node>", when the rule is deleted or switched off, or when a new selector no longer takes its node or item. The event names the person who saved the change. An item with no current value stays open, and changing only the clear level, a duration or the severity closes nothing. An ended item opens a new issue only after the new raise condition has held for its full duration.

## Muting a rule

A rule has a **Mute until...** button in the Rules list and in its editor. The choices are 10 min, 30 min, 1 h, 5 h, 1 day, 1 week, until tomorrow 08:00 or a date and time you pick, in your browser's time zone. While a rule is muted:

- It keeps evaluating, and opens, updates and closes issues as usual, so history and replay stay complete
- Telegram and webhook channels get none of its events. MQTT and the vault note still get every one
- What a person does on an issue (a decision, a comment, a triage request) still goes out
- The stack light lamp for its issues stays lit but does not blink

When the mute ends, or you unmute early, each paging channel gets one message per issue of the rule that is still open, with the issue's link, saying it was muted. Issues that closed during the mute are not listed, and nothing is sent when none is open. Over the API this is `PATCH /api/rules/{id}` with `mutedUntil`; see [Rules and issues API](../../api-reference/rules-issues/).
