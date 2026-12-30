---
title: Map
description: The Map API, nodes, links, link direction and the dependency import.
---

## Link direction

A link from A to B means **A depends on B**: A runs on B, is powered by B, reaches the network through B, is fed by B or is watched by B. B is the parent for failure purposes. Draw the arrow from A to B.

| Type | Meaning | `failurePasses` by default |
|---|---|---|
| `runs_on` | A is a VM, container or service running on B | `true` |
| `powered_by` | A takes power from B (UPS, PDU) | `true` |
| `network_via` | A reaches the rest of the estate through B (switch, tunnel) | `true` |
| `feeds` | B sends data to A; A is not down when B is | `false` |
| `watches` | B watches A | `false` |
| `member_of` | A is a container of the compose stack B | `true` |

When a failure-passing parent is down (an open or snoozed issue from an availability rule), an issue raised on its dependants is folded into the parent's issue. Failure-passing links must not form a loop; links with `failurePasses: false` may.

## Errors

| Status | When |
|---|---|
| `400` | Validation failed, an unknown field was sent, the body is not JSON, or a link id in the path is not a number |
| `404` | No such node or link |
| `409` | The node id or link exists already, or a reported node was sent to `DELETE /api/map/nodes/{id}` |

## GET /api/map

Every node with its current state, and every link.

```json
{
  "nodes": [
    {
      "id": "host1",
      "name": "host1",
      "kind": "host",
      "origin": "reported",
      "source": "server-status",
      "doc": "docs/host1.md",
      "tags": ["path:lan"],
      "address": "192.0.2.11",
      "x": 420,
      "y": 160,
      "state": "down",
      "lastSeen": "2026-12-07T10:02:15Z",
      "issues": 1,
      "foldedInto": null
    },
    {
      "id": "automation",
      "name": "automation",
      "kind": "service",
      "origin": "manual",
      "source": "",
      "doc": "",
      "tags": [],
      "address": "",
      "x": null,
      "y": null,
      "state": "unknown",
      "issues": 0,
      "foldedInto": 12
    }
  ],
  "links": [
    {
      "id": 14,
      "from": "automation",
      "to": "host1",
      "type": "runs_on",
      "failurePasses": true,
      "note": "import: services",
      "origin": "import"
    }
  ]
}
```

| Node field | Meaning |
|---|---|
| `id` | Lowercase, as the source reports it. Fixed once created |
| `name` | Display name. For a reported node the source sets it |
| `kind` | `site`, `host`, `vm`, `container`, `stack`, `service`, `device`, `network`. A node created by the webhook may have `""` until set |
| `origin` | `reported` (created by a source) or `manual` (created on the map or by the import). A manual node that a source later reports becomes `reported` |
| `source` | The source that reports the node; `""` for a manual node |
| `doc` | Vault note, relative to the vault, ending in `.md`; `""` when none |
| `tags`, `address` | `[]` and `""` when none |
| `x`, `y` | Saved position, or `null` for automatic layout. Both or neither |
| `state` | `up`, `down`, `stale`, `unknown` or `off` (a guest switched off on purpose, not a fault) |
| `lastSeen` | Last report; left out when never seen |
| `issues` | The node's open and snoozed issues |
| `foldedInto` | Id of the issue this node's failure is folded into, or `null` |
| `bindings`, `bindingsMissing`, `unbound` | Bound entities, see [Map node bindings](#map-node-bindings) |
| `detail` | Short state phrase of a container or stack (`restarting`, `exited (137)`, `3 of 4 running`); left out otherwise |
| `goneSince` | When a container or stack left its host's list; left out otherwise |
| `heldUntil`, `snoozedUntil` | End of the node's [hold](../holds/), and the latest snooze end when every counted issue of the node is snoozed; left out otherwise |

| Link field | Meaning |
|---|---|
| `id` | Number |
| `from`, `to` | Node ids; `from` depends on `to` |
| `type` | See the table above |
| `failurePasses` | Whether a failure of `to` folds the issues of `from` |
| `note` | Free text, up to 1000 characters |
| `origin` | `manual`, `import` when the import created it, `agent` when an agent manifest drew it, `docker` for the links of containers and stacks. Editing a link keeps its origin |

Nodes are sorted by name, links by id.

## POST /api/map/nodes

Creates a manual node. `id` and `kind` are required; `name` defaults to `id`.

```json
{"id": "ups", "name": "UPS", "kind": "device", "doc": "docs/UPS.md", "tags": ["power"], "address": "192.0.2.50", "x": 80, "y": 40}
```

`201` with the node. `409` when the id exists.

| Field | Rule |
|---|---|
| `id` | `^[a-z0-9][a-z0-9._-]{0,63}$` |
| `name` | Up to 128 characters |
| `doc` | Relative path with forward slashes, ending in `.md`; no `..`, no leading `/` |
| `tags` | Up to 32, each 1 to 64 characters, no duplicates |
| `address` | Up to 255 characters |
| `x`, `y` | Finite numbers within ±10 000 000; both or neither |

## PATCH /api/map/nodes/{id}

Changes only the fields sent: `name`, `kind`, `doc`, `tags`, `address`, `x`, `y`. Any other field is a `400`. Send `"x": null, "y": null` to clear the position. `name` is refused on a reported node. `200` with the node.

## DELETE /api/map/nodes/{id}

Deletes a manual node and every link that names it. `204`. A reported node answers `409`; forget it with `DELETE /api/nodes/{id}`.

## POST /api/map/links

```json
{"from": "vm1", "to": "host1", "type": "runs_on", "note": "VM disk on the host's array"}
```

`failurePasses` is optional and defaults by type. `201` with the link. Refused with `400`: a missing or unknown node, an unknown type, a link from a node to itself, or a failure-passing link that would close a loop:

```json
{"error": "invalid: to: host1 -> vm1 would close a loop of failure-passing links (vm1 already depends on host1 through vm1 -> host1)"}
```

A second link with the same `from`, `to` and `type` is a `409`.

## PATCH /api/map/links/{id}

Changes only the fields sent: `from`, `to`, `type`, `failurePasses`, `note`. A changed `type` without `failurePasses` takes the new type's default. `200` with the link.

## DELETE /api/map/links/{id}

`204`. An imported link that is deleted is not brought back by a later import.

## POST /api/map/import

The body is a whole `outage-dependencies.json` file (version 1), up to 1 MiB. The same import runs at start with `-import-map <file>`.

```json
{
  "nodesCreated": ["vm1", "vm2", "offsite", "automation"],
  "nodesUpdated": ["host1"],
  "linksCreated": [{"id": 1, "from": "vm1", "to": "host1", "type": "runs_on", "failurePasses": true, "note": "import: hosts.vm1.parent", "origin": "import"}],
  "alreadyImported": 0,
  "skipped": []
}
```

Safe to repeat: entries a previous import created or claimed count in `alreadyImported` and are left as they are now. `skipped` names entries that could not be applied, with the reason. A file that is not version 1 or lists no hosts is a `400`.

How the file maps:

| File entry | Becomes |
|---|---|
| `hosts.<key>` | Node `<key>`, kind `host`, with `address` |
| `hosts.<key>.path` | Tag `path:<value>` |
| `hosts.<key>.probe` | Tag `probe:local` or `probe:none`; `tcp22` adds no tag |
| `hosts.<key>.parent` | Link `<key>` `runs_on` `<parent>` |
| `hosts.<key>.via` | Link `<key>` `network_via` `<via>`, when it differs from the parent |
| `hosts.<key>.group`, `groups.<g>` | Node `<g>` of kind `network`, link `<key>` `network_via` `<g>`, tag `group:<g>` |
| `n8n_workflows.*.service` with `depends_on` | Node `<service>` of kind `service`, link `<service>` `runs_on` each host |

A node a source already reports keeps its name, kind and origin; the import fills only its empty address, tags and kind. Probe timing, group thresholds (`min_down`) and alert-routing entries are not imported; set group thresholds under `probes.groups`.

## Map node bindings

A map node can be bound to one or more source entities. Its state then follows them, so a hand-made or imported node (a service such as `nextcloud`, a network such as the Fibre uplink) reads a live state instead of `unknown`. Every route below is behind the same sign-in as the rest of `/api/*`.

An entity is named by a reference, `<provider>:<id>`:

| Provider | Reference | The bound node reads |
|---|---|---|
| `agent` | `agent:orion` | the state of the host a server-status agent reports |
| `item` | `item:orion/fs_usage/root` | the item: a bool is up when true and down when false; any other value is up while fresh; stale past the node's stale time |
| `unit` | `unit:finch/nextcloud.service` | down while the unit is in the host's `systemd_failed_list`; up once the agent has listed it failed and it has left the list; unknown while the agent has never listed it (it reports only failed units, so a healthy unit and one that does not exist look alike); stale with the list |
| `probe` | `probe:mqtt/tcp` | the probe's `probe/<id>/up` item |
| `docker` | `docker:finch.mosquitto` | the container or compose stack node the Docker source reports |
| `integration` | `integration:<instance>/<ext>` | any object an integration instance reported (a Home Assistant device, a Proxmox VM or a UniFi switch): binding maps the object to the node, and the instance then writes its items and availability onto that node |

The agent reports only failed units, so a unit is listed in the picker while it is failed, or when the search is a full unit name (`nextcloud.service`) on a host that reports its failed-unit list.

With several bindings, the node reads the highest availability rank that reads up or down: the agent (`agent`, `unit`, `docker`, and `item` from server-status), then the probes, then the integrations (decided 2026-12-08). Within one rank a down wins over an up. When no binding reads up or down the node is stale if one is stale, else unknown. The node's own source, when it has one, takes part with its own rank. The bound entity's items stay on the entity's node; the node panel shows them, and a rule never sees a value twice.

`GET /api/map` gives every node three fields for this: `bindings` (how many entities it is bound to), `bindingsMissing` (how many of those no longer exist) and `unbound` (no binding and no source of its own: it can only read `unknown`).

### GET /api/map/nodes/{id}/bindings

```json
{
  "node": "openobserve",
  "bindings": [
    {
      "ref": "unit:nimbus/openobserve.service",
      "provider": "unit",
      "providerLabel": "Systemd units",
      "kind": "unit",
      "label": "openobserve.service",
      "group": "nimbus",
      "state": "unknown",
      "detail": "not reported by the agent",
      "notReported": true,
      "node": "nimbus",
      "items": [{"id": "nimbus/systemd_failed_list", "key": "systemd_failed_list", "value": ""}],
      "missing": false,
      "stored": "node"
    }
  ],
  "suggestions": []
}
```

`missing` is set when the entity no longer exists (a forgotten host, a removed container, an integration object marked gone): the binding stays, reads `unknown`, and the panel warns. `notReported` is set (and omitted otherwise) on a systemd unit the agent has never listed as failed since Panopticon started: the binding reads `unknown`, not `up`, the node panel shows "not reported" and warns, and the entity in the picker carries the same flag. It clears once the unit appears in the failed list; after it leaves the list the unit reads `up`. The record of listed units is in memory, so a restart makes every unit not reported again until it next fails. `stored` is `node` for a binding kept in `node_bindings` and `source` for one the source keeps itself (`integration_bindings`).

`suggestions` lists entities to bind, never bound until confirmed. A hand-made or imported node is offered entities whose name is exactly its id or the slug of its name (a container, a failed unit, an agent host, an integration object). Any node is offered the objects an integration's discovery inbox proposed for it. Pairs already bound or dismissed are left out. Each suggestion carries `reason`: `id`, `name` or `inbox`.

### PUT /api/map/nodes/{id}/bindings

Body `{"refs": ["agent:nimbus", "unit:nimbus/openobserve.service"]}` replaces the node's bindings; `{"refs": []}` unbinds everything. A new reference must name an entity that exists now (`400` otherwise); one already bound stays even when its entity is gone, so a binding is only dropped on purpose. A node cannot be bound to itself. At most 32 per node. Unbinding an integration object puts it back in its instance's discovery inbox. Answers like `GET`.

### POST /api/map/nodes/{id}/bindings/accept and /dismiss

Body `{"ref": "..."}`. `accept` binds a suggestion and keeps the node's other bindings. `dismiss` records that the suggestion is wrong; it is not offered for that node again (binding it by hand later still works). Both answer like `GET`.

### GET /api/bindings/entities?q=&limit=

The picker: every entity Panopticon knows whose label, group, kind or id contains `q` (ignoring case), grouped by provider in the order agent hosts, systemd units, host items, Docker, probes, integrations. `limit` (1 to 500, default 50) caps each group; `more` counts the rest.

```json
{"groups": [{"provider": "agent", "label": "Agent hosts", "more": 0, "entities": [
  {"ref": "agent:nimbus", "provider": "agent", "kind": "host", "label": "nimbus", "state": "up", "detail": "host", "node": "nimbus", "boundTo": ["openobserve"]}
]}]}
```

`boundTo` lists the map nodes bound to the entity. An integration object is on one node at a time: binding it to another moves it.

### GET /api/bindings/suggestions

The suggestions of every node, as a list of suggestions with `node` and `nodeName`.

### Providers

Each source registers a provider in `internal/bindings` (`Registry.Register`); `cmd/panopticon/bindings.go` lists them. A provider lists its entities and resolves a reference to its live state and items. An integration type needs no provider of its own: the `integration` provider reads every instance's objects. The `docker` provider reads the container and stack nodes from the state, so it works with or without the Docker package's own listing.
