---
title: Home Assistant
description: Home Assistant as the hub for every source Panopticon has no direct connection to. The user and token, choosing entities, how they map to nodes and items, and the rule test history.
---

Home Assistant is the source for everything Panopticon has no direct source for: a UPS, power meters, Zigbee sensors, update entities, anything Home Assistant already integrates. The server-status agent stays direct: its entities are never read from Home Assistant, whatever the selection says.

## Create the Home Assistant user and token

Panopticon uses a dedicated Home Assistant user that is not an administrator, with its own long-lived token.

1. In Home Assistant, Settings > People > Users > Add user. Name it `panopticon`, leave "Administrator" off, and allow it to sign in only from the local network if you use that option
2. Sign in as that user (a private browser window is enough), open its profile, Security, and create a long-lived access token. Copy it; Home Assistant shows it once
3. On the Panopticon host, put the token in the environment of the container, under a name that starts with `PANOPTICON_INT_`, for example `PANOPTICON_INT_HA_TOKEN` in `.env`. Or write it to a file in `secrets_dir/integrations/`, for example `ha_token`. Or open the integration form and use "Paste key" next to the field, which stores the key in `secrets_dir/integrations/` for you
4. Restart Panopticon so it reads the new variable (a file is read on every start of the instance; Reload is enough)

A non-administrator user is enough. Home Assistant lets it list the area, device and entity registries, read every state, follow state changes and registry updates, and read the recorder's history; only the commands that change the registries need an administrator. Home Assistant has no read-only role: the user can still call services, so the token stays on the Panopticon host only. It never appears in a log line, an error or an API answer.

If a future Home Assistant refused the registry lists to this user, Panopticon would fall back to the states alone: entities without devices or areas, all on one node, and the instance shows degraded with the reason. It never asks for an administrator token.

## Add the integration

Settings > Integrations > Add integration > Home Assistant. Four steps:

1. Choose: Home Assistant
2. Connect: the address Panopticon reaches Home Assistant at (`http://198.51.100.20:8123`, not the one your browser uses), and the token reference (`env:PANOPTICON_INT_HA_TOKEN` or `file:ha_token`). Test connection says what answered: the version, how many entities in how many domains, and how many belong to the server-status agent. When Home Assistant runs on the Panopticon host or on loopback, add its address under "How Panopticon uses it" > "Also allow networks". For HTTPS with an internal or self-signed certificate, the advanced TLS fields take a CA certificate, a pinned certificate SHA-256 or "Do not verify TLS"
3. Choose what to ingest: the entity picker, described below
4. Review: how many entities come in, on which nodes, and which devices wait in the inbox

Saved instances open with Configure; "Choose entities" opens the picker again.

## The entity picker

Filters on the left narrow the list: a search over the name and the entity id, domains with their counts, area, device class, "Selected only", and "Show hidden and disabled". The list shows each entity with its current state, the node it maps to and its item key. The line under the list counts what will come in: "23 entities on 7 nodes will come in as items". Above 2000 the count turns ochre, since each entity is a live item.

The selection is saved as rules, not as a frozen list:

- Include filters: saves the current filters as an include rule, for example "domain sensor, area Rack, id *ups*". An entity added later in Home Assistant that matches it comes in on its own
- Exclude: the same as an exclude rule
- A tick on a row picks one entity; taking the tick off an entity a rule brings in leaves it out. Picks and leave-outs win over the rules
- Rules include hidden and disabled entities: off by default, so hidden and disabled entities need a pick

Entities of the server-status agent are listed in grey as "From the server-status agent, read directly" and cannot be ticked.

The node button on a selected row opens its mapping: a map node instead of the device's, the item key after `ha/`, the unit, the kind (`number`, `bool`, `text`), and "Node's availability", which makes the entity the up or down of its node (`on`, `home`, `online`, `connected` are up). The agent and the probes still come first for availability.

## Nodes and items

- Each Home Assistant device with a selected entity becomes an object of the instance. A device whose name or address matches a node already on the map is never merged on its own: it waits in the inbox as a proposal you confirm, and nothing is written to that node until then. A device no other source reports becomes a new node, at once when "New objects" is "Add them to the map", otherwise after you accept it
- Device kind: `service` for a service entry (Home Assistant Core, add-ons), `host` or `vm` for Proxmox VE, `device` for the rest. The area becomes a tag `area:<area>`
- Entities without a device go on a node for the Home Assistant instance, or on "Node for entities without a device"
- Each entity is an item `ha/<entity_id>`. A second or later Home Assistant instance writes `ha/<instance id>/<entity_id>`, so two instances that report the same node keep separate items. `GET /api/integrations` gives each instance's prefix as `keyPrefix`. Units come from Home Assistant; `binary_sensor`, `switch`, `update` and similar are booleans; `update` items carry the installed and latest version. `unavailable` and `unknown` are not values: the item keeps its last value and goes stale
- Links from `via_device` are off by default, because Home Assistant uses `via_device` loosely; "Draw links from via_device" draws `network_via` to the hub, `runs_on` for Proxmox VE

## History source

A Home Assistant instance also serves history: the recorder's values behind "Test against last 7 days" on the Rules screen and the dashboard time series. It covers the items it imports and the agent's items, which it finds in the entity registry by their MQTT discovery `unique_id`.

Choose it in Settings > History sources, which lists every instance that can serve history and the own history, in the order they are asked. The source is the instance itself, named by its id, so two Home Assistant instances can both be sources. An instance that is switched off or deleted is skipped and shown as missing. The instance's address and token are the ones from the connection step; there is no separate history setting. See [Configuration](../../admin-guide/configuration/#history) for the order and for how the old `history.home_assistant` keys are moved into an instance.

## Instance shape

The instance has this shape. It is a record: Panopticon does not read it at start.

```yaml
integrations:
  instances:
    - id: home
      type: home_assistant
      name: Home Assistant
      config:
        url: http://198.51.100.20:8123
        token: env:PANOPTICON_INT_HA_TOKEN
        include:
          - {domain: update}
          - {area: rack}
          - {entity_id: "sensor.ups_*"}
        exclude:
          - {platform: docker}
        entities: [sensor.speedtest_ping]
        map:
          binary_sensor.pve1_status: {availability: true}
```

The full key list is in the [API reference](../../api-reference/integrations/#home-assistant-home_assistant).
