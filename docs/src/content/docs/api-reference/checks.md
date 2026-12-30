---
title: Checks
description: Endpoints that list probe checks, read their history, test a draft and pause or resume a check.
---

A check is one probe of a node: `tcp`, `http`, `tls` or `dns`. Its ref is `<node>/<id>`, for example `host1/web`. These endpoints read checks, run a draft once and pause them. Creating, editing and deleting a check goes through the `probes.checks` list of `PUT /api/config/probes`.

## Roles and errors

Viewers may send the `GET` requests. `POST` and `DELETE` need an admin. An MCP token does not reach these routes (`401`).

Errors answer `{"error": "..."}`. URLs inside error texts have their passwords and query values masked, here and in the `err` fields of the answers.

| Status | When |
|---|---|
| `400` | a parameter or the body is not valid |
| `403` | a viewer sent a `POST` or a `DELETE` |
| `404` | no such check, or the check to resume is not paused |
| `429` | a test of yours is already running, or more than 10 tests in a minute |
| `500` | the call failed |
| `503` | checks are off on this server |

## Targets

A `target` that is a URL is shown with its password and query values replaced by `xxxxx`, and a user name without a password is replaced too. `host:port` targets are shown as they are. The config list (`GET /api/config`, admin only) holds the target as saved.

## GET /api/checks

Every check: down first, then unknown, up and paused, by node and id within a state. A `state` or `node` that matches nothing answers `[]`.

| Parameter | Meaning |
|---|---|
| `node` | only the checks of this node id |
| `state` | only the checks in this state: `down`, `unknown`, `up` or `paused` |

```json
[
  {
    "ref": "host1/web",
    "node": "host1",
    "nodeName": "host1",
    "id": "web",
    "type": "http",
    "target": "https://files.example.org/status",
    "origin": "config",
    "state": "up",
    "since": "2026-12-07T08:12:00Z",
    "affectsNode": false,
    "expectFailure": false,
    "last": { "t": "2026-12-07T10:00:00Z", "s": "up", "latencyMs": 42 },
    "beats": [{ "t": "2026-12-07T10:00:00Z", "s": "up", "latencyMs": 42 }],
    "uptime": {
      "24h": { "ratio": 0.9993, "counted": 1440 },
      "30d": { "ratio": 0.9991, "counted": 43200 },
      "1y": { "ratio": null, "counted": 0 }
    },
    "rule": "item",
    "ruleName": "Public URL down: web"
  }
]
```

| Field | Meaning |
|---|---|
| `origin` | `config` for a check of the list, `map` for one made from the map |
| `since` | when the check entered its current state, RFC 3339: the newest recorded change into that state. For `up`, a resume counts too, and so does a resume that is the newest change of an `unknown` check. Left out when no such change is found among the recent ones |
| `affectsNode` | whether the check decides the node's availability |
| `expectFailure` | `true` for a check that is healthy only while the target does not answer |
| `paused` | present while paused: `until` (`""` until resumed), `note`, `setBy`, `source`, `setAt` |
| `last` | the newest result; left out before the first one |
| `beats` | the newest 60 results, oldest first. `s` is `up`, `down`, `unknown` (no result), `paused` or `maint` (under a maintenance window or a node hold) |
| `uptime` | share of successful results over 24 h, 30 days and 1 year. `maint` results are not counted. `ratio` is `null` without data |
| `rule` | `item` when an enabled threshold rule watches one of the check's items, `availability` when the check affects the node and an enabled availability rule selects it, else `none`. The items are looked at in this order, and the first one a rule covers decides: `probe/<id>/up`, `latency_ms`, `cert_days` (`tls`), `json_value` (`http` with a `json_path`) |
| `ruleName` | the name of that rule, the one with the lowest id when several apply |

## GET /api/checks/{node}/{id}

One check: the fields of the list, plus `range`, `buckets` and `changes`.

| Parameter | Meaning |
|---|---|
| `range` | `24h` (default), `7d`, `30d` or `1y` |

`buckets` cuts the range into at most 168 equal slices. Each has `at` (its start), `minMs`, `avgMs`, `maxMs` (`null` without results) and `uptime`. `changes` holds the newest 20 state changes.

```json
{
  "ref": "host1/web",
  "state": "up",
  "range": "24h",
  "buckets": [
    { "at": "2026-12-07T09:45:00Z", "minMs": 38, "avgMs": 42, "maxMs": 51, "uptime": { "ratio": 1, "counted": 9 } }
  ],
  "changes": [{ "t": "2026-12-07T08:12:00Z", "state": "up" }]
}
```

The example leaves out the other list fields.

## GET /api/checks/{node}/{id}/changes

State changes, newest first: `[{"t": "2026-12-07T08:10:00Z", "state": "down", "err": "timeout"}]`. `state` is `unknown`, `up`, `down`, `paused` or `resumed`.

| Parameter | Meaning |
|---|---|
| `before` | only changes before this RFC 3339 time |
| `limit` | page size, default and at most 50. A page also holds the rest of its last second, so pass the oldest `t` as the next `before` |

## GET /api/checks/{node}/{id}/beats

The beats of a span, oldest first, at most the newest 2000: `[{"t": "2026-12-07T10:00:00Z", "s": "up", "latencyMs": 42}]`.

| Parameter | Meaning |
|---|---|
| `from` | RFC 3339, included; left out: from the oldest result |
| `to` | RFC 3339, not included; left out: up to the newest |

## POST /api/checks/test

Runs a draft check once and stores nothing. The body is one `probes.checks` row as JSON, with the field names of the config file. Fields left out take the probe defaults. The timeout is capped at 30 s.

```json
{ "id": "web", "node": "host1", "type": "http", "target": "https://files.example.org/status", "timeout": "5s" }
```

A check that ran and failed answers `200` with `ok` false.

```json
{
  "ok": false,
  "err": "status 503, expected 200",
  "latencyMs": 61,
  "detail": { "status": 503, "body": "maintenance" }
}
```

`detail` holds `status`, the first 2 KiB of `body` and, with a `json_path`, `jsonValue` for `http`; `subject`, `issuer` and `notAfter` for `tls`; `answers` for `dns`. For `tls`, `certDays` is the number of days until the certificate expires.

For a draft with `expect_failure`, `ok` and `err` are the [healthy outcome](../../admin-guide/probes/#checks-that-must-not-answer), and `raw` holds the run as it was, with `class` one of `no_answer`, `answered` or `cannot_tell`:

```json
{
  "ok": false,
  "err": "answered: connection opened",
  "latencyMs": 2,
  "raw": { "ok": true, "class": "answered" }
}
```

## POST /api/checks/{node}/{id}/pause

Stops the check until a time or until resumed, resolves the open issues of its items and removes the items.

```json
{ "until": "2026-12-08T09:00:00Z", "note": "moving the server" }
```

`until` is an RFC 3339 time in the future and at most 366 days ahead; `""` or left out means until resumed. `note` is at most 500 characters. Pausing a paused check replaces its end and note. Answers the pause:

```json
{ "until": "2026-12-08T09:00:00Z", "note": "moving the server", "setBy": "alex", "source": "web", "setAt": "2026-12-07T10:00:00Z" }
```

After a `500` the pause may still be stored: `GET /api/checks` shows whether the check is paused.

## DELETE /api/checks/{node}/{id}/pause

Resumes the check. `204` on success, `404` when the check is not paused.
