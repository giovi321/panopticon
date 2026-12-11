---
title: Panopticon
description: A self-hosted monitoring core for one homelab and one operator.
---

Panopticon is a monitoring core for a homelab. One Go service with an embedded web UI and a SQLite database collects host status, applies limits with hysteresis, folds child failures into their root cause using a map of the estate, and sends each issue to the channels you configure.

It is written for one estate and one operator. An issue is a thread you can snooze, ignore or reply to, and a parent failure opens one issue with its children folded in, so the screen shows causes instead of a wall of alerts.

:::caution[Early software]
Panopticon is in active development. Milestones M0 to M7 are built: ingest, state, rules, the map with root-cause folding, own probes, channels, vault issue notes, the Issues screen, agent triage, maintenance windows and parity work, storage and self-metrics. Hardening is not finished.
:::

![The Status screen: fleet table, gauges and open issues on one dashboard](/panopticon/screenshots/status.png)

## What it does

- Reads host metrics from [server-status-go](https://giovi321.github.io/server-status-go/) over MQTT, takes any other value through a webhook, and runs its own TCP, HTTP and TLS probes
- Evaluates rules with separate raise and clear levels, hold durations and staleness, so a value that hovers near a limit opens one issue, not ten
- Keeps a map of sites, hosts, VMs, containers, services, devices and networks with typed dependency links, and folds a child's issue into its parent's when the parent is down
- Lets you snooze, ignore or unsnooze each issue from the UI, the API or a line in its issue note
- Sends every issue event to Telegram, MQTT, a signed webhook, or a Markdown issue note in an Obsidian-style vault, through a delivery outbox that retries with backoff

## The agent

[server-status-go](https://giovi321.github.io/server-status-go/) runs on each host and publishes status, a manifest, containers, disks and the storage layout over MQTT. The Storage screen needs v1.5.0 or later. See [What Panopticon is](getting-started/introduction/#server-status-go-the-agent).

## Where to start

- New here: [What Panopticon is](getting-started/introduction/), then the [Quick start](getting-started/quick-start/)
- Running it: the [Configuration reference](admin-guide/configuration/) lists every key
- Integrating with it: the [API reference](api-reference/overview/)
- Changing it: [Build](development/build/) and [Tests](development/tests/)
