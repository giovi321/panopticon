---
title: Webhook ingest
description: Send values to Panopticon over HTTP with a bearer token per sender.
---

`POST /api/ingest` takes values from anything that can make an HTTP request: workflow tools, log alerting, cron jobs, a systemd `OnFailure=` handler. Each sender has its own bearer token, so a leaked token can be replaced without touching the others.

## Set up a sender

1. Generate a token of at least 16 characters, for example `openssl rand -hex 32`, and put it in `.env`:

   ```sh
   PANOPTICON_INT_TOKEN_BACKUP=3f0c...
   ```

2. Add the sender in Settings > General > Ingest senders: name `backup`, token `env:PANOPTICON_INT_TOKEN_BACKUP` (or enter the token there to store it sealed)

3. Restart once if you put the token in `.env`. Items from this sender get the source `webhook:backup`.

Without any sender configured, the endpoint answers `404`.

## Send a value

```sh
curl -X POST https://panopticon.example.com/api/ingest \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"node": "host1", "key": "backup/age_hours", "value": 26, "unit": "h", "name": "Backup age"}'
```

Answer: `202 {"accepted":1}`.

## Body

One object, or an array of 1 to 1000 objects. The body is at most 1 MiB.

| Field | Required | Meaning |
|---|---|---|
| `node` | yes | Node id, 1 to 200 characters, no spaces or slashes. Created if it does not exist |
| `key` | yes | Item key, 1 to 200 characters, no spaces; slashes allowed (`backup/age_hours`) |
| `value` | yes | A number, `true`/`false`, or a string |
| `unit` | no | Unit shown next to the value |
| `name` | no | Display name of the item |
| `at` | no | RFC 3339 time of the observation; not more than 5 minutes in the future. Default: now |
| `kind` | no | Only `delivery_failure`: the value reports a failed delivery, see below |
| `status` | no | With `kind: delivery_failure`: the HTTP status of the failed delivery, `0` for no answer (HTTP 000) |
| `nodes` | no | A list of up to 32 node ids the alert names, see below |

`kind` and `nodes` are set by every entry: an entry without them clears them on the item.

A node created by the webhook has origin `reported` and an empty kind until you set one on the map. Give it a kind (for example `service`) so the right rules select it: the seeded "Machine unreachable" rule selects kinds `host` and `vm` only.

## Delivery failures and the boot grace

A sender that could not deliver something (the probe's "could not deliver to n8n", a spooled `OnFailure=` post) reports it as an item marked `kind: delivery_failure`, for example `true` while failing and `false` once delivered:

```json
{"node": "orion", "key": "delivery/panopticon", "value": true, "kind": "delivery_failure", "status": 503}
```

With status `0`, `502`, `503` or `504`, or no status, the item is marked `class: delivery_failure` (shown on `GET /api/items`). A rule's raise on such an item waits out the boot grace: for `boot_grace` (default 300 s) after the item's node, or any node it depends on through failure-passing links, came back. A node comes back when its state turns up after being down or stale, or when its `uptime` item drops (the boot time is then the time of the value minus the uptime in seconds). After the grace the issue opens if the raise still holds, with "Held by the boot grace of ..." in the raised event; if the value cleared meanwhile, nothing opens. Status `403`, `404` and every other status are configuration faults: the item is not marked and pages at once.

The same grace holds availability raises of nodes that depend on the node that came back: a VM still booting after its hypervisor. A VM that was folded into its hypervisor's issue and is still down when that issue recovers gets an `unfolded` event saying it is held, and opens its own issue when the grace ends.

## Mixed alerts

An entry with `nodes` is an alert that names those nodes. For folding, the named nodes replace the item's own node:

- every named node is down (an open availability issue on it or on a failure-passing ancestor): the raise folds into the first named node's issue
- some are down: it opens at once, not folded, with "Mixed alert: X down, not folded because Y is not" in the raised event
- none is down: it waits the settle window, longer while a named node is going down, then opens

```json
{"node": "n8n", "key": "check/http-proxied", "value": true, "nodes": ["pike", "marlin"]}
```

## Errors

| Status | When |
|---|---|
| `400` | Not JSON, no entries or more than 1000, or an entry is invalid. The message names the entry: `entry 3: value is required` |
| `401` | Missing or unknown bearer token |
| `413` | Body larger than 1 MiB |

The whole request is refused if one entry is invalid; nothing is half-applied.

## Writing rules for webhook values

Webhook values go through the same rule engine as MQTT values. For a backup that should run every day:

```json
{
  "name": "Backup too old",
  "type": "threshold",
  "selector": {"node": "*", "key": "backup/age_hours"},
  "raise": "[VALUE] > 30",
  "raiseFor": "0s",
  "clear": "[VALUE] < 26",
  "clearFor": "0s",
  "staleAfter": "36h",
  "severity": "warning",
  "enabled": true
}
```

Set `staleAfter` on rules for values that arrive rarely, or the global `stale_after` (5 min) makes them stale between sends.
