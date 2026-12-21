---
title: Delivery outbox
description: How issue events become deliveries, and how they are retried and ordered.
---

The outbox sits between the engine and the channels. It makes delivery durable: an event that cannot be sent now is sent later, and a slow channel never holds up the engine or another channel.

## From event to delivery

1. The engine writes an issue event to SQLite and notifies the outbox
2. The outbox reads events it has not routed yet and, for each one, works out the channels:
   - a kind the rule lists in `routes` goes to exactly the channels named there
   - any other kind goes to every channel whose `events` includes it (or `all`)
   - disabled channels get nothing
   - the vault gets only tracked issues; Telegram gets only decisions, recovery and close while the issue is snoozed or ignored
3. It stores one delivery per channel, status `pending`. For a paging channel the [notification gate](../../admin-guide/notification-gate/) can step in first (see "Gated and held deliveries")

Events from before the outbox first ran are not sent, so upgrading an existing database does not replay history.

When an issue becomes tracked (open 1 h, critical, or recurring), the vault gets a delivery of kind `tracked` that creates its note.

## Workers

Each channel has one worker. It takes that channel's pending deliveries that are due and sends them through the channel's `Send`. A delivery carries the issue as it is now, the event, the rule name and a link built from `public_url`.

- **Order.** A delivery waits for the older deliveries of the same issue on the same channel, so a thread keeps its order on every channel. Older deliveries that are `pending` or `gated` block; `held`, `capped`, `flooded` and `covered` ones do not
- **Isolation.** A failing channel only delays its own deliveries

## Gated and held deliveries

With `gate.enabled` on, a delivery to a paging channel whose event kind is judged (`gate.kinds`) is stored with status `gated` and a deadline instead of `pending`. Vault and MQTT deliveries are never gated, and a notice never is.

| Status | Meaning |
|---|---|
| `gated` | Waiting for the gate's decision. Workers skip it. It ends as `pending` or `held` |
| `held` | The gate decided not to page. Workers never send it. It becomes `pending` or `superseded` only through a release: a late review, the maximum hold, a `missed` verdict or the "Page me" button |
| `superseded` | Released together with another held delivery of the same issue on the same channel, which carries the page. Final: never sent, no longer held, and it blocks nothing |

The decision is stored in `gate_decisions`, and the delivery points to it. A decision that pages moves the delivery to `pending` with its next attempt at once. Two guarantees do not depend on the gate service:

- At the start of every dispatch pass, before it decides new events, the outbox moves each `gated` delivery whose deadline has passed to `pending`, with a stored decision of source `fail-open`. A dead gate worker therefore delays a page by at most the gate timeout (150 s; 60 s for availability rules)
- The update that applies a decision is conditional on the row still being `gated`, so a decision that arrives after the release changes nothing

A better, recovered or closed event of an issue with a gated raise waits as `gated` too, up to 15 s past the raise's deadline, so the worker can settle it from the raise's decision: silent when the issue was only ever held, paged otherwise. The event kind `gate_hold` is the thread text "Held: <reason>"; a vault or MQTT channel can list it in its `events`, and it never goes to a paging channel.

A release pages an issue once per channel: of the deliveries it releases, the newest of each issue on each channel whose kind is judged (raised, worse, reminder, unfolded), or the newest when there is none, goes `pending` and the others go `superseded`. Every hold still gets its own release decision that supersedes it.

## Burst cap

Just before a worker sends a delivery to a paging channel, the [burst cap](../../admin-guide/notification-gate/#burst-cap) checks it. Every path that ends in a `pending` row (dispatch with the gate off, an AI notify, the fail-open release, the late review, the maximum hold) meets it there; a release by the owner (a decision of source `released`) does not.

| Status | Meaning |
|---|---|
| `capped` | Over the burst cap of its rule and node on the channel. Workers skip it; it waits for the follow-up notice at the end of the window and then becomes `covered` |
| `covered` | Final: listed in another page (`covered_by` names that delivery) or in a follow-up notice (`covered_notice`), or the recovery of an issue that was only listed. Never sent on its own |

The count reads the sent deliveries of the channel (`done_ms` inside the window), so it needs no state in memory and survives a restart. The page that takes the last place of the window lists the pending deliveries of the same rule and node and, once it is sent, marks them `covered`; a send that fails covers nothing. The follow-up notices (kind `burst_summary`) are queued in the dispatch pass, next to the digests. A `capped` or `covered` row is never sent by an older version of Panopticon: after a downgrade such rows stay in the issue's delivery history unsent.

## Flood guard

After the burst cap lets a delivery through, the [flood guard](../../admin-guide/notification-gate/#flood-guard) checks it on a paging channel: when the channel has sent `gate.flood.max_per_hour` pages in the current clock hour (in `digest.timezone`), the delivery becomes `flooded` with `next_ms` at the hour's end and is not sent. A release of source `released` and the recovery of an issue paged on its own on the channel are never flooded. The count reads the sent deliveries of the channel with `done_ms` in the hour, of the kinds a maintenance window holds, the owner's releases included, leaving out the recoveries of issues that had a page of a judged kind (`raised`, `worse`, `reminder`, `unfolded`) sent on the channel, plus the `burst_summary` notices created for the channel in the hour. Nothing is kept in memory.

| Status | Meaning |
|---|---|
| `flooded` | Over the flood ceiling of its channel. Workers skip it; at the hour's end it is listed in the `flood_summary` notice and becomes `covered` (`covered_notice`) |

The first delivery flooded in an hour queues a `flood_tripped` notice to the channel (ref `flood:<channel>:<hour start>`, so once per hour), sent by the same worker run after the pages before it. The dispatch pass queues the `flood_summary` notices after the burst follow-ups; a burst follow-up due while its channel is over the ceiling moves its `capped` rows to `flooded` instead. A `flooded` row is never sent by an older version of Panopticon.

`GET /api/channels/{id}/deliveries` counts `gated`, `held`, `superseded`, `capped`, `covered` and `flooded`, and `panopticon_gate_gated` and `panopticon_gate_held_open` are in the metrics.

## Retries

| Setting | Default |
|---|---|
| `outbox.backoff_base` | 30 s |
| `outbox.backoff_max` | 30 min |
| `outbox.max_attempts` | 20 |

After a failure the next attempt waits `backoff_base`, then doubles each time up to `backoff_max`: 30 s, 1 min, 2 min, 4 min and so on. After `max_attempts` the delivery is `failed`. Some errors fail at once, for example a `400` from Telegram, because retrying cannot help.

Every attempt is stored with its time, result and error, and shown by `GET /api/issues/{ref}/deliveries` and on the issue page.

## The vault channel

The vault channel (`internal/tracker`) is a channel like the others for sending, with two extras:

- It writes into a folder shared with an editor, so it re-reads a note before each write, only appends, and takes note numbers under a lock file
- It reads notes back every `vault.poll_every` and after each write, turning reply lines into decisions. Consumed lines are stored by hash and occurrence so each applies once

If the folder is missing or not writable, vault deliveries stay pending and retry; `GET /api/health` shows `"vault": "unavailable"`.
