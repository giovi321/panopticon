---
title: Ingest and health
description: POST /api/ingest, GET /api/health, GET /api/about, and the state endpoints.
---

## POST /api/ingest

Open to senders with a bearer token, no session needed. Configure senders under `ingest.senders`; without any, the endpoint answers `404`.

```http
POST /api/ingest
Authorization: Bearer <token>
Content-Type: application/json

[
  {"node": "host1", "key": "backup/age_hours", "value": 26, "unit": "h", "name": "Backup age"},
  {"node": "host1", "key": "backup/ok", "value": true, "at": "2026-12-07T10:00:00Z"}
]
```

One object or an array of 1 to 1000, at most 1 MiB.

| Field | Required | Rule |
|---|---|---|
| `node` | yes | 1 to 200 characters, no spaces or slashes |
| `key` | yes | 1 to 200 characters, no spaces |
| `value` | yes | Number, `true`/`false`, or string |
| `unit`, `name` | no | Item metadata |
| `at` | no | RFC 3339, not more than 5 minutes in the future |

`202 {"accepted": 2}`. `400` names the bad entry (`entry 1: value is required`), `401` for a missing or unknown token, `413` over 1 MiB. One bad entry refuses the whole request. See [Webhook ingest](../../admin-guide/webhook-ingest/).

## GET /api/health

Open, no session needed. Meant for an external watchdog and the container health check.

```json
{
  "status": "ok",
  "version": "sha-4c0dca9",
  "mode": "live",
  "database": "ok",
  "mqtt": "connected",
  "mqttBrokers": [{"id": "mqtt", "name": "MQTT broker", "default": true, "status": "connected"}],
  "lastIngestAgeSeconds": 4.2,
  "vault": "ok",
  "ingestAgeSeconds": {"mqtt": 4.2, "webhook": 38.0, "probe": 11.5},
  "outboxPending": 0,
  "lastSnapshotAt": "2026-12-07T02:00:03Z",
  "triage": [{"name": "claudecode", "state": "ok"}]
}
```

| Field | Values |
|---|---|
| `status` | `ok`, or `degraded` when the database does not answer within 2 s. Degraded answers `503` |
| `version` | Build version |
| `mode` | `live` or `demo` |
| `database` | `ok`, or the error |
| `mqtt` | `connected` when every enabled MQTT broker integration is connected, `disconnected` when any is not, `off` when there is none |
| `mqttBrokers` | One entry per MQTT broker instance: `id`, `name`, `default` and `status` (`connected`, `disconnected` or `disabled`). Left out when there are none. A disabled broker does not count against `mqtt` |
| `lastIngestAgeSeconds` | Seconds since the last value from any source; `null` before the first |
| `vault` | `ok` or `unavailable`; left out without a vault channel. An unavailable vault does not make the status degraded |
| `ingestAgeSeconds` | Seconds since the last value per ingest path: `mqtt`, `webhook`, `probe`. Never per host. `null` for a configured path that has not reported |
| `outboxPending` | Pending deliveries and notices, retries included |
| `outboxOldestPendingSeconds` | Age of the oldest pending one; left out when nothing is pending |
| `lastSnapshotAt`, `lastSnapshotError` | Time (RFC 3339) and error of the last database snapshot; left out when unknown or successful, and when snapshots are off (`storage.snapshot.keep: 0`) |
| `triage` | Per target `name` and `state`: `ok`, `unavailable` (last run failed) or `untested`. No addresses or keys |

A watchdog should alert both on a non-200 answer and on a `lastIngestAgeSeconds` that is too old (for example over 600), so a running but deaf Panopticon is noticed too. The new fields never change `status`; use `outboxOldestPendingSeconds`, `lastSnapshotAt` and `triage` for further watchdog checks.

## GET /api/about

Behind the sign-in. The build and storage details of this server, shown in Settings under About. They are not in `GET /api/health`, which is open and carries no host details.

```json
{
  "version": "sha-a8b6664",
  "commit": "a8b66640c3f1d0e2b4a5968776655443322110ff",
  "buildDate": "2026-12-08T10:00:00Z",
  "mode": "live",
  "startedAt": "2026-12-08T10:05:12Z",
  "uptimeSeconds": 5400,
  "databaseBytes": 50541363,
  "walBytes": 3250176,
  "snapshots": true,
  "lastSnapshotAt": "2026-12-08T02:00:03Z",
  "nextSnapshotAt": "2026-12-09T02:00:00Z"
}
```

| Field | Values |
|---|---|
| `version` | Build version, `dev` for a local build without ldflags |
| `commit` | Full commit hash; from the VCS stamp of `go build` when not set at build time, else `unknown` |
| `buildDate` | Build time (RFC 3339); from the VCS commit time when not set at build time, else `unknown` |
| `mode` | `live` or `demo` |
| `startedAt`, `uptimeSeconds` | When this process started, and seconds since |
| `databaseBytes`, `walBytes` | Size of the database file and its write-ahead log; left out when unreadable, with the error in `databaseError` |
| `snapshots` | `false` when nightly snapshots are off; the snapshot fields are then left out |
| `lastSnapshotAt`, `lastSnapshotError` | Time and error of the last snapshot since this start |
| `nextSnapshotAt` | The next scheduled snapshot |

## GET /metrics

The same values as gauges in the Prometheus text format. It sits behind the sign-in: a session, basic auth, or the bearer token of an `ingest.senders` entry (which opens this endpoint and the maintenance switch only).

```
# TYPE panopticon_ingest_age_seconds gauge
panopticon_ingest_age_seconds{source="mqtt"} 4.2
panopticon_outbox_pending 0
panopticon_outbox_oldest_pending_age_seconds 0
panopticon_last_snapshot_timestamp_seconds 1796608803
panopticon_open_issues 2
panopticon_informational_issues 1
panopticon_gate_fail_open 0
panopticon_gate_gated 0
panopticon_gate_held_open 1
panopticon_triage_target_up{target="claudecode"} 1
panopticon_mqtt_connected 1
panopticon_mqtt_broker_connected{broker="mqtt"} 1
panopticon_database_up 1
panopticon_build_info{version="sha-4c0dca9"} 1
```

A metric whose value is unknown (no snapshot yet, a path that never reported, MQTT off) is left out rather than set to 0. `panopticon_open_issues` leaves out issues of informational rules, which `panopticon_informational_issues` counts. The three `panopticon_gate_*` gauges count decisions that paged because the gate failed or ran out of time or budget, deliveries waiting for the gate, and unresolved issues whose newest gate decision is a hold. `panopticon_triage_target_up` is 0 only after a failed run; a target that never ran counts as 1.

Scrape config:

```yaml
scrape_configs:
  - job_name: panopticon
    authorization:
      credentials_file: /etc/prometheus/panopticon-token
    static_configs:
      - targets: ["panopticon.<domain>"]
    scheme: https
```

## State

### GET /api/hosts

The Status screen's host list: nodes of kind `host` that a source reports, or that have at least one item from a source other than the probes.

```json
[
  {"id": "host1", "name": "host1", "state": "up", "cpu": 12.5, "mem": 41.0, "disk": 63.2,
   "tempC": 48, "items": 37, "lastSeen": "2026-12-07T10:02:15Z"}
]
```

`cpu`, `mem`, `disk` and `tempC` are `null` when the host does not report them. A row also carries `parent` (the hypervisor, when known), `containers` (`total`, `running`, `unhealthy`, `restarting`, `updates`, on a host with Docker) and `light` (the host's [stack light tower](../stack-light/#tower), while the `hostRows` setting is on). `state` is `up`, `down`, `stale` or `unknown`.

### GET /api/nodes

Every node with its source, availability, origin and map fields (`doc`, `tags`, `address`, `x`, `y`). The map view of nodes, with links and state, is [`GET /api/map`](../map/#get-apimap).

### GET /api/nodes/{id}

One node with its state, its links and its items. The answer is the one the MCP tool `get_node` gives:

```json
{
  "node": {"id": "host1", "name": "host1", "kind": "host", "source": "server-status", "origin": "manual"},
  "state": "up",
  "dependsOn": [{"id": 3, "from": "host1", "to": "switch1", "type": "network_via", "failurePasses": true, "note": "", "origin": "manual"}],
  "dependedOnBy": [],
  "items": [{"node": "host1", "key": "cpu_usage", "name": "CPU usage", "value": "12", "unit": "%", "seen": "2026-12-07T10:02:15Z"}]
}
```

`node` carries all the fields of a row of `GET /api/nodes` (the example is shortened). `dependsOn` lists the links from the node and `dependedOnBy` the links to it. `items` are the last values, with secrets removed. `404` when the node is not on the map. A viewer can read it.

### GET /api/items

Every item with its last value. `?node=<id>` limits it to one node.

```json
[
  {"id": "host1/fs_usage/root", "node": "host1", "key": "fs_usage/root", "name": "Disk usage /",
   "unit": "%", "kind": "number", "source": "server-status", "value": "63.2", "num": 63.2,
   "seen": "2026-12-07T10:02:15Z"}
]
```

`kind` is `number`, `bool` or `text`. `num` is set for numbers and yes/no values (1 or 0). `seen` is left out when the value came from a retained MQTT message and its time is unknown. An item can also carry `attributes` (an object the source publishes next to the value, held in memory), `class` and `nodes` (the nodes an alert names besides its own).

### DELETE /api/nodes/{id}

Forgets a node: removes it, its items and its links, and closes its open issues with a `closed` event. Use it for a host you decommissioned. `204`. If a source reports the node again, it comes back as a new reported node.
