---
title: Rule engine
description: Evaluation, hold clocks, the issue lifecycle and reminders.
---

The engine turns the state into issues. It lives in `internal/engine`.

## When it runs

- On every change to the state (a new value, an availability change)
- On a 15 s tick, so durations, staleness, snooze ends and reminders fire without new data
- After a rule is created, changed, switched or deleted

Each evaluation runs every enabled rule over the nodes and items its selector matches, in rule id order.

## Signals

For each fingerprint (rule, node, item key) a rule produces a signal:

| Rule type | Raise signal | Clear signal | Worse signal |
|---|---|---|---|
| threshold | `raise` holds on the item's value | `clear` holds | `worse` holds |
| availability | The node is `down` or `stale` | The node is `up` | none |

A stale item gives neither a raise nor a clear signal, so a threshold issue neither opens nor closes on data that stopped arriving. Staleness of the host itself is the availability rule's job.

## Hold clocks

Each fingerprint has clocks: since when the raise signal holds, since when the clear signal holds, since when the worse signal holds. A clock starts when its signal turns true and resets when it turns false. An action fires when its clock reaches the rule's duration:

| Clock reaches | Action |
|---|---|
| `raiseFor`, no active issue | The raise is due. It opens an issue, after the settle window if the node has failure-passing ancestors (see [Root-cause folding](../folding/)) |
| `worseFor`, warning issue | Severity becomes critical, `worse` event |
| `clearFor`, active issue | `recovered` event, issue resolved |

The clocks live in memory. After a restart every condition has to hold again for its full duration: a raise can be delayed, never duplicated, because the open issues themselves are loaded from the database.

## Issue lifecycle

```
           raise held           clear held
  (none) ──────────────► open ─────────────► resolved
                          │  ▲
             snooze/ignore│  │unsnooze, snooze ends
                          ▼  │
                    snoozed / ignored ──── clear held ──► resolved
```

- One active issue per fingerprint. An ignored or snoozed issue still holds its fingerprint
- A snooze ends at its time with a `decision` event "Snooze ended"
- An open issue gets a `reminder` event every 24 h with its age
- An issue whose rule is deleted or switched off, or no longer selects its node or item, resolves with a `recovered` event that gives the reason ("rule deleted", "rule disabled"). See [Rules](../../user-guide/rules/#when-a-rule-changes)
- A node forgotten through `DELETE /api/nodes/{id}` closes its issues with a `closed` event

## Notifying

After an evaluation that changed something, the engine notifies its subscribers: the outbox, which looks for new events to deliver, and the API, which sends a `change` on the server-sent events stream.

## Seeded rules

On first start, with an empty rules table, six base rules are inserted: Disk usage, Memory usage, Failed systemd units, RAID failed devices, Machine unreachable and Check down, the last one switched off. Each further rule set (containers, integrations, webhooks, UniFi, disk health, the storage layout, SMART reviews, the kernel log) is seeded once per database under its own meta key, also into a database seeded before the set existed, without touching other rules. Deleting a seeded rule is permanent. See [First sign-in](../../getting-started/first-sign-in/).

## Testing approach

Engine tests use a fake clock and advance it through each wait: raise and clear durations, the settle window, reminders. They never disable a wait to test its outcome. See [Tests](../../development/tests/).
