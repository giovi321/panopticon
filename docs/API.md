# API

This file holds the contracts a screen is built against.

Every endpoint under `/api/` except `/api/health`, `/api/ingest` and the two sender endpoints (`/api/integrations/{id}/push` and `/webhook`, which carry their own secret) sits behind the sign-in: a session cookie (local account or OIDC) or HTTP basic credentials of a break-glass user (`PANOPTICON_BASIC_USER_<NAME>`). Without credentials the answer is `401`. Roles, the cross-site check and the content-type rule are described under [Session and sign-in](#session-and-sign-in). `GET /metrics` sits behind the sign-in too, and also accepts an ingest sender's bearer token, see [Metrics](#metrics).

## Map API

### Link direction

A link from A to B means **A depends on B**: A runs on B, is powered by B, reaches the network through B, is fed by B or is watched by B. B is the parent for failure purposes. Draw the arrow from A to B.

| Type | Meaning | failurePasses by default |
|---|---|---|
| `runs_on` | A is a VM, container or service running on B | true |
| `powered_by` | A takes power from B (UPS, PDU) | true |
| `network_via` | A reaches the rest of the estate through B (switch, tunnel) | true |
| `feeds` | B sends data to A; A is not down when B is | false |
| `watches` | B watches A | false |
| `member_of` | A is a container of the compose stack B; drawn as containment on the map | true |

When a failure-passing parent is down (an open or snoozed issue from an availability rule), an issue raised on its dependants is folded into the parent's issue instead of opening its own. Failure-passing links must not form a loop; links with `failurePasses: false` may.

### Errors

Every error is JSON with one field, and the message names the field at fault:

```json
{"error": "invalid: kind \"router\": must be one of site, host, vm, container, service, device, network"}
```

| Status | When |
|---|---|
| 400 | Validation failed, an unknown field was sent, the body is not JSON, or an id in the path is not a number (links) |
| 401 | No session and no basic credentials, wrong basic credentials, or a client address blocked after 20 failures in 15 minutes. The answer carries `WWW-Authenticate: Basic` for scripts only: a request with `Sec-Fetch-Site` or `Sec-Fetch-Mode` (a browser) gets none |
| 404 | No such node or link |
| 409 | The node id or link exists already, or a reported node was sent to `DELETE /api/map/nodes/{id}` |
| 503 | The map is off (only in tests) |

### GET /api/map

The whole map: every node with its current state, and every link.

```json
{
  "nodes": [
    {
      "id": "wren",
      "name": "WREN",
      "kind": "host",
      "origin": "reported",
      "source": "server-status",
      "doc": "ops-notes/WREN.md",
      "tags": ["path:lan"],
      "address": "198.51.100.65",
      "x": 420,
      "y": 160,
      "state": "down",
      "lastSeen": "2026-12-07T10:02:15Z",
      "issues": 1,
      "foldedInto": null
    },
    {
      "id": "home-assistant",
      "name": "home-assistant",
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
      "from": "home-assistant",
      "to": "wren",
      "type": "runs_on",
      "failurePasses": true,
      "note": "import: n8n_workflows (ESP-ParkingValet image to MQTT, Server temperature alerts)",
      "origin": "import"
    }
  ]
}
```

| Node field | Meaning |
|---|---|
| `id` | Lowercase, as the source reports it (`orion`). Fixed once created |
| `name` | Display name. For a reported node the source sets it |
| `kind` | `site`, `host`, `vm`, `container`, `stack`, `service`, `device`, `network`. A node created by the webhook may have `""` until set on the map |
| `origin` | `reported`: created by a source (MQTT, webhook). `manual`: created on the map or by the import. A manual node that a source later reports becomes `reported` |
| `source` | The source that reports the node; `""` for a manual node |
| `doc` | Vault note, relative to the vault, ending in `.md`; `""` when none |
| `tags`, `address` | Free tags and address; `[]` and `""` when none |
| `x`, `y` | Saved position on the canvas, or `null` when the screen should lay the node out itself. Both or neither |
| `state` | `up`, `down` (the source said offline), `stale` (nothing within the stale time), `unknown` (never reported, as for most manual nodes), `off` (a guest switched off on purpose: a stopped Proxmox guest that does not start on boot; it is not down, no availability rule raises on it and it has no stack light lamp) |
| `lastSeen` | Last report; left out when never seen |
| `issues` | The node's open and snoozed issues |
| `foldedInto` | The id of the issue this node's failure is folded into (`GET /api/issues/{ref}`; the id is the local number, the reference is `L<id>`), or `null` |
| `detail` | Containers and stacks only: the short state phrase, as in [Containers](#containers) |
| `goneSince` | Containers and stacks only: when the node left its host's list; left out while present |
| `bindings`, `bindingsMissing`, `unbound` | Bound entities, see [Map node bindings](#map-node-bindings) |
| `heldUntil`, `snoozedUntil` | End of the node's hold, and the latest snooze end when every counted issue of the node is snoozed; left out otherwise |

| Link field | Meaning |
|---|---|
| `id` | Number |
| `from`, `to` | Node ids; `from` depends on `to` |
| `type` | See the table above |
| `failurePasses` | Whether a failure of `to` folds the issues of `from` |
| `note` | Free text, up to 1000 characters |
| `origin` | `manual`, `import` when the import created it, `agent` when an agent manifest drew it, `docker` for the links of containers and stacks. Editing a link keeps its origin |

Nodes are sorted by name, links by id. The issue a node is folded into lists the folded node names in `children`; its `root` is the name of the root-cause node.

### POST /api/map/nodes

Creates a manual node. `id` and `kind` are required; the rest is optional. `name` defaults to `id`.

```json
{"id": "ups", "name": "UPS", "kind": "device", "doc": "ops-notes/UPS monitoring.md", "tags": ["power"], "address": "198.51.100.50", "x": 80, "y": 40}
```

`201` with the node in the `GET /api/map` shape. `409` when the id exists.

| Field | Rule |
|---|---|
| `id` | `^[a-z0-9][a-z0-9._-]{0,63}$` |
| `name` | Up to 128 characters |
| `doc` | Relative path with forward slashes, ending in `.md`; no `..`, no leading `/` |
| `tags` | Up to 32, each 1 to 64 characters, no duplicates |
| `address` | Up to 255 characters |
| `x`, `y` | Finite numbers within ±10 000 000; both or neither |

### PATCH /api/map/nodes/{id}

Changes only the fields sent: `name`, `kind`, `doc`, `tags`, `address`, `x`, `y`. Any other field, such as `state` or `origin`, is a `400`. Send `"x": null, "y": null` to clear the position. `name` is refused on a reported node, whose source sets it. Works on reported and manual nodes. `200` with the node.

```json
{"x": 420, "y": 160}
```

### DELETE /api/map/nodes/{id}

Deletes a manual node and every link that names it. `204`. A reported node answers `409`; forget it with `DELETE /api/nodes/{id}`, which also closes its issues and removes its links.

### POST /api/map/links

```json
{"from": "pike", "to": "orion", "type": "runs_on", "note": "VM disk on md0"}
```

`failurePasses` is optional and defaults by type. `201` with the link:

```json
{"id": 31, "from": "pike", "to": "orion", "type": "runs_on", "failurePasses": true, "note": "VM disk on md0", "origin": "manual"}
```

Refused with `400`: a missing or unknown node (`"to: no node \"x\""`), an unknown type, a link from a node to itself, or a failure-passing link that would close a loop:

```json
{"error": "invalid: to: orion -> pike would close a loop of failure-passing links (pike already depends on orion through pike -> orion)"}
```

A second link with the same `from`, `to` and `type` is a `409`.

### PATCH /api/map/links/{id}

Changes only the fields sent: `from`, `to`, `type`, `failurePasses`, `note`. A changed `type` without `failurePasses` takes the new type's default. The same validation as on create applies. `200` with the link.

### DELETE /api/map/links/{id}

`204`. An imported link that is deleted is not brought back by a later import.

### POST /api/map/import

The body is the whole `outage-dependencies.json` file, up to 1 MiB. `200` with what was done:

```json
{
  "nodesCreated": ["pike", "marlin", "vpn-remote", "home-assistant"],
  "nodesUpdated": ["orion", "wren"],
  "linksCreated": [{"id": 1, "from": "pike", "to": "orion", "type": "runs_on", "failurePasses": true, "note": "import: hosts.pike.parent", "origin": "import"}],
  "alreadyImported": 0,
  "skipped": []
}
```

Safe to repeat: entries a previous import created or claimed count in `alreadyImported` and are left as they are now. `skipped` names entries that could not be applied, with the reason (for example a link to a node deleted since). A file that is not version 1 or lists no hosts is a `400`.

### Map node bindings

A map node can be bound to one or more source entities. Its state then follows them, so a hand-made or imported node (a service such as `nextcloud`, a network such as the Fibre uplink) reads a live state instead of `unknown`. Every route below is behind the same sign-in as the rest of `/api/*`.

An entity is named by a reference, `<provider>:<id>`:

| Provider | Reference | The bound node reads |
|---|---|---|
| `agent` | `agent:orion` | the state of the host a server-status agent reports |
| `item` | `item:orion/fs_usage/root` | the item: a bool is up when true and down when false; any other value is up while fresh; stale past the node's stale time |
| `unit` | `unit:finch/nextcloud.service` | down while the unit is in the host's `systemd_failed_list`; up once the agent has listed it failed and it has left the list; unknown while the agent has never listed it (it reports only failed units, so a healthy unit and one that does not exist look alike); stale with the list |
| `probe` | `probe:mqtt/tcp` | the probe's `probe/<id>/up` item |
| `docker` | `docker:finch.mosquitto` | the container or compose stack node the Docker source reports |
| `integration` | `integration:<instance>/<ext>` | any object an integration instance reported (a Home Assistant device, a Proxmox VM, a UniFi switch): binding maps the object to the node, and the instance then writes its items and availability onto that node |

The agent reports only failed units, so a unit is listed in the picker while it is failed, or when the search is a full unit name (`nextcloud.service`) on a host that reports its failed-unit list.

With several bindings, the node reads the highest availability rank that reads up or down: the agent (`agent`, `unit`, `docker`, and `item` from server-status), then the probes, then the integrations. Within one rank a down wins over an up. When no binding reads up or down the node is stale if one is stale, else unknown. The node's own source, when it has one, takes part with its own rank. The bound entity's items stay on the entity's node; the node panel shows them, and a rule never sees a value twice.

`GET /api/map` gives every node three fields for this: `bindings` (how many entities it is bound to), `bindingsMissing` (how many of those no longer exist) and `unbound` (no binding and no source of its own: it can only read `unknown`).

#### GET /api/map/nodes/{id}/bindings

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

#### PUT /api/map/nodes/{id}/bindings

Body `{"refs": ["agent:nimbus", "unit:nimbus/openobserve.service"]}` replaces the node's bindings; `{"refs": []}` unbinds everything. A new reference must name an entity that exists now (`400` otherwise); one already bound stays even when its entity is gone, so a binding is only dropped on purpose. A node cannot be bound to itself. At most 32 per node. Unbinding an integration object puts it back in its instance's discovery inbox. Answers like `GET`.

#### POST /api/map/nodes/{id}/bindings/accept and /dismiss

Body `{"ref": "..."}`. `accept` binds a suggestion and keeps the node's other bindings. `dismiss` records that the suggestion is wrong; it is not offered for that node again (binding it by hand later still works). Both answer like `GET`.

#### GET /api/bindings/entities?q=&limit=

The picker: every entity Panopticon knows whose label, group, kind or id contains `q` (ignoring case), grouped by provider in the order agent hosts, systemd units, host items, Docker, probes, integrations. `limit` (1 to 500, default 50) caps each group; `more` counts the rest.

```json
{"groups": [{"provider": "agent", "label": "Agent hosts", "more": 0, "entities": [
  {"ref": "agent:nimbus", "provider": "agent", "kind": "host", "label": "nimbus", "state": "up", "detail": "host", "node": "nimbus", "boundTo": ["openobserve"]}
]}]}
```

`boundTo` lists the map nodes bound to the entity. An integration object is on one node at a time: binding it to another moves it.

#### GET /api/bindings/suggestions

The suggestions of every node, as a list of suggestions with `node` and `nodeName`.

#### Providers

Each source registers a provider in `internal/bindings` (`Registry.Register`); `cmd/panopticon/bindings.go` lists them. A provider lists its entities and resolves a reference to its live state and items. An integration type needs no provider of its own: the `integration` provider reads every instance's objects. The `docker` provider reads the container and stack nodes from the state, so it works with or without the Docker package's own listing.

### GET /api/hosts and the map

The Status screen's host list (`GET /api/hosts`) holds the nodes of kind `host` that a source reports or that have at least one item from a source other than Panopticon's own probes. A host that exists only on the map, such as one the import created and only the probes reach (sw-core, heron), stays on the map but is not listed there.

`GET /api/nodes` lists every node with its source, availability, origin and map fields (`doc`, `tags`, `address`, `x`, `y`); `GET /api/items` every item with its last value, `?node=<id>` for one node.

`GET /api/nodes/{id}` answers one node: `node` (its fields), `state` (`up`, `down`, `stale` or `unknown`), `dependsOn` (the links from it), `dependedOnBy` (the links to it) and `items` (last values, with secrets removed). It is the answer of the MCP tool `get_node`, and `404` when the node is not on the map. Readable by a viewer.

### Server-sent events

`GET /api/events` sends `event: change` after any change to the state, the issues, the rules or the map. Refetch `GET /api/map` on it.

## Channels and deliveries

Every issue event (`raised`, `worse`, `better`, `reminder`, `decision`, `recovered`, `closed`, `comment`, `folded`, `unfolded`, `triage_requested`, `triage_started`, `agent_note`, `triage_failed`, `noted`, `reported`, `gate_hold`) becomes one delivery per channel it is routed to. `gate_hold` (the notification gate's "Held: <reason>" line) is never sent to a paging channel. A channel's `events` may also name `rule_changed` (a change of a node's rule limits; never paged). Deliveries are stored (migration 0004); a worker per channel sends them, retries a failure after 30 s, 1 min, 2 min and so on up to 30 min, and gives up after 20 attempts (config `outbox`). Every attempt is recorded. A delivery waits for the older `pending` and `gated` deliveries of the same issue on the same channel, so a thread keeps its order; `held`, `capped`, `flooded` and `covered` ones do not block. A delivery to a paging channel can also be `gated` (waiting for the notification gate) or `held` (the gate decided not to page); see [Notification gate](#notification-gate). Events from before the outbox first ran are not sent.

### Routing

A channel gets the event kinds in its config `events` list (`all` for every kind; Telegram defaults to `raised` and `worse`, the others to `all`). A rule's `routes` override that per kind: a kind listed in `routes` goes to exactly the channels named there, a kind left out keeps the defaults. A disabled channel gets nothing. The vault channel gets only events of tracked issues, and never the kind `noted`, which it writes itself. The kind `noted` (who `vault`) is added to an issue when its note gets a number (on create or reopen) or a new one (a renumber); it never reaches Telegram or the webhook, as `hold`, and goes to MQTT so the retained state carries the number. The kind `reported` (who `source`) is added to an active issue on a `webhook/` item when a later post carries a message that differs from the last one recorded, at most once per issue per 10 minutes (a later text within the window replaces the waiting one); it goes to the vault thread and MQTT, never to Telegram or the webhook channel. The kind `rule_changed` (who the person who changed the limits) is added to each active issue a limit change touches; it never reaches Telegram or the webhook either, and goes to MQTT and the vault.

### Rules: selector kinds and tags

A rule's selector is `{"node": "*", "key": "fs_usage/*", "kinds": ["host", "vm"], "tags": ["prod"]}`. A node matches when its id fits the `node` glob, its kind is any of `kinds` (empty: every kind) and it carries every one of `tags` (empty: no tag required). An availability rule with no kinds takes `["host"]`. Lists are trimmed, deduplicated and returned as `[]` when empty; an empty entry, more than 32 entries or an entry over 64 characters is a `400` naming `selector.kinds` or `selector.tags`. The older `"kind": "vm"` is still accepted on `POST` and `PATCH` and means `"kinds": ["vm"]` (`"kind": ""` clears the list); sending `kind` and `kinds` together is a `400`. Responses carry `kinds` only. A `PATCH` that sends `selector` changes only the selector fields it names. The rule test replays the same selection. The seeded rule "Machine unreachable" selects `host` and `vm`.

### Rules: routes and track

Rules (`GET|POST /api/rules`, `PATCH /api/rules/{id}`) carry two more fields. Clients that do not send them keep working.

```json
{
  "name": "Disk usage",
  "routes": {"raised": ["telegram", "mqtt"], "recovered": ["mqtt"]},
  "track": "lasting"
}
```

| Field | Rule |
|---|---|
| `routes` | Object: event kind to a list of channel ids. Left out or `null`: the channel defaults. A `PATCH` with `routes` replaces the whole object. An unknown kind or a channel id not in the config is a `400` |
| `informational` | Boolean, default `false`. A rule whose issues wait for the owner without being an incident. The seeded "Container image update available" rule is the one such rule (migration 0020 sets it on any rule that selects `container/update_available`, by selector, not by name). Its issues carry `informational: true`, light no lamp of the node and estate towers and count in no open figure (map `issues`, `GET /metrics`); their own issue tower still shows. The 08:00 digest is unchanged |
| `gate` | `ai` (default; empty or missing reads as `ai`), `always` or `never`: how the [notification gate](#notification-gate) treats this rule's judged events. `always` pages without asking the AI, `never` holds without asking it. Another value is a `400`. The triage actor cannot set it |
| `track` | `lasting` (default), `always` or `never`: which issues get a vault issue note. `lasting` means active for at least `vault.grace` (default 10 minutes; for a resolved issue the time from opened to resolved), or the third opening of the same rule, node and item within 7 days; there is no severity shortcut. `always` gives a note at once. `never` gives none. An issue of an informational rule never gets a note, whatever `track` says. An issue that reopens within 24 h of a tracked one's recovery appends to the same note at once |
| `overrides` | Read only on every rule answer, `[]` when none: the per-node limits (see Per-node limits). A patch never changes them; they change only through the override routes |

### GET /api/channels

The configured channels, from the database. Each item has `source`, always `db`. No secrets: settings ending in `_env` are left out, and the API masks what could still be one: the value of a key that names a token, secret, password, key, auth or credential becomes `(hidden)`, a password in a URL and the values of URL query parameters become `xxxxx`. URLs in error messages (test answers, `lastError`, attempt errors) are masked the same way.

```json
[
  {"id": "telegram", "type": "telegram", "enabled": false, "events": ["raised", "worse"], "trackedOnly": false, "source": "db",
   "settings": {"chat_id": "-1001234567890"}},
  {"id": "mqtt", "type": "mqtt", "enabled": true, "events": ["all"], "trackedOnly": false, "source": "db", "settings": {"prefix": "homelab"}},
  {"id": "vault", "type": "vault", "enabled": true, "events": ["all"], "trackedOnly": true, "source": "db", "settings": {}, "status": "ok"}
]
```

`status` is only set for the vault: `ok` or `unavailable` (the issues directory is missing or not writable).

### GET /api/channels/events

The event names a channel's `events` list accepts, for the editor's picker. Viewers can read it. `all` comes first, then every routable kind and the kinds only the vault and MQTT channels get:

```json
[{"name": "all", "label": "Every event"}, {"name": "raised", "label": "Raised"}, {"name": "worse", "label": "Got worse"}]
```

### Saving channels

Channels are saved as rows of the list setting `channels`: `PUT /api/config/channels` with `{"list": "channels", "rows": [...]}`, which replaces the saved rows, so send every row to keep. Administrators only. A row is `{"id", "type", "enabled", "events": [...], "settings": {...}}`.

- `id`: lowercase letters, digits, `-` and `_`, up to 64, starting with a letter or digit
- `type`: `telegram`, `webhook`, `mqtt` or `vault`
- `events`: known event names or `all`
- telegram settings: `chat_id` (required while on), `message_thread_id` (optional number), `token_env`. webhook: `url` (http or https, required while on), `secret_env`. mqtt: `prefix` (no `+` or `#`), `broker` (empty is the default broker)
- `token_env` and `secret_env` hold a reference: `secret:list:channels/<id>/settings.token_env` (or `.secret_env`), stored first with `PUT /api/config/secrets/list:channels/<id>/settings.token_env` (or `.secret_env`), `env:PANOPTICON_INT_<NAME>`, or `file:<NAME>`. A secret is required while the channel is on

A channel is checked when it is saved. A failure is a `400` whose `error` starts with the field path and whose body names the row and the field when known:

```json
{"error": "settings.chat_id: is required for a telegram channel", "item": "telegram", "field": "settings.chat_id"}
```

`field` is a dotted path relative to the row: `id`, `type`, `events`, `events[1]`, `settings.chat_id`, `settings.token_env`, `settings.url`, `settings.secret_env`, `settings.broker`, `settings.prefix`, `settings.message_thread_id`. `item` is the row id. The `400` of any list save that fails on one row carries the same two members, `field` only where the check names one.

### POST /api/channels/{id}/test

Sends a test message through the channel at once, enabled or not, and is not stored. `200 {"ok": true}`; `502 {"ok": false, "error": "..."}` when the channel failed; `404` for an unknown id. For the vault it only checks that the issues directory is writable; it writes no note.

### GET /api/channels/{id}/deliveries

A channel's outbox: counts per status over everything on record, when the oldest pending message was queued, and the newest messages, newest first. Messages are an issue's deliveries (`source: "issue"`) and the maintenance and digest notices (`source: "notice"`, no `issueId`). `limit` is 0 to 200, default 20; `limit=0` returns only the counts. `400` for another limit, `404` for an unknown channel.

```json
{
  "channel": "telegram",
  "counts": {"pending": 1, "sent": 57, "failed": 0},
  "oldestPending": "2026-12-07T10:02:00Z",
  "deliveries": [
    {"id": 7, "source": "issue", "issueId": 42, "title": "host1 unreachable", "kind": "raised", "status": "pending",
     "attempts": 2, "created": "2026-12-07T10:02:00Z", "nextAt": "2026-12-07T10:03:30Z", "lastError": "telegram: 502 Bad Gateway: "},
    {"id": 3, "source": "notice", "title": "Daily digest: Disk usage", "kind": "digest", "status": "sent",
     "attempts": 1, "created": "2026-12-07T07:00:00Z", "done": "2026-12-07T07:00:01Z"}
  ]
}
```

`attempts` is a count here; `GET /api/issues/{ref}/deliveries` lists each attempt. `title` is the issue's title or the notice's.

With `-demo` and no channel in the config, `GET /api/channels`, this endpoint and the test send answer from sample channels (the `n8n` webhook fails its test, the others pass), and `GET /api/triage` shows sample targets.

### Issue references

Every route with `{ref}` takes the issue's reference. The local form is `L<id>`: written with a capital L, accepted in either case and with leading zeros (`L27`, `l027`). The vault form is the note number, written `256` or `#256` (`%23256` in a path). A number resolves to the newest issue row that holds it; older rows with the same number (an earlier occurrence of the same problem) stay reachable by their `L<id>`. A reference that matches none of the forms answers `400` with the reason; a well-formed one that names no issue answers `404` `issue not found`.

The issue JSON carries these fields beside `id`:

| Field | Meaning |
|---|---|
| `ref` | `#<number>` when the issue has a vault note, else `L<id>`. The page address of an issue is `#/issues/<ref number or L id>` |
| `local` | Always `L<id>` |
| `number` | The vault note number, `0` when the issue has no note |
| `note` | The note's file name, left out when the issue has no note |
| `noteLink` | The link that opens the note, built from `vault.note_link` (`{file}` is the file name without `.md`, percent-encoded with spaces as `%20`); left out when no template is set or the issue has no note |
| `noteFields` | Only on `GET /api/issues/{ref}`, and only with a note: `status`, `priority` and `nextAction` as read from the note's frontmatter. Read only; the web page shows them in the Vault panel |
| `rule` | Only on `GET /api/issues/{ref}`: what the issue page reads about the issue's rule, see Per-node limits. For a deleted rule it is `{"id": 5, "deleted": true}` |
| `nodeFacts` | Only on `GET /api/issues/{ref}`: what a hold on the issue's node would touch, see Per-node limits |

### GET /api/issues

Open and snoozed issues, newest first; `?all=1` adds ignored and resolved ones. Each carries `informational` (true when its rule is informational, see Rules) and its `light`. Query `informational`: `exclude` drops informational issues, `only` keeps just those, anything else (default) keeps all. Query `number=<n>` returns every issue row that holds that vault number, newest first, resolved ones included (it implies `all`). The Issues screen filter "Updates available" is kept in the hash, `#/issues?show=updates`.

### POST /api/issue-numbers

Reserves the next vault number so that a person or an MCP client can create a hand-written note without a clash. Needs a signed-in user (`401` otherwise). Body, optional: `{"seen": 256}`, where `seen` is the highest number the caller has seen (an integer from 0 to 999999999; `400` otherwise). Answer:

```json
{"number": 257, "actor": "alex", "reservedAt": "2026-12-10T10:00:00Z", "expiresAt": "2026-12-10T11:00:00Z"}
```

The number is one more than the highest of the leading numbers of the files in the Issues folder, the numbers of reservations that have not expired and `seen`. A reservation lasts 1 hour or until a file with its number appears. An expired reservation of a number is replaced by a new one for it. Panopticon's own new notes skip reserved numbers. `503` `{"error":"the vault channel is off"}` when no vault channel is configured. The MCP tool `reserve_issue_number` does the same.

### GET /api/issues/{ref}/deliveries

```json
[
  {
    "id": 7,
    "eventId": 41,
    "channel": "telegram",
    "kind": "raised",
    "status": "pending",
    "attempts": [{"at": "2026-12-07T10:02:00Z", "ok": false, "error": "telegram: 502 Bad Gateway: "}],
    "created": "2026-12-07T10:02:00Z",
    "nextAt": "2026-12-07T10:02:30Z",
    "lastError": "telegram: 502 Bad Gateway: "
  }
]
```

`status` is `pending`, `sent`, `failed`, `gated`, `held`, `superseded` (released with another held delivery of the issue on the channel, which carried the page; never sent), `capped` (over the burst cap, waiting for the follow-up at the end of the window), `flooded` (over the flood guard's ceiling, waiting for the summary at the end of the hour) or `covered` (listed in another page, a follow-up or a flood summary; never sent on its own). `nextAt` is set while pending, `done` once sent, failed, superseded or covered. A `gated` row has `gateUntil`, the time the outbox pages it if the gate has not decided. A row the gate decided on has `gateDecisionId`, `gateReason` and `gateSource` (masked like every text the API shows). `kind` is the event kind, or `tracked` for the delivery that starts a vault note. `404` when the issue does not exist.

### Channel types

| Type | Settings | Sends |
|---|---|---|
| `telegram` | `chat_id`, `message_thread_id` (optional forum topic), `token_env`, `api_url` (tests only) | Bot API `sendMessage`, HTML: severity, title, event kind, age, link to `<public_url>/#/issues/<ref>` labelled with the issue reference (`#256` or `L27`). A `400` from Telegram fails at once; other errors are retried |
| `mqtt` | `prefix` (default `homelab`), `broker` (id of an [MQTT broker integration](#mqtt-broker-mqtt); empty is the default broker; an id that is not an MQTT broker instance is refused when the channel is saved in Settings) | Retained issue state on `<prefix>/issues/<id>` (fields include `id`, `ref`, `local`, `number`, `note`, `noteLink`), cleared (empty retained message) when the issue resolves; every event, not retained, on `<prefix>/issues/events`. QoS 1, over the channel's broker connection. The topic is keyed by the local id. At the first start with the channel's broker connected, the old retained `<prefix>/problems/<id>` message of every unresolved issue is cleared once on that broker (meta key `mqtt_problem_topics_cleared` for the default broker, `mqtt_problem_topics_cleared:<broker id>` for a named one; a failure leaves it unset, so the next start retries) |
| `webhook` | `url`, `secret_env` | `POST` JSON `{delivery, kind, event, issue}` (`issue` carries `ref`, `local`, `number`, `note` and `noteLink` as the MQTT state does); headers `X-Panopticon-Signature: sha256=<hex HMAC-SHA256 of the body>`, `X-Panopticon-Event`, `X-Panopticon-Delivery`. Any non-2xx answer is retried |
| `vault` | none; `vault.issues_dir`, `vault.poll_every`, `vault.timezone`, `vault.grace`, `vault.note_link` at the top level | Issue notes |

## Agents

What a `server-status` agent reports through the opt-in contract (the agent side is the [Panopticon integration](https://giovi321.github.io/server-status/integrations/panopticon/) page of the server-status docs). Both endpoints sit behind auth.

### GET /api/nodes/{id}/agent

`200` with the node's agent record and its state, `404` when there is no such node or its agent does not send the contract.

```json
{
  "node": "wren",
  "version": "v1.5.0",
  "hostname": "wren",
  "kind": "vm",
  "parent": "orion",
  "address": "203.0.113.20",
  "tags": ["ha"],
  "doc": "ops-notes/WREN.md",
  "commands": ["refresh", "restart", "update"],
  "features": ["containers"],
  "intervalSeconds": 60,
  "staleAfterSeconds": 180,
  "boot": "2026-12-07T08:12:40Z",
  "started": "2026-12-07T08:13:05Z",
  "manifestAt": "2026-12-07T08:13:06Z",
  "shutdownAt": "2026-12-07T09:00:00Z",
  "shutdownSystem": true,
  "maintenance": {"on": true, "at": "2026-12-07T09:00:00Z", "until": "2026-12-07T10:00:00Z", "reason": "kernel upgrade"},
  "lastCommand": {"name": "refresh", "ok": true, "message": "refresh queued", "at": "2026-12-07T09:30:02Z"},
  "state": "unknown"
}
```

Fields the agent did not send are left out. `features` lists the optional agent features its manifest names: `containers` means it publishes the [panopticon/containers](#topic-panopticoncontainers) topic and `storage` the [panopticon/storage](#topic-panopticonstorage) topic. `staleAfterSeconds` is the stale time the node gets (3 times the interval, at least 60). `shutdownAt` is set while a shutdown the agent announced is pending; `state` reads `unknown` instead of `down` during the shutdown grace. The record is held in memory and rebuilt from the retained manifest after a restart.

### POST /api/nodes/{id}/refresh

Asks the node's agent to collect and publish at once: Panopticon publishes `1` to `<base>/<id>/cmd/refresh`. No body.

| Status | When |
|---|---|
| `202` | Sent. Body `{"node": "...", "command": "refresh", "topic": "server-status/<id>/cmd/refresh"}`. The values arrive over MQTT; the agent's answer becomes `lastCommand` |
| `404` | No such node |
| `409` | The node is not reported by `server-status` |
| `503` | MQTT is off or not connected |

The command goes to the broker the node's messages came from, under that broker's base topic; a node never seen on any broker uses the default broker. Works with every `server-status` version, with or without the contract: the refresh command predates it.

### Topic: panopticon/containers

From server-status v1.3.0. Panopticon reads it; what it does with it is in [Containers](#containers).

`<base>/<node>/panopticon/containers`, retained JSON with `"v": 1`, published by an agent with the `panopticon:` section enabled and Docker present. The agent lists `features: ["containers"]` in its manifest. It publishes when the container list changed and at least every 10 collection cycles otherwise.

```json
{"v": 1, "at": "2026-12-07T10:00:00Z", "complete": true, "engine": "27.3.1",
 "containers": [
  {"id": "3f2a9c1e7b4d", "name": "nextcloud-app-1", "image": "nextcloud:30",
   "state": "running", "health": "healthy", "exit_code": 0,
   "restart_policy": "unless-stopped", "restart_count": 0,
   "created": "2026-12-01T09:00:00Z", "started": "2026-12-07T08:13:10Z",
   "project": "nextcloud", "service": "app", "oneoff": false,
   "working_dir": "/srv/compose/nextcloud", "update": false,
   "labels": {"panopticon.watch": "true"}}]}
```

- `complete` is `false` when Docker failed to list or inspect, or the list was cut at 1000 containers (`omitted` counts the rest). An incomplete payload carries a short `error` and, after a Docker failure, an empty list. A consumer marks nothing gone from an incomplete payload
- `id` changes when a container is recreated; `restart_count` rises on a restart
- `finished` is left out for a container that never stopped; `update` is left out until the agent's first image-update scan has finished
- `labels` holds only labels starting with `panopticon.` and those the host admin listed in the agent's `container_labels`. Environment variables and other labels are never sent
- A payload Panopticon cannot read (not JSON, an unknown `v`, no `containers` list) is ignored and logged as a warning, at most once per host every 10 min. The first payload read from a host is logged at info ("docker: panopticon/containers topic in use")
- Compatibility: an agent without the topic keeps working through the `docker/docker_containers` attributes, and a Panopticon that does not know the topic ignores it. When both arrive, the topic is preferred for that host

### Topic: panopticon/storage

From server-status v1.5.0. Panopticon reads it; what it does with it is in [Storage layout](#storage-layout).

`<base>/<node>/panopticon/storage`, retained JSON with `"v": 1`, published by an agent with the `panopticon:` section enabled (no separate switch). It publishes when the layout changed and at least every 10 collection cycles otherwise; the republish of an unchanged layout moves only "as of".

```json
{"v": 1, "at": "2026-12-10T10:00:00Z", "complete": true,
 "devices": [
  {"id": "sdd", "type": "disk", "size": 8001563222016, "model": "ST8000VN004", "serial": "SER0004", "rota": true, "tran": "sata", "component": "disk-ser0004"},
  {"id": "sdd1", "type": "part", "parents": ["sdd"], "size": 8001560000000},
  {"id": "zfs:tank", "type": "zpool", "size": 7999000000000, "zfs": {"state": "DEGRADED"}, "parents": ["zfs:tank/mirror-0"]},
  {"id": "zfs:tank/mirror-0", "type": "vdev", "vdev": "mirror", "parents": ["sdd1"], "zfs": {"state": "DEGRADED"}},
  {"id": "zfs:tank/vm-101-disk-0", "type": "zvol", "kname": "zd0", "parents": ["zfs:tank"]}],
 "zfs_devices": [
  {"vdev": "zfs:tank/mirror-0", "id": "sdd1", "path": "/dev/disk/by-id/ata-ST8000VN004-SER0004-part1", "state": "FAULTED", "read": 0, "write": 0, "cksum": 12}],
 "mounts": [{"target": "/mnt/tank/media", "device": "zfs:tank/media", "fstype": "zfs", "ro": false}]}
```

- Fields: `v`, `at`, `complete`, `error`, `missing`, `omitted`, `devices`, `zfs_devices`, `mounts`. A list that is absent means "not read", never "none"; an empty list means "read, nothing there"
- `devices[]`: `id`, `type`, `parents`, `size`, `fstype`, `uuid`, `label`, `partlabel`, `model`, `serial`, `wwn`, `rota`, `tran`, `ro`, `component`, `kname`, `vdev`, `mountpoint`, plus `md` (`level`, `state`, `degraded`, `members[]` with `id`, `slot`, `role`) on an array and `zfs` (`state`) on a pool. Ids are kernel names (not stable across reboots) or `zfs:<name>`; `serial`, `wwn`, `uuid` and the disk `component` are the stable keys. Nested vdev ids are `zfs:<pool>/mirror-0/replacing-1`; a pool's root dataset is the `zpool` device; a zvol carries its kernel name in `kname` so the guest disk it backs can be told from the `zd*` device. Zvols are always listed; ZFS datasets only while mounted, never snapshots. When the agent could not read mountinfo (`missing` holds `mounts`), it lists every dataset.
- `zfs_devices[]`: `vdev`, `id`, `path`, `state`, `role`, `read`, `write`, `cksum`, one per leaf of the pool, with `role` `spare`, `cache`, `log`, `special` or `dedup` where it applies
- `mounts[]`: `target`, `device`, `source`, `fstype`, `root`, `ro`
- `complete` is `false` when a source failed or the list was cut (`omitted` counts what was dropped); an incomplete payload carries a short `error`: `lsblk failed`, `zpool status failed`, `zpool list failed`, `zfs list failed`, `mdstat failed` or `mountinfo failed`. `missing` names the sections not read: `"zfs"` when `zpool` or `zfs` failed, and it may also hold `"md"` and `"mounts"`. A consumer never concludes anything is gone from an incomplete payload
- Limits: Panopticon keeps at most 2000 devices, 1000 `zfs_devices` and 1000 mounts of a payload, twice the agent's own limits. A device whose `id` is over 512 bytes, a parent id over 512 bytes and a mount whose `target` is over 4096 bytes are dropped; other ids (`vdev`, a mount's `device`, a `zfs_devices` or md member `id`) are cut to 512 bytes, other strings to 256, paths (`mountpoint`, `path`, `source`, `root`) to 4096
- A payload Panopticon cannot read (not JSON, a `v` above 1) is ignored and logged as a warning, at most once per host every 10 min. An empty payload (the retained topic cleared) is ignored. SQLite is written only when the payload changed with `at` ignored
- Compatibility: an agent without the topic keeps working; a host with an agent and no layout is listed with `reported: false`. A Panopticon that does not know the topic ignores it

### Items: attributes

`GET /api/items` carries `attributes`, the JSON object the agent publishes next to an item's value, for example `{"units": ["backup.service"]}` on `systemd_failed_list`. In memory only.

### Health

`GET /api/health` gains `"vault": "ok"` or `"vault": "unavailable"` when a vault channel is enabled. An unavailable vault does not make the status `degraded`: its deliveries wait and retry.

### Health: MQTT brokers

`mqtt` is `connected` when every enabled MQTT broker integration is connected, `disconnected` when any is not, and `off` when there is none (or in demo mode). `GET /api/health` also carries `mqttBrokers`, one entry per broker instance, left out when there are none:

```json
"mqttBrokers": [{"id": "mqtt", "name": "MQTT broker", "default": true, "status": "connected"}]
```

`status` is `connected`, `disconnected` or `disabled`. A disabled instance does not count against `mqtt`.

### Health: self-metrics

`GET /api/health` stays open and keeps every field above with the same meaning. It also carries:

- `ingestAgeSeconds`: object, age in seconds of the last value per ingest path. Keys are `mqtt`, `webhook`, `probe` (and `other` for a source outside those). Never per host or per sender. `mqtt` and `webhook` are listed with `null` while configured and silent; `probe` appears once it has reported
- `outboxPending`: pending deliveries plus pending notices, retries included. Left out if the count cannot be read
- `outboxOldestPendingSeconds`: age of the oldest of them since it was queued; left out when nothing is pending
- `lastSnapshotAt`: RFC 3339 time of the last database snapshot; left out until there is one, and when snapshots are off (`storage.snapshot.keep: 0`)
- `lastSnapshotError`: error text of the last snapshot attempt; left out when it succeeded
- `triage`: `[{"name": "claudecode", "state": "ok"}]`, targets in fallback order. `state` is `ok` (last run answered or was accepted), `unavailable` (last run failed) or `untested` (no run yet). No addresses, keys or error text. Left out without a triage service

None of the new fields changes `status`. It stays `degraded` (503) only when the database does not answer, as before. A stale ingest path, a backlog, a failed snapshot or an unavailable triage target is for the watchdog to judge from the fields.

### About (GET /api/about)

`GET /api/about` sits behind the sign-in. It carries the build and storage details that the open `GET /api/health` leaves out because they describe the host: the full commit, the build date and the database size. The Settings screen shows it under About.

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

- `version`, `commit`, `buildDate`: set at build time with `-ldflags -X main.version=... -X main.commit=... -X main.buildDate=...`. Without them a local build shows `dev`, and the commit and date fall back to the VCS stamp of `go build` (`vcs.revision`, `vcs.time`), then to `unknown`
- `mode`: `live` or `demo`
- `startedAt`, `uptimeSeconds`: when this process started and how long ago
- `databaseBytes`, `walBytes`: size of the database file and of its write-ahead log. Left out when the size cannot be read; `databaseError` then has the error
- `snapshots`: `false` when nightly snapshots are off (`storage.snapshot.keep: 0`); the snapshot fields are then left out
- `lastSnapshotAt`, `lastSnapshotError`: as in health. `lastSnapshotAt` is left out until a snapshot succeeds after this start
- `nextSnapshotAt`: the next scheduled snapshot

## Containers

Docker containers and compose stacks. They come from each host's container list: the `panopticon/containers` topic above when the agent sends it, otherwise the attributes of the `docker/docker_containers` item that every server-status agent with Docker publishes (`{"containers": [{"name", "image", "state", "health", "project", "update"}], "omitted": n}`). While a host's topic has arrived within the last 30 min its attributes list is ignored, so an agent that is downgraded falls back on its own.

### Nodes and links

| Node | Kind | Id | Name | Links |
|---|---|---|---|---|
| A container | `container` | `<host>.<container name>` | the container name | `member_of` its stack, or `runs_on` the host without a compose project |
| A compose project on one host | `stack` | `<host>.stack.<project>` | the project | `runs_on` the host |

Ids are lowercased and every character outside `[a-z0-9._-]` becomes `-`. An id that does not fit in 64 characters is cut and gets `-` and 6 hex of a SHA-256 of `<host>/<name>` (`<host>/stack/<project>` for a stack). Two names that only differ in case keep the plain id for the lowercase one; the others get the hash suffix. Compose names a container `<project>-<service>-<n>`, so a recreated container keeps its node.

The nodes have `source: "docker"` and `parent` set to the host. The links have `origin: "docker"` and `failurePasses: true`, so a host down folds its stacks and containers, a whole stack down folds its containers, and one container down opens alone. A Docker link deleted on the map is not drawn again (the key `docker:<from>:<type>=<to>` is recorded like the import's keys); a container moved to another project gets its new `member_of` link and loses the old one.

### Items

On a container (keys under `container/`): `state` (text: running, exited, restarting...), `running` (bool), `image` (text), `project` (text), `update_available` (bool), `healthy` (bool, only with a healthcheck), `restarting` (bool). With the topic also `restart_count`, `exit_code`, `restart_policy`, `id`, `started`, `service`, `working_dir` and `down` (bool). `restarting` is true while Docker says restarting, or with the topic when `restart_count` grew by 3 or more within 10 min. `down` exists only when the restart policy is known: true for a stopped container whose policy is `always` or `unless-stopped`, or `on-failure` after a non-zero exit, that is not a one-off (`compose run`). A container labelled `panopticon.watch: "false"` gets no `healthy`, `restarting` or `down` item.

On a stack (keys under `stack/`): `state` (`up`, `degraded`, `down`, `stopped`), `containers`, `running`, `unhealthy`, and with the topic `expected` (members meant to run).

### State

A running, restarting or paused container is up. A stopped container is down only when it is meant to run (from the topic); otherwise it reads `unknown` (a stopped one-shot job is not a fault). A stack is down only when at least one member is known to be meant to run and none of those runs; a stack whose members all stopped without that knowledge reads `unknown`. Containers and stacks of a host whose agent stopped sending read `unknown`, never `stale`: the host carries the fault once.

### Gone and forgotten

A container or stack missing from a complete list is gone: `goneSince` is set on the node, it reads `unknown`, its issues clear and nothing new opens on it (gone is not down: `docker compose down` pages nothing). Nothing is marked gone from a list with `omitted` above 0, a topic with `complete: false`, a retained message replayed by the broker, or a host that is not up. A container that comes back clears `goneSince` and keeps its node, links, position and history. Seven days after it left, a gone node is forgotten like `DELETE /api/nodes/{id}` (issues closed, items and links removed), unless it has manual edits (a position, a doc, a tag or a hand-made link): then it is kept as a manual node. The sweep runs every 10 min.

### Default rules

Seeded once per database, also into a database seeded before they existed, without touching other rules (meta key `rules_seeded_docker`; a deleted one is not recreated):

| Rule | Selector | Raise, clear | Default |
|---|---|---|---|
| Container unhealthy | kind `container`, `container/healthy` | `== 0` for 2 min, `== 1` for 2 min, warning | on |
| Container restarting | kind `container`, `container/restarting` | `== 1` for 5 min, `== 0` for 5 min, warning | on |
| Container down | kind `container`, `container/down` | `== 1` for 2 min, `== 0` for 1 min, warning | off: turn it on once the agents send the topic; hosts without it have no `down` item |
| Container image update available | kind `container`, `container/update_available` | `== 1`, `== 0`, warning, digest `daily 08:00`, track never, triage off | on |
| Stack down | availability, kind `stack` | 2 min, 1 min, critical | on; raises only with the topic (see State) |

Issue titles name host, project and container: `nimbus / toolbox / toolbox-gitea-1 restarting` (the compose service replaces the container name when the topic gives it), `nimbus / toolbox down`.

### GET /api/containers

Per host with containers, its stacks with their containers, then the containers without a compose project. Hosts and stacks are sorted by name.

```json
{
  "hosts": [{
    "id": "nimbus", "name": "nimbus", "state": "up",
    "stacks": [{
      "id": "nimbus.stack.toolbox", "name": "toolbox", "state": "up", "stack": "degraded",
      "total": 4, "running": 3, "unhealthy": 0, "detail": "3 of 4 running", "issues": 0, "foldedInto": null,
      "containers": [{
        "id": "nimbus.toolbox-gitea-1", "name": "toolbox-gitea-1", "state": "up",
        "docker": "restarting", "health": "", "restarting": true, "image": "lscr.io/linuxserver/gitea:1",
        "update": false, "restartCount": null, "exitCode": null, "detail": "restarting",
        "issues": 0, "foldedInto": null
      }]
    }],
    "containers": []
  }],
  "suggestions": [{"node": "mqtt", "entity": "wren.stack.mqtt", "reason": "same name as mqtt", "at": "2026-12-08T18:50:09Z"}]
}
```

`state` is the node state; `docker` the engine's word; `health` is `healthy`, `unhealthy` or `""` without a healthcheck; `restartCount`, `exitCode`, `restartPolicy` and `started` are null or left out without the topic; `goneSince` is set on a gone container or stack. `detail` is the phrase the screens show (also on `GET /api/map` nodes): `restarting`, `unhealthy`, `exited (137)`, `gone`, or for a stack `3 of 4 running, 1 unhealthy`.

`suggestions` lists hand-made or imported map nodes whose id or name equals a container name, a compose service or a project, ignoring case: they look like the same thing. Nothing is merged and no duplicate is created silently: the container node exists on its own and the suggestion waits for the owner (see [Map node bindings](#map-node-bindings)). Suggestions are held in memory and found again on the next list.

`GET /api/hosts` rows carry `containers` (`total`, `running`, `unhealthy`, `restarting`, `updates`) from the host's `docker/*` items; left out on a host without Docker.

## Disks

Every physical disk that a server-status agent reports (component `disk-<serial slug>` on the host node) gets a health score. The agent's items are `disk-<slug>/<leaf>` with the leaves `disk_health` (bool, true means the SMART overall status failed), `disk_temperature` (°C), `disk_power_on_hours`, `disk_power_cycles`, `disk_reallocated_sectors`, `disk_pending_sectors`, `disk_offline_uncorrectable`, `disk_crc_errors`, `disk_percentage_used`, `disk_available_spare`, `disk_media_errors`, `disk_unsafe_shutdowns`, `disk_data_written`, `disk_model`, `disk_serial`, `disk_firmware`, `disk_capacity`, `disk_rotation` (`SSD` or `<n> rpm`) and, from agent 1.4.0, `disk_self_test_status` (`passed`, `failed`, `aborted`, `in progress`, `none`), `disk_self_test_type`, `disk_self_test_power_on_hours` and `disk_self_test_age_hours`. Items an agent or a disk does not have are absent.

### Score item

`internal/disks` writes the number item `disk-<slug>/disk_health_score` (0 to 100, no unit, source `disks`) on the host node, named "<disk name> health score". It is recomputed when an item of the component changes (at most once in 2 s, and every minute) and carries the time of the disk's newest input, so a host that stops reporting leaves it stale. Nothing is written for a disk whose values are all retained. The item's attributes are `{"reasons": [{"label": "6 pending sectors", "points": -32}]}`, worst first, held in memory.

The formula starts at 100 and takes off the following for each item the agent reports; a missing item costs nothing:

| Item | Penalty |
|---|---|
| `disk_pending_sectors`, `disk_offline_uncorrectable` | 20 for the first sector and 2 for each further one, at most 45 each |
| `disk_reallocated_sectors` | 1 to 4: 5, 5 to 19: 10, 20 to 99: 20, 100 or more: 30 |
| `disk_media_errors` | 1 to 9: 20, 10 or more: 40 |
| `disk_crc_errors` | 1 to 9: 3, 10 to 99: 6, 100 or more: 10 |
| `disk_percentage_used` (wear) | 50 to 79: 10, 80 to 89: 25, 90 to 99: 40, 100 or more: 50 |
| `disk_available_spare` | below 50: 10, below 20: 25, below 10: 40 |
| `disk_temperature`, SSD (rotation `SSD` or missing) | 70 to 74: 5, 75 to 79: 15, 80 or more: 30 |
| `disk_temperature`, HDD (rotation names a speed) | 45 to 49: 5, 50 to 54: 15, 55 or more: 30 |
| Latest self-test | older than 720 power-on hours (`disk_self_test_age_hours`), or status `none`: 5. Nothing without self-test items (agents before 1.4.0) and nothing while a test is in progress |

The score is never below 0. A failed overall SMART status (`disk_health` true) caps it at 5 and a failed latest self-test at 10; the cap is the first reason, with the points it took off (0 when the penalties were lower already). An aborted test is not a failure.

### Default rule

Seeded once per database, also into a database seeded before it existed, without touching other rules (meta key `rules_seeded_disks`; a deleted one is not recreated):

| Rule | Selector | Raise, clear | Default |
|---|---|---|---|
| Disk health low | kind `host`, `disk-*/disk_health_score` | `< 60` for 5 min, `>= 60` for 5 min, warning; worse `< 30` for 5 min, critical | on |

The SMART review rules act on items derived on the host node (source `smartreview`). Seeded once per database (meta key `rules_seeded_smart`), on, triage off:

| Rule | Selector | Raise, clear | Default |
|---|---|---|---|
| SMART replace verdict | kind `host`, `disk-*/smart_verdict` | `>= 2`, clear `< 2`, warning; worse `>= 3`, critical | on |
| SMART review failed | `disk-*/smart_verdict` | `< 0`, clear `>= 0`, warning | on |
| SMART test overdue | `disk-*/smart_test_overdue` | true for 1 h, clear false, warning | on |
| SMART test runner failed | `smart-tests/runner_failed` | true for 5 min, clear false, warning | on |
| SMART redundancy at risk | `*/smart_group_at_risk` | true, clear false, critical, on the array component | on |

Notes on the derived items: a failed review writes `-1`, except over an earlier verdict of replace soon or worse, which keeps its value with the attribute `reviewFailed` so the open issue keeps paging. `smart_test_overdue` counts only passed or failed tests of the scheduled type and only for disks the schedule tests (`disks`, `arrays`, `exclude` of the published config). The redundancy item is written for md levels raid1, raid5 and raid6 and ZFS mirror, raidz1, raidz2 and raidz3 vdevs only (not raid10 or stripes), and only from a complete storage layout. The items of a removed disk are retired (set to their clear value, then removed) once its host is up, still reports other disks and the disk has been silent for 48 h. An admin can retire them at once with [POST /api/disks/{component}/retire](#post-apidiskscomponentretire).

Disk issue titles name the disk serial first, with the device in brackets: "host1 Disk ZR5XYZ90 (sdf) SMART verdict at 3", so a title stays right when a replacement takes the device name. The derived items are named the same way ("Disk ZR5XYZ90 (sdf) health score"). A disk without a serial keeps its device name. Open issues keep the title they were raised with until they get worse; the worse step builds the title again, in the new form.

### GET /api/disks

The physical disks of every host, worst score first, then by host and name; `?host=<node id>` lists one host's. An empty list when no agent reports disks. The score is computed on the spot with the same function that writes the item, so the two never differ. Virtual disks (the disks of a VM as the guest sees them: a model starting QEMU, VBOX, VMware, VirtualBox, virtio, Msft Virtual, Virtual disk, Red Hat VirtIO, Xen, Google PersistentDisk or Amazon Elastic Block Store, or a `vd*` or `xvd*` device with no serial and no model) are listed after the physical ones, by host and name, with `"virtual": true` and only identity fields: `id`, `host`, `hostName`, `hostState`, `name`, `model`, `serial`, `ssd`, `capacityBytes`, `seen`, `label`, `silent`, and `holds` and `chains` where a layout reports them. They have no `score`, `reasons`, `failed`, `temperature`, `selfTest`, `scoreItem`, `verdict` or `last_test`, get no health score item, no SMART review and no self-test, and a disk that turns out to be virtual has its score item removed. A disk passed through to a guest keeps its own model and serial, so it stays physical. Physical rows have no `virtual` field.

```json
[{
  "id": "disk-zr5def34", "host": "nimbus", "hostName": "nimbus", "hostState": "up",
  "name": "Disk sdc", "model": "ST8000VN004-2M2101", "serial": "ZR5DEF34", "rotation": "7200 rpm", "ssd": false,
  "score": 7,
  "reasons": [{"label": "self-test failed", "points": 0}, {"label": "140 pending sectors", "points": -45}],
  "failed": false, "temperature": 53, "powerOnHours": 70400, "wearPercent": null, "spare": null,
  "capacityBytes": 8000000000000,
  "selfTest": {"status": "failed", "type": "extended", "ageHours": 40, "powerOnHours": 70360},
  "seen": "2026-12-09T10:00:00Z", "scoreItem": "disk-zr5def34/disk_health_score"
}]
```

A row also carries `smartTests` (boolean, camelCase): true when the host's agent reports the `smart-tests` feature, so a client knows whether it can ask for a test without reading `GET /api/smart/hosts`. With SMART diagnostics on, a row also carries `verdict` (the verdict of the newest finished review: `healthy`, `watch`, `replace_soon` or `replace_now`), `verdict_at` (when that review finished) and `last_test` (`{"type", "result", "at"}`, the newest self-test whatever its result). Each is left out when there is none, for example `"verdict": "watch", "verdict_at": "2026-12-12T03:10:00Z", "last_test": {"type": "long", "result": "passed", "at": "2026-12-12T02:58:00Z"}`.

`label` names the disk serial first, `"ZR5DEF34 (sdc)"`, or the device alone without a serial. `silent` is true when the host is up but the disk has sent nothing for longer than the host's stale time; `label` then reads `"ZR5DEF34 (was sdc)"`, since the device name may already belong to another disk. `replaces` lists the retired disks this one was named as the replacement of, newest first: `[{"component": "disk-zr5abc12", "serial": "ZR5ABC12", "device": "sdf", "retiredAt": "2026-12-20T09:00:00Z"}]`; it is left out when there are none.

`name` is the agent's name for the disk. `failed`, the temperature, wear, spare and capacity fields are null when the agent does not report them, and `selfTest` is null for an agent without the self-test items. `hostState` is the node state of the host (`up`, `down`, `stale`, `unknown`). `seen` is the newest time an item of the disk arrived.

### POST /api/disks/{component}/retire

Marks a disk removed. Admin only. The body is optional: `{"replacedBy": "disk-zr5xyz90", "note": "swapped in bay 3"}`; `replacedBy` is the component of another disk of the same host, and `note` is at most 500 characters. A component that is on more than one host also needs `"host": "<node id>"`.

What it does:

- the disk's items, the agent's and the derived ones (score, SMART verdict, test overdue, storage layout items), leave the state and the database at once, as the 48 h silence rule would retire them
- each of its issues that is open, snoozed or ignored gets the comment "Disk removed by alex; replaced by ZR5XYZ90" (plus the note) by the caller and then recovers ("Recovered: disk removed"), so the channels route it as any other recovery
- the retirement is stored: component, serial, device and model, host, when, who, the replacement (component, serial and device as they were) and the note

The answer is `{"retirement": {...}, "resolvedIssues": [12], "removedItems": 18}`. `404` for a component no host reports; `409` when the disk already has a retirement in force; `400` for a bad body, a `replacedBy` that is the disk itself or not a disk of the host, or a component on several hosts without `host`; `503` when the service is off.

The broker may replay retained values of the removed disk after a reconnect or a restart. Those values (they carry no time) are dropped again, every minute, and so are derived items written again for the disk; an issue raised on them in between resolves with the same note, by `core`. A disk that really reports again, with an agent value newer than its last report before the retirement (`lastSeen` in the record), ends the retirement: the record gets `returnedAt` and the disk comes back as a normal disk, its items starting from the new values (its SMART verdict comes back from its latest stored review).

### GET /api/disks/retired

The retirements, newest first; `?host=<node id>` lists one host's. Each row is the stored record plus `label`, the retired disk serial first with its old device: `"ZR5ABC12 (was sdf)"`.

```json
[{
  "id": 3, "node": "nimbus", "component": "disk-zr5abc12", "serial": "ZR5ABC12", "device": "sdf", "model": "ST8000VN004-2M2101",
  "retiredAt": "2026-12-20T09:00:00Z", "retiredBy": "alex",
  "replacedBy": "disk-zr5xyz90", "replacedBySerial": "ZR5XYZ90", "replacedByDevice": "sdf",
  "note": "swapped in bay 3", "label": "ZR5ABC12 (was sdf)"
}]
```

`lastSeen` is the time of the disk's newest report before it was retired. `device` is empty when the agent named the disk in its config rather than "Disk sdX". A retirement that ended is left out of the `replaces` of `GET /api/disks`. `returnedAt` is set, and `label` reads `"ZR5ABC12 (sdf)"`, for a disk that reported again after it was retired. Without the service the list is empty.

## SMART diagnostics

Scheduled self-tests run in the server-status agent (1.7.0 or later). Panopticon stores each result, has an AI task review it and shows the verdict per disk. Reads need a sign-in; the two `POST` endpoints are for administrators (see "Who may write" below). The endpoints answer `503` (`{"error": "SMART diagnostics are off"}`) when no SMART store is wired. Field names are camelCase, except `verdict_at` and `last_test` on `GET /api/disks`.

### GET /api/smart/hosts

One row per host that reports a `disk-*` component, sorted by node id. This is what Settings > SMART diagnostics shows.

```json
{
  "hosts": [{
    "node": "host1", "name": "host1", "agentVersion": "1.7.0", "feature": true,
    "schedule": {"enabled": true, "type": "long", "every": "monthly", "day": 15, "window": "01:00-05:00", "disks": "arrays", "arrays": ["md0"]},
    "lastRun": {"runId": "r-2026-12-15", "startedAt": "2026-12-15T01:00:00Z", "endedAt": "2026-12-15T04:12:00Z", "counts": {"passed": 2}},
    "nextRun": "2027-01-15T01:00:00Z",
    "run": {"runId": "r-2026-12-15", "runState": "finished", "disks": []},
    "groups": [{"name": "md0", "firstCycleDone": true}],
    "setup": {},
    "diskCount": 2
  }],
  "leftOut": 3
}
```

- `feature` is true when the agent's manifest names the `smart-tests` feature. `schedule` comes from the agent's published config (`smart_tests`), else from the manifest block, and is left out when neither has one; `day` can be a number or a word
- `lastRun` summarises the run of the newest stored test: its start and end and the count of each result. `nextRun`, `run` (the agent's retained run state) and `lastError` are left out when the agent reports none
- `groups` lists the redundancy groups of a host that has the feature: an md array or ZFS pool, or a disk on its own, named by its component. `firstCycleDone` is true when every member has a passed or failed long test with a finished review. The list is empty without the feature
- `setup` says what a host that does not run tests needs. `reason` is `update` (agent older than 1.7.0; `version` set), `snippet` (1.7.0 or later but the manifest lacks the feature; `snippet` is the `smart_tests` block to add and `configPath` the file to add it to, `/etc/server-status/config.yaml` when the agent published no path) or `panopticon_off` (no manifest, so the agent does not publish for Panopticon). `setup` is an empty object when the host runs tests. The snippet names the arrays and pools of the host's storage layout (`disks: arrays`, `arrays: [...]`), or `disks: all` without a layout
- `leftOut` counts the host nodes, not gone, that report no disk and are not listed

### GET /api/smart/tests

Stored self-test results, newest first. Query: `node`, `component` (a disk, `disk-<serial slug>`), `limit` (default 50, at most 500), `payload=1`.

```json
[{
  "id": 41, "node": "host1", "component": "disk-ser0003", "serial": "SER0003", "device": "sda", "groups": ["md0"],
  "type": "long", "runId": "r-2026-12-15", "startedAt": "2026-12-15T01:00:00Z", "endedAt": "2026-12-15T03:40:00Z",
  "result": "passed", "powerOnHours": 31200
}]
```

`result` is `passed`, `failed`, `aborted`, `timeout`, `skipped` or `error`. `serial`, `device`, `groups`, `runId`, `detail`, `lbaFirstError`, `retries`, `reportLost` and the times are left out when empty. `reportLost` marks a result whose report the agent could not deliver: it has no payload and no review. The raw `smartctl` payload (`payload`, with `arrays` and, when the agent sent a non-zero smartctl exit status, `smartctl_exit_bits`) is left out unless `payload=1`; it is pruned after `storage.retention.smart_payload_days` (default 730 days), except for the 3 newest tests of a disk.

### GET /api/smart/reviews

The reviews of one disk, newest first. Query: `component` (required, else `400`), `limit` (default 20, at most 200).

```json
[{
  "id": 17, "testId": 41, "node": "host1", "component": "disk-ser0003", "trigger": "test", "target": "claudecode",
  "state": "done", "verdict": "watch", "baseVerdict": "watch", "confidence": "medium",
  "summary": "Disk SER0003 passed its long test. Reallocated sectors rose from 0 to 2.",
  "reasons": [{"signal": "Reallocated_Sector_Ct", "evidence": "2, was 0 on 2026-11-15", "weight": "minor"}],
  "arrayRisk": "none", "actions": ["Re-check after the next long test"],
  "costUsd": 0.04, "tokens": 5200, "attempts": 1,
  "createdAt": "2026-12-15T03:41:00Z", "finishedAt": "2026-12-15T03:42:10Z"
}]
```

`trigger` is `test` (a finished test), `score_drop` (the health score is 15 points or more below the score of the last finished review, at most once per disk per 7 days) or `manual`. `state` is `pending`, `deferred`, `done` or `failed`. `deferred`: the task's share of the target's daily cap (or the cap itself) was used up; the review becomes `pending` again at the next UTC midnight, and issue triage keeps the rest of the cap. `pending`: waiting to run; after a target error it waits 1 h and carries `attempts` above 0, and after 3 attempts without an answer it is `failed` with the last error in `summary`. A review with no target to run on stays `pending` without counting an attempt. `attempts` is left out when 0. `verdict` is `healthy`, `watch`, `replace_soon` or `replace_now`, `confidence` is `low`, `medium` or `high`, `arrayRisk` is `none`, `reduced` or `at_risk`. `verdict`, `baseVerdict` and `arrayRisk` are computed by fixed rules, not by the AI target, which writes `summary`, `reasons` and `actions` and cannot change them. Base verdict: `replace_now` for a failed SMART overall status, a failed newest self-test (the newest one that passed or failed; timeouts and aborts do not count), pending or offline uncorrectable sectors above 0, an NVMe critical warning, or a failure counter (reallocated sectors, reported uncorrectable errors, NVMe media errors) that rose in each of the last two report intervals; `replace_soon` for a failure counter that rose since the previous report, NVMe spare below its threshold or NVMe wear at 100% or more; `watch` for a failure counter above 0 but stable, an attribute at or below its threshold now, a past threshold crossing on attribute 5, 187, 197 or 198, or no readable report; `healthy` otherwise, whatever the drive's age, load cycles, temperature history, CRC errors or vendor-encoded error rates. `baseVerdict` is the verdict on the drive's own evidence, before the array raise: `verdict` is one step above it when `arrayRisk` is `at_risk` (the array is degraded or a partner drive is degrading) and equal to it otherwise. The array is also at risk while it is degraded or rebuilding (sync action `recover`). `arrayRisk` is `reduced` when no partner is degrading but one has a base verdict of `watch` or reallocated sectors above 0. A partner counts as degrading only on its own condition: a failed self-test, pending or offline uncorrectable sectors above 0, or a base verdict of `replace_soon` or worse. A partner with stable reallocated sectors does not raise the drive next to it; like a partner with a base verdict of `watch`, it makes `arrayRisk` `reduced`. Array members and state come from the current storage layout; a report from an older test adds only the firmware, so a disk swapped out since then is not listed as a partner. The review of a drive is shown each partner's base verdict and counters, never the partner's final verdict, so two mirrored drives cannot keep each other raised. `baseVerdict` is left out for reviews stored before it was kept; for those the partner's counters and newest test stand in. The raw reply text of the target is never served. A failed review has the error in `summary`.

### POST /api/smart/reviews

Body `{"component": "disk-ser0003"}`. Queues a manual review of the disk and answers `202 {"id": 18, "component": "disk-ser0003"}`. `400` for a value that is not a disk component, `404` for a disk no host reports, `503` when reviews are off. Administrators only.

When the newest passed or failed long test of the disk has a failed review, that review is queued again, still linked to the test, and its id comes back. When that test has no review at all, the new review is linked to it. Either way the test then counts toward `firstCycleDone` once the review is done. In every other case the request is an ordinary manual review with no test.

### POST /api/smart/hosts/{node}/run

Body (optional): `{"disks": ["disk-ser0003"], "type": "long"}`. `disks` are components or device names of that node and go to the agent as device names; `type` is `long` or `short`. An empty body leaves the choice to the agent. Publishes the agent command `smart-test-run` (not retained) and answers `202 {"node": "host1", "command": "smart-test-run", "topic": "<base>/host1/cmd/smart-test-run"}`. `400` for an unknown type or disk, `404` for an unknown node, `409` when the agent reports neither the `smart-tests` feature nor the command, `503` when MQTT is off. The agent's own checks (busy, maintenance, a running resync) still apply. Administrators only.

### Who may write

Both `POST` endpoints are administrator only. The role guard that covers every route answers `403` (`this needs an admin`) to a viewer; the `GET` endpoints under `/api/smart` stay readable by a viewer. An MCP bearer token is accepted on `/mcp` only, so on these routes it is refused with `401`. As for every write, a request with a body needs `Content-Type: application/json`, and a browser request from another site is refused with `403`.

### SMART MCP tools

Two read-only tools in their own toolset, listed only when SMART diagnostics are wired. Neither returns a raw payload or a review's raw reply text.

| Tool | Input | Returns |
|---|---|---|
| `list_smart_tests` | `node` or `component` (one is required), `limit` (default 20, at most 100) | The tests newest first: `id`, `node`, `component`, `device`, `type`, `result`, `detail`, `startedAt`, `endedAt`, `powerOnHours` |
| `get_smart_review` | `component` (required) | The newest finished (`done`) review of the disk: `id`, `component`, `trigger`, `state`, `verdict`, `baseVerdict`, `confidence`, `summary`, `reasons`, `arrayRisk`, `actions`, `createdAt`, `finishedAt`; plus `newer` (`{"state", "createdAt"}`) when a later review exists that is queued, deferred or failed, so the drive's verdict is not hidden by a review in flight. With no finished review, the newest review in its own state. The error `no review of "<component>"` when there is none |

## Storage layout

What the disk layout view reads and serves: the block device topology a `server-status` agent (v1.5.0 or later) publishes on the [panopticon/storage](#topic-panopticonstorage) topic, joined with the disk health scores, array and pool items and filesystem usage Panopticon already holds. The latest layout of each host is kept in memory and in SQLite (migration 0027, table `storage_layouts`, one row per node). Panopticon reads it and shows it; it is a view of the host's own report, never a source of truth for what the host should have.

A host with an agent but no layout yet is listed with `reported: false`; the host (`GET /api/storage/{node}` and `?detail=1`) then carries its physical disks in `disks` (the `GET /api/disks` rows) so the screen has something to show. Every host also carries `virtualDisks`, its virtual disks (the `GET /api/disks` rows with `"virtual": true`, which have no score or SMART fields); it is left out when there are none. The counts are `diskCount`, `stackCount` and `mountCount`, so they do not clash with the host's `disks` and `stacks` lists.

### GET /api/storage

One summary per host that has a layout or an agent, in a stable order (guests after their hypervisor). An empty list when no layout tracker is wired. `?detail=1` returns the full hosts (the `GET /api/storage/{node}` shape) in the same order, so the screen can filter them without a request per host.

```json
[{
  "node": "host1", "name": "host1", "kind": "host", "state": "up",
  "reported": true, "asOf": "2026-12-10T10:00:00Z", "complete": true,
  "diskCount": 5, "stackCount": 4, "mountCount": 6, "worstScore": 92, "attention": 1
}]
```

`state` is the node state as `GET /api/hosts` gives it. `parent` (the hypervisor) is left out for a host with none. `asOf` is the payload's `at` (clamped to one minute ahead of now) and moves on every arrival, also when the layout is unchanged; it is left out until a payload arrived. `complete` is false when the newest payload is incomplete, and `error` then carries its message. `diskCount` counts distinct physical disks, `virtualDiskCount` the virtual ones (left out when there are none; a virtual disk is a disk row marked `virtual`, see below), `stackCount` the stacks without network mounts, `mountCount` the mounts of the payload (the host's own `stacks` and `disks` are lists, see below), `worstScore` the lowest health score of the host's disks (left out when none has one) and `attention` the stacks that need attention.

### GET /api/storage/{node}

`200` with the host, `404` (`{"error": "unknown node"}`) when neither the state nor the layout tracker knows it. The summary fields above, plus:

```json
{
  "node": "host1", "name": "host1", "kind": "host", "state": "up", "reported": true,
  "asOf": "2026-12-10T10:00:00Z", "complete": false, "error": "zpool status failed",
  "diskCount": 5, "stackCount": 4, "mountCount": 6, "worstScore": 92, "attention": 1,
  "lastCompleteAt": "2026-12-10T09:50:00Z",
  "stacks": [{
    "id": "zfs:tank", "kind": "zpool", "attention": true,
    "components": ["pool-tank", "pool-tank/mirror-0", "disk-ser0003", "disk-ser0004"],
    "mounts": ["tank-media"],
    "rows": [
      {"id": "zfs:tank", "label": "tank", "type": "zpool", "depth": 0,
       "size": 7999000000000, "usedPct": 61.2, "usedLevel": "ok",
       "state": "DEGRADED", "stateLevel": "warning"},
      {"id": "zfs:tank/mirror-0", "label": "mirror-0", "type": "vdev", "depth": 1,
       "state": "DEGRADED", "stateLevel": "warning"},
      {"id": "sdd1", "label": "sdd1", "type": "part", "depth": 2,
       "disk": "Disk sdd", "component": "disk-ser0004", "size": 8000000000000,
       "score": 92, "scoreLevel": "ok", "state": "FAULTED", "stateLevel": "critical",
       "errors": "cksum 12"}
    ]
  }],
  "guests": [{"node": "vm101", "name": "vm101", "vmid": 101, "reported": true}],
  "servedTo": [{"node": "vm101", "name": "vm101", "target": "/mnt/media", "fstype": "nfs4", "path": "tank/media"}]
}
```

- `stacks`: one stack per group of devices built on each other, headed by an md array, a ZFS pool, an LVM volume group, a crypt device or a bare disk (`kind` `md`, `zpool`, `lvm`, `crypt`, `disk`, `other`; `other` is also what a network mount or a device in no other stack gets). Within each of those two groups stacks are ordered md, zpool, lvm, crypt, disk, other. `rows[0]` is the header; `depth` makes the tree. `attention` is true when any row of the stack has a `warning` or `critical` state, usage or score level; stacks that need attention come first. `components` lists the item components the stack covers (`disk-*`, `raid-*`, `pool-*`, `pool-<pool>/<vdev>`) and `mounts` the `fs_*` mount slugs, so the screen can link issues and items to it
- A row carries what it has and leaves out the rest: `type` (the payload type: `disk`, `part`, `md`, `zpool`, `vdev`, `dataset`, `zvol`, `lvm-pv`, `lv`, `crypt` and so on), `disk` and `component` on a disk or member partition row, `size`, `parts` (the partition strip of a disk row: `id`, `size`), `usedPct` and `usedLevel`, `errors` (ZFS counters as text), `score` and `scoreLevel` (the disk's health score), `state` and `stateLevel` (`ok`, `warning`, `critical`), `role` (`spare`, `faulty`, `cache`, `log`, `special`), `mount`, `readOnly`, `links`, `ref` and `virtual`. `virtual: true` is set on a `disk` row whose disk is virtual (model QEMU, VirtualBox, VMware, virtio, Hyper-V, Xen, Google PersistentDisk or Amazon Elastic Block, or a `vd*` or `xvd*` device with no serial and no model; the same rule as `virtual` in `GET /api/disks`), and on the stack when it is a bare disk stack (`kind` `disk`). A virtual disk has no `score` and does not count in `diskCount` or `worstScore`; a disk passed through from the hypervisor keeps its own model and serial and stays physical. A disk whose partitions are all claimed has no row of its own: its partition rows carry the `disk` tag and `component`
- `state` of an md row reads `<active>/<total> <word>`, for example `2/2 active` or `1/2 degraded`; `word` is the array state, or `degraded` when the agent says so. A disk with no SMART row (a virtual disk, a USB bridge) has no `score`, and its stack still builds
- Pool and vdev rows take their health and capacity from the `pool-*` items, md rows from the `raid-*` items, and mount rows their usage from `fs_usage/<slug>`. When two mounts slug to the same value, `/` owns the figure and the other mount shows no usage; when neither is `/`, none does
- `links` on a row: `{"node": "<node id>", "text": "..."}`, `node` left out when the target is not a monitored node. A zvol, dataset or LV named `vm-<vmid>-disk-<n>`, `base-<vmid>-disk-<n>` or `subvol-<vmid>-disk-<n>` links to the guest with that vmid on the hypervisor, from the Proxmox integration's guest config. A disk passed through to a VM shows in full under the guest and as a one-line reference (`ref: true`, text `passed through to <guest> (<vmid>)`) under the hypervisor. A network mount (`nfs`, `cifs` and the like) links to the host and dataset it comes from, when that host is monitored
- `guests`: the guests of a hypervisor that have a layout or an agent (`vmid`, `reported`). `servedTo`: the mounts of other nodes that this node's storage serves (`target` on the client, `path` on the server). Both are empty lists when there are none
- `lastCompleteAt` and `error` appear when the newest payload is incomplete. Every section the incomplete payload lacks is then taken from the last complete one: devices, ZFS devices and mounts when `devices` is absent, the ZFS objects and `zfs_devices` when `missing` holds `zfs`. The `md` objects of the arrays are taken from the last complete report when `missing` holds `md`, and the mounts when `mounts` is absent. A ZFS mount of the incomplete payload (`fstype` `zfs`, no `device`) points at its restored dataset and is never listed as a network mount. `lastCompleteAt` is set in each of these cases. `note` carries a sentence when the node has no layout yet ("No storage layout has been reported by this node.")
- Times are UTC RFC 3339

### Derived items and issues

Each layout writes items on the host node with source `disklayout`, so the rules engine treats them like any other:

| Item | Type | Meaning |
|---|---|---|
| `disk-<slug>/zfs_device_errors` | number | READ + WRITE + CKSUM summed over the disk's pool devices; 0 while the pool is not `ONLINE` |
| `disk-<slug>/md_member_faulty` | bool | the disk's partition is a faulty member of an md array that still reads clean (a spare took over); false while the array is `degraded` |
| `raid-<md>/array_member_left` | bool | a member left the array and is not back in a complete report |
| `pool-<pool>/<vdev>/array_member_left` | bool | the same for a ZFS vdev; a pool of plain-disk vdevs uses `pool-<pool>/array_member_left` |

Items carry the attribute `{"title": "<text without the host>"}`, and an issue title is the host's name plus that text: "host1 Disk sdd: 12 ZFS errors (tank mirror-0)", "host1 md0: sdb1 faulty, array clean on spare", "host1 tank mirror-0: sdd1 left the pool", "host1 md0: sdb1 left the array". A derived item follows its host's freshness: it goes stale when the host does. While an array or pool is degraded (md `degraded`, pool state other than `ONLINE`) its three items read 0 or false, because the state items already raise an issue.

`array_member_left` compares members by a stable key (the disk's component plus the partition suffix), so a member that came back as `sdc` after being `sdb` is not left. The left members are stored in `members_left` of the `storage_layouts` row, so a restart between the report that drops a member and the next one forgets nothing. An incomplete payload never raises or resolves it. It resolves when the member is back in a complete report, or 24 hours after the owner acknowledged its issue (`Issue.AcknowledgedAt`, set when its page is opened or a decision is taken); the release is per member and applies to those that left before the acknowledgement.

Rules seeded once per database, also into one seeded before they existed (meta key `rules_seeded_storage`; a deleted one is not recreated). All are warning, enabled, with no kind filter (agent nodes may be `host`, `vm` or `container`), raise and clear immediately (`0s`):

| Rule | Selector | Raise, clear |
|---|---|---|
| ZFS device errors | `disk-*/zfs_device_errors` | `[VALUE] > 0`, `[VALUE] == 0` |
| md member faulty | `disk-*/md_member_faulty` | `[VALUE] == 1`, `[VALUE] == 0` |
| Array member left | `*/array_member_left` | `[VALUE] == 1`, `[VALUE] == 0` |

A ZFS device error issue is open while READ + WRITE + CKSUM is above 0 and closes after `zpool clear`.

#### Kernel log rules

The server-status agent's kernel collector counts ATA link errors per disk from the journal and publishes boot totals plus `_recent` counts over a time window. Rules seeded once per database, also into one seeded before they existed (meta key `rules_seeded_kernel`; a deleted one is not recreated). All are enabled, with no kind filter and no routes: channel ids belong to an install, so set the routes on each rule. They carry no gate field, since the per-rule gate is not built; the gate migration defaults every rule to `ai`. The selectors start with `*/` so the item of a port with no disk mapped (`ata-<port>/...`) raises too:

| Rule | Selector | Raise | Clear | Severity |
|---|---|---|---|---|
| Disk link errors | `*/ata_link_errors_recent` | `[VALUE] > 0` at once | `[VALUE] == 0` for 5 min | warning |
| Disk dropped by kernel | `*/ata_disabled_recent` | `[VALUE] > 0` at once | `[VALUE] == 0` for 5 min | critical |
| Kernel log unreadable | `kernel_log/readable` | `[VALUE] == false` for 15 min | `[VALUE] == true` | warning |

The two `_recent` leaves carry the attribute `{"title": "<text without the host>"}` and join the storage title path: an issue title is the host's name plus that text, for example "host1 Disk sde: +1 exception, +1 link reset in 1h (ata5, this boot: exc 1, rst 1, dead 0)"; an item without a title keeps the generic threshold title. The `ata_*` items never move the disk health score.

### Holds on GET /api/disks

Each row of [GET /api/disks](#get-apidisks) gains `holds` and `chains`. `chains` lists everything the disk holds, one chain for each array or pool it is part of, found by walking up from the disk through its partitions, arrays, vdevs, encryption and LVM layers to the mounts: `{array, level, component, layers, mounts, stateLevel, passed}`. `array` and `level` are the md name and level ("md0", "raid1") or the pool and vdev ("tank", "mirror-0"); `component` is the array's or pool's item component ("raid-md0", "pool-tank"); `layers` are "encrypted" and "lvm <name>" from the bottom up; `usage` is the chain's one usage figure, `{mount, usedPct, totalBytes, freeBytes}` (a pool chain: the pool's `pool_capacity` as `usedPct`, no `mount`; any other chain: the filesystem with the largest total), and `mountUsage` lists the same for every mounted filesystem of the chain that has one. `usedPct` is the item `fs_usage/<mount slug>`, `totalBytes` is `fs_total_bytes/<mount slug>` (a pool: the size of the pool device in the storage payload) and `freeBytes` is `totalBytes` times (100 minus `usedPct`) divided by 100; the agent has no free-bytes item. A mount whose slug is shared with another mount (and is not `/`) has no figure, and a figure with no total has no `totalBytes` or `freeBytes`. `mounts` are the mount points at the top of the chain (a chain of several logical volumes lists them all; a zfs pool lists its mounted datasets); `stateLevel` is the level of the array's own row (`ok`, `warning`, `critical`); `passed` names the guest a disk is passed through to. A disk or partition mounted directly has a chain with no `array`; a disk in two arrays has two chains; a disk with nothing mounted has one chain with no mounts. `holds` is a short text built from the same chains, at most 60 characters: "md0 raid1 /, md7 raid1 /mnt/data", "tank mirror-0 /tank/media", "passed through to vm101", "/boot /data" or "not mounted" (three or more mounts read "3 mounts"). Both are left out when the disk is in no layout, and also when the chains of one request pass their cap (about 16 MB of strings per host, 64 MB over all hosts) or a crafted layout stops the walk; Panopticon then logs "storage layout chains cut short by the walk limit", at most once per host every 10 min. The disks card shows `holds` in a Holds column (setting `holds`), and the issue page of a disk, array, pool or filesystem item shows the stack the item belongs to.

#### GET /api/prefs/{key} and PUT /api/prefs/{key}

The signed-in user's saved preference under `key`, as JSON. `GET` answers the stored JSON, or 404 when nothing is saved (the page then uses its default). `PUT` takes a JSON body of at most 8 KiB and answers 204. The user is the login name (`GET /api/me`); with auth off there is one shared user. Only listed keys are accepted, anything else is 404; today `storage.physical.columns`, `{"desktop": [column ids], "narrow": [column ids]}` for the Storage screen's physical drives table. 503 when the server has no preference store.

## Session and sign-in

### Roles, cross-site check and content type

A signed-in request runs as an `admin` or a `viewer`. Break-glass users (`PANOPTICON_BASIC_USER_<NAME>`) are always administrators. OIDC users who pass `allowed_groups` are administrators too, unless `auth.oidc.admin_groups` is set: then only members of those groups are, and the rest are viewers. A viewer may `GET` every route outside the administrator-only ones, change their own password, end their own sessions, save their own preferences (`PUT /api/prefs/{key}`) and sign out. Everything else answers `403 {"error": "..."}`: every other `POST`, `PUT`, `PATCH` and `DELETE`, including the dry-run and test endpoints (rule test and check, stack light preview, channel and integration tests, issue numbers) and `/mcp`. Administrator-only for every method, `GET` included: `/api/users`, `/api/auth/*`, `/api/config` and below, `/api/ai/*`, `/api/data/*`, `/api/mcp/tokens`, `/api/integration-secrets/*` and `GET /api/integrations/secret-refs`. `/api/me` and `/api/me/*` are open to every signed-in user. An MCP token reaches `/mcp` only and an ingest sender token only its three routes; both get `401` elsewhere.

Every mutating request is checked against cross-site use: one that a browser marks as cross-site (`Sec-Fetch-Site: cross-site`, or an `Origin` that is not the request's host or the origin of `public_url`) answers `403`. A request with neither header passes. A `POST`, `PUT` or `PATCH` under `/api/` that has a body must send `Content-Type: application/json`, else `415`. No content type is needed without a body. Exempt: requests with an `Authorization: Bearer` header, `POST /api/ingest`, `POST /api/integrations/{id}/push` and `POST /api/integrations/{id}/webhook`. HTTP basic is not exempt.

Sign-in answers are the same for an unknown name, a disabled or locked account and a wrong password. A blocked address answers `429` before any password check.

### GET /api/me

```json
{"name": "alex", "method": "local", "role": "admin", "mustChangePassword": false,
 "canChangePassword": true, "mode": "both", "groups": ["monitoring-users"], "proxyWarning": false}
```

`method` is `local`, `env` (an environment user at the form), `oidc`, `basic` (HTTP basic), `token` or `none`. `groups` only for OIDC. `mode` is the effective sign-in mode (`none` when sign-in is off). `canChangePassword` is true for a local account signed in with a session. `proxyWarning` is present for administrators: true when `auth.trusted_proxies` is empty and recent requests carried forwarded headers from one address. With sign-in off the answer is `{"name": "local", "method": "none", "role": "admin", "mode": "none", ...}`.

### Pages outside `/api/`

| Route | Does |
|---|---|
| `GET /auth/sign-in`, `POST /auth/sign-in` | The form. Fields `username`, `password`, `next`. `?local=1` shows the form in mode `oidc` |
| `GET /auth/setup`, `POST /auth/setup` | First run: `token`, `username`, `password`, `password2`. Open only while no administrator can sign in and no provider or break-glass user exists |
| `GET /auth/change-password`, `POST /auth/change-password` | Forced or voluntary change for a local session: `current`, `password`, `password2` |
| `GET /auth/login`, `GET /auth/callback` | The OIDC flow. The callback of a provider test records the result and creates no session |
| `GET /auth/logout`, `POST /auth/logout` | `GET` shows a confirmation page and ends nothing; `POST` ends the session and clears the cookie |
| `GET /auth/fonts/{name}` | The fonts of these pages (Latin subsets of Atkinson Hyperlegible Next and Mono), so they never load from outside the origin. Open without sign-in like every `/auth/` route |

The session cookie is `panopticon_session` (`__Host-panopticon_session` when `Secure`), `HttpOnly`, `SameSite=Lax`. It is `Secure` only when the request shows TLS: the connection is HTTPS, or `X-Forwarded-Proto` says `https` (from any peer; an untrusted peer can only add `Secure`). The OIDC redirect URL never decides it, so a plain-HTTP sign-in at a LAN address gets a plain cookie.

A session belongs to a name and a sign-in method (`local`, `oidc`, `env`). `GET /api/me/sessions`, the end calls and every account action (disable, role change, reset, delete, sign out everywhere) touch only the sessions of the account's own method, and names match without regard to case. A provider user named like an environment user is allowed, and the two never share sessions. A session the current mode refuses is answered `401`, and provider sessions end when the issuer, client id, `allowed_groups` or `admin_groups` change.

HTTP basic is for break-glass users only; database accounts get `401`. A failed basic request counts against the client address like a failed form sign-in and writes a sign-in event (`event: sign_in`, `outcome: failed`, `method: env`, `detail` starting `http basic`). Twenty failures in 15 minutes block the address for 15 minutes, and a blocked address is answered `401` without a password check. Break-glass users are never locked, and a good request is not counted.

### Your account

| Endpoint | Answer |
|---|---|
| `POST /api/me/password` | Body `{"current": "...", "new": "..."}`. Changes the signed-in local user's password and ends their other sessions. `200 {"sessionsEnded": n}`; `400` for a password that breaks the rules (12 to 256 characters, not the username, not a common password) or equals the current one; `403` for the wrong current password or an account without a password here; `429` when the address or account is blocked |
| `GET /api/me/sessions` | The user's live sessions: `[{id, method, current, createdAt, lastSeenAt, expiresAt, remote, userAgent}]`. `id` is a prefix of the stored hash, not the cookie |
| `DELETE /api/me/sessions/{id}` | Ends one of the user's own sessions. `200 {"revoked": true}`; `404` for any other id |
| `POST /api/me/sessions/revoke-all` | Sign out everywhere, this session included. `200 {"revoked": n, "signedOut": bool}`, and the cookie is cleared |

### Users (administrators)

A user is `{id, username, source, role, disabled, mustChangePassword, locked, lockedUntil, readOnly, hasPassword, createdAt, createdBy, passwordChangedAt, lastSignInAt, lastSignInMethod}`. `source` is `local`, `oidc` or `environment` (a break-glass user). `id` is a string: `"7"` for a database user, `"env:admin1"` for an environment user, which is `readOnly` and answers `409` to every change. No answer holds a password hash.

| Endpoint | Does |
|---|---|
| `GET /api/users` | Database and break-glass users, sorted by name |
| `POST /api/users` | Body `{"username", "role": "admin" \| "viewer" (default viewer), "password" \| "generate": true, "mustChangePassword"}`. `201` with the user; with `generate` the answer carries `password` once (20 characters, `Cache-Control: no-store`) and the account must change it at first sign-in. `400` for a bad name or password, `409` for a taken name or an environment user's name |
| `PATCH /api/users/{id}` | Body, any of `{"role", "disabled", "unlock": true}`. Changing the role or disabling ends the user's sessions. `409` when it would demote or disable the last administrator who can sign in under the current mode. Answers the user |
| `DELETE /api/users/{id}` | Deletes the user and ends their sessions; audit rows stay. `409` for the last usable administrator. `{"deleted": true}` |
| `POST /api/users/{id}/reset-password` | New generated password, shown once in `password`, sessions ended, lock cleared, must change at next sign-in. `400` for an OIDC account |
| `POST /api/users/{id}/revoke-sessions` | `{"revoked": n}` |
| `GET /api/auth/events` | Sign-in and account events, newest first: `{"events": [{id, at, event, actor, subject, method, remote, outcome, detail}], "next": id}`. Query `user` (subject or actor), `event`, `limit` (default 100, at most 500), `before` (an event id). `next` is 0 on the last page. Events: `sign_in`, `account_locked`, `address_blocked`, `setup_token_used`, `user_added`, `password_changed`, `password_change_failed`, `password_reset`, `user_disabled`, `user_enabled`, `user_role_changed`, `user_unlocked`, `user_deleted`, `sessions_revoked`, `auth_mode_changed`, `reauth_failed`, `oidc_test` |

### Sign-in settings (administrators)

The sign-in settings are the section `sign-in` of [the settings API](#settings): `GET /api/config` lists the keys `auth.mode`, `auth.oidc.issuer`, `auth.oidc.client_id`, `auth.oidc.client_secret_env`, `auth.oidc.redirect_url`, `auth.oidc.scopes`, `auth.oidc.allowed_groups`, `auth.oidc.admin_groups`, `auth.oidc.name`, `auth.session_ttl`, `auth.session_max` and `auth.trusted_proxies`, each with its source (`env`, `file`, `db`, `default`).

`PUT /api/config/sign-in`, `DELETE /api/config/{key}` for a sign-in key and `PUT` or `DELETE /api/config/secrets/auth.oidc.client_secret_env` run the checks of a safe switch whenever the effective mode or provider values would change:

- Re-authentication: the header `X-Current-Password: <the signed-in person's password>` for a local account or a break-glass user signed in at the form (a header, so `DELETE` can carry it; a reverse proxy must not log it); an OIDC administrator needs a sign-in within the last 15 minutes; HTTP basic needs nothing more. `403` with `{"error": "..."}` for a missing or wrong password or a stale sign-in, `429` for a blocked address or account. A wrong password counts toward the lockouts
- `409 {"error": "...", "rule": "draft" | "test" | "way_back"}` for a draft that is incomplete or has a bad address (`draft`), a provider draft with no passed test of the same values by the person saving (`test`), or a switch that leaves nobody able to sign in (`way_back`)
- `?dry_run=1` runs the rules and asks for no password
- The body of a section save may carry `auth.oidc.client_secret` (a string): the checks judge it with the other values, it is sealed and stored in the same save and never echoed. `412` without `PANOPTICON_SECRETS_KEY`
- While sign-in is off, `auth.mode` cannot be saved: `409` with the message that it is set in the environment and needs a restart
- Saving `auth.mode: none` is refused with `400`: none can be set in the environment only (`PANOPTICON_AUTH_MODE=none`)
- A save that carries `auth.oidc.client_secret` and fails after the secret was stored puts the stored secret back as it was (or deletes it when there was none) before it answers `500`
- When the mode changes, the answer adds `"revokedSessions": n` and `"signedOut": bool`, because sessions of the method the new mode refuses end

### OIDC test (administrators)

`POST /api/auth/oidc/test` takes the draft sign-in values as a flat object, for example `{"auth.oidc.issuer": "...", "auth.oidc.client_id": "...", "auth.oidc.redirect_url": "...", "auth.oidc.client_secret": "..."}` (the secret only when it is not stored yet; `auth.mode` is ignored). It answers `{"id", "url"}`: the page opens `url` in a new tab, the provider returns to `/auth/callback`, and the result is recorded without a session. `400` for incomplete values, `409` for a key the file or environment sets, while sign-in is off too.

`GET /api/auth/oidc/test/{id}` answers `{"done", "username", "groups", "allowed", "role", "error"?}`. A test is visible only to the administrator who started it and counts for 10 minutes, bound to the values tested. `404` for an unknown, expired or other administrator's id.

### Secrets key export

`POST /api/config/secrets-key/export` takes `{"confirm": true, "currentPassword": "..."}`. A local administrator gives the current password, a break-glass user signed in at the form too, an OIDC administrator needs a sign-in within 15 minutes, and HTTP basic needs nothing more. Errors as for the sign-in settings above.

## Metrics

`GET /metrics` serves the same values in the Prometheus text format (`text/plain; version=0.0.4`), as gauges:

| Metric | Labels | Meaning |
|---|---|---|
| `panopticon_build_info` | `version` | Always 1 |
| `panopticon_database_up` | | 1 when the database answers |
| `panopticon_mqtt_connected` | | 1 when every enabled MQTT broker is connected, else 0; absent when no broker exists |
| `panopticon_mqtt_broker_connected` | `broker` | 1 or 0 per MQTT broker instance (the instance id); a disabled instance has no sample |
| `panopticon_ingest_age_seconds` | `source` | Seconds since the last value on that path; no sample for a path that never reported |
| `panopticon_outbox_pending` | | Pending deliveries and notices |
| `panopticon_outbox_oldest_pending_age_seconds` | | 0 when nothing is pending |
| `panopticon_last_snapshot_timestamp_seconds` | | Unix time; absent until a snapshot exists |
| `panopticon_open_issues` | | Open and snoozed issues, without those of informational rules |
| `panopticon_informational_issues` | | Open and snoozed issues of informational rules (image updates) |
| `panopticon_triage_target_up` | `target` | 0 only when the target's last run failed |
| `panopticon_gate_gated` | | Deliveries waiting for the notification gate |
| `panopticon_gate_held_open` | | Unresolved issues whose newest gate decision is a hold |
| `panopticon_gate_fail_open` | | Kept gate decisions with source `fail-open` or `cap` (pages sent because the gate failed, ran late or reached its budget). It can fall when `storage.retention.gate_days` prunes |

Access is the API sign-in: a session, or basic auth (`basic_auth` in a Prometheus scrape config). A bearer token of an `ingest.senders` entry also opens `GET /metrics` and nothing else but the maintenance switch, so a scraper can use `authorization: {credentials: <token>}` without a user password.

## Ingest

`POST /api/ingest` takes one entry or an array of up to 1000, with the sender's bearer token (`ingest.senders` in the config). It sits outside the sign-in. `202 {"accepted": n}`; a bad entry rejects the whole body with `400` naming the entry.

```json
{"node": "nimbus", "key": "openobserve/ingest_lag", "value": 42, "unit": "s", "name": "Ingest lag", "at": "2026-12-07T10:00:00Z"}
```

| Field | Rule |
|---|---|
| `node`, `key` | Required. 1 to 200 characters without spaces; no `/` in `node` |
| `value` | Required: a number, a string or a bool. A bool counts as 1 or 0 in rules |
| `unit`, `name` | Optional item metadata |
| `at` | Optional RFC 3339 time, at most 5 minutes in the future; default the arrival |
| `kind` | Optional. Only `delivery_failure`: the value reports a failed delivery (see boot grace) |
| `status` | Optional, with `kind: delivery_failure`: the HTTP status of the failed delivery, `0` for no answer (HTTP 000) |
| `nodes` | Optional list of up to 32 node ids the alert names (mixed alerts) |

`kind` and `nodes` are set by every entry: an entry without them clears them on the item.

### Delivery failures and the boot grace

A sender that could not deliver something (the probe's "could not deliver to n8n", a spooled `OnFailure=` post) reports it as an item marked `kind: delivery_failure`, for example `true` while failing and `false` once delivered:

```json
{"node": "orion", "key": "delivery/panopticon", "value": true, "kind": "delivery_failure", "status": 503}
```

With status `0`, `502`, `503` or `504`, or no status, the item is marked `class: delivery_failure` (shown on `GET /api/items`). A rule's raise on such an item waits out the boot grace: for `boot_grace` (default 300 s) after the item's node, or any node it depends on through failure-passing links, came back. A node comes back when its state turns up after being down or stale, or when its `uptime` item drops (the boot time is then the time of the value minus the uptime in seconds). After the grace the issue opens if the raise still holds, with "Held by the boot grace of ..." in the raised event; if the value cleared meanwhile, nothing opens. Status `403`, `404` and every other status are configuration faults: the item is not marked and pages at once.

The same grace holds availability raises of nodes that depend on the node that came back: a VM still booting after its hypervisor. A VM that was folded into its hypervisor's issue and is still down when that issue recovers gets an `unfolded` event saying it is held, and opens its own issue when the grace ends.

### Mixed alerts

An entry with `nodes` is an alert that names those nodes. For folding, the named nodes replace the item's own node:

- every named node is down (an open availability issue on it or on a failure-passing ancestor): the raise folds into the first named node's issue
- some are down: it opens at once, not folded, with "Mixed alert: X down, not folded because Y is not" in the raised event
- none is down: it waits the settle window, longer while a named node is going down, then opens

```json
{"node": "n8n", "key": "check/http-proxied", "value": true, "nodes": ["pike", "marlin"]}
```

## Maintenance windows

A window has a scope and an end. Inside it issues are recorded as always, the vault and MQTT get every event, but the paging channels (config `maintenance.paging_channels`, default every Telegram and webhook channel; vault and MQTT can never be listed) get no events written by the core (raised, worse, better, reminder, recovered, closed, folded, unfolded) for issues whose node is in scope at the event's time. Decisions, comments and triage requests still go out. Each paging channel gets one notice when a window starts and one summary when it ends:

```
Maintenance ended: all, Sat 7 Nov 14:00 to 16:05 (2 h 5 min)
Reason: UPS work
Opened: 2
- L12 WREN unreachable (folded: home-assistant, mqtt), opened 14:02, recovered 14:47
- L13 NIMBUS disk at 91 %, opened 14:30
Still open: 1
- L13 NIMBUS disk at 91 %
Recovered: 1
- L12 WREN unreachable (folded: home-assistant, mqtt), recovered 14:47
```

An issue still open at the end pages again only with its 24 h reminder; the summary is its announcement. Notices are stored (migration 0005, table `notices`) and retried like deliveries; times in them use `digest.timezone`.

### Window

```json
{
  "id": 3,
  "scope": "all",
  "from": "2026-12-07T13:00:00Z",
  "until": "2026-12-07T15:00:00Z",
  "endedAt": "2026-12-07T14:05:00Z",
  "reason": "UPS work",
  "createdBy": "alex",
  "source": "api",
  "created": "2026-12-07T12:58:00Z",
  "state": "ended"
}
```

| Field | Meaning |
|---|---|
| `scope` | `all`, `node:<glob>` (`*` and `?` on the node id), `kind:<kind>` or `tag:<tag>` (a map tag such as `path:wg`) |
| `from`, `until` | The window; `until` is the planned end |
| `endedAt` | Set when ended early; left out otherwise |
| `source` | `api`; `switch` for a window the switch opened; `agent` for a window opened by a `server-status` maintenance request (scope `node:<node>`, ended when the host turns it off) |
| `createdBy` | The signed-in user; `sender:<name>` for the switch with an ingest token; `agent:<node>` |
| `state` | `scheduled`, `active` or `ended`, now |

### GET /api/maintenance

Every window, newest first. `?active=1`: only scheduled and active ones.

### GET /api/maintenance/{id}

One window; `404` when there is none.

### POST /api/maintenance

```json
{"scope": "node:sw-*", "duration": "2h", "reason": "UPS work"}
```

`scope` defaults to `all`; `from` (RFC 3339) defaults to now and may lie at most 5 minutes in the past; `until` (RFC 3339) or `duration` (`90m`, `2h`) is required, not both. A window lasts at most 30 days and must end in the future. `201` with the window. Unknown fields and invalid values are a `400`.

### PATCH /api/maintenance/{id}

Changes `until` or `duration` (counted from `from`), `reason`, `scope`, and `from` while the window has not started. `200` with the window; `409` when it has ended.

### DELETE /api/maintenance/{id}

Ends the window now: `200` with the window, `state: ended`. Its summary follows. A window that had not started is dropped without notices. `409` when it has ended already.

### POST /api/maintenance/switch

The trigger for Home Assistant's `input_boolean.homelab_maintenance`. Accepts a sign-in, or an ingest sender's bearer token (only on this path; the token opens nothing else).

```json
{"on": true, "reason": "planned shutdown"}
```

- `on: true` opens an `all` window from now for `maintenance.switch_for` (default 2 h): `201 {"on": true, "created": true, "windows": [window]}`. While the switch's window is open, another `on: true` moves its end to `switch_for` from now and answers `200` with `created: false`, so the repeated "on" Home Assistant sends keeps it open, and a Home Assistant that goes down with it ends it `switch_for` after the last push
- `on: false` ends every window the switch opened: `200` with them (an empty list when none was open). Windows opened through `POST /api/maintenance` are left alone
- `on` missing: `400`

Home Assistant side (not changed by Panopticon; optional). A sender `home-assistant` in `ingest.senders` gives the token, kept in Home Assistant's `secrets.yaml`:

```yaml
rest_command:
  panopticon_maintenance:
    url: https://panopticon.<domain>/api/maintenance/switch
    method: POST
    headers:
      Authorization: !secret panopticon_ingest_token   # "Bearer <token>"
    content_type: application/json
    payload: '{"on": {{ on }}, "reason": "input_boolean.homelab_maintenance"}'

automation:
  - alias: Panopticon maintenance switch
    trigger:
      - platform: state
        entity_id: input_boolean.homelab_maintenance
      - platform: time_pattern
        minutes: /5
    condition:
      - condition: template
        value_template: "{{ trigger.platform == 'state' or is_state('input_boolean.homelab_maintenance', 'on') }}"
    action:
      - service: rest_command.panopticon_maintenance
        data:
          on: "{{ 'true' if is_state('input_boolean.homelab_maintenance', 'on') else 'false' }}"
```

## Rule mute

`GET /api/rules/{id}` answers one rule as `GET /api/rules` lists it, `404` for an unknown id and `400` for an id that is not a positive number. Readable by a viewer.

`PATCH /api/rules/{id}` with `{"mutedUntil": "2026-12-08T21:00:00Z"}` mutes the rule until that RFC 3339 time; `{"mutedUntil": null}` unmutes it. The time must be in the future and at most 366 days ahead, else `400`. `GET /api/rules` and every rule answer carry `mutedUntil` (`null` when not muted; a time in the past means the mute has ended) and `mutedBy`, the signed-in user who set it (a value sent by the client is ignored). Other patches leave the mute as it is. `POST /api/rules` ignores both fields.

A muted rule keeps evaluating and opens, updates and closes issues. The paging channels (Telegram and webhook) get none of their events until the mute ends, except what a person did (decisions, comments, triage requests). Vault and MQTT get every event. Events of a digest rule are held, not digested. When the mute ends, or is lifted early, each paging channel gets one notice per issue of the rule that is still open, kind `mute_ended`. An issue that closed during the mute gets nothing, and nothing is sent when none is open. A notice for issue 12 reads:

```
Rule muted until now: Disk usage, L12 ORION / at 91 % (ORION)
This rule was muted, so this issue was not paged; it is still open. Muted by alex.
issue L12 (link)
```

On the webhook channel it arrives as `{"kind": "mute_ended", "event": {"text": <body>}, "issue": {"id": 12, "title": <title>, "node": ..., "severity": ..., "link": ...}}`: the issue object carries the issue's id, node, severity and link, and its `title` is the notice title. A notice is stored once per channel, rule, mute and issue (ref `mute:<rule>:<mute_set_ms>:<issue>`), so a restart cannot send it twice; the notice row keeps the issue in `issue_id` (migration 0018). Issues have no separate mute: muting an issue is the `snooze` decision (`POST /api/issues/{ref}/decisions`). The stack light does not blink for a muted rule's issues; the lamp stays lit.

## Node holds

A node hold pauses paging for one map node until a time. The node's issues keep their state (open stays open) and stay listed; the paging channels (Telegram and webhook) get none of the events a maintenance window would hold (raised, worse, better, reminder, recovered, closed, folded, unfolded), including events of issues that open on the node during the hold, until the hold ends. What a person did (decisions, comments, triage requests) still goes out. Vault and MQTT get every event. Folded children follow their root issue, so a hold on a folded child does not stop the root's events. Holds and maintenance windows are independent and can apply at once.

Table `node_holds` (migration 0025; back up the database before deploying it):

| Column | Meaning |
|---|---|
| `node` | map node id, primary key: one hold per node |
| `until` | end of the hold, UTC, whole seconds |
| `note` | free text, at most 500 characters after trimming |
| `set_by` | who set it (a signed-in user, an MCP token name or `triage`) |
| `set_at` | when the hold started, UTC, whole seconds; kept when a hold is replaced |
| `source` | `web`, `mcp` or `triage` |

### GET /api/holds

The active holds, ended soonest first, as `[{"node": "sw-attic", "until": "2026-12-12T09:00:00Z", "note": "moving the cable", "setBy": "alex", "setAt": "2026-12-10T08:00:00Z", "source": "web"}]`. An empty list is `[]`. `503` when there is no engine.

### PUT /api/holds/{node}

Body `{"until": "2026-12-12T09:00:00Z", "note": "optional"}`. `until` is required, an RFC 3339 time in the future and at most 366 days ahead (the limit of rule mutes). `note` is trimmed and at most 500 characters. Answers the hold. A hold on a held node replaces its end and note and keeps `setAt`; it writes a new "Held with ..." event. A node with no issues can be held. Errors: `400` (missing or invalid `until`, past or too far, note too long), `404` (no such node), `409` (holds are off: the server has no hold storage), `503` (no engine). The hold's `setBy` is the signed-in user and `source` is `web`.

### DELETE /api/holds/{node}

Ends the hold now. `204` on success, `404` when the node has no hold, `409` when holds are off (the server has no hold storage), `503` when there is no engine. No notice is sent when the owner ends a hold by hand.

### Where a hold shows

- `GET /api/map`: a held node carries `heldUntil` (omitted when not held). A node whose counted issues are all snoozed carries `snoozedUntil`, the latest snooze end (omitted otherwise)
- Issue JSON (`GET /api/issues`, `GET /api/issues/{ref}`): `heldUntil` while the issue's node is held (omitted otherwise; never on a resolved issue)
- Thread events of the new kind `hold`, speaker `core`, not paged: "Held with <node> until Sat 12 Dec 09:00 UTC" when a hold starts or is replaced, "Opened while <node> is held until ..." for an issue that opens during the hold, and "Hold on <node> ended" when it ends
- The stack light counts a held issue like a snoozed one (lit, not blinking) and names it with the word "held"

### The end notice

A hold ends at its end time in the engine's tick. When it ends that way and the node still has open or snoozed issues that are not informational, one notice of kind `hold_ended` goes to the paging channels. Title `<node name>: hold ended, still open`; body one line per issue, `#21 SW-ATTIC unreachable` (at most 50 lines, then `... and N more`); ref `hold:<node>:<setAt ms>:<until ms>`. A notice is stored once per channel and ref, so a restart or a retry cannot send it twice. When nothing is open, or the owner ended the hold by hand, no notice is sent. A hold that ended while the server was down ends at the first evaluation after start and sends its notice then. If the notifier fails, the hold stays and the next tick tries again.

On the webhook channel it arrives as `{"kind": "hold_ended", "event": {"text": <body>}, ...}`, like the other notices.

An event stamped up to and including the end instant of a hold stays held, so the last event of a hold does not page just after it ends. Ended holds are remembered in memory for one hour for that check.

### MCP tools

`list_holds` (no arguments), `set_node_hold` (`node`, `until` or `for`, optional `note`; write, idempotent) and `end_node_hold` (`node`; write, idempotent). `for` is a span from now such as `90m`, `6h` or `3d`. All three run the same engine calls as the HTTP endpoints, are recorded in the MCP activity log, and the triage toolset offers them too: triage acts as `triage` with source `triage`, and the only limit is the 366 days.

## Digests

A rule with `"digest": "daily HH:MM"` (`GET|POST /api/rules`, `PATCH /api/rules/{id}`; `""` or left out for none) sends its events to the paging channels as one notice per channel at that time each day, in `digest.timezone` (default `vault.timezone`), instead of one message per event. Each event is held for the first such time after it happened. Vault and MQTT still get every event. Nothing is sent on a day without events. Events held by a maintenance window are not digested; the window's summary covers them. An invalid setting is a `400`: `digest "weekly": must be daily HH:MM, for example daily 08:00`.

```
Digest: Server temperature, 3 events
Mon 11:02 L41 ORION CPU at 81 °C: Raised: [VALUE] > 80 held for 5m (now 81 °C)
Mon 11:40 L41 ORION CPU at 81 °C: Recovered: [VALUE] < 75 held for 5m (now 70 °C)
Mon 15:10 L44 WREN CPU at 83 °C: Raised: [VALUE] > 80 held for 5m (now 83 °C)
```

On the webhook channel a notice arrives as `{"kind": "maintenance_started" | "maintenance_summary" | "digest", "event": {"text": <lines>}, "issue": {"id": 0, "title": <title>}}`.

## Per-node limits

A rule can give one node, or one item on a node, its own limits. An override replaces only the fields it sets (`raise`, `raiseFor`, `clear`, `clearFor`, `worse`, `worseFor`); a field left empty means "as the rule". Evaluation looks up the override for the node and item key first, then the one for the node alone, then the rule. The fingerprint does not change, so an open issue continues under the new limits, and the engine keeps its hold clocks, as a rule edit does. When a change of the raise condition (of the rule or of an override) means it no longer holds on the item's current value, the issue resolves at once with a `recovered` event ("Recovered: rule changed: ..."); a change of the clear level, a duration or the severity alone does not. Migration 0031 (`rule_overrides`).

Every rule answer carries `overrides`, sorted by node then key:

```json
{"id": 2, "name": "Memory usage", "raise": "[VALUE] > 90", "...": "...",
 "overrides": [
   {"node": "orion", "raise": "[VALUE] > 95", "setBy": "alex", "setAt": "2026-12-10T09:12:00Z", "source": "web", "selected": true}
 ]}
```

| Field | Meaning |
|---|---|
| `node` | Node id, lower case |
| `key` | Optional item key: the override applies only to that item on the node; left out for the whole node |
| `raise`, `raiseFor`, `clear`, `clearFor`, `worse`, `worseFor` | Left out when the override does not set them |
| `setBy`, `setAt` | Who set it (the signed-in user, or the MCP token's name) and when, UTC |
| `source` | `web` for the HTTP API, `mcp` for an MCP token, `triage` for the actor `triage` |
| `selected` | Read only: `false` when the rule's selector no longer selects the node (it was re-tagged, say). The override stays stored and has no effect; it applies again once the node is selected |

Rules for an override, checked when it is saved or drafted:

- The node must be selected by the rule now (known to the state; kind, tags and id match the selector). A keyed override needs an item of that node whose key matches the rule's key glob
- The merged rule must pass the checks of a stored rule. In addition, for a threshold rule whose raise is `>` or `>=` and clear is `<` or `<=`, the clear value must be at or below the raise value (a `<` or `<=` raise with a `>` or `>=` clear: at or above). This ordering check applies to merged overrides only, so stored rules that are out of order keep loading, and such a rule refuses every override on it, even one that sets only durations
- An availability rule's override may set only `raiseFor` and `clearFor` and takes no `key`
- An override sets at least one field
- A rule edit (`PATCH`, `update_rule`) that would make a node's own limit invalid is refused with `<node>'s own limit would not hold under this change: <reason>; change or remove it first`. "Out of force" means an override that no longer compiles against the rule; it does not block the edit. An override whose node the rule no longer selects still counts and can block an edit. `POST /api/rules/{id}/check` and `POST /api/rules/{id}/test` refuse a draft that would break such an override with the same reason, so a draft that tests clean also saves. A selector edit that stops selecting an override's node is accepted

### PUT /api/rules/{id}/overrides/{node}

Sets the node's own limits. Body, every field optional but at least one required: `{"key": "fs_usage/root", "raise": "[VALUE] > 95", "raiseFor": "10m", "clear": "...", "clearFor": "...", "worse": "...", "worseFor": "..."}`. An override for the same node and key is replaced whole. Answers the rule, `200`. `400` for an invalid override (with the reason), `404` for an unknown rule, `503` when there is no engine. `source` is `web` and `setBy` the signed-in user. Each active issue of the rule on that node (and item) gets a `rule_changed` event.

### DELETE /api/rules/{id}/overrides/{node}

Removes the node's own limits; the node is judged by the rule again. Query `key=<item key>` removes a keyed override; without it the node-wide one. Answers the rule, `200`; `404` when the rule or the override does not exist.

### POST /api/rules/{id}/check

Says what a draft means for the items the rule matches now. Read-only: it stores nothing and writes no tracker, issue or event. All body fields are optional and together form the draft:

```json
{"rule": {"raise": "[VALUE] > 92"},
 "override": {"node": "orion", "raise": "[VALUE] > 95"},
 "removeOverrides": [{"node": "nimbus"}],
 "issue": "L27"}
```

- `rule`: fields that go over the stored rule, for every node. Not a whole rule: fields left out stay (a full rule body therefore works too). `overrides` inside it is ignored; overrides change only through `override` and `removeOverrides`
- `override`: a draft override, in place of the stored one of its node and key, whole: the fields it leaves out are the rule's, not the stored override's, so an edit sends every field the override keeps. It is validated as a stored one is
- `removeOverrides`: `[{"node": ..., "key": ...}]`, the stored overrides the draft leaves out
- `issue`: the ref of the issue the owner is on (`L27`, `256`); the summary leaves it out. A malformed ref is a `400`

Answer, `200`:

```json
{
  "items": [
    {"node": "orion", "nodeName": "ORION", "key": "memory_used", "value": 93.1, "unit": "%",
     "issue": {"ref": "#262", "state": "open"}, "own": true,
     "verdict": "stays_open", "text": "stays open: 93.1 is between the limits"},
    {"node": "nimbus", "nodeName": "NIMBUS", "key": "memory_used", "value": 76.2, "unit": "%",
     "issue": {"ref": "#263", "state": "open"}, "own": false,
     "verdict": "would_resolve", "text": "would resolve after 10m below 80"},
    {"node": "kestrel", "nodeName": "KESTREL", "key": "memory_used", "value": 91.5, "unit": "%",
     "issue": null, "own": false,
     "verdict": "would_open", "text": "would open after 10m above 90"}
  ],
  "matched": 3,
  "above": 1,
  "opens": ["kestrel"],
  "closes": ["#263"],
  "summary": "Opens on kestrel. Closes #263 on nimbus."
}
```

| Field | Meaning |
|---|---|
| `items[].node`, `nodeName`, `key` | The matched item; `key` is left out for an availability rule |
| `items[].value`, `unit` | The value now; `null` for an availability rule or a stale item |
| `items[].state` | Node state (`up`, `down`, `stale`, ...), availability rules only |
| `items[].issue` | The active issue on the item (`ref`, `state`), else `null` |
| `items[].own` | An override applies to this item in the draft |
| `items[].verdict` | One of `would_open`, `would_resolve`, `would_worsen`, `stays_open`, `stays_clear`, `no_value` |
| `items[].text` | The verdict in words, for example `would open after 10m above 95`; a zero duration reads `would open now above 95` |
| `matched` | Nodes the draft matches now: for a threshold rule, the selected nodes that report an item matching the key glob; for an availability rule, the selected nodes |
| `above` | Items whose value holds the draft's raise condition now |
| `opens` | Items that would open: the node id, with the item key when the node has more than one matched item |
| `closes` | Refs of every issue that would resolve, the request's own included |
| `summary` | One sentence: `Opens on ... Closes <ref> on <node>.`, or `No other issue opens or closes`; it leaves out the request's `issue` |

The verdict reads the draft limits against the value now. It ignores the engine's hold clocks, so it shows no time already held: `would_open` is the verdict if the value held for the whole duration. An availability rule, and a `== 1` rule on a bool item, answer per node with a verdict and no meter data. `POST /api/rules/{id}/test` also takes `override` and `removeOverrides` in its body, as the check does. Both endpoints lay `rule` over the stored rule, so the check and the 7-day history replay see the same draft, with the stored overrides (`overrides` inside `rule` is ignored in both). Errors: `400` (a draft that does not compile or is out of order, an override for a node the rule does not select, a malformed `issue`), `404` (unknown rule), `503` (no engine).

### Per-node limits on the issue

`GET /api/issues/{ref}` carries two extra objects for the Actions section of the issue page:

```json
{
  "rule": {"id": 2, "name": "Memory usage", "type": "threshold", "deleted": false, "informational": false,
           "inForce": {"raise": "[VALUE] > 95", "raiseFor": "10m", "clear": "[VALUE] < 80", "clearFor": "10m"},
           "ruleLimits": {"raise": "[VALUE] > 90", "raiseFor": "10m", "clear": "[VALUE] < 80", "clearFor": "10m"},
           "own": {"node": "orion", "raise": "[VALUE] > 95", "setBy": "alex", "setAt": "2026-12-10T09:12:00Z", "source": "web", "selected": true},
           "nodeOverride": true, "numeric": true, "value": 93.1, "unit": "%", "matched": 14, "itemsOnNode": 1,
           "routes": {"raised": ["telegram", "mqtt"], "worse": ["telegram", "mqtt"], "reminder": ["mqtt"], "recovered": ["mqtt"]}, "mutedUntil": null},
  "nodeFacts": {"openIssues": 2, "heldUntil": null, "others": ["#257"]}
}
```

- `rule.inForce`: the limits that evaluate this node and item; `rule.ruleLimits` the rule's own. `own` is the override in force (`null` when the rule's limits apply) and `nodeOverride` is true when the node has any override on the rule
- `rule.numeric`: the raise and clear in force are ordered comparisons, so a limit can be edited as numbers
- `rule.value`, `unit`: the item's value now; `matched` the nodes the rule matches now (for a threshold rule, the selected nodes that report a matching item); `itemsOnNode` the items it matches on this node, `0` for an availability rule
- `rule.routes` is a summary, not the rule's stored `routes`: the kinds `raised`, `worse`, `reminder` and `recovered`, each with the ids of the enabled channels that would get it (the rule's own routes where it sets the kind, the channel defaults otherwise), `[]` when none. `digest` is the rule's digest and is left out when empty; `mutedUntil` is set only while the mute lasts, else `null`
- `nodeFacts` is called that, not `node`, because `node` is the node id string. `openIssues` counts the non-informational open and snoozed issues on the node, `others` lists their refs apart from this issue, and `heldUntil` is the end of the node's hold (`null` when the node is not held, whether or not it has listed issues)

### Events of a limit change

`rule_changed` events, speaker the person who made the change, are written to each active issue the change touches and never paged (see Routing; the vault and MQTT get them). Texts:

- `Limit for orion changed: raise > 95 for 10m (was > 90), clear < 80 for 10m`: a node limit saved. The "was" part lists only the fields that changed
- `Limit for orion fs_usage/root changed: ...`: a keyed limit names node and item. A node-wide limit's event skips issues that have their own keyed override
- `Own limit for orion removed: back to raise > 90 for 10m, clear < 80 for 10m`
- `Rule changed for every node: raise > 95 for 10m (was > 90), clear < 80 for 10m`: a rule edit that changes a limit or duration. A node that keeps its own limit for a changed field has `; orion keeps its own limit` appended on its issues; nothing changes that node silently. Rules are compared in their normalized form, so `600s` against `10m` is no change

## Rule test

History comes from Home Assistant's recorder, OpenObserve or Panopticon's own rolling history, in an order the operator sets.

### POST /api/rules/{id}/test and POST /api/rules/test

Replays a rule over the last days of history of the items it matches now, with the real rule engine on a fake clock, and answers when issues would have opened and closed. Read-only: the run has its own engine, state and in-memory store, so it creates no issue, event, fold or delivery and never touches the live engine.

`POST /api/rules/{id}/test` tests the stored rule. The body is optional:

```json
{"rule": {"name": "Disk usage", "selector": {"node": "*", "key": "fs_usage/*"}, "raise": "[VALUE] > 92", "raiseFor": "5m", "clear": "[VALUE] < 85", "clearFor": "5m"},
 "days": 7, "source": "auto"}
```

- `rule`: fields laid over the stored rule, as in the check, so the editor can test an edited rule before saving it; a full rule body works too, and fields left out stay. `overrides` inside it is ignored. It is validated like a saved rule, except that a missing name is allowed. A draft that breaks a stored override that is in force is a `400`, as on save
- `override`, `removeOverrides`: as in the check: a draft override replaces the stored one of its node and key whole, and `removeOverrides` drops stored ones
- `days`: 1 to 14, default 7
- `source`: `auto` (default) asks the sources in the configured order (`history.sources`); an integration instance id, or `own`, forces that one source. A source that is not available (no such instance, switched off, or one that does not serve history) is a `400`. The type names `home_assistant` and `openobserve` are still accepted when the configured list uses them

`POST /api/rules/test` tests a rule that is not saved yet; the body must carry `rule`, the whole rule.

The rule is tested as if it were switched on. Each item's history comes from the first source in the order that is reachable and covers it:

- A `home_assistant` instance: the recorder, through `/api/history/period` with `minimal_response` and `no_attributes`. Its address and token are the instance's. An instance covers the items it imports under its own key prefix (`ha/<entity>`, or `ha/<instance id>/<entity>` for a later instance) and agent items found in the entity registry by their MQTT discovery `unique_id`. The source is named by the instance id
- An `openobserve` instance: the PromQL `query_range` endpoint, with the query from the instance's key map. An item whose key matches no entry is not covered. A value counts as reporting for two steps. The source is named by the instance id
- `own`: Panopticon's own rolling history. A value counts as reporting for `history.sample_every` after its row, so an item that stopped reporting goes stale as it would have live

An item no source covers is listed with `source: "none"` and a note. The answer also carries `labels`, a map from each source name in it to its label. Answer, `200`:

```json
{
  "rule": {"id": 1, "name": "Disk usage", "...": "..."},
  "from": "2026-11-30T10:00:00Z", "to": "2026-12-07T10:00:00Z", "tick": "15s",
  "requested": "auto", "order": ["home_assistant", "own"],
  "matched": 2, "sources": {"home_assistant": 1, "own": 1},
  "items": [
    {"item": "orion/fs_usage/root", "node": "orion", "key": "fs_usage/root", "name": "Filesystem / usage", "unit": "%",
     "source": "home_assistant", "ref": "sensor.orion_filesystem_usage",
     "from": "2026-11-30T10:00:00Z", "to": "2026-12-07T10:00:00Z", "samples": 812,
     "buckets": [{"t": "2026-11-30T10:00:00Z", "min": 61.2, "max": 61.4}]},
    {"item": "kestrel/fs_usage/root", "...": "...", "source": "own", "note": "Home Assistant has no entity for this item"}
  ],
  "issues": [
    {"item": "orion/fs_usage/root", "node": "orion", "key": "fs_usage/root", "title": "ORION Filesystem / usage at 93 %",
     "severity": "critical", "opened": "2026-12-02T18:05:00Z", "openedValue": 93,
     "worse": "2026-12-02T19:10:00Z", "worseValue": 96, "closed": "2026-12-03T02:05:00Z", "closedValue": 84}
  ],
  "notes": []
}
```

- `items[].source`: `home_assistant`, `openobserve`, `own` or `none`; `ref` is the entity id or the query; `from` and `to` the span the history covers; `buckets` the low and high per 1/168 of the span, for the chart
- `issues[]`: opened, escalated (`worse`) and closed times with the value at each; an issue without `closed` was still open at the end
- `notes`: a source that could not be read (its error, never a credential), or more matched items than one test replays (60; narrow the selector)
- Evaluation follows the live engine's 15 s tick, so times are exact to 15 s. Root-cause folding, the settle window and the boot grace are not replayed: each item is judged on its own values. Item freshness uses the global `stale_after` unless the rule sets its own

Errors: `400` for an invalid rule, an availability rule (node state has no history), `days` out of range or an unknown source; `404` for an unknown id; `429` when two tests already run; `503` when no history source is available (none configured, or the Home Assistant source has no running instance); `504` after 2 minutes. The `429`, `503` and `504` answers are plain text.

### GET /api/history/sources

The configured sources, for the source pickers and Settings > History sources. Viewers can read it.

```json
{
  "enabled": true,
  "order": ["ha-main", "own"],
  "labels": {"ha-main": "Home Assistant (ha-main)", "own": "own history"},
  "configured": ["ha-main", "o2", "own"],
  "missing": [{"id": "o2", "why": "is switched off"}],
  "candidates": [
    {"id": "ha-main", "name": "Home Assistant", "type": "home_assistant", "typeName": "Home Assistant", "enabled": true}
  ],
  "legacyKeys": [{"key": "history.home_assistant.url", "source": "env"}],
  "notice": ""
}
```

- `enabled` is false when there is no source
- `order`: the available sources in the order they are asked. An entry is an instance id or `own`
- `labels`: the words for each source name in `order` and in answers, so a client never has to guess
- `configured`: the effective `history.sources`. `missing`: entries of it that were skipped, with `why` in words, for example "is not an integration", "is switched off", "does not serve history", "is not running; see Settings > Integrations", "is switched off (retention 0s)" for `own`, or "has no enabled integration that serves history" for a type name. Labels read `<name> (<id>)`. The arrays are always present
- `candidates`: every integration instance whose type serves history, enabled or not. The own history is not listed; clients add it
- `legacyKeys`: old `history.home_assistant.*`, `history.openobserve.*` or `history.sources` keys still set, with where they are set (`env` or `db`), as for `GET /api/brokers`. `legacyKeys` lists deprecated history keys, except the `history.home_assistant.*` keys while Home Assistant still runs from them and the `history.openobserve.*` keys while OpenObserve does (without `PANOPTICON_SECRETS_KEY`: they still drive history), plus `history.sources` when it still names a type and an instance of that type exists. `notice` is a sentence for the user, for example when the old keys could not be moved because `PANOPTICON_SECRETS_KEY` is unset; empty otherwise

### GET /api/history/series

The values of items over a span, downsampled on the server, for the dashboard's sparklines and time series. It reads the same sources as the rule test, in the same order (`history.sources`); per item the first source that is reachable and covers it wins.

`GET /api/history/series?node=orion&node=kestrel&key=cpu_usage&range=6h&points=180&source=auto`

- `node` and `key`: repeat either; the answer has one series per node and key, nodes first. At most 32 of them
- `range`: a duration back from `to`, such as `1h`, `24h` or `7d` (default 24 h); or `from` as an RFC 3339 time. The span is at most 14 days
- `to`: an RFC 3339 time, default now
- `points`: buckets per series, 2 to 500, default 240
- `source`: `auto` (default), or an integration instance id, or `own`, for that one source

Each series is cut into `points` equal buckets. A bucket holds the mean of the values in it as `v`, with `min` and `max`. A bucket without values carries the last value before it while that value still holds (for Home Assistant, which records changes only, until the next change; for the own history, `history.sample_every`; for OpenObserve, two steps); after that `v` is null, so a silent item draws a gap. `t` is the start of the bucket.

```json
{
  "from": "2026-12-08T14:00:00Z", "to": "2026-12-08T20:00:00Z", "stepSeconds": 120,
  "requested": "auto", "order": ["home_assistant", "own"],
  "series": [
    {"item": "orion/cpu_usage", "node": "orion", "key": "cpu_usage", "name": "CPU usage", "unit": "%",
     "source": "own", "note": "Home Assistant has no entity for this item",
     "points": [{"t": "2026-12-08T14:00:00Z", "v": 18.7, "min": 18.2, "max": 19.2}, {"t": "2026-12-08T14:02:00Z", "v": null}]},
    {"item": "kestrel/cpu_usage", "...": "...", "source": "none", "note": "Home Assistant has no entity for this item; own history has nothing for this item yet", "points": []}
  ],
  "notes": []
}
```

`labels` maps every source name in the answer to its label. `source` is the source each series came from (an instance id or `own`), or `none` with a `note` and no points; `ref` names the Home Assistant entity or OpenObserve query when one was read; `name` and `unit` come from the live item. `notes` lists sources that could not be read.

Errors: `400` for a missing node or key, more than 32 items, a bad time, range or point count, a span over 14 days, or an unknown or unconfigured source; `503` when no history source is configured. Behind sign-in like every `/api` path.

## Triage

An issue goes to the triage targets when its rule says `"triage": "on_open"` (at the raise), when someone presses "Ask the agent" (`POST /api/issues/{ref}/triage`), or when a line in its vault issue note mentions `@agent` or starts with `triage` (read back as a `triage_requested` event). The service takes the targets in the configured order (`triage.order`, default `claudecode`, `claudeapi`, `webhook`, `mqtt`, enabled ones only) and stops at the first answer. A target that fails or passes its timeout hands over to the next. When every target fails, the issue records a `triage_failed` event and nothing else changes: the issue keeps its state and pages as before.

### Events and the thinking orb

| Event kind | Actor | Meaning |
|---|---|---|
| `triage_requested` | `me`, `vault` | A request. Text `Asked the agent: <question>` from the UI, or the note line |
| `triage_started` | `core` | A run started: `Sent to triage: claudecode, then claudeapi. Question: ...` |
| `agent_note` | the target (`claudecode`, `claudeapi`, `webhook`, `mqtt`, or the `who` of `POST .../notes`) | The answer |
| `triage_failed` | `core` | Every target failed; the text lists each reason. Also written at start for a run a restart cut off |
| `comment` | `core` | `Triage not started: ...` for a vault request that could not run (rate limit, rule off, no target) |

The issue JSON's `triage` is derived from the latest of these: `idle` (none), `thinking` (`triage_started`), `answered` (`agent_note`), `failed` (`triage_failed`). Every event fires `GET /api/events`, so the orb follows the run live. The events go through the outbox like any other kind: the vault note gets `- <date> panopticon: agent (claudecode): <answer>` on one line, MQTT gets them on `homelab/issues/events`. Rules can route the four kinds like the others.

### Rules: triage

`"triage": "on_request"` (default), `"on_open"` or `"off"`. `off` refuses requests too (`409` from the API, a `Triage not started` comment for vault lines). Stored by migration 0006.

### POST /api/issues/{ref}/triage

Body optional: `{"question": "is this the known RAID issue?"}` (at most 2000 characters). Answers `202` with the issue and its new `triage_requested` event; the run starts within 5 s.

| Status | When |
|---|---|
| `202` | Accepted |
| `404` | No such issue |
| `409` | A run for this issue is still going, or the rule's triage is `off` |
| `429` | The last run for this issue started less than `triage.min_interval` (5 min) ago; `Retry-After` gives the seconds |
| `503` | No triage target is enabled |

### POST /api/issues/{ref}/notes

An agent that answers later (a webhook target that answered `202`, an MQTT consumer, any script) records its answer: `{"who": "my-agent", "text": "..."}`. `who` defaults to `agent`, must match `[a-z0-9][a-z0-9_-]{0,63}` and must not be `core`, `me` or `vault`; `text` 1 to 8000 characters, secrets stripped. Answers `201` with the issue. Behind the same sign-in as the rest of the API.

### GET /api/triage

`{"targets": ["claudecode", "claudeapi"], "minInterval": "5m0s", "running": [41]}`.

### The payload

Every target gets the same versioned JSON shape (`v` 1). Fields may be added within version 1; receivers ignore what they do not know. The issue is under the key `issue` (it was `problem`; the version stays 1). `ref` is `#<number>` or `L<id>`, `number` is `0` and `note` empty for an issue without a note, and `link` uses the page address of that reference. During the rollout window the runner on the triage host accepts both keys, and a follow-up removes the old one.

```json
{
  "v": 1,
  "kind": "panopticon.triage",
  "session": "0f8c2a8e-6c1d-4b8e-9a7e-2b1c3d4e5f60",
  "model": "opus",
  "issue": {"id": 41, "ref": "#256", "number": 256, "note": "256 orion md0 failed devices.md", "title": "ORION md0 failed devices", "node": "orion", "severity": "critical", "state": "open", "link": "https://panopticon.<domain>/#/issues/256"},
  "question": "is this the known RAID issue?",
  "bundle": "# Panopticon issue L41: ...markdown...",
  "files": [{"path": "ops-notes/ORION.md", "status": "included"}]
}
```

`model` is set for the Claude Code target only. Webhook and MQTT receivers also get `context`, the bundle as data (issue with events, rule, node, parents, children, items, files).

### Context bundle

Built per run from the database and the read-only vault copy (`triage.vault_dir`, default two levels above `vault.issues_dir`):

1. The issue with its last 60 events, the rule with its thresholds, the question
2. The node with its state, the nodes it depends on and the nodes that depend on it (every link type), with their states
3. The last values of the affected item (threshold rules) or of all the node's items (availability rules), with attributes
4. Vault notes, in this order: the issue node's note (its `doc` path, else the note in `ops-notes` named like the node id ignoring case), open `Issues/` notes whose `hosts` frontmatter names an involved node by id, name or vault name (newest number first; `status: resolved` is skipped), then the neighbours' notes
5. The list of files considered, each `included`, `truncated`, `omitted` or `missing`

Size cap `triage.max_bundle_bytes` (default 120000). Parts 1 to 3 come first; the notes share the rest in order, each whole when it fits, else its head when at least 3000 bytes remain (marked `[truncated: n of m bytes]`), else omitted. Secrets are stripped everywhere: private key blocks, lines that assign a value to a secret-named key (`password:`, `token=`, `api_key:`, `Authorization:` and the like) become `[line withheld: possible secret]`, credentials in URLs and known token shapes (`sk-ant-`, `ghp_`, JWTs, bcrypt hashes, AWS keys) become `[withheld]`, and secret-named keys in item attributes are withheld.

### Targets

Targets are AI targets now (see "AI targets and AI tasks" below). The table describes what each of the four file targets does; the old `triage:` block is read as targets with one deprecation line.

| Target | How | Answer |
|---|---|---|
| `claudecode` | SSH to the triage host as `triage` with a dedicated key (`triage.claudecode.key_file`, host key pinned in `known_hosts`). Command `<triage home>/bin/triage-run.sh --panopticon <session>`, payload on stdin. That key's `authorized_keys` line forces the gate script with `--panopticon`, which runs Claude Code headless in `ops-notes` with Read, Grep, Glob, `ssh triage@<host>` and, when configured there, this MCP server | The gate's one JSON line: `status` `ok` gives the answer (`result`), anything else (`timeout`, `usage-limit`, `auth`, `bad-output`, `error`, `rejected`) is a failure. `total_cost_usd` counts toward the daily cap |
| `claudeapi` | Off unless configured with a key, `tokens_per_issue` and `daily_cap_usd`. Anthropic Go SDK, Messages API (beta endpoint) streaming, model `claude-opus-5-5`, adaptive thinking, effort `high`, the bundle in the system prompt behind a cache breakpoint, server-side refusal fallback (`fallbacks: default`). Tools are the MCP read and write tools below, called in-process; its writes are audited as the actor `triage`. Its prompt is built from alert content, which is untrusted (see "Triage access" under the MCP server) | The final text. The run stops when its tokens reach `tokens_per_issue` |
| `webhook` | `POST` of the payload with `X-Panopticon-Signature: sha256=<hex HMAC>` | `200` with `{"answer": "...", "cost_usd": 0.1}` or `{"error": "..."}`; `202` means the answer comes later through `POST /api/issues/{ref}/notes` |
| `mqtt` | Publishes the payload on `<prefix>/requests/<issue id>` (the local number; prefix `homelab/triage`) on the target's broker | The first message on `<prefix>/replies/<session>`, same JSON as the webhook reply |

Guardrails: a timeout per target, a daily spend cap per Claude target (UTC days, from the cost each run reports; stored in `ai_spend`), a per-issue token budget for `claudeapi`, one run at a time per issue and at most one start per `min_interval`.

## AI targets and AI tasks

An AI target is a place an AI task can run: a coding agent reached over SSH, a model API, a webhook or an MQTT topic. An AI task (`triage`, `smart-review`) keeps an ordered list of targets and tries them in that order. Targets are stored in the database (saved from Settings or through the API). The `ai.targets` list and the old `triage:` block of a config file are moved into the database by the one-time import ([Upgrades](https://giovi321.github.io/panopticon/admin-guide/upgrades/)). All endpoints sit behind auth and answer `503` when settings are off. Errors are JSON, `{"error": "..."}`. No key, signing secret or private key is part of any response.

The `pin` and `generate-key` endpoints change credentials, so the request must carry an `Origin` or `Referer` that names the request's host (or the host of `public_url`); otherwise `403`. Browsers send it. Bodies are at most 64 KiB (`413`).

### GET /api/ai/targets

`{"targets": [...]}`. Each:

| Field | Meaning |
|---|---|
| `id` | The target id |
| `source` | `db` |
| `error` | Why the target cannot be used (failed validation), else absent |
| `config` | The target as stored (see "Target fields"). References to secrets (`*_env`) appear as written, never their values |
| `apiKeySet`, `sshKeySet` | Whether a key is stored sealed for the target (`ai.<id>.api_key`, `ai.<id>.ssh_key`) |
| `pinnedFingerprint` | `SHA256:...` of the pinned host key of an `ssh-agent` target, if any |
| `updatedAt`, `updatedBy` | Of the saved row |
| `spendTodayUsd` | USD spent today (UTC day, from the `ai_spend` table), or `null` for a target that is not metered (no cap and no recorded spend) or whose spend cannot be read |

### Target fields

`id` (required), `name`, `type` (required), `enabled`, `timeout` (duration), `daily_cap_usd`, `notes`, and the section of the type:

| Type | Section | Fields |
|---|---|---|
| `ssh-agent` | `ssh` | `host`, `port` (default 22), `user`, `command`, `agent_label`, `model_hint`, `key_env`, `known_hosts_env`, `pinned_host` |
| `anthropic`, `openai`, `openrouter`, `ollama`, `openai-compatible` | `api` | `endpoint`, `model`, `key_env`, `effort`, `tokens_per_run`, `in_usd_per_mtok`, `out_usd_per_mtok`, `tools` (`off`, `read` default, `read-write`) |
| `webhook` | `webhook` | `url`, `secret_env` |
| `mqtt` | `mqtt` | `prefix`, `broker` (id of an MQTT broker instance; empty is the default broker; an id that is not an MQTT broker instance is a `400` when the target is saved) |

A `*_env` field holds a reference (`env:NAME`, `file:NAME` or `secret:NAME`), never a value. A saved target's `env:` references need the `PANOPTICON_INT_` prefix and its `file:` references read from `integrations.secrets_dir`.

Cap rules. A paid target (`anthropic`, `openai`, `openrouter`, and `openai-compatible` with prices) needs `daily_cap_usd` above 0 and `tokens_per_run` above 0 before it can be enabled, and prices unless the provider reports cost (`openrouter`) or the model has a built-in price (only `claude-opus-5-5`, USD 4 in and 20 out per million tokens). `ollama`, `openai-compatible` without prices, `ssh-agent`, `webhook` and `mqtt` are unmetered: they are allowed without a cap and count runs only, so a cap on them is not enforced (an `ssh-agent` target is metered only when its runner reports `total_cost_usd`). A capped target whose spend cannot be read is skipped, not run.

### PUT /api/ai/targets/{id}

Saves one target in the database. Body: the target as the file writes it, plus an optional write-only `apiKey` string. `id` in the body, when present, must equal the id in the address. The key is stored sealed as `ai.<id>.api_key` and the row's `api.key_env` is set to its `secret:` reference; a key written into the row itself is refused. Answers `{"id", "changed": [...], "keyCleared": bool}`, with `changed` naming `endpoint`, `model`, `tools`, `key_env` and `api_key` as far as they differ. `400` for a body that fails validation (the message names the field), `409` for an id a file target declares, `412` without `PANOPTICON_SECRETS_KEY` when a key is sent.

Stored-key rule. A stored key belongs to the endpoint origin (scheme, host and port) it was stored for. A save that changes the origin, or creates a target that finds a key left under its id, clears the stored key (`keyCleared: true`) and the key must be entered again. The same rule holds for every path that writes the rows: a generic list save (`PUT /api/config/ai-targets` with `rows`) that names a stored key (`secret:ai.<id>.api_key` or the plain-row name `list:ai.targets/<id>/api.key_env`) for a row whose origin changed, or for a new row, is refused with `400`. The SSH private key is not tied to the host: it is never sent to the host, and the pinned host key protects the connection.

Changes to endpoint (query string and credentials removed), model, tools, key reference and keys are audited in Settings activity.

### DELETE /api/ai/targets/{id}

Removes a saved target, its stored keys and its place in the task lists. `204`. `404` for an id with no saved row (a file target stays). A key that cannot be deleted is logged and noted in the audit; the request still succeeds.

### POST /api/ai/targets/{id}/test

Sends the connection probe to the target in use (file or saved, saved ones tested as stored, not as edited). Answers `{"status", "runner", "kinds", "hostKeyFingerprint", "message"}`. `status` is `ok`, `error` or `unpinned`. For an `ssh-agent` target the host key is read first: a pinned key that differs gives `error` with "Host key changed"; an unpinned host gives `unpinned` and its `hostKeyFingerprint`, which is what the pin step confirms. `kinds` lists the runner's task kinds when the runner reports them. A runner that predates the probe answers `ok` with a message that says so. `404` when no target with the id is in use (unknown, or one whose row failed validation), `503` when testing is not available. The call waits at most 30 s.

### POST /api/ai/targets/{id}/pin

Body `{"fingerprint": "SHA256:..."}`: the fingerprint the test showed. Stores the host key presented at that test as `ssh.pinned_host`; pinning again replaces it and the audit row has both fingerprints. Answers `{"fingerprint", "repinned": bool}`.

| Status | When |
|---|---|
| `400` | `fingerprint` missing, or the target is not an `ssh-agent` target |
| `403` | No same-origin `Origin` or `Referer` |
| `404` | No saved target with the id |
| `409` | No test since the start ("test the connection first"), the host or port changed since the test, the host now presents another key than the `fingerprint` sent |

### POST /api/ai/targets/{id}/generate-key

For a saved `ssh-agent` target with a `command` set. Makes an ed25519 key, stores the private half sealed as `ai.<id>.ssh_key`, sets `ssh.key_env` to it and answers `{"publicKey", "fingerprint", "authorizedKeysLine"}` with `Cache-Control: no-store`. The line restricts the key to the target's command; it is shown once and never stored in plain form. Generating again replaces the key. `400` for a missing command or one with control characters or line breaks, `403` without same origin, `409` for a file target, `412` without `PANOPTICON_SECRETS_KEY`.

### GET /api/ai/tasks/{task}

`{"task", "targets": [ids], "saved": bool, "accepts": [types]}` for `triage`, `smart-review` or `notify-gate` (`404` otherwise). `saved: false` means no list is saved: triage then tries the targets of the old `triage.order`, then the other enabled targets in `ai.targets` order; smart-review has none. `accepts` lists the target types the task takes: `smart-review` and `notify-gate` need their answer in the same call and refuse `webhook` and `mqtt`. `503` when task lists are off.

The `smart-review` task has two settings (Settings > AI tasks, `ai.tasks.smart-review.*`): `cap_share` (default 0.5, above 0 up to 1) is the share of a target's daily cost cap the reviews may spend, so issue triage keeps the rest; it applies to any target with a daily cap, and a target without one (for example an `ssh-agent` target whose runner reports no cost) is not limited by it. A review that would pass the share waits until the next UTC midnight. `model` is the model hint sent with each review, `sonnet` by default; an explicit empty value uses the target's own model. Only `ssh-agent` targets use the hint; an API target (anthropic, openai, openrouter, ollama, openai-compatible) always uses its own configured model. An API target gets the review instructions as system text, the report in the user turn and no tools.

The `notify-gate` task is the [notification gate](#notification-gate)'s: its targets are tried in order (a runner first, an API target as fallback), it reads `ai.tasks.notify-gate.cap_share` (default 0.2), `model` (default `sonnet`, a hint for runners only) and `max_bundle_bytes` (default 40000, at least 4000), and an API target gets the gate prompt as system text, the batch as the user turn and no tools. A task's target list is stored in the database and is not part of the settings export.

### PUT /api/ai/tasks/{task}

Body `{"targets": ["id", ...]}`. Saves the ordered list and applies it without a restart. `400` for an id that is not a usable target or a type the task does not accept. Answers `{"task", "targets"}`. An empty list is saved as empty: the task then has no target.

### Spend

Every run writes its cost to `ai_spend` (UTC day, target, task, USD, runs, tokens). The daily cap of a target is shared by the tasks that use it. The only read endpoint is `spendTodayUsd` on `GET /api/ai/targets`; the store's retention is `storage.retention.spend_days` (Settings > Data and retention).

### Network policy

Every AI target connection goes through `network.allow`: the private ranges unless a CIDR or single address is listed (which replaces them), plus the host names listed there. A provider API host (for example `api.anthropic.com`) must be listed. Loopback, link-local and this host's own addresses are reachable only through a single-address entry (`127.0.0.1`) never a range or a host name. A webhook target's receiver must be listed the same way. An `ssh-agent` target's SSH connection is not checked against `network.allow`.

### GET /api/agents/configs and GET /api/agents/{node}/config

The configuration each host's `server-status` agent published (agent 1.6.0 and later), read-only. `GET /api/agents/configs` answers an array, one row per node that has an agent or a stored config, sorted by node: `{"node", "version", "publishesConfig", "receivedAt", "config"}`. `config` is the payload the agent published with `receivedAt` added, passed through as received; `receivedAt` and `config` are absent until the agent has published. `publishesConfig` is `false` for an agent that predates the feature. `GET /api/agents/{node}/config` answers that payload alone, or `404` `{"error": "no config published"}`. A payload that is not a JSON object is withheld. The config is removed when the node is deleted. Nothing here changes an agent: it is edited in the agent's own file on its host.

## Notification gate

The notification gate decides whether an event that would page the owner pages now (admin guide: `docs/src/content/docs/admin-guide/notification-gate.md`). Everything below is read-only except feedback. The routes need the gate store; without it they answer `503`.

### Deliveries and events

- A delivery to a paging channel in gate scope is stored `gated` with a deadline, then becomes `pending` (notify) or `held` (hold). A release pages an issue once per channel: on each channel the newest released row of a judged kind (raised, worse, reminder, unfolded), or the newest released row when there is none, becomes `pending` and the others `superseded`, and the page's release reason ends with "(covers N held events)" when it covers more than one held event on that channel. The channel workers send `pending` rows only. At the deadline the outbox pages a `gated` row itself, with a decision of source `fail-open`
- The event kind `gate_hold` is added to the thread with the text "Held: <reason>" (who `gate`). It is never sent to a paging channel and can be listed in the `events` of a vault or MQTT channel
- The webhook payload of a page the gate decided carries `"gate": {"decision": "notify", "source": "ai", "reason": "..."}`; the field is left out when no decision exists. The Telegram text adds one line (`Gate: <reason>`, `Gate: not decided (<reason>), sent anyway`, `Late page: ...`, `(released by you)`); rule, pause and follow decisions add none

### Burst cap

`gate.burst.max_pages` (default 1, `0` off) and `gate.burst.window` (default 15m) cap the pages of one rule on one node per paging channel, with the gate on or off. The cap counts issues with a delivery of a judged kind sent on the channel inside the window, read from the sent rows, leaving out releases of source `released` ("Page me", `missed`), which are never capped. A worse or reminder of an issue already paged on the channel is not capped. The page that takes the last place of the window lists the pending deliveries of the pair, which become `covered` (`deliveries.covered_by`); the webhook payload carries `"burst": {"more": N, "issues": [{"ref", "title"}]}` (at most ten named) and the Telegram text the line "and N more from the same rule on this node: <title>; ...". Deliveries that come due later in the window become `capped`; once no page of the pair is left in the window, one notice of kind `burst_summary` ("<rule>: <N> more on <node>", one line per issue "<ref> <title> (<state>)", at most 50 lines and 3500 characters, then "... and N more") lists them and they become `covered` (`deliveries.covered_by` 0, `covered_notice` the notice). `better`, `recovered` and `closed` are never capped; that of an issue whose judged deliveries on the channel were only covered or capped becomes `covered` without a send. A read error sends the page. Migration 0038.

### Flood guard

`gate.flood.max_per_hour` (default 10, `0` off) is a ceiling of pages per paging channel per clock hour in `digest.timezone`, with the gate on or off. The count is read from the deliveries sent on the channel in the hour, of every kind but `decision`, `comment` and `triage_requested`, releases of source `released` included, leaving out the `recovered` deliveries of issues that had a `raised`, `worse`, `reminder` or `unfolded` delivery sent on the channel, plus the `burst_summary` notices created for the channel in the hour. It applies after the burst cap. A delivery over the ceiling becomes `flooded` (`next_ms` the hour's end) and covers no other delivery; the first one of the hour queues a notice of kind `flood_tripped` ("Flood guard: more than N pages this hour", "The rest come as one summary at HH:MM."). At the hour's end one notice of kind `flood_summary` ("N alerts held by the flood guard", one line per issue "<SEVERITY> <node> <ref> <title> (<state>)", critical first, at most 50 lines and 3500 characters, then "... and N more") lists them and they become `covered` (`covered_notice` the notice). A burst follow-up due while the channel is over the ceiling moves its `capped` rows to `flooded`. The recovery of an issue that had such a delivery sent on the channel is never held; other recoveries are held. Releases of source `released` are never held. A read error sends the page.

### Notices

The kinds `gate_summary` (the monthly summary), `gate_alarm` (the hold-rate alarm) and `gate_paused` ("Gate paused until <time>") are notices: they go to the paging channels (the summary to `gate.summary.channels` when set) and are never gated. On the webhook channel they arrive as the other notices do. A notice's `notices.data` holds, for the summary, the listed still-open decisions, which the Telegram adapter turns into buttons.

### GET /api/gate/decisions

Viewer. Newest first, a bare array:

```json
[{"id": 12, "eventId": 9182, "issueId": 41, "ruleId": 3, "channels": ["telegram"], "decision": "hold",
  "reason": "Review tooling failure, not disk health", "confidence": "high", "source": "ai",
  "target": "runner", "model": "m", "costUsd": 0, "latencyMs": 0, "runId": "r-1", "applied": true,
  "created": "2026-12-21T10:00:00Z", "issueRef": "L41", "title": "SMART review failed", "node": "node-a",
  "feedback": [{"id": 3, "decisionId": 12, "verdict": "ok_hold", "origin": "owner", "actor": "alex", "via": "ui", "created": "2026-12-21T10:05:00Z"}]}]
```

`supersedes`, `attachTo`, `groupKey`, `confidence`, `target`, `model` and `runId` are left out when empty or 0, and `issueRef`, `title` and `node` when the issue is gone. `feedback` is always a list. `decision` is `notify`, `hold` or `attach` (an `attach` answer is stored as `hold` for now). `source` is `ai`, `rule`, `fail-open`, `cap`, `paused`, `follow`, `late_review`, `max_hold` or `released`. `applied` is false for a decision that moved no delivery (it came after the timeout release); such a decision is no gate state and takes no verdict. Reasons are stripped of secrets.

| Query | Meaning |
|---|---|
| `decision` | `notify`, `hold` or `attach` |
| `source` | One of the sources above |
| `since` | RFC 3339 or a span such as `24h` or `7d` |
| `rule` | A rule id |
| `issue` | An issue reference such as `L41`; a bad reference is a `400` |
| `open` | `1` keeps applied holds that are not superseded, on unresolved issues |
| `before` | A decision id: only older decisions, to page through the list |
| `limit` | `0` or left out is 100; above 500 reads as 500 |

### GET /api/gate/decisions/{id}

One decision of the same shape. `404` for an unknown id, `400` for a non-numeric one.

### POST /api/gate/decisions/{id}/feedback

Administrator. Body `{"verdict": "missed", "note": "real disk"}`; unknown fields are a `400`. Answers `{"id": 5, "decisionId": 12, "verdict": "missed", "released": 1}`.

| Verdict | Valid on | Effect |
|---|---|---|
| `missed` | a hold | Releases the deliveries held by that decision first and, while the decision is still an open hold, those of the issue's other open holds, with a decision of source `released` per hold that supersedes it (one page per channel, the other rows `superseded`), then stores the verdict on the judged hold. A hold a release already ended releases nothing. `released` is the number of rows released, made pending or superseded; a repeated `missed` stores the verdict and reports `0` |
| `ok_hold` | a hold | Stores the verdict |
| `noise` | a notify | Stores the verdict; `400` on a release whose rows were all superseded (it sent nothing) |
| `useful` | a notify | Stores the verdict; `400` on a release whose rows were all superseded |

A verdict that does not fit the decision, a note over 1000 characters, or a decision that moved no delivery is a `400`; `404` for an unknown id; `403` for a viewer. A note is cut to one line and stripped of secrets. A verdict equal to the newest owner verdict on the decision stores nothing and answers the existing row. Feedback is used as examples in the gate's prompt (most useful first, at most `gate.feedback_examples`). The actor is the signed-in user, or `telegram:<user id>` for a button, with `via` of `ui`, `telegram`, `mcp`, `vault` or `api`. The late review's own verdicts, in the decision's `feedback`, have origin `ai_review`, actor `late review` and via `late_review`.

### The issue and its deliveries

`GET /api/issues/{ref}` carries, once the gate decided on the issue, `"gate": {"decisionId": 12, "decision": "hold", "reason": "...", "source": "ai", "confidence": "high", "at": "...", "feedback": ["ok_hold"]}` (`feedback` lists the verdict names and is left out when there are none). The issue list does not. `GET /api/issues/{ref}/deliveries` shows `gated` and `held` rows with `gateDecisionId`, `gateReason`, `gateSource` and, for a waiting row, `gateUntil`. `GET /api/channels/{id}/deliveries` counts `gated`, `held`, `superseded`, `capped`, `covered` and `flooded`.

### Pausing

The gate is paused through the setting `gate.paused_until` (an RFC 3339 time; empty clears it): save it with `PUT /api/config/ai-tasks` like any hot setting, or press "Gate off 24h" on an alarm in Telegram. There is no separate pause route. Only the button queues a notice, "Gate paused until <time>" (kind `gate_paused`), to the paging channels, and only when the stored value changes; a key pinned by the environment makes the button fail with a `409`, and the audit lists the button as via `api` with the actor `telegram:<user id>`.

### MCP tools

| Tool | Input | Does |
|---|---|---|
| `list_gate_decisions` | `decision`, `source`, `since`, `rule`, `issue`, `open`, `before`, `limit` (default 25) | As `GET /api/gate/decisions` |
| `gate_feedback` | `decision` (id), `verdict`, `note` | As the feedback route; audited as the caller; refused for the actor `triage` |

`get_issue` carries the issue's `gate`. The triage actor also cannot create or patch a rule with a gate mode other than `ai`.

### Retention

`storage.retention.gate_days` (default 400, `0` keeps everything) deletes decisions and their feedback older than that, nightly. It keeps a decision that a held or gated delivery still points to and a decision that a kept decision supersedes. The Telegram button rows are a second store, "Telegram buttons", deleted 30 days after they expire; it has no setting. Both are in `GET /api/data/stores`.

## Checks

A check is one probe of a node, referred to as `<node>/<id>`. Field meanings and examples are in the [API reference](src/content/docs/api-reference/checks.md).

| Method and path | Parameters or body | Answer |
|---|---|---|
| `GET /api/checks` | `node`, `state` (`down`, `unknown`, `up` or `paused`) | Every check, down first |
| `GET /api/checks/{node}/{id}` | `range`: `24h` (default), `7d`, `30d` or `1y` | The row plus `range`, `buckets` (at most 168) and `changes` (newest 20) |
| `GET /api/checks/{node}/{id}/changes` | `before` (RFC 3339), `limit` (default and at most 50) | State changes, newest first: `[{t, state, err}]` |
| `GET /api/checks/{node}/{id}/beats` | `from` (included), `to` (excluded), both RFC 3339 | Beats, oldest first, at most the newest 2000: `[{t, s, latencyMs, err}]` |
| `POST /api/checks/test` | One `probes.checks` row | `{ok, err, latencyMs, certDays, detail, raw}`; nothing is stored |
| `POST /api/checks/{node}/{id}/pause` | `{until, note}` | The pause `{until, note, setBy, source, setAt}` |
| `DELETE /api/checks/{node}/{id}/pause` | | `204`; `404` when not paused |

Each row of `GET /api/checks` carries `since` (RFC 3339): when the check entered its current state. It is left out when no recorded state change says so. `err` is left out when empty. Viewers may send the `GET` requests; `POST` and `DELETE` need an admin. Errors: `400` invalid parameter or body, `404` no such check, `429` a test of yours is running or more than 10 in a minute, `503` checks are off.

## Folders

The Checks and Rules screens file their items in nested folders, one tree per screen (`screen` is `checks` or `rules`). An item ref is a check's `node/id`, or a rule id as text.

| Method and path | Body | Answer |
|---|---|---|
| `GET /api/folders?screen=checks` | | `{folders: [{id, parentId, name, position}], items: {itemRef: folderId}}` |
| `POST /api/folders` | `{screen, parentId, name}` | The folder |
| `PATCH /api/folders/{id}` | `{name?, parentId?, position?}` | The folder |
| `DELETE /api/folders/{id}` | | `204`; child folders and items move to the parent |
| `PUT /api/folders/items` | `{screen, itemRefs: [...], folderId \| null}` | `204`; `folderId` is required and `null` unfiles |

`parentId` is `null` at the top level. In a `PATCH`, a `parentId` left out keeps the parent and `null` moves the folder to the top level. Folders are listed by name, ignoring case. A name is 1 to 80 characters, folders nest at most 6 levels deep, and one `PUT` takes 1 to 500 item refs. Deleting a folder deletes no item: items of a top-level folder become unfiled, and a child folder whose name is already taken in the parent merges into that folder.

Viewers may send the `GET`; every write needs an admin (`403`). Errors answer `{"error": "..."}` in words the screens show: `404` folder not found, `409` name already in this folder, `400` too deep, a move into itself or an invalid name, screen or item ref, and `503` when folders are off on this server.

## Stack light

A signal tower ("stack light") per issue, per host and for the whole estate, computed on the server so the console and MQTT show the same lamps. Lamps top to bottom: red, yellow, green, then blue and white. Red, yellow and green keep their IEC 60204-1 meaning; blue and white show a Panopticon state the owner picks in Settings > Status light.

| Lamp | Lit by |
|---|---|
| Red | An open or snoozed critical issue, or a node down |
| Yellow | An open or snoozed warning, or a node stale |
| Green | Nothing lights red or yellow in scope: the estate with data; a resolved issue; a healthy host only with `greenOnHealthy` |
| Blue | Its assigned signal, by default `decision_waiting` |
| White | Its assigned signal, by default `maintenance` |

Signals for blue and white: `decision_waiting` (the agent answered and no decision by `me` followed, the issue is open), `maintenance` (a window holds paging for the node; for the estate, any active window), `agent_thinking` (a triage run is on), `snoozed`, `none`. The same signal cannot sit on both lamps. Ignored issues light nothing. A node in state `unknown` with no issue lights nothing (no data).

A lamp state is `off`, `on` or `blink`. Red and yellow blink while an open issue that lit them is unseen: its last `raised` or `worse` event is newer than `acknowledgedAt`. Blue blinks while the agent's answer is newer than `acknowledgedAt`. Snoozed issues and issues in a maintenance window never blink. Each of red, yellow and blue can be set to never blink. Green and white never blink. With `mode: "most_severe"` only the most severe lit lamp stays on (red, yellow, blue, white, green).

### Tower

```json
{
  "lamps": [
    {"color": "red", "state": "blink", "why": "1 critical, 1 down", "detail": "KESTREL temperature at 86 °C, WREN", "items": [{"issue": 57, "title": "KESTREL temperature at 86 °C"}, {"title": "WREN"}]},
    {"color": "yellow", "state": "on", "why": "2 warnings", "detail": "nimbus / at 91 %, gitea restarting"},
    {"color": "green", "state": "off"},
    {"color": "blue", "state": "blink", "why": "1 to decide", "detail": "nimbus / at 91 %"},
    {"color": "white", "state": "on", "why": "1 in maintenance", "detail": "WREN unreachable"}
  ],
  "rateHz": 1
}
```

`lamps` has 3, 4 or 5 entries, as many as the tower has. `why`, `detail` and `items` are set on lit lamps only; `detail` names at most three issues or nodes and says how many more. `items` lists up to five of them as `{"issue", "ref", "title"}`, where `issue` and `ref` are left out for a node. The tower appears as `light` on every issue from `GET /api/issues`, `GET /api/issues/{ref}`, the decision and ask-the-agent answers, and on every host from `GET /api/hosts` while `hostRows` is on.

### Acknowledgement

`acknowledgedAt` on an issue (RFC3339, left out until set) is when the owner last saw it. It is stored in `issues.acknowledged_at` (migration 0010).

- `POST /api/issues/{ref}/ack`: the issue page calls it once when it opens; reading the issue with GET does not acknowledge. With `ackOnOpen` off it changes nothing. Answers the issue with its `light`; `404` for an unknown id. It adds no thread event
- Every decision (`POST /api/issues/{ref}/decisions`: snooze, unsnooze, ignore) and `POST /api/issues/{ref}/triage` acknowledge the issue too, while `ackOnDecision` is on

### GET /api/settings/stacklight and PUT /api/settings/stacklight

```json
{
  "lamps": 5,
  "blue": "decision_waiting",
  "white": "maintenance",
  "mode": "all",
  "blink": {"red": "until_seen", "yellow": "until_seen", "blue": "until_seen"},
  "rateHz": 1,
  "ackOnOpen": true,
  "ackOnDecision": true,
  "hostRows": true,
  "greenOnHealthy": false,
  "broker": "",
  "unlit": []
}
```

These are the defaults. `broker` is the MQTT broker instance the towers are published on (empty is the default broker). `PUT` takes the whole object or only the fields it changes and answers the saved settings. `unlit` is read only: the signals given to blue or white whose lamp the chosen count leaves out (with 4 lamps, white's). `400` names the field (`white: "decision_waiting" is already on blue; give each lamp its own state`); an unknown field is a `400` too. The settings are stored as JSON in the generic `settings` table under the key `stacklight`.

| Field | Values |
|---|---|
| `lamps` | 3, 4 or 5 |
| `blue`, `white` | `decision_waiting`, `maintenance`, `agent_thinking`, `snoozed`, `none` |
| `mode` | `all` (every lamp that applies) or `most_severe` |
| `blink.red`, `blink.yellow`, `blink.blue` | `until_seen` or `never` |
| `rateHz` | 1 or 2 |
| `ackOnOpen`, `ackOnDecision`, `hostRows`, `greenOnHealthy` | true or false |

### GET /api/stacklight and POST /api/stacklight/preview

`GET` answers `{"settings": {...}, "estate": Tower, "nodes": {"orion": Tower}}`, the estate tower now and the tower of each host of the fleet table by node id (the dashboard's stack light card set to one node reads it; left out when there is none). `POST /api/stacklight/preview` takes draft settings (whole or partial, as for `PUT`) and answers the same shape computed with them, without saving: the Settings screen's preview. Both answer `503` when the stack light is off.

`items` lists what lights the lamp, the first five, for a client that shows each title in full: `issue` is the issue id and `ref` its reference, `#256` or `L27` (both left out for a node), `title` the issue title or node name. `detail` keeps the three-name text and "and N more" for the count beyond.

### MQTT

With an enabled `mqtt` channel, Panopticon publishes the towers retained through an MQTT broker, under that channel's `prefix` (default `homelab`). The broker is the `broker` setting of the stack light (`GET` and `PUT /api/settings/stacklight`, empty is the default broker; an id that is not an MQTT broker instance is a `400`):

- `<prefix>/stacklight/estate`: the estate tower
- `<prefix>/stacklight/<node>`: one per host of the fleet table, the node id lowercased with `/`, `+` and `#` replaced by `_`

```json
{"v": 1, "scope": "node", "node": "wren", "name": "WREN", "lamps": 5, "rateHz": 1,
 "red": "on", "yellow": "off", "green": "off", "blue": "off", "white": "on"}
```

The estate payload has `"scope": "estate"` and no `node` or `name`. Each lamp is `off`, `on` or `blink`; lamps the tower does not have are left out, so a 3-lamp tower has no `blue` or `white` key. Messages go out at start and then only when a payload changes, checked on every issue, state, maintenance or settings change and every 15 s (a host going stale, a window starting). A failed publish is retried on the next check. A host that leaves the fleet table gets its retained message cleared with an empty payload. The prefix comes from the channel and the broker from the stack light setting: no mqtt channel, no publishing. A stack light whose broker does not exist or is disabled logs that and retries on the next check.

## MCP server

`/mcp`, behind the same sign-in as the API (basic auth) or an MCP bearer token (below). Streamable HTTP, stateless: each `POST` carries one JSON-RPC message or a batch and gets `application/json` back; notifications get `202`; `GET` is `405` (no server-sent stream). Protocol versions `2025-06-18`, `2025-03-26`, `2024-11-05`. The read tools below are marked `readOnlyHint`; the write tools are listed further down.

| Tool | Input | Returns |
|---|---|---|
| `list_issues` | `all` (bool) | Issues newest first: id, `ref` (`#256` or `L27`), title, severity, state, node, opened, triage |
| `get_issue` | `issue` (string, such as `L27` or `256`) | The issue with its events, and its rule |
| `get_map` | none | Nodes (id, name, kind, state, doc, tags) and links |
| `get_node` | `id` | The node, its state, links from and to it, its items |
| `get_items` | `node` | Last values with units, seen times and attributes |
| `read_doc` | `path`, `offset` | A markdown note of the vault copy by vault-relative path, 50000 bytes per call. `..`, absolute paths, hidden parts and non-`.md` files are refused |
| `search_docs` | `query` | Up to 50 matching lines of the vault's notes, `path:line: text`, ignoring case |
| `list_integrations` | none | Every integration instance: id, type, name, enabled, managed by (`ui`), health status and message, last poll, last error, item key prefix, object counts |
| `get_integration` | `id` | One instance: the same, plus health detail, recent errors, objects by state (active, inbox, gone, dismissed) and the config with secret fields as references (`env:NAME`, `file:NAME`) only |
| `get_history` | `node` and `key`, or `item` (`node/key`); `from` and `to` (RFC 3339), or `for` (`90m`, `6h`, `7d`); `points` (2 to 500, default 240); `source` | The answer of `GET /api/history/series` for one item: time range, step, and the points with `min` and `max` per bucket. The same limits: at most 14 days, at most 500 points |
| `list_issue_deliveries` | `issue` | As `GET /api/issues/{ref}/deliveries`: the deliveries of the issue's events to the channels, with attempts and errors |
| `list_channels` | none | As `GET /api/channels`: id, type, state and public settings; no secrets |
| `list_maintenance_windows` | `id` (optional), `active` (bool) | As `GET /api/maintenance` and `GET /api/maintenance/{id}` |
| `get_integration_inbox` | `id` | As `GET /api/integrations/{id}/discovered`: the external objects of an instance with their state and bound node |
| `get_stack_light` | none | As `GET /api/stacklight`: settings, estate tower and node towers |
| `list_containers` | `node` (optional) | As `GET /api/containers`, limited to one host when `node` is set |
| `list_disks` | `node` (optional) | As `GET /api/disks` (`?host=`) |
| `get_about` | none | `GET /api/about` as `about`, and the status of `GET /api/health` as `health` |
| `get_storage_layout` | `node` (optional) | Without `node`: one summary per host (disks, stacks, mounts, worst disk score, stacks needing attention, as of). With `node` (an id as `list_issues` or `get_map` gives it): that host's stacks (arrays, pools, volume groups, lone disks) with member disks, health scores, states, ZFS error counts, filesystems, mount points and links to guests and network mounts. An unknown node is the error `unknown node "<id>"`; without a layout tracker the answer is "storage layouts are not available". Read only, so it is not written to the MCP activity log. |
| `list_checks` | `node` (optional), `state` (`down`, `unknown`, `up` or `paused`) | As `GET /api/checks`, without the beats |
| `get_check` | `ref` (`node/id`) | One check: the fields of `list_checks`, its last 20 beats (oldest first) and last 20 state changes (newest first) |
| `list_folders` | `screen` (`checks` or `rules`) | As `GET /api/folders`: the screen's folders and which folder each item is in |

These read tools call the same functions as the HTTP handlers (`internal/mcpread` over the API server), so an answer and its limits are the same. The `claudeapi` target is offered them with the other read tools. A feature that is switched off answers its error, for example `stack light is off`.

Secrets are stripped from what the tools return, as in the bundle.

### Write tools

The same server also serves the write toolset (`internal/mcpwrite`): it designs the Status dashboard pages, manages rules and mutes, and binds map nodes. A server built without it (the toolset is nil) lists only the read tools above. Write tools carry `readOnlyHint: false`, `destructiveHint` (true for the tools that delete) and `idempotentHint`; a destructive tool's description starts with `Destructive:`. Every call of a write tool is audited (below), failures included. The actor is the name of the token, or the signed-in user, or `triage` for the in-process triage (`internal/actor`).

| Tool | Write | Input | Does |
|---|---|---|---|
| `list_dashboards` | no | none | The dashboard pages in tab order: `{"pages": [{id, name, position, isDefault}]}`. Where a tool takes `dashboard`, leaving it out means the first page |
| `create_dashboard_page` | yes | `name` | Adds an empty page at the end; answers with the bare page object (`id`, `name`, `layout`, `isDefault`, ...), not the `{dashboard, latestVersion}` wrapper of `get_dashboard`. At most 20 pages |
| `update_dashboard_page` | yes | `dashboard`, `name`, `position` | Renames and/or moves a page; answers the page list |
| `delete_dashboard_page` | yes, destructive | `dashboard` | Removes a page with its version history; Home cannot be deleted |
| `get_dashboard` | no | `dashboard` | The dashboard page: name, `isDefault`, layout, `advanced`, `latestVersion` |
| `list_card_types` | no | none | The grid limits, the CSS rules, and every card type with sizes, settings (key, type, allowed values, default) and an example card |
| `list_dashboard_sources` | no | `kind` (`hosts`, `containers`, `integrations`, `items`), `node`, `query`, `limit` | What a card can show. `items` with `node` gives that node's item keys with name, unit, kind and value; without it the keys across all nodes with their unit |
| `validate_dashboard_layout` | no | `layout` | Dry run: the checks of `PUT /api/dashboards/{id}` plus warnings about settings (unknown keys, values outside the allowed ones). Stores nothing |
| `apply_dashboard_layout` | yes | `dashboard`, `layout`, `name` | Replaces the layout; stores a version |
| `add_dashboard_card` | yes | `dashboard`, `type`, `id`, `x`, `y`, `w`, `h`, `settings`, `css` | Adds a card at the end of the phone order; no place means the first free one, no size the type's default |
| `move_dashboard_card` | yes | `dashboard`, `id`, any of `x`, `y`, `w`, `h` | Moves or resizes; an overlap is refused, nothing is pushed aside |
| `update_dashboard_card` | yes | `dashboard`, `id`, `settings`, `css` | Replaces the card's settings and/or CSS |
| `remove_dashboard_card` | yes, destructive | `dashboard`, `id` | Removes a card |
| `list_dashboard_versions` | no | `dashboard` | Stored layout versions, newest first |
| `get_dashboard_version` | no | `dashboard`, `version` | One version with its layout |
| `rollback_dashboard` | yes | `dashboard`, `version` | Applies an old version again, as a new version |
| `list_rules`, `get_rule` | no | none, `id` | Rules as `GET /api/rules` |
| `create_rule` | yes | `rule` | As `POST /api/rules` |
| `update_rule` | yes | `id`, `patch` | As `PATCH /api/rules/{id}` |
| `set_rule_enabled` | yes | `id`, `enabled` | A patch of `enabled` |
| `delete_rule` | yes, destructive | `id` | As `DELETE /api/rules/{id}`. Refused for the actor `triage` |
| `test_rule` | no | `id` and/or `rule`, `days`, `source` | As `POST /api/rules/{id}/test` and `POST /api/rules/test`; changes nothing, so it is not audited |
| `set_rule_override` | yes, destructive | `id`, `node`, `key`, `raise`, `raiseFor`, `clear`, `clearFor`, `worse`, `worseFor` | As `PUT /api/rules/{id}/overrides/{node}`; `source` is `mcp`, or `triage` for the actor `triage`. Run `check_rule_change` first |
| `remove_rule_override` | yes, destructive | `id`, `node`, `key` | As `DELETE /api/rules/{id}/overrides/{node}` |
| `check_rule_change` | no | `id`, `rule`, `override`, `removeOverrides`, `issue` | As `POST /api/rules/{id}/check`; changes nothing, so it is not audited |
| `mute_rule`, `unmute_rule` | yes | `id`, `until` (RFC 3339) or `for` (`90m`, `6h`, `3d`) | A patch of `mutedUntil`; `mutedBy` is the actor; at most 366 days. `mute_rule` is refused for the actor `triage`; `unmute_rule` is not |
| `reserve_issue_number` | yes | `seen` (integer, optional) | As `POST /api/issue-numbers`; answers the reservation. Needs the vault channel (the tool is left out without it). Refused for the actor `triage` with `triage does not write vault notes` |
| `ack_issue` | yes | `issue` | As `POST /api/issues/{ref}/ack`: marks the issue seen. Honours the stack light setting `ackOnOpen` |
| `ignore_issue` | yes, destructive | `issue` | The `ignore` decision of `POST /api/issues/{ref}/decisions`; the stack light acknowledgement follows as for `snooze_issue`. `unsnooze_issue` ends it. Refused for the actor `triage` |
| `add_issue_note` | yes | `issue`, `text` (1 to 8000 characters) | As `POST /api/issues/{ref}/notes`: an agent note by the actor, secrets removed. The actor's name must be lowercase letters, digits, `-` and `_`, and not `core`, `me` or `vault` |
| `create_maintenance_window`, `update_maintenance_window`, `end_maintenance_window` | yes | `scope`, `from`, `until` or `duration`, `reason`; `id` for update and end | As `POST /api/maintenance`, `PATCH /api/maintenance/{id}` and `DELETE /api/maintenance/{id}` (which ends the window; the API has no other delete). Open to the actor `triage` |
| `create_map_node`, `update_map_node`, `delete_map_node` | yes; the delete is destructive | As `POST`, `PATCH` and `DELETE /api/map/nodes`: `id`, `name`, `kind`, `doc`, `tags`, `address`, `x`, `y` | The delete also drops the node's bindings. `delete_map_node` is refused for the actor `triage` |
| `create_map_link`, `update_map_link`, `delete_map_link` | yes; the delete is destructive | As `POST`, `PATCH` and `DELETE /api/map/links`: `from`, `to`, `type`, `failurePasses`, `note`; `id` for update and delete | `delete_map_link` is refused for the actor `triage` |
| `decide_integration_objects` | yes | `id`, `decisions` (`ext`, `action` of `accept`, `map`, `ignore` or `reset`, `node`) | As `POST /api/integrations/{id}/bindings`; 1 to 1000 decisions |
| `reload_integration` | yes | `id` | As `POST /api/integrations/{id}/reload`; answers the status, not the configuration |
| `test_integration` | yes | `id` | As `POST /api/integrations/{id}/test`, with its limit of one test every 5 seconds per caller |
| `run_smart_test` | yes | `node`, `disks` (components or device names), `type` (`short` or `long`) | As `POST /api/smart/hosts/{node}/run`: the command goes to the host's agent over MQTT |
| `retire_disk` | yes, destructive | `component`, `replacedBy`, `note`, `host` | As `POST /api/disks/{component}/retire`: the disk's items leave at once, its issues resolve with a note, the retirement is kept. Refused for the actor `triage` |
| `queue_smart_review` | yes | `component` | As `POST /api/smart/reviews`: queues a manual review of a disk; when the newest passed or failed long test of the disk has a failed review, that review is queued again, still linked to the test |
| `snooze_issue`, `unsnooze_issue` | yes | `issue` (string, such as `L27` or `256`), `until` or `for` | The `snooze` and `unsnooze` decisions, by the actor; the stack light acknowledgement follows as for a web decision. A snooze by the actor `triage` lasts at most 30 days |
| `test_check` | yes | `ref` (`node/id`) | Runs an existing check once and stores nothing; it takes no target. One test at a time and 10 a minute for each caller |
| `pause_check` | yes | `ref`, `note`, `until` or `for` | As `POST /api/checks/{node}/{id}/pause`; with neither `until` nor `for`, until resumed. An end is at most 366 days ahead for every caller. The actor `triage` must give an end, at most 30 days ahead |
| `resume_check` | yes | `ref` | As `DELETE /api/checks/{node}/{id}/pause` |
| `list_node_bindings` | no | `node` | The node's bindings and suggestions |
| `list_binding_entities` | no | `q`, `limit` | The picker: entities by provider |
| `bind_node` | yes | `node`, `ref` | Adds one binding, keeps the others (`PUT /api/map/nodes/{id}/bindings` path) |
| `unbind_node` | yes, destructive | `node`, `ref` | Removes one binding; an integration object returns to its inbox |

`update_rule` adds a note to its answer when a per-node limit stays in force over a changed field: `Per-node limits still in force: orion (raise [VALUE] > 95); ...`, several overrides joined with `;` and the fields of one with `, `.

Tools whose dependency is not wired are left out: the maintenance tools without maintenance windows, the map tools without the map, the integration tools without integrations, the SMART tools without the SMART operations, `retire_disk` without the disk retirement service. Users, sessions and passwords, MCP tokens, AI targets and tasks, settings and secrets, channel edits, integration create, edit and delete, data compaction, snapshots and retention, restart and the secrets key export have no MCP tool, by design.

`mute_rule`, `ignore_issue`, `delete_rule`, `delete_map_node` and `delete_map_link` are refused for the actor `triage` (`triage does not mute rules`, and so on): triage runs on alert text from outside, so it must not silence or remove a rule, silence an issue without an end, or remove map entries. A rule patch that sets `mutedUntil` or `enabled` to false is refused for it too, through `update_rule` and `set_rule_enabled` alike, and so is a patch that changes `routes` or `digest` (`triage does not change rule routing`); it may still change a rule's other fields, switch a rule on and lift a mute. It may snooze an issue and pause a check for at most 30 days, and open, change and end maintenance windows. The refusal is audited as an error row.

Rules created or edited through MCP use `internal/ruleops`, the code behind the HTTP handlers, so the checks and the store path are the same. Card and dashboard CSS obeys the same limits and the same advanced-mode rule as the web save: it is stored either way and applied only while advanced mode is on in Settings > Dashboard, which no MCP tool can change; the answer says so when CSS is stored with advanced mode off.

### Triage access

Both triage targets can use the write tools, and their writes are audited as the actor `triage`:

- `claudecode` reaches `/mcp` over HTTP from the triage host with the config in `/etc/default/triage-panopticon-mcp.json` and a bearer token named `triage`; the actor is the token's name. If the headless gate on the triage host filters tools with an allowed-tools list (it lives in your configuration repository, not in this one), the operator must allow `mcp__panopticon__*` there.
- `claudeapi` calls the same toolset in-process, as the actor `triage` (`internal/actor`), with the read toolbox and the write toolset as one tool list.

Triage runs on prompts built from alert content: issue titles, item values, log lines and vault notes. That content is untrusted input and can try to steer the model, so the write tools are reachable from it, except `mute_rule`, `ignore_issue`, `delete_rule` and the two map deletes, which refuse the actor `triage`, and the rule patches that mute or disable a rule. Maintenance windows stay open to it: review its windows in the audit as well. The system prompt of `claudeapi` tells the model to prefer reading, to change something only when the evidence in the issue supports it, never to call a `Destructive:` tool unless the issue thread explicitly asks for it, and to list every change in its answer. These are guard rails, not a boundary: review the `triage` rows of the audit (below) and roll back what you do not want.

### Layout versions

Every apply of a layout (the web save, a reset, an MCP tool, a rollback) stores a numbered version in `dashboard_versions` (migration 0022): number, time, actor, source (`web` or `mcp`), a note, the name and the layout. The newest 100 per dashboard are kept. A rollback is a new version of its own.

| Endpoint | Answer |
|---|---|
| `GET /api/dashboards/{id}/versions` | `{"keep": 100, "versions": [{n, at, actor, source, note, name, cards}]}`, newest first, without layouts |
| `GET /api/dashboards/{id}/versions/{n}` | One version with its `layout`; `404` when it never existed or left the history |
| `POST /api/dashboards/{id}/versions/{n}/rollback` | Applies it again and answers like `GET /api/dashboards/{id}`; `400` when it no longer passes the checks |

Settings > Dashboard lists the versions with a Roll back button and a confirmation.

### MCP audit

Each call of a write tool stores a row in `mcp_audit` (migration 0022): time, actor, tool, the arguments as one line of JSON cut to 8 KiB, outcome `ok` or `error` and the error text. No write tool takes a secret. The newest 5000 rows are kept.

`GET /api/mcp/audit?limit=` (behind sign-in, 1 to 500, default 100) answers `{"keep": 5000, "maxArguments": 8192, "entries": [{id, at, actor, tool, arguments, outcome, error?}]}`, newest first. Settings > MCP activity lists it, with the arguments on expanding a row.

### MCP tokens

A client reaches `/mcp` with `Authorization: Bearer pnp_...`, next to basic auth and the OIDC session. A token is 32 random bytes from `crypto/rand` with the prefix `pnp_`; only its SHA-256 is stored, and the plain token is shown once, in the answer that creates it. A token grants read and write: there are no scopes. The request runs as the user `<token name>` with method `token`, so actions the tools record carry the token's name as actor.

- A token is accepted on `/mcp` and nowhere else. On `/api/*`, `/metrics` and the UI it is refused like any unknown credential, so a token cannot manage tokens. The ingest sender tokens of the maintenance switch, `/metrics` and push are checked on their own paths only and are not MCP tokens
- A deleted or unknown token gets `401` with `WWW-Authenticate: Bearer realm="panopticon"`
- The last-used time is written at most once a minute per token
- It works with sign-in off (development) and on

Endpoints, behind the normal sign-in (a token cannot call them). Errors are `{"error": "..."}`.

| Endpoint | Answer |
|---|---|
| `GET /api/mcp/tokens` | `[{id, name, prefix, createdAt, createdBy, lastUsedAt?}]`, oldest first. Never the token or its hash. `prefix` is the first 8 characters of the token |
| `POST /api/mcp/tokens` `{"name": "triage"}` | `201` with the same fields plus `token`, the plain token, shown this once (`Cache-Control: no-store`). `name` is trimmed, then 1 to 64 characters of letters (either case), digits, space, `.`, `_`, `-`, and unique among tokens without regard to case (`409`); a bad name is `400`. `createdBy` is the signed-in user |
| `DELETE /api/mcp/tokens/{id}` | Deletes the row: `204`. The name can be used again; the MCP audit keeps the actor name as text. An unknown id is `404`. This is the route the earlier revoke button called, so nothing else changed for clients |

Settings > MCP lists the tokens, creates one (showing it once, with a copy button) and deletes with a confirmation.

Register it in Claude Code (any client), with a token:

```sh
claude mcp add --transport http panopticon https://panopticon.<domain>/mcp \
  --header "Authorization: Bearer pnp_..."
```

Basic auth with a Panopticon user still works as an alternative:

```sh
claude mcp add --transport http panopticon https://panopticon.<domain>/mcp \
  --header "Authorization: Basic $(printf '%s' 'user:password' | base64)"
```

For the headless triage runs on the triage host the same server goes into `/etc/default/triage-panopticon-mcp.json` (`root:triage`, mode 640), which `triage-run.py` passes with `--mcp-config` when it exists. Use a token named `triage`, so what triage does is recorded under the actor `triage`:

```json
{"mcpServers": {"panopticon": {"type": "http", "url": "https://panopticon.<domain>/mcp",
  "headers": {"Authorization": "Bearer pnp_..."}}}}
```

## Integrations

An integration instance is one configured connection to an external source (a Home Assistant, a Proxmox cluster). Every instance is stored in the database. Every endpoint sits behind the sign-in.

Errors are `{"error": "..."}`: `400` for a refused body or config (one line per field, `config.<key>: <why>`), `404` for an unknown id, `409` for an id that exists, `429` for a second connection test within 5 s.

### Secrets

A field of type `secret_ref` holds a reference, never a value:

- `env:PANOPTICON_INT_<NAME>`: an environment variable of the Panopticon process. Only names with the `PANOPTICON_INT_` prefix are accepted, so an instance cannot send the MQTT password or the session key to a URL of its choosing. Read when the instance starts; a new variable needs a restart
- `file:<name>`: the file `<secrets_dir>/integrations/<name>`, read through a rooted handle so neither `..`, an absolute path nor a symlink leaves that folder. Read on every start of the instance, so a new file works after Reload. A key pasted in the form (below) restarts the instances that use it by itself
- `secret:<name>`: a key stored sealed in the database (name `^int\.[a-z0-9][a-z0-9._-]{0,123}$`). Only names that start with `int.` are integration secrets: a reference cannot name the Settings secrets or the AI target keys kept in the same table, and the Settings secret routes do not write `int.` names. It needs `PANOPTICON_SECRETS_KEY`; without it the instance reports "stored secrets need PANOPTICON_SECRETS_KEY". The form names these `int.<instance id>.<field>`. A key entered before the instance is first saved is stored as `int.new-<hex>.<field>`; creating the instance seals it again as `int.<instance id>.<field>`, rewrites the reference and deletes the temporary name. An edit that stops naming one of the instance's own `int.<instance id>.` secrets deletes it. Deleting an instance deletes the sealed secrets of its config under the `int.<instance id>.` prefix, and only those, once the instance is gone. At start, a temporary `int.new-*` secret that no instance names is deleted once it is more than a day old (a form that was cancelled)

A secret is bound to the host of the instance's URL when it is saved. An edit that moves the URL to another host must send the secret field again (`400` otherwise), and a secret whose bound host differs from the URL's host is not resolved. No answer, error or log line carries a secret value; the answer of a connection test is scrubbed of the resolved values.

A key can also be pasted in the form: every secret field has a "Paste key" button ("Enter password" for a password) that sends the value once to `PUT /api/integration-secrets/{name}`. With the store `file` it writes `<secrets_dir>/integrations/<name>` and fills the field with `file:<name>`; it needs `integrations.secrets_dir` to point at a writable folder. With the store `sealed` it keeps the value sealed in the database and fills the field with `secret:<name>`; it needs `PANOPTICON_SECRETS_KEY`. The value never enters the YAML export or the MCP tools, and nothing returns it afterwards. The form picks `sealed` when `GET /api/integrations/secret-refs` says `"sealed": true`, and `file` otherwise.

### GET /api/integrations/types

The types built into this Panopticon. Types that are not built are not listed.

```json
{"types": [{"id": "demo", "name": "Demo source", "description": "...", "version": "1.0", "mode": "poll",
  "capabilities": ["discovery"], "keyPrefix": "demo", "schemaVersion": 1, "icon": "flask-conical", "intervalSeconds": 30,
  "schema": {"urlField": "url", "fields": [
    {"key": "url", "label": "Address", "type": "url", "required": true, "default": "http://demo.invalid"},
    {"key": "token", "label": "Access token", "type": "secret_ref"},
    {"key": "interval", "label": "Poll every", "type": "duration", "default": "30s", "group": "Panopticon", "advanced": true}
  ]}}]}
```

Field types: `string`, `url`, `int`, `duration` (`30s`, `5m`, `7d`), `bool`, `enum` (with `options`), `list` (of text), `object` (any JSON), `secret_ref`, `node` (a node id, stored as text; the UI offers the nodes and keeps free text). Optional keys: `required`, `default`, `help`, `placeholder`, `group`, `advanced`, `min`, `max`, `schemes`, `widget` (a control of the UI that edits the field instead of the form: `ha-selection` for the Home Assistant entity picker). `urlField` names the field secrets are bound to.

Every type also has these common fields, in the group `Panopticon`:

| Key | Default | Meaning |
|---|---|---|
| `interval` | the type's | Poll types only: time between polls, at least `10s` |
| `auto_add` | the type's | `all`: a new object becomes a node; `none`: it waits in the inbox |
| `merge` | the type's | `auto`: an object whose name or address matches a node binds to it; `off`: the match waits in the inbox |
| `forget_after` | `7d` | A gone object's node is forgotten after this; `0s` never. Nodes with edits on the map are kept as manual nodes |
| `attach_node` | none | A node (type `node`) that gets the items `integration/<id>/up`, `integration/<id>/last_success_age` and `integration/<id>/failing` |
| `allow_networks` | none | CIDRs this instance may reach besides `network.allow`; the only way to reach loopback, link-local or the host's own addresses |

The instance's own node and the failing flag: an instance writes `integration/<id>/failing` (a bool, `true` while its health status is `error`; `degraded` and `starting` are `false`). It sits on `attach_node` when that node exists, else on a node of kind `service` with the id `integration.<id>` and the name `Integration <name>`, made with the instance and forgotten with it when the instance is deleted. The flag turns `false` when the instance is disabled or deleted, so its issue closes. The flag is not counted in `health.items`.

### Default rules

One rule is seeded once per database, also into a database seeded before it existed, without touching other rules (meta key `rules_seeded_integration`; a deleted one is not recreated):

| Rule | Selector | Raise, clear | Default |
|---|---|---|---|
| Integration failing | `integration/*/failing` on any node | `== 1` for 10 min, `== 0` for 2 min, warning | on; track and triage at their defaults |

The issue title reads `Integration <name> failing` on the instance's own node, `<node> Integration <id> failing` on an attached node.

### GET /api/integrations

The instances, by name. `config` holds secret references as saved for an administrator; for a viewer the secret fields are left out of `config` and the references in `health` error texts are replaced. `reselect` lists secret fields bound to another host than the URL's. `keyPrefix` is the prefix of every item key the instance writes: the type's prefix (`demo/`) for the first instance of a type, the type's prefix and the instance id (`demo/<id>/`) for every later one. It is fixed when the instance is created and does not change on an edit, a rename or the deletion of another instance; empty when the type is not built in.

```json
[{"id": "demo-lab", "type": "demo", "typeName": "Demo source", "name": "Lab sensors", "enabled": true, "managedBy": "ui",
  "config": {"url": "http://lab.demo.invalid", "token": "file:lab_token", "devices": 4, "interval": "30s",
             "auto_add": "all", "merge": "auto", "forget_after": "7d"},
  "secretHosts": {"token": "lab.demo.invalid"}, "schemaVersion": 1, "built": true, "keyPrefix": "demo/",
  "createdAt": "2026-12-08T17:23:21Z", "updatedAt": "2026-12-08T17:23:21Z",
  "health": {"status": "ok", "lastOkAt": "2026-12-08T17:30:01Z", "lastRunMs": 4, "nodes": 4, "proposed": 0, "items": 8}}]
```

`health.status`:

| Status | When |
|---|---|
| `ok` | The last poll succeeded, or a push connection is up |
| `starting` | No result yet |
| `degraded` | The last poll failed but one succeeded within 3 intervals, a push connection is reconnecting (down less than 2 min), or the instance reports some objects failed. `detail` says which |
| `error` | No successful poll within 3 intervals, a push connection down 2 min or more, or a setup failure (a missing secret, a refused config, a type not built). `detail` says why |
| `disabled` | Switched off |

Failed polls are retried after 30 s, doubling to 10 min. `lastOkAt`, `lastError` and `lastErrorAt` survive a restart.

### GET /api/integrations/{id}

One instance; `health.errors` holds its newest 50 errors, newest first. A viewer gets the same redaction as in the list.

### POST /api/integrations

```json
{"id": "lab", "type": "demo", "name": "Lab sensors", "enabled": true, "config": {"url": "http://lab.lan", "token": "env:PANOPTICON_INT_LAB"}}
```

`id` (lower case letters, digits, `-` and `_`, at most 32) is made from the type when left out; `name` defaults to the type's name; `enabled` to true. The config is checked against the schema, defaults are filled in, and unknown keys are refused. Answers `201` with the instance, which starts at once.

### PATCH /api/integrations/{id}

`name`, `enabled` and `config`. Config keys present replace the saved ones; `null` removes one. A secret field sent again is bound to the current URL host. The instance restarts.

### DELETE /api/integrations/{id}?nodes=keep|forget

`keep` (default) turns the nodes the instance created into manual nodes; `forget` forgets them like `DELETE /api/nodes/{id}`, except nodes with edits on the map, which are kept as manual nodes. Answers `204`.

### POST /api/integrations/test and POST /api/integrations/{id}/test

`/test` tests a config that is not saved: the body of a create, or `{"id": "...", "config": {...}}` for unsaved edits of a saved instance (patch rules apply). `/{id}/test` tests the saved instance. Both go through the guarded client and are limited to one per 5 s per signed-in user.

```json
{"ok": true, "summary": "Demo source 1.0 answered with 3 devices and 6 values.", "version": "1.0",
 "counts": {"devices": 3, "values": 6}, "durationMs": 2}
```

A failed connection is `200` with `"ok": false` and the reason in `summary`.

### POST /api/integrations/{id}/reload

Restarts the instance and reads its `file:` secrets again.

### PUT /api/integration-secrets/{name}

Stores a pasted key, as the file `<secrets_dir>/integrations/<name>` (store `file`, the default) or sealed in the database (store `sealed`), and answers with its reference. Needs a signed-in user: an MCP bearer token is refused (`401`: bearer tokens are accepted on `/mcp` only; `403` if one ever got through). The name is 1 to 128 letters, digits, `.`, `-` or `_`, starting with a letter or digit, without a path. The file is written to a temporary name, synced and renamed over the target, with mode `0600`; the folder is created with `0700` when missing. The value is never logged, echoed or returned. Instances whose secret field holds `file:<name>` are restarted, so the new key serves their next poll.

```json
{"value": "the key, at most 64 KiB", "store": "sealed"}
```

`store` is `file` or `sealed`; left out it means `file`. A sealed name is `int.` followed by 1 to 124 characters of `a-z`, `0-9`, `.`, `-` or `_`, starting with a letter or digit, lower case only. Answer `200`: `{"ref": "file:<name>"}` or `{"ref": "secret:<name>"}`. `400` for a bad name, an empty or oversize value, an unknown store or body field, when `integrations.secrets_dir` is not set (file) or when `PANOPTICON_SECRETS_KEY` is not set (sealed); the message says which. `500` when the folder is not writable.

### GET /api/integration-secrets/{name}

Says whether the file exists and holds a key: `{"ref": "file:<name>", "stored": true}`. With `?store=sealed` it asks about the sealed secret instead and answers `{"ref": "secret:<name>", "stored": true}`; a name that does not start with `int.` is a `400`. Never the key. Admin only: a viewer gets `403`.

### GET /api/integrations/secret-refs

The references the form can offer: every `PANOPTICON_INT_` variable that is set, every file in `secrets_dir/integrations`, and references in use that are missing. Names only. `sealed` is true when `PANOPTICON_SECRETS_KEY` is set, so `secret:` references can be stored and read.

```json
{"secretsDir": true, "sealed": true, "envPrefix": "PANOPTICON_INT_", "refs": [{"ref": "env:PANOPTICON_INT_HA", "set": true}, {"ref": "file:pve_token", "set": false}]}
```

### GET /api/integrations/{id}/discovered

The instance's objects with their bindings: `proposed` (waiting in the inbox, with `proposedNode` and `proposal`: `nodeid`, `name`, `address` or `new`), `active` (bound to `node`), `ignored`, `gone` (with `goneSince`).

### POST /api/integrations/{id}/bindings

```json
{"decisions": [{"ext": "dev1", "action": "accept"}, {"ext": "dev2", "action": "map", "node": "ups"}, {"ext": "dev3", "action": "ignore"}]}
```

Actions: `accept` (bind to the proposed node, creating it when new), `map` (bind to `node`), `ignore` (never proposed again), `reset` (back to the inbox). They take effect on the object's next report. Answers with the bindings.

### POST /api/integrations/catalog

What a source offers, for a type with a picker (capability `catalog`; today `home_assistant`). The body is the body of a test: a type and config, or `{"id": "...", "config": {...}}` for a saved instance with unsaved edits. Limited to one per 5 s per signed-in user, on its own counter.

```json
{"data": {"version": "2026.12.1", "limit": 2000, "areas": [{"id": "rack", "name": "Rack"}],
  "devices": [{"id": "dev-ups", "ext": "device:dev-ups", "name": "UPS Eaton 5P", "area": "rack", "platform": "nut", "kind": "device"}],
  "entities": [{"id": "sensor.ups_load", "ext": "entity:sensor.ups_load", "domain": "sensor", "platform": "nut", "area": "rack",
    "device": "dev-ups", "deviceClass": "power_factor", "name": "UPS load", "unit": "%", "state": "23", "kind": "number"}]},
 "nodes": [{"ext": "device:dev-ups", "name": "UPS Eaton 5P", "kind": "device", "node": "ups-eaton-5p", "match": "new", "auto": true}],
 "durationMs": 41}
```

`data` is the type's own answer. `nodes` says where each object that would become a node goes: `match` is `bound` (an existing binding), `ignored`, or the reason a new binding would get (`nodeid`, `name`, `address`, `new`); `auto` says it would be bound without a decision in the inbox. Errors: `400` for a type without a picker or a refused config, `429` within 5 s, `502` when the source could not be read.

### Home Assistant (`home_assistant`)

A push type: one websocket to Home Assistant, kept open. Home Assistant is the source for everything without a direct source; server-status stays direct.

Config keys:

| Key | Type | Meaning |
|---|---|---|
| `url` | url, required | Home Assistant's base address as Panopticon reaches it |
| `token` | secret_ref, required | A long-lived token of a dedicated non-admin Home Assistant user |
| `include` | object | Include rules: a list of objects with any of `domain`, `platform`, `area` (id or name), `device` (id), `device_class`, `entity_id` (glob with `*` and `?`). Each value is text or a list. Keys in one rule must all match; values of one key are alternatives; any rule may match. An empty rule is refused |
| `exclude` | object | Exclude rules, same shape |
| `entities` | object | A list of entity ids picked whatever the rules say |
| `skip` | object | A list of entity ids left out whatever the rules say |
| `include_hidden` | bool, `false` | Rules also match entities hidden or disabled in Home Assistant |
| `map` | object | Per entity id: `node` (an existing map node instead of the device's), `key` (the item key after `ha/`), `name`, `unit`, `kind` (`number`, `bool`, `text`), `availability` (the entity is its node's availability) |
| `default_node` | `node` | The node for entities without a device; empty puts them on a node for the instance itself (ext `hass`) |
| `via_links` | bool, `false` | Draw `network_via` (`runs_on` for Proxmox VE) from a device to its `via_device` |
| `tls_ca`, `tls_pin_sha256`, `tls_insecure` | | An extra CA (secret file), a pinned leaf certificate, or no verification |

`merge` must stay `off`: a device whose name or address matches a node already on the map always waits in the inbox (`400` otherwise). `auto_add` defaults to `none`.

Selection order per entity: an entity of the server-status agent never (its `unique_id` starts with `server-status-`, or its device has an identifier that does; not configurable); then `skip`; then `entities`; then `exclude`; then hidden and disabled entities only with `include_hidden`; then `include`. Nothing is selected by default.

Mapping:

- Each device with a selected entity is an object `device:<device id>`, named `name_by_user` or `name`, kind `service` for a service entry, `host` or `vm` (`container` for LXC) for Proxmox VE devices, `device` otherwise, tagged `area:<area slug>`. It becomes a node through the bindings: a new node only when no node matches it by id, name or address, otherwise a proposal in the inbox
- Each selected entity is the item `ha/<entity_id>` (or `ha/<map key>`), and `ha/<instance id>/<entity_id>` for a second or later Home Assistant instance: name from `friendly_name`, unit from `unit_of_measurement`, kind `bool` for `binary_sensor`, `switch`, `input_boolean`, `update`, `light`, `fan` and similar, `number` for numeric sensors and `number`/`input_number`/`counter`, else `text`. `update` entities carry `installed_version`, `latest_version`, `title` and `release_url` as attributes. `unavailable` and `unknown` are not written: the item keeps its last value and goes stale
- A value's time is Home Assistant's `last_updated` (or `last_reported`), so a snapshot after a reconnect does not make a stale entity look fresh
- An entity mapped with `availability` reports its node up for `on`, `home`, `online`, `connected`, `true`, `ok`, `running`, `up`, down for anything else, below the agent and the probes

Connection: auth with the token, `get_states`, `config/entity_registry/list`, `config/device_registry/list`, `config/area_registry/list`, then `subscribe_entities` with the selected entity ids (on a Home Assistant without it, `subscribe_events` `state_changed` filtered here), and `subscribe_events` for `entity_registry_updated`, `device_registry_updated` and `area_registry_updated`: 5 s after such an event the registries are read again and new entities that match a rule come in. A ping every 30 s; no pong within 10 s drops the connection. The supervisor reconnects after 30 s, doubling to 10 min, from a fresh snapshot. A websocket message above 16 MiB drops the connection.

Non-admin user: the registry list commands, `get_states`, `subscribe_entities`, `subscribe_events` for these event types and `/api/history/period` do not require an administrator (Home Assistant core `homeassistant/components/config/entity_registry.py`, `device_registry.py`, `area_registry.py`: only the update and remove commands carry `require_admin`; `homeassistant/auth/permissions/events.py`, `SUBSCRIBE_ALLOWLIST`). Should a future version refuse the lists, the instance falls back to `get_states`: entities without devices or areas, all on the instance's node, and the health says degraded with the reason.

Discovery inventory (`Instance.Discover`): every device except the agent's as a node (`device:<id>`, plus `hass`), every entity except the agent's as an item with `ext` `entity:<entity_id>`, `node` (the device's ext, or empty), `key`, `name`, `unit`, `class` (the domain), `state` and `selected`.

History: a running instance serves the rule test's `home_assistant` source. See the rule test section for the order.

### POST /api/integrations/{id}/push

The push contract for out-of-process integrations. An instance of type `push` names an ingest sender in its `sender` key; only that sender's bearer token (the one `POST /api/ingest` uses) may post to it. A signed-in person, a missing or unknown token answers `401`, a token of another sender `403`, an unknown or non-push instance `404` or `400`, a disabled instance `409`. The sender token reaches this endpoint and nothing else besides the maintenance switch.

```json
{"v": 1, "complete": false,
 "nodes": [{"ext": "nas", "name": "NAS", "kind": "device", "parent": "orion", "tags": ["storage"], "up": true}],
 "links": [{"from": "nas", "to_node": "orion", "type": "network_via"}],
 "items": [{"node": "nas", "key": "pool/used_pct", "value": 71.5, "unit": "%", "at": "2026-12-07T10:00:00Z"}]}
```

- `v` must be 1; the body is at most 4 MiB, 2000 nodes, 4000 links and 20000 items; unknown fields are refused, and a refused payload changes nothing
- Nodes: `ext` (required, unique in the payload, at most 256 characters), `name`, `kind` (a node kind), `parent` (the `ext` of another object of this instance, drawn as `runs_on`), `address`, `tags`, `doc`, `node_id` (ask for a node id; an existing node with it is bound), `up` (availability, at the integration rank)
- Links: `from` (an ext), and exactly one of `to` (an ext) and `to_node` (a node id); `type` is a link type
- Items: `node` (an ext), `key` (without the `push/` or `push/<instance id>/` prefix the core adds), `value` (number, string or bool), `name`, `unit`, `at` (RFC 3339, at most 5 minutes ahead; default the time of receipt)
- `complete: true` says the nodes are the full list: objects of the instance that are not in it are gone and forgotten after the instance's `forget_after`. `scope` limits that to objects declared with the same scope
- The core treats the payload exactly like the sink calls of an in-tree type: bindings, the inbox, the map-wins rule and availability rank apply. An object that waits in the inbox, or is ignored, drops its items and links until it is bound

Answers `202` with what was applied and what waits:

```json
{"nodes": 1, "links": 1, "items": 1, "waiting": ["ghost"]}
```

`waiting` lists the ext ids the payload used that are not bound to a node yet.

### POST /api/integrations/{id}/webhook

Scripts post their own JSON to an instance of type `webhook`; the instance's mapping turns it into items. The post proves itself with the instance's secret in the way the instance's `auth` says (below); no sign-in, session or sender token is involved, and only the content-type check is waived: the cross-site check still applies, so a post with `Sec-Fetch-Site: cross-site` or a foreign `Origin` header answers `403` (scripts send neither). The body is JSON and at most 1 MiB.

| Status | Meaning |
|---|---|
| `202` | Accepted: `{"items": n}`, with `"unmapped": [...]` when a value had no entry in the mapping's `map` (an unmapped value sets no item, so a post with only that item answers `{"items": 0, ...}`), and `"note": "..."` when a forward notice was held back from the paging channels (`held: node <id> is in maintenance or held, paging channels not notified`). In forward mode `items` is always 0 |
| `400` | The instance is not a webhook, or the body is not JSON |
| `401` | A missing or wrong secret or signature (no `WWW-Authenticate` header) |
| `403` | The request is marked cross-site (`Sec-Fetch-Site: cross-site` or a foreign `Origin`) |
| `404` | Unknown instance |
| `409` | The instance is disabled or has no valid configuration |
| `413` | Body over 1 MiB |
| `500` | Forward mode: a `forward_channels` id does not exist or is a vault channel, or notices are not available. Nothing is queued |

```json
{"items": 0, "unmapped": ["sync-job/failing=weird"]}
```

- `unmapped` lists values the mapping's `map` does not know, as `<item key>=<value>`. The item keeps its last value, the answer stays `202` (a `400` would make the script retry something it cannot fix), and the instance's health turns degraded with the first of them until a post maps cleanly
- Receipts: every post to a webhook instance is recorded in the instance's receipts (`GET /api/integrations/{id}/receipts`), accepted or refused, except a `413` and a body that could not be read, which leave no receipt, as for push. A post to an unknown id or to an instance that is not a webhook leaves none either. On an accepted receipt `error` is a note, `unmapped: <entries>` or `held: node <id> is in maintenance or held, paging channels not notified`, not a failure. The preview is redacted: the value of any JSON key whose name contains `secret`, `token`, `password`, `auth` or `key` is replaced by `<redacted>`. No header is stored or logged

### GET /api/integrations/{id}/receipts

The last pushes a push instance received, newest first, accepted or not (the push inbox on the instance page). Behind the API sign-in; a sender token does not read it. At most 50 per instance are kept in SQLite (migration 0021, table `push_receipts`); older ones are deleted as new ones arrive and all of them with the instance. `404` for an unknown instance, `400` for one that is not a push instance. A body over 4 MiB is refused with `413` before it is read and leaves no receipt.

```json
[{"id": 12, "instance": "nas", "at": "2026-12-08T09:50:00Z", "sender": "nas-reporter", "size": 212,
  "preview": "{\"v\":1,...}", "accepted": true, "nodes": 1, "links": 1, "items": 3,
  "complete": false, "waiting": ["ghost"], "waitingCount": 1},
 {"id": 11, "instance": "nas", "at": "2026-12-08T09:40:00Z", "sender": "nas-reporter", "size": 7,
  "preview": "{\"v\":2}", "accepted": false, "error": "invalid: v must be 1", "nodes": 0, "links": 0, "items": 0, "waitingCount": 0}]
```

- `sender` is the name of the sender whose token was used, not the token; no header is stored
- `preview` is the first 2048 bytes of the body (cut on a character boundary); `size` is the full size and `truncated` is true when the preview is cut
- `error` is the text of the refusal, as the push answered it. A push with the wrong sender's token, or to a disabled instance, is recorded as rejected too
- `waiting` lists at most 20 ext ids; `waitingCount` is how many there were

### Proxmox VE (`proxmox`)

A poll type, every 60 s by default. Reads `GET /api2/json/cluster/resources` on each poll, and `GET /api2/json/cluster/status` on the first poll and every 10 minutes (node addresses and quorum). Nothing is written to Proxmox.

| Key | Type | Meaning |
|---|---|---|
| `url` | url, required | Any node of the cluster, for example `https://198.51.100.10:8006` |
| `token_id` | string, required | `user@realm!tokenname`; not a secret |
| `token` | secret_ref, required | The token's secret |
| `storage` | bool, `true` | Storage as items on its PVE node |
| `include_templates` | bool, `false` | Templates become nodes too |
| `ignore_guests` | list of text, empty | Guest names or vmids to skip entirely, with `path.Match` wildcards (`debian-*`, `9*`, `31?`), case-insensitive. Write a vmid as text. An ignored guest has no object, node or items; one that was known goes through the normal gone path. An invalid pattern is a `400` |
| `tls_ca`, `tls_pin_sha256`, `tls_insecure` | | An extra CA (secret file), a pinned leaf certificate, or no verification |

`auto_add` defaults to `all` and `merge` to `auto`; a name or address match with a node drawn by hand is still proposed in the inbox.

The token needs the `PVEAuditor` role on path `/` with Propagate. A token made with privilege separation (the default) needs the role on the token itself, not only on its user. Without it the cluster list comes back empty or `403`, and Test connection says so.

Objects:

| Object | Ext id | Kind | Node id |
|---|---|---|---|
| PVE node | `node/<name>` | `host` | the binding rules: a node with the slug of the name, else `<slug>` |
| qemu guest | `qemu/<vmid>` | `vm` | see below |
| lxc guest | `lxc/<vmid>` | `lxc` | see below |

The vmid does not change when a guest migrates or is renamed, so the node keeps its history. A guest runs on its PVE node (`runs_on`, which follows a migration). Templates are skipped.

Guest node ids: a name that is unique in the cluster (and differs from every PVE node name) is left to the binding rules, so a guest `wren` and the agent's host `wren` are proposed as one node. A name two guests or a guest and a PVE node share becomes `<pve node>.<name>`, lower case, and gets a 6 character hash of the ext id when that id is taken too (`pve2.dup-3fa9c1`).

Items (keys carry the prefix `pve/`, or `pve/<instance id>/` for a second or later Proxmox instance):

| Key | On | Meaning |
|---|---|---|
| `status` | guests, nodes | Proxmox's status text (`running`, `stopped`, `online`, `offline`) |
| `running` | guests | bool |
| `online` | nodes | bool |
| `cpu_pct`, `mem_pct`, `uptime` | running guests, online nodes | percent, percent, seconds |
| `disk_pct` | guests and nodes that report a disk size | qemu guests report no usage without the guest agent, so it reads 0 |
| `lock` | guests | the lock, or `none` |
| `ha_state` | guests in HA | `started`, `stopped` and so on |
| `quorate` | PVE nodes of a cluster | bool |
| `storage/<id>/used_pct`, `storage/<id>/active` | PVE nodes | with `storage` on |

Availability: a running guest is up; a stopped guest is `off` when its `onboot` option is unset or 0 (switched off on purpose) and down when `onboot` is 1; other states report nothing; PVE nodes follow `online`. It is the lowest rank, so the agent and the probes win. A guest on a node that does not answer, or in state `unknown`, writes no items and no availability. While any PVE node is offline the list may be incomplete: nothing is declared gone, and the instance reads degraded with the node's name. Gone guests are forgotten after `forget_after` (7 days).

`onboot` is read from `GET /api2/json/nodes/{node}/{qemu|lxc}/{vmid}/config` (readable with `PVEAuditor`), only for a stopped guest, on the first poll that sees it stopped and then at most every 10 minutes per guest. A failed read keeps the last value; with none known the guest reads down and one warning is logged. The `off` availability replaces the online or offline report: the node state is `off`, the "Machine unreachable" rule never raises on it and clears an open issue, and, like any integration availability, it yields to the agent and the probes.

### UniFi Network (`unifi`)

A poll type, every 60 s by default. Reads the official local UniFi Network Integration API of a UniFi OS console under `/proxy/network/integration/v1/`, with the header `X-API-KEY`: `GET /info`, `GET /sites`, `GET /sites/{siteId}/devices`, `GET /sites/{siteId}/devices/{deviceId}`, `GET /sites/{siteId}/devices/{deviceId}/statistics/latest` (online devices only) and `GET /sites/{siteId}/clients` (the `totalCount` of a one-row page). Listings are read with `offset` and `limit=200` until `totalCount` is reached. Only `GET` is ever sent: no device or port action, no restart, no PoE change.

| Key | Type | Meaning |
|---|---|---|
| `url` | url, required | The console, for example `https://<console address>` |
| `api_key` | secret_ref, required | The API key, for example `env:PANOPTICON_INT_UNIFI_KEY` |
| `tls_ca`, `tls_pin_sha256`, `tls_insecure` | | An extra CA (secret file), a pinned leaf certificate (SHA-256, hex, colons allowed), or no verification; the same verification as Proxmox |

`auto_add` defaults to `all` and `merge` to `auto`.

Objects:

| Object | Ext id | Kind | Tags |
|---|---|---|---|
| Site | `site/<site id>` | `site` | `unifi` |
| Gateway, switch, access point | `device/<device id>` | `device` | `unifi`, and `gateway`, `switch` and `ap` by the device's features (a UDM-Pro is both gateway and switch) |

The ids are the ones the API gives; they do not change when a device is renamed. Two devices with the same name get node ids `<name>-<6 character hash of the id>`. Kind `device` is used (not a new kind) because the map, the Status screen and the rule selectors already handle it, and the tags carry the role.

Uplink: the device details name the device a device hangs off (`uplink.deviceId`). Panopticon draws a `network_via` link from the device to that device, with the origin `integration:<instance id>`; when the API reports another uplink the link follows it, and a link of another origin is left alone. The API names no uplink port, so none is shown.

Items (keys carry the prefix `unifi/`, or `unifi/<instance id>/` for a second or later UniFi instance):

| Key | On | Meaning |
|---|---|---|
| `state` | devices | UniFi's state text (`ONLINE`, `OFFLINE`, `UPDATING`, ...) |
| `online` | devices | bool; not written for a transitional state |
| `cpu_pct`, `mem_pct`, `uptime` | online devices | percent, percent, seconds (`cpuUtilizationPct`, `memoryUtilizationPct`, `uptimeSec`) |
| `firmware` | devices | `firmwareVersion` |
| `firmware_update_available` | devices | bool, `firmwareUpdatable` |
| `clients` | sites | number of connected clients (`totalCount` of the clients list) |

Availability: `ONLINE` is up; `OFFLINE`, `CONNECTION_INTERRUPTED` and `ISOLATED` are down; every other state (adopting, updating, getting ready, pending adoption) reports no availability, so a firmware upgrade is not an outage. It is the integration rank, below the agent and the probes. A device that cannot be read (details or statistics fail) keeps its node and the instance reads degraded with what failed. When a listing fails nothing is declared gone; otherwise a device that is no longer listed is gone, and its node is forgotten after 7 days unless it was edited on the map.

WAN state is not read: the API lists WAN interfaces (`GET /sites/{siteId}/wans`) with an id and a name only, and no state, so nothing is shown and the legacy controller API is not used.

Default rules, seeded once per database, also into a database seeded before they existed, without touching other rules (meta key `rules_seeded_unifi`; a deleted one is not recreated):

| Rule | Selector | Raise, clear | Default |
|---|---|---|---|
| Network device firmware update available | `unifi/*firmware_update_available` on kind `device` with tag `unifi` | `== 1` for 0 s, `== 0` for 0 s, warning | on; informational (listed under "Updates available", not counted), daily 08:00 digest, track never, triage off |
| Network device offline | availability of kind `device` with tag `unifi` | down for 2 min, up for 1 min, warning | on |

"Machine unreachable" selects the kinds `host` and `vm` only, so it never sees a network device; the offline rule names the tag so devices of other sources are not caught.

### Syncthing (`syncthing`)

A poll type, every 60 s by default. Reads the REST API of one Syncthing daemon with the API key of its GUI, sent as the header `X-API-Key`. See the [Syncthing page](../../integrations/syncthing/) for the items.

| Key | Type | Meaning |
|---|---|---|
| `url` | url, required | The GUI address, for example `http://host1:8384` |
| `api_key` | secret_ref, required | The API key, for example `env:PANOPTICON_INT_SYNCTHING_KEY` |
| `host_node` | node | The map node the daemon runs on; a `runs_on` link is drawn to it |
| `timeout` | duration, `15s` | Time one request may take, 1 s to 2 min |
| `tls_ca` | secret_ref | A PEM file in `secrets_dir/integrations`, for an internal CA |
| `tls_pin_sha256` | string | SHA-256 of the leaf certificate in hex, colons allowed; only the pin is checked |
| `tls_insecure` | bool, `false` | Do not verify the certificate |

The daemon is one node of kind `service` with the ext id of its own device ID. Folders and peers are items on it, with the keys `syncthing/folder/<id>/...`, `syncthing/peer/<name>/...` and `syncthing/system/...`.

### NUT UPS (`nut`)

A poll type, every 30 s by default. Speaks the NUT network protocol to one upsd over TCP, without TLS, and sends only `VER`, `USERNAME`, `PASSWORD`, `LIST UPS`, `LIST VAR` and `LOGOUT`: nothing is written to upsd. See the [NUT page](../../integrations/nut/) for the items.

| Key | Type | Meaning |
|---|---|---|
| `host` | string, required | Name or address of the machine that runs upsd, without scheme or path (`host1.example.net`) |
| `port` | int, `3493` | 1 to 65535 |
| `username` | string | Optional read-only user of `upsd.users` |
| `password` | secret_ref | Optional, for example `env:PANOPTICON_INT_NUT_PASSWORD`; crosses the network in clear text |
| `ups` | list | The UPS names to read; empty reads every UPS upsd lists |
| `host_node` | node | The map node the UPS units hang under; a `runs_on` link is drawn to it |
| `timeout` | duration, `10s` | For connecting and for each answer, at most 1 min |

Each UPS is one node of kind `device` with the tags `nut` and `ups` and the ext id `<host>:<port>/<ups>`. Item keys carry the prefix `nut/` (`nut/<instance id>/` for a second or later instance). The connection test reports the server version from `VER`, the UPS units upsd lists and the status of the first one.

### REST JSON (`rest`)

A poll type: one request per interval, the JSON answer mapped to nodes, items and availability. See the [REST page](../../integrations/rest/) for the mapping.

| Key | Type | Meaning |
|---|---|---|
| `url` | url, required | The request address |
| `method` | enum, `GET` | `GET` or `POST` |
| `token` | secret_ref | Sent as `<token_header>: <token_prefix> <token>` |
| `token_header` | string, `Authorization` | |
| `token_prefix` | string, `Bearer` | Empty for a bare key |
| `headers` | object | Other headers, never secrets |
| `body` | string | Sent with POST |
| `timeout` | duration, `10s` | 1 s to 30 s |
| `nodes` | object, required | The list of node blocks |
| `complete` | bool, `false` | Objects missing from an answer are gone |
| `tls_ca`, `tls_pin_sha256`, `tls_insecure` | | As for Proxmox |

Item keys carry the prefix `rest/` (`rest/<instance id>/` for a second or later instance). `POST /api/integrations/catalog` answers for this type with `data` holding `status`, `bytes`, `response` (the first 4000 characters, indented), `items` (the first 100 values) and `issues`, and `nodes` with where each object would go.

### MQTT JSON (`mqtt_json`)

A push type on an [MQTT broker integration](#mqtt-broker-mqtt). See the [MQTT JSON page](../../integrations/mqtt-json/).

| Key | Type | Meaning |
|---|---|---|
| `broker` | string, widget `mqtt-broker` | Id of an MQTT broker instance; empty is the default broker. An id that is not an MQTT broker instance is refused (`400`) at create, edit, import and Test. A broker deleted or disabled later shows in the instance's health detail |
| `topic` | string, required | A topic filter: `+` one level, `#` the rest |
| `nodes` | object, required | The list of node blocks |
| `gone_after` | duration | An object with no message for this long is gone; empty never |

Item keys carry the prefix `mqtt/` (`mqtt/<instance id>/` for a second or later instance). Test connection listens for 5 s and maps the first JSON message it sees; a quiet topic passes with a note. Without a broker the instance waits and the test fails with the reason (no broker is set up, or the named one does not exist or is disabled).

### Webhook (JSON) (`webhook`)

A push type that takes posts of JSON from scripts at [`POST /api/integrations/{id}/webhook`](#post-apiintegrationsidwebhook). See the [Webhook page](../../integrations/webhook/). Several instances are allowed. The mapping is the one of `mqtt_json`, plus a `message` template on items.

| Key | Type | Meaning |
|---|---|---|
| `auth` | enum, required; default `header` | `bearer`: `Authorization: Bearer <secret>`. `header`: the header named by `auth_header` carries the secret as it is. `hmac`: `X-Signature: sha256=<hex of the HMAC-SHA256 of the body>`, as the webhook channel signs. Secrets are compared in constant time. No timestamp or replay protection |
| `auth_header` | string | The header name for `header`, for example `X-Auth-Token`. Required with `header`, refused with the others |
| `secret` | secret_ref, required | The shared secret; same references as other integrations |
| `mode` | enum, `issue` | `issue` maps the body to items and a rule raises. `forward` passes each accepted post to channels as a notice and writes no item and opens no issue; the endpoint answers `202` with `{"items": 0}` |
| `forward_text` | template | Forward mode. The notice text, rendered over the body's top-level fields. Empty, or a template that renders nothing or fails: the body's `detail`, `message` or `text` (first non-empty, in that order), else the compact body. Cut at 1000 characters. Validated when saved in either mode, ignored in issue mode. A template that names a field the post lacks fails to render and leaves the instance degraded until a post renders cleanly |
| `forward_node` | template | Forward mode. Names the node the post is about, rendered over the body and lower-cased. Empty or a failed render: no node (a failed render also leaves the instance degraded until a post renders cleanly). See "Forward mode" below |
| `forward_channels` | list | Forward mode. Channel ids that get the notice. Empty: the paging channels. Only telegram, webhook and mqtt channels are allowed. A listed id that does not exist or is a vault channel is refused (`400`) when the integration is created or updated and on the unsaved test and catalog endpoints; once a referenced channel is removed, any later save that carries config, a secret rotation included, is refused until `forward_channels` is fixed; instances loaded from the config file are not checked at load, so a bad id there fails only at post time (`500`); a listed channel that is disabled is skipped |
| `nodes` | object, required in `issue` mode | The list of node blocks, as for `mqtt_json`. An item may carry `message`, a template: when it renders non-empty, the item's attributes carry `{"message": "<text>"}` (at most 1000 characters, cut on a character boundary; attributes are in memory only) |
| `stale_after` | duration | An item with no post for this long gets the item `webhook/<id>/silent` set true on its node. Empty or 0 never. The last post time is read from the stored item, so a restart or reload loses nothing. The check runs in the instance's `Run` loop every `min(stale_after / 4, 1 min)` |

Defaults: `auto_add` is `none` and `merge` is `auto`. A post whose node is not bound yet is not lost: its items land on the instance's own node (`integration.<id>`) and the object waits in the inbox; once bound, later posts go to the bound node. An issue already open on `integration.<id>` stays open after the binding, and is closed by hand. Item keys carry the prefix `webhook/` (`webhook/<instance id>/` for a second or later instance). Node ids are lower case, so a mapping lower-cases host names (`{{ .host | lower }}`). A template that names a missing field renders nothing: for `message` the value is still recorded and no problem is raised; for other templates the run is a problem and shows in the instance's health.

An item with a `message` that raises a rule gets the issue title `<node name> <item name>: <message>` (only for `webhook/` items). While the issue is active, a later post whose message differs from the last recorded one adds an event of kind `reported` (see [Routing](#routing)).

Seeded rules, once per database, also into a database seeded before they existed, without touching other rules (meta key `rules_seeded_webhook`; a deleted one is not recreated):

| Rule | Selector | Raise, clear | Default |
|---|---|---|---|
| Script reports failure | `webhook/*/failing` on any node | `== 1` at once, `== 0` at once, warning, `staleAfter` 87600h | on; track and triage at their defaults |
| Script silent | `webhook/*/silent` on any node | `== 1`, `== 0`, warning, `staleAfter` 87600h | off |

The selector `webhook/*/failing` matches both `webhook/<x>/failing` and `webhook/<id>/<x>/failing`, since a `*` spans `/`.

Both rules set their own `staleAfter` of 87600h (10 years). A script posts only when its state changes, so its last post stays the current value until the next post. A rule on webhook items made by hand needs the same `staleAfter`: without it the value goes stale after the global stale time and the rule sees no current value, so it never raises. A failure from a script retired without ever posting ok stays open until you close it by hand.

Forward mode: each accepted post becomes one notice of kind `webhook_forward` per channel (the notice mechanism of `maintenance_started`: stored, retried, sent once per channel and ref). Title is the instance name, body the rendered text, ref `<instance id>:<post time in ns>.<n>`; posts are not merged, so a script that retries a post the core already accepted sends a duplicate notice. In forward mode `nodes` is optional and ignored. With a `forward_node` that names a node in an active maintenance window or under a node hold, the notice is not queued for the paging channels (as held issue events are) and the receipt note reads `held: node <id> is in maintenance or held, paging channels not notified`; a listed channel that is not a paging channel still gets it. With no node the notice always goes out. Snooze does not apply, since there is no issue. A channel id in `forward_channels` that does not exist, or that is a vault channel, fails the whole post with `500` and `{"error": "channel \"<id>\" does not exist"}` (a vault channel: `channel \"<id>\" is a vault channel, which cannot take forwarded notices`), queues nothing, and the receipt records the error. On the webhook channel the notice arrives as `{"kind": "webhook_forward", "event": {"text": <body>}, ...}`, like the other notices.

### OpenObserve (`openobserve`)

A poll type with the capability `history`, shown as "OpenObserve". It serves the history of the items its key map covers and reports no objects, so `auto_add`, `merge` and `forget_after` are not part of its schema. See the [OpenObserve page](src/content/docs/integrations/openobserve.md).

| Key | Type | Meaning |
|---|---|---|
| `url` | url, required | `http(s)://host:port` |
| `org` | string, default `default` | Organization in `/api/<org>/prometheus/api/v1/query_range` |
| `stream` | string | Fills `{stream}` in the queries |
| `user` | string | With `password` |
| `password` | secret_ref | `secret:<name>`, `env:PANOPTICON_INT_<NAME>` or `file:<name>` |
| `token` | secret_ref | The value after `Basic `. Set either the token, or user and password |
| `step` | duration, default `1m` | At least `1s` |
| `timeout` | duration, default `15s` | At least `1s` |
| `map` | list, required, widget `openobserve-map` | `[{"key": "<glob over the item key>", "query": "<PromQL>"}]`, first match wins; in a query `{node}`, `{key}`, `{match}` and `{stream}` are replaced. At least one entry; key and query are required. Errors name the entry, for example `config.map[2].query: is required` |

Test connection (`POST /api/integrations/test`, unsaved values) runs one small query over the last minute and says in words whether OpenObserve answered, refused the login (HTTP 401 or 403) or is not in `network.allow`. Credentials never appear in an answer, a log line or an error. Health: `connected` is true after a good check (every 5 minutes), `lastError` is the last failed check.

### MQTT broker (`mqtt`)

A push type, shown as "MQTT broker". Several instances are allowed; each owns one connection, opened when the instance is enabled, reconnected when it is saved and closed when it is disabled or deleted. Consumers (the `mqtt` channel, the stack light, `mqtt_json` instances, the MQTT AI target and the server-status agent ingest) name a broker by instance id, empty meaning the default broker. The instance reports no objects, so `auto_add`, `merge` and `forget_after` are not part of its schema. See the [MQTT broker page](../../integrations/mqtt-broker/).

| Key | Type | Meaning |
|---|---|---|
| `broker` | url, required | `tcp://host:1883` or `ssl://host:8883`. Other schemes and a missing port are refused. TLS is verified |
| `username` | string | Broker user. A password needs a user name |
| `password` | secret_ref | `secret:<name>`, `env:PANOPTICON_INT_<NAME>` or `file:<name>` |
| `client_id` | string | Empty means `panopticon-<instance id>`. The effective client id must be unique across MQTT instances; the error names the other instance |
| `agents` | bool, default true | Group "Server-status agents": subscribe to server-status topics on this broker |
| `base_topic` | string, default `server-status` | Same group; no wildcards |
| `discovery_prefix` | string, default `homeassistant` | Same group |
| `shutdown_grace` | duration, default `10m` | Same group; an offline that follows an agent's shutdown event reads unknown, not down, for this long. `0s` switches it off. The default broker's value applies to every node |

Test connection (`POST /api/integrations/test`, unsaved values) connects with the client id plus `-test`, reports whether the broker accepted the login (bad user name or password, not authorised, unreachable, TLS failure, in words) and, with `agents` on, waits up to 5 s for messages on `<base_topic>/#` and says how many arrived. A host the outbound allowlist refuses answers with a summary that names the host and says it is not in `network.allow`. The connection goes through the guarded dialer below.

Health: `connected` comes from the connection, `lastError` is the last connect or subscribe error, and `health.lastMessageAt` (RFC 3339, left out when none) is the time of the last message received. An instance that never connected shows `degraded` for the first 2 minutes, then `error`.

### GET /api/brokers

Open to a viewer. The MQTT broker instances with their connection state, the default and what is left of the old `mqtt:` keys.

```json
{
  "default": "mqtt",
  "brokers": [
    {"id": "mqtt", "name": "MQTT broker", "enabled": true, "default": true,
     "broker": "tcp://host1:1883", "agents": true, "baseTopic": "server-status",
     "connected": true, "lastMessageAt": "2026-12-13T10:00:00Z", "lastError": ""}
  ],
  "legacyKeys": [{"key": "mqtt.broker", "source": "env"}],
  "notice": ""
}
```

`default` is the id of the default broker: the `mqtt.default_broker` setting when it names an existing instance, otherwise the earliest-created instance (so the first one created is the default, and deleting the default falls back the same way). `lastMessageAt` is left out until a message arrived. A broker served from the old keys (see below) has `"legacy": true`. `legacyKeys` lists old `mqtt.*` keys that are still set, with where they are set (`env` or `db`); the console tells the user to delete them. `notice` is a sentence for the user, empty normally.

### PUT /api/brokers/default

Administrators only. Body `{"id": "<instance id>"}` makes that instance the default. `400` when the id is not an MQTT broker instance or the body has an unknown field. An empty id clears the setting, which brings back the earliest-created instance. Answers with the same body as `GET /api/brokers`.

### Migration from the old keys

At start, when the old `mqtt.broker` is set (file, environment or database) and no `mqtt` instance exists, Panopticon creates the instance `mqtt` ("MQTT broker") from `mqtt.broker`, `mqtt.username`, `mqtt.client_id` (kept, so the broker session identity does not change) and `mqtt.server_status.*`.

- With `PANOPTICON_SECRETS_KEY` set, the password (the variable `mqtt.password_env` names) is stored sealed as `int.mqtt.password` and the instance's `password` is `secret:int.mqtt.password`. It is never logged or returned. A broker without a password moves without the key
- Without the key, no instance is created. The old keys keep driving one connection, served as the default broker under id `mqtt` (with `"legacy": true`), and `notice` says to set `PANOPTICON_SECRETS_KEY`, restart, or add the broker in Settings > Integrations by hand. That legacy connection is not checked against `network.allow`, as before. As soon as an `mqtt` instance exists (added by hand), the legacy connection stops without a restart, `notice` is cleared and `legacyKeys` lists the old keys as ignored
- When the old broker host is one the outbound allowlist refuses (loopback, this host, an address outside `network.allow`), its addresses are added to the new instance's `allow_networks` as /32 or /128 so a working setup keeps working
- When the instance cannot be created (for example the old address has no port), the old keys keep driving the broker and `notice` says why
- Once an `mqtt` instance exists, the old `mqtt.*` keys are ignored: one log line at start names them, and `legacyKeys` lists them until they are deleted. The migration runs once: after it, or once any `mqtt` instance existed, the meta key `mqtt_keys_migrated` is set and the old keys stay ignored, so a migrated broker the user deleted does not come back at the next start. They are not shown on Settings > General and `GET /api/config/schema` does not serve them. The `record`, `replay` and `compare` commands use the default broker instance from the database and fall back to the old keys

### Outbound connections

Every connection an instance makes goes through one guarded dialer:

- The resolved address is checked at dial time and the checked address itself is dialled, so a DNS answer that changes between check and connect cannot reach another address; the socket's control hook checks again
- Allowed: addresses in `network.allow` (default the private ranges `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`) and in the instance's own `allow_networks`
- Refused unless the instance lists them itself: loopback, link-local (including `169.254.169.254`), unspecified and multicast addresses, the host's own interface addresses and its default gateway (the Docker bridge in a container)
- No proxy from the environment. Redirects only to the same host and port, at most 3
- Connect timeout 5 s, request timeout 15 s, response bodies capped at 4 MiB; websocket clients cap a message at 16 MiB (`integrations.MaxMessage`)
- TLS is verified; a type can offer an extra CA, a pinned SHA-256 certificate fingerprint, or verification off

## Status dashboard

The Status screen is a dashboard of cards on a 12-column grid, and it holds several pages, shown as tabs and ordered by `position`; the first page opens at `#/status`. Home (`home`) always exists and cannot be deleted; at most 20 pages exist. The layout is stored on the server, so every browser shows the same one. Home, when never saved or reset, answers with the default layout: the fleet table on the left (7 columns) with the container table under it, and the issues on the right (5). Any other page that was never saved or was reset answers with no cards.

### Layout

```json
{
  "version": 1,
  "cards": [
    {"id": "issues", "type": "issues", "x": 7, "y": 0, "w": 5, "h": 8, "settings": {}, "css": ""},
    {"id": "fleet", "type": "hosts", "x": 0, "y": 0, "w": 7, "h": 8, "settings": {"title": "Fleet"}, "css": ""}
  ],
  "css": ""
}
```

| Field | Meaning |
|---|---|
| `cards[].id` | 1 to 40 lowercase letters, digits or dashes, unique in the layout |
| `cards[].type` | A known card type (below) |
| `cards[].x`, `w` | Column (0 to 11) and width in columns; `x + w` at most 12 |
| `cards[].y`, `h` | Row from the top and height in rows; `y + h` at most 400. A row is 56 px in edit mode. In view mode `h` is a cap: a card that sizes to its content (`hosts`, `issues`, `containers`, `disks`, `storage`, `stat`, `figures`) is as high as its content up to `h` rows and folds behind "Show all N <things>" past that; the other cards are exactly `h` rows high. Cards are placed under the lowest card above them in their columns, so one card's height does not move its neighbours |
| `cards[].settings` | A JSON object owned by the card type, at most 4 KiB. Every type reads an optional `title` |
| `cards[].css` | CSS for this card, at most 4 KiB, checked as below |
| `css` | CSS for the whole dashboard, at most 16 KiB |

The order of `cards` is the phone order: below 1024 px the cards stack in that order (no separate phone order). The editor keeps it in reading order (top to bottom, then left to right) after a move on a wide screen; the default layout lists `issues` first so a phone shows Issues first, as before. Cards may not overlap; at most 48 cards.

| Type | Card | Width | Height |
|---|---|---|---|
| `hosts` | Host table. Settings: `title`, `note` (bool, default true), `sparks`: the percentages that carry a sparkline from the history, any of `cpu`, `mem`, `disk` (default `["cpu"]`), `sparkRange`: `1h` or `24h` (default) | 4 to 12 | 3 to 40 |
| `containers` | Container table by compose stack ([Containers](#containers)). Settings: `title`, `note` (bool, default true) | 4 to 12 | 3 to 40 |
| `disks` | Disks: one row per physical disk with health score, temperature, power-on time, wear, self-test and what lowered the score ([Disks](#disks)). Settings: `title`, `host` (a fleet host's id; empty lists every host), `holds` (bool, default true: show what each disk holds, from the storage layout), `note` (bool, default true) | 4 to 12 | 3 to 40 |
| `storage` | Storage: one host's disk layout as compact stacks, or without a host one summary row per machine ([Storage layout](#storage-layout)). Settings: `title`, `host` (a host's id; empty is the estate summary) | 4 to 12 | 3 to 40 |
| `issues` | Issues list: finger signs with each issue's stack light and the thinking orb. Settings: `title`, `limit` (0 is all) | 3 to 12 | 3 to 40 |
| `stat` | Stat tile. Settings: `title`, `metric`: `issues.open`, `issues.critical`, `hosts.total`, `hosts.down`, `hosts.stale`, `hosts.oldest`, `rules.enabled`; `hideZero` (bool, default true: for the four metrics where 0 is the good answer, a 0 shows small and grey and the line under the figure leaves out zero parts) | 2 to 12 | 2 to 6 |
| `figures` | Figures strip: the figures among `issues.open`, `issues.critical`, `hosts.down` and `hosts.stale` (setting `metrics`, default all four) that are not zero, side by side, and one quiet line when all are zero. Settings: `title`, `metrics` | 3 to 12 | 1 to 3 |
| `estate-light` | Stack light: the estate tower, or one host's. Settings: `title`, `words` (bool, default true), `node` (a fleet host's id; empty is the estate) | 2 to 12 | 2 to 12 |
| `gauge` | Gauges: values of any nodes on dials against their levels, as many as the card's size fits (about 120 px per dial). Settings: `title`, `gauges`: objects `{node, key, label, unit, min, max, warn, crit}`, unique by node and key, no count limit; a gauge with no `node` takes the card-level `node` of an older layout (read only, a save writes `node` on every gauge and drops the card-level one). `title` defaults to the node's name when every gauge is on one node, else "Gauges". Empty or null fields follow the item (name, unit) and the enabled threshold rules that select it (the lowest warning and critical raise levels; a percentage no rule watches is marked at 90). The dial runs from `min` (0) to `max` (100 for a percentage, else a round number above the value and levels). The card draws as many dials as fit and says "N not shown" for the rest | 2 to 12 | 2 to 8 |
| `timeseries` | Time series: one item of up to six nodes over a range ([series](#get-apihistoryseries)). Settings: `title`, `key`, `nodes` (up to 6), `ink` (the node drawn in ink, default the first), `range`: `1h`, `6h`, `24h` (default), `7d`; `source`: `auto` (default), `own`, the id of an integration that serves history, or a type name listed in `history.sources` (`home_assistant`, `openobserve`); `limit` (bool, default true: the warning level of the rules that select the item as a dashed line, drawn while it lies inside the value axis; a level outside it is written as "limit 90 above" and does not stretch the axis); `yMin`, `yMax` (numbers: fix the lowest and highest value of the axis; missing scales to the data; ignored as a pair when `yMin` is not below `yMax`) | 3 to 12 | 3 to 12 |
| `minimap` | Mini map: a read-only, cropped map with compose stacks folded; a sign opens the full map at that node. Settings: `title`, `root` (a map node: it and everything that runs on it, is powered by it or reaches the network through it; empty is the whole estate), `hl` (a highlight in the map hash form, such as `issues` or `down,chain`) | 4 to 12 | 3 to 16 |

### Card CSS

With advanced mode on (Settings > Dashboard), the browser applies each card's `css` inside `@scope ([data-card="<id>"])` and the dashboard's inside `@scope ([data-dashboard="<id>"])`, so a rule cannot reach the shell or another card; `:scope` is the card (or the dashboard). With advanced mode off the CSS is kept and not applied. The server refuses, with 400, CSS that:

- is over its size limit
- leaves a comment or a string open, or has a `}` that closes more than was opened or a `{` left open
- contains `</style`, `<!--` or `-->`, or any backslash escape
- uses `@import`, `@charset` or `@namespace`
- uses `expression(`, `javascript:`, `vbscript:`, `behavior:` or `-moz-binding`
- calls `url()` with anything but a path on this server (`/x`, `./x`, `x`; not `//host`, not `https:`) or a `data:image/` URI, or calls `image-set()` or `src()`

The checks ignore case and run on the text with comments removed. The editor runs the same checks as you type (`web/src/lib/dashboard.ts`).

### Content-Security-Policy

Every answer carries this header, which stops CSS (and anything else) from loading from another origin:

```
default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; media-src 'self'; object-src 'none'; base-uri 'self'
```

`style-src` allows inline styles because the card CSS is applied in `<style>` elements; `img-src` and `font-src` are what keep a `url()` in that CSS on this server. Answers also carry `X-Content-Type-Options: nosniff`.

### GET /api/dashboards

The pages in tab order: `[{"id": "home", "name": "Home", "position": 0, "isDefault": true}]`, with `updatedAt` once saved.

### POST /api/dashboards

Body `{"name": "Rack"}` (1 to 60 characters; unknown fields answer 400). Adds an empty page at the end and answers 201 like `GET /api/dashboards/{id}`. The id is the name as a slug: lower case ASCII letters and digits, runs of anything else become one dash, at most 40 characters, `page` when nothing usable is left; a taken id gets `-2`, `-3` and so on. 400 for a bad name or when 20 pages exist.

### GET /api/dashboards/{id}

```json
{"id": "home", "name": "Home", "layout": {"version": 1, "cards": [], "css": ""}, "isDefault": false, "updatedAt": "2026-12-08T18:40:00Z", "advanced": false}
```

`isDefault` is true while the page shows its default layout: Home's built-in one (fleet table, containers and issues), no cards for any other page. `advanced` repeats the Settings switch. An unknown id answers 404, as for every endpoint with an `{id}`.

### PUT /api/dashboards/{id}

Body `{"name": "Home", "layout": {...}}`; `name` (1 to 60 characters) may be left out. Replaces the layout and answers like GET. A 400 names the card and what is wrong: `card stat: css: url(https://example.com/x.png) points outside this server; only paths on this server and data:image/ are allowed`.

### PATCH /api/dashboards/{id}

Body `{"name"?: string, "position"?: int}`. `name` renames the page; `position` is the target index, 0 to the last page, and the other pages shift. Answers 200 with the page list as `GET /api/dashboards`. 400 when both are missing (`nothing to change`), for a bad name or a position out of range; 404 for an unknown id.

### DELETE /api/dashboards/{id}

Deletes the page with its versions, renumbers the rest and answers 200 with the page list. `home` answers 400; an unknown id 404.

### POST /api/dashboards/{id}/reset

Deletes the stored layout and answers like GET with the default layout. The page, its name and its position stay.

### GET /api/settings/dashboard and PUT /api/settings/dashboard

`{"advanced": false}`. Advanced mode adds the Advanced tab to card settings and applies the stored CSS. Off by default. Stored in the generic settings table under `dashboard`. Unknown fields answer 400.

## Settings

The endpoints below read and write the settings described in Configuration (`docs/src/content/docs/admin-guide/configuration.md`). Administrators only: a viewer gets `403`. Errors are JSON, `{"error": "...", "keys": [...]}`, with `keys` present when the message names settings. Every endpoint answers `503` when settings are off. No secret value is part of any response. The MCP tools do not read or write settings, secrets or the activity list.

| Endpoint | Purpose |
|---|---|
| `GET /api/config/schema` | The registry: `sections` and `keys` with `path`, `section`, `label`, `type`, `class` (`bootstrap`, `restart` or `hot`), `secret`, `envName`, `min`, `max`, `pattern`, `default`, `enum` |
| `GET /api/config` | `values` (per key: `value`, `source` of `env`, `db` or `default`, `envName`, `updatedAt`, `updatedBy`, `restartPending`, `overridden`), `secrets` (per secret: `set`, `source`, `envName`, `updatedAt`, `updatedBy`, `unreadable`, `restartPending`), `lists` (items of each list setting, with their source), `secretsAvailable` and `secretsReason` (`unset` or `invalid` when secrets cannot be stored), and `importNotice`: a sentence saying why an old config file is still read and what to do, left out or empty when nothing is pending. The Settings page shows it at the top |
| `PUT /api/config/{section}` | Saves the keys of one page, all or none. Body: a flat JSON object of path to value. `?dry_run=1` validates and writes nothing. Answers `{"dryRun", "changed", "restartPending"}`. `400` for a value that fails its checks or a cross-field check, with the loader's message (a list row that fails adds `item`, the row id, and `field`, the path inside the row, when they are known); `409` when a key is set by the file, the environment or is a bootstrap key (`keys` lists them); `404` for an unknown section; `413` over 256 KiB. The `sign-in` section adds the checks of [Sign-in settings](#sign-in-settings-administrators) |
| `PUT /api/config/{section}` with `rows` | Saves a list setting. Body `{"rows": [...]}`, plus `"list": "<path>"` when the page has several lists (probes). The save replaces the saved rows of that list, so send every row to keep. Rows use the field names of the config file. Rows cannot be combined with scalar keys (`400`). Same answer and status codes as above |
| `DELETE /api/config/{key}` | Clears the stored value of a key, back to the environment or the default. For a list setting it removes every saved row. `204`; `404` for an unknown key |
| `PUT /api/config/secrets/{name}` | Stores a secret. Body `{"value": "..."}`. `204`; `400` for an invalid name or an empty value; `412` when `PANOPTICON_SECRETS_KEY` is unset or shorter than 32 bytes; `413` over 64 KiB. Names are registry paths such as `triage.claudeapi.api_key_env`, or `list:<list>/<id>/<field>` for a row. A name that starts with `int.` (an integration secret) is a `400`, for `DELETE` too |
| `DELETE /api/config/secrets/{name}` | Clears a stored secret. `204`, also when none was stored |
| `GET /api/config/audit` | Settings changes, newest first: `id`, `at`, `actor`, `via` (`ui`, `api`, `import` or `cli`), `key`, `old`, `new`, `note`. A secret shows only as set, replaced or cleared. Query `limit` (default 100, at most 500) and `before` (an id: older rows only) |
| `POST /api/config/restart` | Answers `200 {"restarting": true}`, then stops the services and exits with code 75 after 250 ms. Needs a container restart policy. `503` when restart is not wired |
| `POST /api/config/secrets-key/export` | Body `{"confirm": true, "currentPassword": "..."}` (the password is needed for a local account or a break-glass user signed in at the form; an OIDC administrator needs a sign-in within 15 minutes; see [Session and sign-in](#session-and-sign-in)). Answers the secrets key as a `text/plain` attachment `panopticon-secrets-key-<key id>.txt` with `Cache-Control: no-store`. `400` without the flag, `403` unless Origin or Referer names the request's host (or the host of `public_url`) and when `auth.mode` is `none`, `405` for other methods, `412` without a usable key, `429` after three in an hour (`Retry-After`). Audited as `secrets-key-export`, never logged. `GET /api/config` carries `secretsKey` (`set`, `keyId`, `reason`, `lastBackup`, `signInRequired`), never the key |

A key saved in the `restart` class keeps its running value until the next start and appears in `restartPending`.

## Data and retention

| Endpoint | Purpose |
|---|---|
| `GET /api/data/stores` | One row per store: `id`, `label`, `tables`, `rows`, `bytes`, `oldest`, `retentionKey`, `retention` (effective value and source, as in `GET /api/config`), `lastRun` and `lastResult` (last retention run since the start) |
| `POST /api/data/stores/{id}/apply-retention` | Runs the nightly deletion for that store now. Answers `{"deleted": n}`; a retention of `0` deletes nothing. `404` for an unknown store |
| `POST /api/data/compact` | Runs `VACUUM`. Reads and writes wait until it ends. Answers `{"before": bytes, "after": bytes}`; `409` when the free disk space in the database folder is below twice the size of the database plus its write-ahead log, or cannot be read. SQLite writes its temporary files to a `tmp` folder next to the database, so a read-only root file system does not stop it |
| `POST /api/data/snapshot` | Takes a snapshot now and answers `{"name": file}`; `409` when `storage.snapshot.keep` is `0` |

Sizes come from SQLite's `dbstat` table; when it is missing, from the share of the database pages that the rows of the store make. Each manual action is logged with the signed-in user.

All data endpoints answer `503` when data and retention are off and `500` with a generic message when an action fails (the detail is in the log).
