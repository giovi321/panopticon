---
title: MQTT broker
description: Connect Panopticon to one or more MQTT brokers, choose the default, read server-status agents and publish channels, the stack light and AI requests.
---

The `mqtt` type connects Panopticon to an MQTT broker. It is the only place a broker is configured: the server-status agent ingest, the MQTT channel, the stack light, [MQTT JSON](../mqtt-json/) instances and the MQTT AI target all use a broker added here. A broker reports no objects, so it has no nodes to add, merge or forget.

## Add one

Settings > Integrations > Add integration > MQTT broker.

| Field | Meaning |
|---|---|
| Address | `tcp://host1:1883` or `ssl://host1:8883`. Other schemes and an address without a port are refused. TLS is verified |
| User name | The broker user. Leave empty for an anonymous broker |
| Password | A secret field: "Enter password" stores it sealed in the database when `PANOPTICON_SECRETS_KEY` is set. You can also point at an `env:PANOPTICON_INT_<NAME>` variable or a `file:<name>` secret. A password needs a user name |
| Client id | Empty means `panopticon-<instance id>`. It must be unique across MQTT broker instances; the error names the other instance |
| Also allow networks | `allow_networks` of the instance (advanced, in the Panopticon group), as on every integration |

The broker user needs read access to `<base_topic>/#` and `<discovery_prefix>/+/+/+/config` for the agents, and write access to what the consumers publish: the MQTT channel's prefix (`homelab/issues/#` by default), the stack light's topics under the same prefix and the AI target's `<prefix>/requests/#`.

### Server-status agents

A group of four fields that the "Server-status agents" switch turns on or off. The fields stay visible and dimmed when it is off.

| Field | Default | Meaning |
|---|---|---|
| Server-status agents | on | Subscribe to the agents' topics on this broker |
| Base topic | `server-status` | Where the agents publish |
| Home Assistant discovery prefix | `homeassistant` | Prefix of the retained discovery configs, which give item names, units and kinds |
| Shutdown grace | `10m` | An offline that follows an agent's shutdown event reads unknown, not down, for this long. `0s` switches it off |

The topics and what becomes an item are described in [MQTT and server-status](../../admin-guide/mqtt/). Every broker with agents on subscribes to its own base topic and discovery prefix. A command to a node (refresh, SMART test run) goes to the broker that node's messages came from, under that broker's base topic; a node that has not been seen on any broker uses the default broker. The shutdown grace is one value for the whole estate: the default broker's.

## Several brokers and the default

You can add several brokers. One is the default broker. The first one you create is the default; the instance editor has "Make default" to choose another, and the list marks the default. Deleting the default makes the earliest-created broker the default.

Wherever a consumer has a broker setting, empty means the default broker:

| Consumer | Setting |
|---|---|
| MQTT channel | `settings.broker` |
| Stack light | Settings > Status light, Publishing |
| MQTT JSON | the Broker field |
| MQTT AI target | `mqtt.broker` in the target editor |

A consumer looks its broker up each time it publishes or subscribes, so a reconnect or a changed default takes effect without restarting the consumer. Subscriptions are set again on the new connection. A setting that names an instance that is not an MQTT broker is refused when you save it: the stack light, MQTT JSON (also on import and Test), and channels and AI targets saved in Settings. A channel, AI target or MQTT JSON instance in the config file with such a setting still starts: it logs a warning and reports the broker error in its health or when it publishes, and a broker declared later in the file counts as present. Saved settings that name a broker deleted since (stack light, channels, AI targets, `triage.mqtt.broker`) are kept as they are, and a save of another row of the same list is not blocked by them. The stack light waits for its broker before its first publish and logs that once; changing the broker in Settings ends the wait. A broker that was deleted or disabled later makes its consumers report "MQTT broker "x" does not exist" or "is disabled" in their health or errors; nothing fails silently.

## Saving, reconnecting and Test connection

Saving a broker reconnects that broker only, without a restart. Switching it off or deleting it closes its connection; deleting it also deletes the sealed secrets whose names start with `int.<instance id>.`. A password entered in the Add form is stored under a temporary name until the broker is saved, then moved to `int.<instance id>.password`; one left behind by a cancelled form is deleted at a start a day later. Replacing a stored password with another reference deletes the old one.

A subscription the broker refuses or does not acknowledge in time (an MQTT JSON topic filter, for example) stays registered: it is tried again on the broker's next connect and every 30 seconds, and the error shows as the broker's last error. A slow broker holds up only its own subscriptions.

Test connection works on the values in the editor, before you save. It connects with the client id plus `-test`, says whether the broker accepted the login (bad user name or password, not authorised, unreachable, TLS failure) and, with agents on, listens up to 5 seconds on `<base_topic>/#` and says how many agent messages arrived. A quiet broker passes the login check and says no message arrived.

## network.allow

The connection to the broker goes through the outbound allowlist like every integration. The private ranges are allowed by default; a host outside them must be in `network.allow`, and loopback, link-local and this host's own addresses need an entry in the instance's "Also allow networks" field (`allow_networks`). When the host is refused, Test connection says the host is not in `network.allow`, and the editor offers "Add <host> to network.allow", the same confirmation dialog the AI targets use. Nothing is added until you confirm.

## Health

The Integrations list shows, per broker, whether it is connected, the time of the last message and the last error. A broker that has never connected shows degraded for the first two minutes and error after that, with the connect error as the detail. `GET /api/health` keeps `mqtt` (`connected` when every enabled broker is connected, `off` when there is none) and adds `mqttBrokers` with one entry per broker. `GET /metrics` has `panopticon_mqtt_connected` and `panopticon_mqtt_broker_connected{broker="<id>"}`. See [Ingest and health](../../api-reference/ingest-health/).

In demo mode no broker is connected and everything that needs one says none is set up.

## Moving from the old `mqtt:` keys

See [MQTT and server-status](../../admin-guide/mqtt/#moving-from-the-mqtt-block).
