---
title: MQTT and server-status-go
description: Reading host metrics from server-status-go over MQTT, and how topics become items.
---

Panopticon subscribes to an MQTT broker and reads host metrics published by [server-status-go](https://giovi321.github.io/server-status-go/), the recommended agent. It reads the broker directly; nothing has to sit in between. The same MQTT connection carries the MQTT channel's output.

## Configuration

```yaml
mqtt:
  broker: tcp://192.0.2.10:1883
  username: panopticon
  password_env: PANOPTICON_MQTT_PASSWORD
  client_id: panopticon
  server_status:
    base_topic: server-status
    discovery_prefix: homeassistant
    shutdown_grace: 10m   # default; an offline after an agent's shutdown event reads unknown, not down, for this long
```

The broker user needs read access to `<base_topic>/#` and `<discovery_prefix>/+/+/+/config`. If you use the MQTT channel, it also needs write access to the channel's prefix, `homelab/issues/#` by default.

`GET /api/health` reports `"mqtt": "connected"`, `"disconnected"` or `"off"`.

## Installing the agent

Install server-status-go on each host and point it at the same broker. Its documentation covers installation, configuration and the sensors it publishes: [giovi321.github.io/server-status-go](https://giovi321.github.io/server-status-go/). Keep its Home Assistant discovery switched on: Panopticon reads the retained discovery configs for item names, units and kinds, whether or not Home Assistant is running.

## Topics and items

Panopticon subscribes to these patterns:

| Topic | Use |
|---|---|
| `<base>/<node>/availability` | `online` or `offline` (retained, and the agent's last will). Sets the node's availability |
| `<base>/<node>[/<component>]/<key>[/<instance>]` | A value. The item key is the topic path after the node |
| `<base>/<node>/.../attributes` | Ignored |
| `<base>/<node>/cmd/...`, `<base>/<node>/agent/update` | Control topics, ignored |
| `<base>/<node>/panopticon/containers` | Retained container inventory, from server-status-go v1.3.0. See [Containers](../../api-reference/containers/) |
| `<base>/<node>/panopticon/storage` | Retained block device layout, from server-status-go v1.5.0 (v1.5.1 drops pseudo mounts). See [Storage](../../user-guide/storage/) |
| `<discovery>/<sensor or binary_sensor>/<node>/<object>/config` | Item name, unit and kind |

So `server-status/host1/fs_usage/root` becomes the item `fs_usage/root` on node `host1`, and `server-status/host1/md0/raid_failed_devices` becomes `md0/raid_failed_devices`. The key is the topic path, so it is unique and stable, and rules select it with globs such as `fs_usage/*`.

Node ids are the host names as the agent reports them. The display name comes from the agent's discovery config. A node created this way has origin `reported` and source `server-status`.

## Freshness

A retained value replayed by the broker when Panopticon subscribes does not count as a sighting, because its publish time is unknown. The agent's `last_seen` heartbeat carries its own publish time, so even its retained copy tells how fresh the host is. After a restart, hosts show their last values at once, and a host whose agent stopped long ago shows as stale rather than up.

A node with nothing received for `stale_after` (default 5 min) shows as stale; the seeded "Machine unreachable" rule treats stale like down.

## Other publishers

Only the server-status-go topic layout is mapped today. To feed values from other systems, use [Webhook ingest](../webhook-ingest/).

<!-- A "server-status-go integration" subsection goes here once the closer integration is designed. -->
