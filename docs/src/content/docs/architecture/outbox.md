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
3. It stores one delivery per channel, status `pending`

Events from before the outbox first ran are not sent, so upgrading an existing database does not replay history.

When an issue becomes tracked (open 1 h, critical, or recurring), the vault gets a delivery of kind `tracked` that creates its note.

## Workers

Each channel has one worker. It takes that channel's pending deliveries that are due and sends them through the channel's `Send`. A delivery carries the issue as it is now, the event, the rule name and a link built from `public_url`.

- **Order.** A delivery waits for the older deliveries of the same issue on the same channel, so a thread keeps its order on every channel
- **Isolation.** A failing channel only delays its own deliveries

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
