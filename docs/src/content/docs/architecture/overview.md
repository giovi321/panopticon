---
title: Data flow
description: How values move from sources through state, rules and issues to channels.
---

Panopticon is one Go process with an embedded web UI and one SQLite database.

```
sources ──► ingest ──► state ──► rule engine ──► issues ──► outbox ──► channels
  MQTT                   │            │              │                   Telegram
  webhook                │            │              │                   MQTT
  probes                 │           map ──► folding │                   webhook
                         │                           │                   vault notes
                         └──────────── API and server-sent events ──► web UI
```

## Sources

| Source | Package | Writes |
|---|---|---|
| MQTT (server-status topic layout) | `internal/ingest` | Items, node availability, node name and parent from discovery |
| `POST /api/ingest` | `internal/ingest` | Items; creates nodes |
| Probes | `internal/probe` | `probe/...` items and node availability for map nodes |

Every source produces observations: node, key, raw value, source and time. A retained MQTT message has no time, so it sets the value without moving the node's last-seen time.

## State

`internal/state` holds every node and item in memory: one last value per item, the node's availability as reported, and its last-seen time. It derives the node state (`up`, `down`, `stale`, `unknown`). Changed nodes and items are flushed to SQLite every 5 seconds and on shutdown, and loaded at start.

`internal/history` keeps a rolling own history of item values (7 days by default, `history.retention`) for rule tests and charts. It is not a long-term metric store.

## Map

`internal/topo` keeps the nodes' map fields and the typed links, validates them (no loops of failure-passing links), and answers one question for the engine: the failure-passing ancestors of a node. It also runs the dependency import.

## Rule engine

`internal/engine` evaluates every enabled rule on each change and on a 15 s tick, so durations and staleness fire without new data. It keeps one issue per fingerprint (rule, node, item key), writes each issue and its events to SQLite, and folds children into root issues. See [Rule engine](../engine/) and [Root-cause folding](../folding/).

## Outbox and channels

`internal/channels` turns each new issue event into one delivery per routed channel, stores it, and runs one worker per channel that sends and retries. `internal/tracker` is the vault channel: it writes issue notes and reads replies back as decisions. See [Delivery outbox](../outbox/).

## API and UI

`internal/api` serves the JSON API, the server-sent events stream and the embedded front end (`internal/webui`, built from `web/`). `internal/auth` wraps everything with sign-in: local accounts, OIDC and environment users over HTTP basic, with server-side sessions. The UI holds one event stream and refetches on each `change` event.

## Storage

SQLite in WAL mode through `modernc.org/sqlite`, so the binary needs no cgo. Migrations are embedded and applied at start:

| Migration | Adds |
|---|---|
| `0001_init` | Nodes and items |
| `0002_rules_problems` | Rules, issues, events |
| `0003_map` | Map fields, links, import keys, folds |
| `0004_channels` | Deliveries, attempts, vault note state |
| `0005_parity` | Maintenance windows, notices, the digest queue |
| `0006_triage` | Agent triage sessions |
| `0009_history` | Own rolling history of item values |
| `0010_stacklight` | Acknowledgement of issues |
| `0011` to `0021` | Rule kind lists, integrations, Docker, dashboards, map node bindings, rule mute, informational rules, push receipts |
| `0022` to `0024` | Dashboard layout versions, the MCP activity log, MCP tokens |
| `0025_node_holds` | Node holds |
| `0026_dashboard_pages` | Several dashboard pages |
| `0027_storage_layouts` | The latest disk layout of each host |
| `0028_issues` | `problems` becomes `issues` |
| `0029_issue_numbers` | Vault issue numbers and their reservations |
| `0030_user_prefs` | Per-user preferences, such as saved views and table columns |
| `0031_rule_overrides` | Per-node limits of a rule |
| `0032` to `0034` | The settings framework with sealed secrets and an audit, list settings, AI targets |
| `0035_accounts` | Local accounts, sessions and the sign-in audit log |
| `0036_smart` | SMART tests and reviews |
| `0037`, `0038` | The notification gate and its burst cap |
| `0039_smart_base_verdict` | The base verdict of a SMART review |
| `0040_disk_retirements` | Disks marked removed |
| `0041_check_results` | Probe check results, hourly rollups and state changes |
| `0042_folders` | Folders and the placement of checks and rules in them |

## Repository layout

```
cmd/panopticon        entry point, flags, subcommands
internal/config       environment, the settings model and the one-time config file import
internal/store        SQLite, migrations
internal/state        in-memory state
internal/ingest       MQTT and webhook
internal/probe        own probes
internal/checks       check results, uptime and pauses for the Checks screen
internal/jsonfield    the JSON field path of http checks
internal/topo         map, links, import
internal/engine       rules, issues, folding, routing, node holds
internal/maint        maintenance windows
internal/triage       agent triage and its toolbox
internal/mcp          MCP server (read tools)
internal/mcpread      MCP read tools on history, checks, folders and the gate
internal/mcptoken     MCP bearer tokens
internal/mcpwrite     MCP write tools
internal/integrations Home Assistant, Proxmox, UniFi, Syncthing, NUT, OpenObserve, REST, MQTT JSON, webhook, MQTT broker, push
internal/docker       containers and compose stacks
internal/disks        disk health score
internal/smartreview  SMART review AI task and its derived items
internal/diskretire   marking a disk removed
internal/disklayout   storage layout per host
internal/dashboard    Status dashboard layouts and card documentation
internal/history      item history and rule tests
internal/channels     channel adapters and outbox
internal/gate         notification gate
internal/ai           AI targets
internal/settings     registry of every setting
internal/storage      nightly database housekeeping and snapshots
internal/tracker      vault issue notes
internal/auth         sign-in: local accounts, OIDC, HTTP basic, sessions
internal/api          HTTP API
internal/webui        embedded front end
web                   front end source (React, Vite, Tailwind CSS, shadcn/ui)
deploy                compose file and example config
docs                  design documents and this site
```
