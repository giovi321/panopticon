---
title: What Panopticon is
description: The issue Panopticon solves, its parts, and what it leaves to other tools.
---

Panopticon is a single service that holds the current state of a homelab, decides what counts as an issue, and tells you about it once.

![The Status screen: fleet table, gauges and open issues on one dashboard](/panopticon/screenshots/status.png)

## The issue it solves

In a typical homelab, thresholds are spread across Home Assistant automations, workflow tools and host scripts. Each alerts on its own, with no shared idea of dependencies: when a hypervisor goes down, every VM on it alerts too. There is also no single screen to list open alerts, silence one for two hours, or keep a conversation about it.

Panopticon puts the limits, the dependencies and the decisions in one place:

- Limits and hysteresis are rules, edited on one screen
- Dependencies come from a map: a link from a VM to its host means the VM depends on the host
- Each issue is a thread with its events, decisions and replies

## Parts

| Part | What it does |
|---|---|
| Ingest | MQTT from server-status, `POST /api/ingest` with a bearer token per sender, own probes |
| State | One current value per item (for example `host1 / fs_usage/root`), node availability, staleness |
| Rule engine | Raise, clear and worse conditions with hold durations; one open issue per rule, node and item |
| Map | Nodes and typed links; failure-passing links decide which issues fold into which |
| Channels | Telegram, MQTT, webhook and vault issue notes, fed by a delivery outbox |
| Web UI | Status, Map, Checks, Storage, Rules, Issues, Maintenance and Settings screens, embedded in the binary |

## server-status, the agent

[server-status](https://giovi321.github.io/server-status/) is the agent that feeds Panopticon. It runs on each host and publishes status, a manifest (what the host is and what it runs on), containers, disks and the storage layout over MQTT. Panopticon reads them from the broker directly; nothing sits in between. Documentation, installation and the list of sensors are on the [server-status site](https://giovi321.github.io/server-status/) and in its [repository](https://github.com/giovi321/server-status).

Minimum versions:

| Feature | server-status |
|---|---|
| Container inventory | v1.3.0 |
| SMART self-test results in disk health | v1.4.0 |
| Storage layout view (the Storage screen) | v1.5.0 (v1.5.1 drops pseudo mounts) |
| Agent config on Settings > Agents | v1.6.0 |
| SMART self-test schedule and Run now | v1.7.0 |
| Kernel log disk rules | v1.8.0 |

Any other sender can use [`POST /api/ingest`](../../api-reference/ingest-health/) instead.

## What it does not do

- It keeps no long-term metric history. Its own history holds item values for 7 days by default (`history.retention`), for rule tests and charts. Keep long-term history in Home Assistant, Prometheus or whatever you use today
- It does not collect logs
- It does not install agents. Use [server-status](https://giovi321.github.io/server-status/) or any MQTT or HTTP sender

## Vocabulary

| Term | Meaning |
|---|---|
| Node | Anything on the map: site, host, VM, container, service, device or network |
| Item | One measured value on a node, keyed by a path such as `fs_usage/root` |
| Rule | A selector plus raise and clear conditions with durations |
| Issue | An open condition, identified by its fingerprint: rule, node and item key |
| Root, children | The node whose failure caused an issue, and the nodes folded into it |
| Thread | The events of an issue: raised, worse, decisions, folded in, recovered |
| Channel | An output that receives issue events |
| Decision | Snooze, ignore or unsnooze, set in the UI, the API or an issue note |

## A first look

An issue is a thread: events, decisions, folded nodes, deliveries and the triage agent's answer.

![An issue page with its thread, an agent answer and the vault note](/panopticon/screenshots/issue.png)

The map shows why a node is marked, and lets you put it on hold.

![The map with a node on hold and its open issue in the side panel](/panopticon/screenshots/map-hold.png)

## What is built

Built and in use: ingest, state, rules, the map with root-cause folding and node holds, own probes (TCP, HTTP with a JSON field assertion, TLS and DNS) on the Checks screen, folders, filters and saved views on the Checks and Rules screens, channels, the notification gate, vault issue notes with numbers, the Issues screen, agent triage with the homelab docs as context, SMART reviews and self-tests, maintenance windows, a nightly database snapshot, metrics about Panopticon itself, integrations, Docker containers, the Status dashboard with several pages, disk health scores, the Storage screen and an MCP server.
