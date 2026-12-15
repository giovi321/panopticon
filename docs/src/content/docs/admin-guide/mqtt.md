---
title: MQTT and server-status
description: Reading host metrics from server-status over MQTT, and how topics become items.
---

Panopticon subscribes to an MQTT broker and reads host metrics published by [server-status](https://giovi321.github.io/server-status/), the recommended agent. It reads the broker directly; nothing has to sit in between.

## Configuration

Brokers are integrations. Add one in Settings > Integrations > Add integration > MQTT broker: address, user name, password, and the "Server-status agents" group (on by default) with the base topic (`server-status`), the Home Assistant discovery prefix (`homeassistant`) and the shutdown grace (`10m`: an offline after an agent's shutdown event reads unknown, not down, for this long). Saving connects at once, without a restart. The fields, several brokers, the default broker and Test connection are on the [MQTT broker](../../integrations/mqtt-broker/) page.

The broker user needs read access to `<base_topic>/#` and `<discovery_prefix>/+/+/+/config`. If you use the MQTT channel, it also needs write access to the channel's prefix, `homelab/issues/#` by default.

`GET /api/health` reports `"mqtt": "connected"`, `"disconnected"` or `"off"`, and `mqttBrokers` with the state of each broker.

## Moving from the `mqtt:` block

Older versions read one broker from the `mqtt:` block of `panopticon.yaml` (`mqtt.broker`, `mqtt.username`, `mqtt.password_env`, `mqtt.client_id`, `mqtt.server_status.*`). At start, when `mqtt.broker` is set (in the file, the environment or the database) and no MQTT broker instance exists, Panopticon creates one instance, id `mqtt`, from those keys. It is the default broker, and it keeps the old client id, so the broker sees the same client.

With `PANOPTICON_SECRETS_KEY` set:

1. Panopticon reads the variable that `mqtt.password_env` names, stores the password sealed in the database and puts `secret:int.mqtt.password` in the instance's password field. The password is never logged
2. The instance appears in Settings > Integrations as "MQTT broker" and connects. If the old address is loopback or outside `network.allow`, its address is added to the instance's "Also allow networks" field (`allow_networks`) so the setup keeps working
3. Check that the instance is connected, then delete the whole `mqtt:` block from `panopticon.yaml` (and `PANOPTICON_MQTT_PASSWORD` from `.env`) and restart. Until you do, Settings shows a notice on the Integrations page and on Settings > General, and the start log says once which old keys are ignored

Without `PANOPTICON_SECRETS_KEY`:

1. No instance is created. The old keys keep driving one connection exactly as before, shown as the default broker with id `mqtt`, and Settings shows a notice. That connection is not checked against `network.allow`, as before. A broker without a password is the exception: it moves even without the key, since nothing has to be sealed
2. To move it, either set `PANOPTICON_SECRETS_KEY` (generate it with `openssl rand -hex 32`, keep a copy) and restart, or add the broker by hand in Settings > Integrations, with the password as an `env:PANOPTICON_INT_<NAME>` variable or a `file:<name>` secret. As soon as a broker exists in Settings > Integrations, the connection from the old keys stops, without a restart, and Settings lists the old keys as ignored
3. After the instance exists, delete the `mqtt:` block as above

Once an instance exists the old keys are ignored, and Settings > General no longer shows an MQTT group. The move happens once: if you delete the migrated broker, it does not come back at the next start, even while the `mqtt:` block is still in the file. The `record`, `replay` and `compare` commands use the default broker from the database and fall back to the old keys.

## Installing the agent

Install server-status on each host and point it at a broker that has agents switched on. Its documentation covers installation, configuration and the sensors it publishes: [giovi321.github.io/server-status](https://giovi321.github.io/server-status/). Keep its Home Assistant discovery switched on: Panopticon reads the retained discovery configs for item names, units and kinds, whether or not Home Assistant is running.

## Topics and items

Panopticon subscribes to these patterns:

| Topic | Use |
|---|---|
| `<base>/<node>/availability` | `online` or `offline` (retained, and the agent's last will). Sets the node's availability |
| `<base>/<node>[/<component>]/<key>[/<instance>]` | A value. The item key is the topic path after the node |
| `<base>/<node>/.../attributes` | Ignored |
| `<base>/<node>/cmd/...`, `<base>/<node>/agent/update` | Control topics, ignored |
| `<base>/<node>/panopticon/containers` | Retained container inventory, from server-status v1.3.0. See [Containers](../../api-reference/containers/) |
| `<base>/<node>/panopticon/storage` | Retained block device layout, from server-status v1.5.0 (v1.5.1 drops pseudo mounts). See [Storage](../../user-guide/storage/) |
| `<discovery>/<sensor or binary_sensor>/<node>/<object>/config` | Item name, unit and kind |

So `server-status/host1/fs_usage/root` becomes the item `fs_usage/root` on node `host1`, and `server-status/host1/md0/raid_failed_devices` becomes `md0/raid_failed_devices`. The key is the topic path, so it is unique and stable, and rules select it with globs such as `fs_usage/*`.

Node ids are the host names as the agent reports them. The display name comes from the agent's discovery config. A node created this way has origin `reported` and source `server-status`.

## Freshness

A retained value replayed by the broker when Panopticon subscribes does not count as a sighting, because its publish time is unknown. The agent's `last_seen` heartbeat carries its own publish time, so even its retained copy tells how fresh the host is. After a restart, hosts show their last values at once, and a host whose agent stopped long ago shows as stale rather than up.

A node with nothing received for `stale_after` (default 5 min) shows as stale; the seeded "Machine unreachable" rule treats stale like down.

## Other publishers

Only the server-status topic layout is mapped today. To feed values from other systems, use [Webhook ingest](../webhook-ingest/).

<!-- A "server-status integration" subsection goes here once the closer integration is designed. -->
