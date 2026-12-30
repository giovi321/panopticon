---
title: Channels and deliveries
description: Listing and testing channels, and the deliveries of an issue.
---

Channels are saved in Settings > Channels (`PUT /api/config/channels`). The API lists and tests them. See [Channels](../../admin-guide/channels/) for the types and their settings.

## GET /api/channels

The configured channels. Settings ending in `_env` are left out. The value of a key that names a token, secret, password, key, auth or credential becomes `(hidden)`; a password in a URL and the values of URL query parameters become `xxxxx`. URLs in error messages are masked the same way.

```json
[
  {"id": "telegram", "type": "telegram", "enabled": false, "events": ["raised", "worse"], "trackedOnly": false, "source": "db",
   "settings": {"chat_id": "-1001234567890"}},
  {"id": "mqtt", "type": "mqtt", "enabled": true, "events": ["all"], "trackedOnly": false, "source": "db", "settings": {"prefix": "homelab", "broker": ""}},
  {"id": "vault", "type": "vault", "enabled": true, "events": ["all"], "trackedOnly": true, "source": "db", "settings": {}, "status": "ok"}
]
```

`source` is always `db`. `trackedOnly` is true for the vault, which gets only tracked issues. `status` is set only for the vault: `ok` or `unavailable`.

## GET /api/channels/events

The event names a channel's `events` list accepts, each as `{"name", "label"}`. `all` comes first, then every routable kind and the kinds only the vault and MQTT channels get. Viewers can read it.

```json
[{"name": "all", "label": "Every event"}, {"name": "raised", "label": "Raised"}, {"name": "worse", "label": "Got worse"}]
```

## POST /api/channels/{id}/test

Sends a test message through the channel at once, enabled or not. Nothing is stored.

| Answer | When |
|---|---|
| `200 {"ok": true}` | Sent |
| `502 {"ok": false, "error": "..."}` | The channel failed |
| `404` | Unknown channel id |

For the vault it only checks that the issues directory is writable; it writes no note.

## GET /api/channels/{id}/deliveries

A channel's outbox: counts per status over everything on record, when the oldest pending message was queued, and the newest messages, newest first. Messages are an issue's deliveries (`source: "issue"`) and the maintenance and digest notices (`source: "notice"`, no `issueId`). `limit` is 0 to 200, default 20; `limit=0` returns only the counts. `400` for another limit, `404` for an unknown channel.

```json
{
  "channel": "telegram",
  "counts": {"pending": 1, "sent": 57, "failed": 0},
  "oldestPending": "2026-12-07T10:02:00Z",
  "deliveries": [
    {"id": 7, "source": "issue", "issueId": 42, "title": "host1 unreachable", "kind": "raised", "status": "pending",
     "attempts": 2, "created": "2026-12-07T10:02:00Z", "nextAt": "2026-12-07T10:03:30Z", "lastError": "telegram: 502 Bad Gateway: "},
    {"id": 3, "source": "notice", "title": "Daily digest: Disk usage", "kind": "digest", "status": "sent",
     "attempts": 1, "created": "2026-12-07T07:00:00Z", "done": "2026-12-07T07:00:01Z"}
  ]
}
```

`attempts` is a count here; `GET /api/issues/{ref}/deliveries` lists each attempt. `title` is the issue's title or the notice's.

`counts` also has `gated`, `held` and `superseded` (notification gate), `capped` and `covered` (burst cap) and `flooded` (flood guard). A follow-up of the burst cap is a notice of kind `burst_summary`; the flood guard sends notices of kinds `flood_tripped` (the ceiling is reached) and `flood_summary` (the pages it held in the hour).

With `-demo` and no channel in the config, `GET /api/channels`, this endpoint and the test send answer from sample channels (the `n8n` webhook fails its test, the others pass), and `GET /api/triage` shows sample targets.

## GET /api/issues/{ref}/deliveries

Every delivery of an issue, with its attempts.

```json
[
  {
    "id": 7,
    "eventId": 41,
    "channel": "telegram",
    "kind": "raised",
    "status": "pending",
    "attempts": [{"at": "2026-12-07T10:02:00Z", "ok": false, "error": "telegram: 502 Bad Gateway"}],
    "created": "2026-12-07T10:02:00Z",
    "nextAt": "2026-12-07T10:02:30Z",
    "lastError": "telegram: 502 Bad Gateway"
  }
]
```

| Field | Meaning |
|---|---|
| `status` | `pending`, `sent` or `failed`; on a paging channel also `gated`, `held`, `superseded` (notification gate), `capped` (over the burst cap, waiting for the follow-up at the end of the window), `flooded` (over the flood guard's ceiling, waiting for the hour's summary) or `covered` (listed in another page, a follow-up or a flood summary, never sent on its own) |
| `kind` | The event kind, or `tracked` for the delivery that starts a vault note |
| `nextAt` | Next attempt, while pending |
| `done` | When it was sent or gave up |
| `lastError` | The last attempt's error, left out when there is none |
| `gateUntil` | On a `gated` row, when the outbox pages it if the gate has not decided |
| `gateDecisionId`, `gateReason`, `gateSource` | On a row the [notification gate](https://github.com/giovi321/panopticon/blob/main/docs/API.md#notification-gate) decided |
| `attempts` | Every attempt with its time, result and error |

`404` when the issue does not exist.

## Outgoing payloads

The MQTT and webhook channels send the same JSON for an event:

```json
{
  "delivery": 7,
  "kind": "raised",
  "event": {"id": 41, "at": "2026-12-07T10:02:00Z", "kind": "raised", "who": "core", "text": "host1 is down"},
  "issue": {
    "id": 42, "title": "host1 unreachable", "severity": "critical", "state": "open",
    "node": "host1", "root": "host1", "rule": "Host unreachable", "children": [],
    "opened": "2026-12-07T10:02:00Z", "link": "https://panopticon.example.com/#/issues/L42"
  }
}
```

The `issue` part alone is the retained MQTT message on `<prefix>/issues/<id>`. Optional issue fields: `itemKey`, `resolved`, `snoozedUntil`.

A webhook page that stands for other pages of the same rule on the same node under the [burst cap](../../admin-guide/notification-gate/#burst-cap) carries `"burst": {"more": 4, "issues": [{"ref": "L43", "title": "host1 core 1 temperature"}]}`: `more` counts them, `issues` names up to ten. The field is left out otherwise.

Webhook headers: `X-Panopticon-Signature: sha256=<hex HMAC-SHA256 of the body>`, `X-Panopticon-Event: <kind>`, `X-Panopticon-Delivery: <id>`.

A receiver can check the signature like this (Python):

```python
import hmac, hashlib

def valid(secret: bytes, body: bytes, header: str) -> bool:
    want = "sha256=" + hmac.new(secret, body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(want, header)
```
