---
title: Integrations
description: Integration types, instances, connection tests, secret references and the discovery inbox.
---

An integration instance is one configured connection to an external source (a Home Assistant, a Proxmox cluster). Every instance is stored in the database (see [Configuration](../../admin-guide/configuration/#integrations)). Every endpoint sits behind the sign-in.

Errors are `{"error": "..."}`: `400` for a refused body or config (one line per field, `config.<key>: <why>`), `404` for an unknown id, `409` for an id that exists, `429` for a second connection test within 5 s.

## Secrets

A field of type `secret_ref` holds a reference, never a value:

- `env:PANOPTICON_INT_<NAME>`: an environment variable of the Panopticon process. Only names with the `PANOPTICON_INT_` prefix are accepted, so an instance cannot send the MQTT password or the session key to a URL of its choosing. Read when the instance starts; a new variable needs a restart
- `file:<name>`: the file `<secrets_dir>/integrations/<name>`, read through a rooted handle so neither `..`, an absolute path nor a symlink leaves that folder. Read on every start of the instance, so a new file works after Reload. A key pasted in the form (below) restarts the instances that use it by itself
- `secret:<name>`: a key stored sealed in the database (name `^int\.[a-z0-9][a-z0-9._-]{0,123}$`). Only names that start with `int.` are integration secrets: a reference cannot name the Settings secrets or the AI target keys kept in the same table, and the Settings secret routes do not write `int.` names. It needs `PANOPTICON_SECRETS_KEY`; without it the instance reports "stored secrets need PANOPTICON_SECRETS_KEY". The form names these `int.<instance id>.<field>`. A key entered before the instance is first saved is stored as `int.new-<hex>.<field>`; creating the instance seals it again as `int.<instance id>.<field>`, rewrites the reference and deletes the temporary name. An edit that stops naming one of the instance's own `int.<instance id>.` secrets deletes it. Deleting an instance deletes the sealed secrets of its config under the `int.<instance id>.` prefix, and only those, once the instance is gone. At start, a temporary `int.new-*` secret that no instance names is deleted once it is more than a day old (a form that was cancelled)

A secret is bound to the host of the instance's URL when it is saved. An edit that moves the URL to another host must send the secret field again (`400` otherwise), and a secret whose bound host differs from the URL's host is not resolved. No answer, error or log line carries a secret value; the answer of a connection test is scrubbed of the resolved values.

A key can also be pasted in the form: every secret field has a "Paste key" button ("Enter password" for a password) that sends the value once to `PUT /api/integration-secrets/{name}`. With the store `file` it writes `<secrets_dir>/integrations/<name>` and fills the field with `file:<name>`; it needs `integrations.secrets_dir` to point at a writable folder. With the store `sealed` it keeps the value sealed in the database and fills the field with `secret:<name>`; it needs `PANOPTICON_SECRETS_KEY`. The value never enters the YAML export or the MCP tools, and nothing returns it afterwards. The form picks `sealed` when `GET /api/integrations/secret-refs` says `"sealed": true`, and `file` otherwise.

## GET /api/integrations/types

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

## Default rules

One rule is seeded once per database, also into a database seeded before it existed, without touching other rules (meta key `rules_seeded_integration`; a deleted one is not recreated):

| Rule | Selector | Raise, clear | Default |
|---|---|---|---|
| Integration failing | `integration/*/failing` on any node | `== 1` for 10 min, `== 0` for 2 min, warning | on; track and triage at their defaults |

The issue title reads `Integration <name> failing` on the instance's own node, `<node> Integration <id> failing` on an attached node.

## GET /api/integrations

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

## GET /api/integrations/{id}

One instance; `health.errors` holds its newest 50 errors, newest first. A viewer gets the same redaction as in the list.

## POST /api/integrations

```json
{"id": "lab", "type": "demo", "name": "Lab sensors", "enabled": true, "config": {"url": "http://lab.lan", "token": "env:PANOPTICON_INT_LAB"}}
```

`id` (lower case letters, digits, `-` and `_`, at most 32) is made from the type when left out; `name` defaults to the type's name; `enabled` to true. The config is checked against the schema, defaults are filled in, and unknown keys are refused. Answers `201` with the instance, which starts at once.

## PATCH /api/integrations/{id}

`name`, `enabled` and `config`. Config keys present replace the saved ones; `null` removes one. A secret field sent again is bound to the current URL host. The instance restarts.

## DELETE /api/integrations/{id}?nodes=keep|forget

`keep` (default) turns the nodes the instance created into manual nodes; `forget` forgets them like `DELETE /api/nodes/{id}`, except nodes with edits on the map, which are kept as manual nodes. Answers `204`.

## POST /api/integrations/test and POST /api/integrations/{id}/test

`/test` tests a config that is not saved: the body of a create, or `{"id": "...", "config": {...}}` for unsaved edits of a saved instance (patch rules apply). `/{id}/test` tests the saved instance. Both go through the guarded client and are limited to one per 5 s per signed-in user.

```json
{"ok": true, "summary": "Demo source 1.0 answered with 3 devices and 6 values.", "version": "1.0",
 "counts": {"devices": 3, "values": 6}, "durationMs": 2}
```

A failed connection is `200` with `"ok": false` and the reason in `summary`.

## POST /api/integrations/{id}/reload

Restarts the instance and reads its `file:` secrets again.

## PUT /api/integration-secrets/{name}

Stores a pasted key, as the file `<secrets_dir>/integrations/<name>` (store `file`, the default) or sealed in the database (store `sealed`), and answers with its reference. Needs a signed-in user: an MCP bearer token is refused (`401`: bearer tokens are accepted on `/mcp` only; `403` if one ever got through). The name is 1 to 128 letters, digits, `.`, `-` or `_`, starting with a letter or digit, without a path. The file is written to a temporary name, synced and renamed over the target, with mode `0600`; the folder is created with `0700` when missing. The value is never logged, echoed or returned. Instances whose secret field holds `file:<name>` are restarted, so the new key serves their next poll.

```json
{"value": "the key, at most 64 KiB", "store": "sealed"}
```

`store` is `file` or `sealed`; left out it means `file`. A sealed name is `int.` followed by 1 to 124 characters of `a-z`, `0-9`, `.`, `-` or `_`, starting with a letter or digit, lower case only. Answer `200`: `{"ref": "file:<name>"}` or `{"ref": "secret:<name>"}`. `400` for a bad name, an empty or oversize value, an unknown store or body field, when `integrations.secrets_dir` is not set (file) or when `PANOPTICON_SECRETS_KEY` is not set (sealed); the message says which. `500` when the folder is not writable.

## GET /api/integration-secrets/{name}

Says whether the file exists and holds a key: `{"ref": "file:<name>", "stored": true}`. With `?store=sealed` it asks about the sealed secret instead and answers `{"ref": "secret:<name>", "stored": true}`; a name that does not start with `int.` is a `400`. Never the key. Admin only: a viewer gets `403`.

## GET /api/integrations/secret-refs

The references the form can offer: every `PANOPTICON_INT_` variable that is set, every file in `secrets_dir/integrations`, and references in use that are missing. Names only. `sealed` is true when `PANOPTICON_SECRETS_KEY` is set, so `secret:` references can be stored and read.

```json
{"secretsDir": true, "sealed": true, "envPrefix": "PANOPTICON_INT_", "refs": [{"ref": "env:PANOPTICON_INT_HA", "set": true}, {"ref": "file:pve_token", "set": false}]}
```

## GET /api/integrations/{id}/discovered

The instance's objects with their bindings: `proposed` (waiting in the inbox, with `proposedNode` and `proposal`: `nodeid`, `name`, `address` or `new`), `active` (bound to `node`), `ignored`, `gone` (with `goneSince`).

## POST /api/integrations/{id}/bindings

```json
{"decisions": [{"ext": "dev1", "action": "accept"}, {"ext": "dev2", "action": "map", "node": "ups"}, {"ext": "dev3", "action": "ignore"}]}
```

Actions: `accept` (bind to the proposed node, creating it when new), `map` (bind to `node`), `ignore` (never proposed again), `reset` (back to the inbox). They take effect on the object's next report. Answers with the bindings.

## POST /api/integrations/catalog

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

## Home Assistant (`home_assistant`)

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

Setting up the Home Assistant user and token: [Home Assistant](../../integrations/home-assistant/).

## POST /api/integrations/{id}/push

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

## POST /api/integrations/{id}/webhook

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
| `429` | Over the rate or concurrency limit of the instance or of the route; nothing is read or recorded |
| `500` | Forward mode: a `forward_channels` id does not exist or is a vault channel, or notices are not available. Nothing is queued |

```json
{"items": 0, "unmapped": ["sync-job/failing=weird"]}
```

- `unmapped` lists values the mapping's `map` does not know, as `<item key>=<value>`. The item keeps its last value, the answer stays `202` (a `400` would make the script retry something it cannot fix), and the instance's health turns degraded with the first of them until a post maps cleanly
- Receipts: every post to a webhook instance is recorded in the instance's receipts (`GET /api/integrations/{id}/receipts`), accepted or refused, except a `413` and a body that could not be read, which leave no receipt, as for push. A post to an unknown id or to an instance that is not a webhook leaves none either. On an accepted receipt `error` is a note, `unmapped: <entries>` or `held: node <id> is in maintenance or held, paging channels not notified`, not a failure. The preview is redacted: the value of any JSON key whose name contains `secret`, `token`, `password`, `auth` or `key` is replaced by `<redacted>`. No header is stored or logged

## GET /api/integrations/{id}/receipts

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

## Proxmox VE (`proxmox`)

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

## UniFi Network (`unifi`)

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

## Syncthing (`syncthing`)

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

## NUT UPS (`nut`)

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

## REST JSON (`rest`)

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

## MQTT JSON (`mqtt_json`)

A push type on an [MQTT broker integration](#mqtt-broker-mqtt). See the [MQTT JSON page](../../integrations/mqtt-json/).

| Key | Type | Meaning |
|---|---|---|
| `broker` | string, widget `mqtt-broker` | Id of an MQTT broker instance; empty is the default broker. An id that is not an MQTT broker instance is refused (`400`) at create, edit, import and Test. A broker deleted or disabled later shows in the instance's health detail |
| `topic` | string, required | A topic filter: `+` one level, `#` the rest |
| `nodes` | object, required | The list of node blocks |
| `gone_after` | duration | An object with no message for this long is gone; empty never |

Item keys carry the prefix `mqtt/` (`mqtt/<instance id>/` for a second or later instance). Test connection listens for 5 s and maps the first JSON message it sees; a quiet topic passes with a note. Without a broker the instance waits and the test fails with the reason (no broker is set up, or the named one does not exist or is disabled).

## Webhook (JSON) (`webhook`)

A push type that takes posts of JSON from scripts at [`POST /api/integrations/{id}/webhook`](#post-apiintegrationsidwebhook). See the [Webhook page](../../integrations/webhook/). Several instances are allowed. The mapping is the one of `mqtt_json`, plus a `message` template on items.

| Key | Type | Meaning |
|---|---|---|
| `auth` | enum, required; default `header` | `bearer`: `Authorization: Bearer <secret>`. `header`: the header named by `auth_header` carries the secret as it is. `hmac`: `X-Signature: sha256=<hex of the HMAC-SHA256 of the body>`, as the webhook channel signs. Secrets are compared in constant time. No timestamp or replay protection |
| `auth_header` | string | The header name for `header`, for example `X-Auth-Token`. Required with `header`, refused with the others |
| `secret` | secret_ref, required | The shared secret; same references as other integrations |
| `mode` | enum, `issue` | `issue` maps the body to items and a rule raises. `forward` passes each accepted post to channels as a notice and writes no item and opens no issue; the endpoint answers `202` with `{"items": 0}` |
| `forward_text` | template | Forward mode. The notice text, rendered over the body's top-level fields. Empty, or a template that renders nothing or fails: the body's `detail`, `message` or `text` (first non-empty, in that order), else the compact body. Cut at 1000 characters. Validated when saved in either mode, ignored in issue mode. A template that names a field the post lacks fails to render and leaves the instance degraded until a post renders cleanly |
| `forward_node` | template | Forward mode. Names the node the post is about, rendered over the body and lower-cased. Empty or a failed render: no node (a failed render also leaves the instance degraded until a post renders cleanly). See "Forward mode" below |
| `forward_channels` | list | Forward mode. Channel ids that get the notice. Only telegram, webhook and mqtt channels are allowed. Empty: the paging channels. A listed id that does not exist or is a vault channel is refused (`400`) when the integration is created or updated and on the unsaved test and catalog endpoints; once a referenced channel is removed, any later save that carries config, a secret rotation included, is refused until `forward_channels` is fixed; instances loaded from the config file are not checked at load, so a bad id there fails only at post time (`500`); a listed channel that is disabled is skipped |
| `nodes` | object, required in `issue` mode | The list of node blocks, as for `mqtt_json`. An item may carry `message`, a template: when it renders non-empty, the item's attributes carry `{"message": "<text>"}` (at most 1000 characters, cut on a character boundary; attributes are in memory only) |
| `stale_after` | duration | An item with no post for this long gets the item `webhook/<id>/silent` set true on its node. Empty or 0 never. The last post time is read from the stored item, so a restart or reload loses nothing. The check runs in the instance's `Run` loop every `min(stale_after / 4, 1 min)` |

Defaults: `auto_add` is `none` and `merge` is `auto`. A post whose node is not bound yet is not lost: its items land on the instance's own node (`integration.<id>`) and the object waits in the inbox; once bound, later posts go to the bound node. An issue already open on `integration.<id>` stays open after the binding, and is closed by hand. Item keys carry the prefix `webhook/` (`webhook/<instance id>/` for a second or later instance). Node ids are lower case, so a mapping lower-cases host names (`{{ .host | lower }}`). A template that names a missing field renders nothing: for `message` the value is still recorded and no problem is raised; for other templates the run is a problem and shows in the instance's health.

An item with a `message` that raises a rule gets the issue title `<node name> <item name>: <message>` (only for `webhook/` items). While the issue is active, a later post whose message differs from the last recorded one adds an event of kind `reported` (see the event kinds on the [channels page](../channels/)).

Seeded rules, once per database, also into a database seeded before they existed, without touching other rules (meta key `rules_seeded_webhook`; a deleted one is not recreated):

| Rule | Selector | Raise, clear | Default |
|---|---|---|---|
| Script reports failure | `webhook/*/failing` on any node | `== 1` at once, `== 0` at once, warning, `staleAfter` 87600h | on; track and triage at their defaults |
| Script silent | `webhook/*/silent` on any node | `== 1`, `== 0`, warning, `staleAfter` 87600h | off |

The selector `webhook/*/failing` matches both `webhook/<x>/failing` and `webhook/<id>/<x>/failing`, since a `*` spans `/`.

Both rules set their own `staleAfter` of 87600h (10 years). A script posts only when its state changes, so its last post stays the current value until the next post. A rule on webhook items made by hand needs the same `staleAfter`: without it the value goes stale after the global stale time and the rule sees no current value, so it never raises. A failure from a script retired without ever posting ok stays open until you close it by hand.

Forward mode: each accepted post becomes one notice of kind `webhook_forward` per channel (the notice mechanism of `maintenance_started`: stored, retried, sent once per channel and ref). Title is the instance name, body the rendered text, ref `<instance id>:<post time in ns>.<n>`; posts are not merged, so a script that retries a post the core already accepted sends a duplicate notice. In forward mode `nodes` is optional and ignored. With a `forward_node` that names a node in an active maintenance window or under a node hold, the notice is not queued for the paging channels (as held issue events are) and the receipt note reads `held: node <id> is in maintenance or held, paging channels not notified`; a listed channel that is not a paging channel still gets it. With no node the notice always goes out. Snooze does not apply, since there is no issue. A channel id in `forward_channels` that does not exist, or that is a vault channel, fails the whole post with `500` and `{"error": "channel \"<id>\" does not exist"}` (a vault channel: `channel \"<id>\" is a vault channel, which cannot take forwarded notices`), queues nothing, and the receipt records the error. On the webhook channel the notice arrives as `{"kind": "webhook_forward", "event": {"text": <body>}, ...}`, like the other notices.

## OpenObserve (`openobserve`)

A poll type with the capability `history`, shown as "OpenObserve". It serves the history of the items its key map covers and reports no objects, so `auto_add`, `merge` and `forget_after` are not part of its schema. See the [OpenObserve page](../../integrations/openobserve/).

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

## MQTT broker (`mqtt`)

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

## GET /api/brokers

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

## PUT /api/brokers/default

Administrators only. Body `{"id": "<instance id>"}` makes that instance the default. `400` when the id is not an MQTT broker instance or the body has an unknown field. An empty id clears the setting, which brings back the earliest-created instance. Answers with the same body as `GET /api/brokers`.

## Migration from the old keys

At start, when the old `mqtt.broker` is set (file, environment or database) and no `mqtt` instance exists, Panopticon creates the instance `mqtt` ("MQTT broker") from `mqtt.broker`, `mqtt.username`, `mqtt.client_id` (kept, so the broker session identity does not change) and `mqtt.server_status.*`.

- With `PANOPTICON_SECRETS_KEY` set, the password (the variable `mqtt.password_env` names) is stored sealed as `int.mqtt.password` and the instance's `password` is `secret:int.mqtt.password`. It is never logged or returned. A broker without a password moves without the key
- Without the key, no instance is created. The old keys keep driving one connection, served as the default broker under id `mqtt` (with `"legacy": true`), and `notice` says to set `PANOPTICON_SECRETS_KEY`, restart, or add the broker in Settings > Integrations by hand. That legacy connection is not checked against `network.allow`, as before. As soon as an `mqtt` instance exists (added by hand), the legacy connection stops without a restart, `notice` is cleared and `legacyKeys` lists the old keys as ignored
- When the old broker host is one the outbound allowlist refuses (loopback, this host, an address outside `network.allow`), its addresses are added to the new instance's `allow_networks` as /32 or /128 so a working setup keeps working
- When the instance cannot be created (for example the old address has no port), the old keys keep driving the broker and `notice` says why
- Once an `mqtt` instance exists, the old `mqtt.*` keys are ignored: one log line at start names them, and `legacyKeys` lists them until they are deleted. The migration runs once: after it, or once any `mqtt` instance existed, the meta key `mqtt_keys_migrated` is set and the old keys stay ignored, so a migrated broker the user deleted does not come back at the next start. They are not shown on Settings > General and `GET /api/config/schema` does not serve them. The `record`, `replay` and `compare` commands use the default broker instance from the database and fall back to the old keys

## Outbound connections

Every connection an instance makes goes through one guarded dialer:

- The resolved address is checked at dial time and the checked address itself is dialled, so a DNS answer that changes between check and connect cannot reach another address; the socket's control hook checks again
- Allowed: addresses in `network.allow` (default the private ranges `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`) and in the instance's own `allow_networks`
- Refused unless the instance lists them itself: loopback, link-local (including `169.254.169.254`), unspecified and multicast addresses, the host's own interface addresses and its default gateway (the Docker bridge in a container)
- No proxy from the environment. Redirects only to the same host and port, at most 3
- Connect timeout 5 s, request timeout 15 s, response bodies capped at 4 MiB; websocket clients cap a message at 16 MiB (`integrations.MaxMessage`)
- TLS is verified; a type can offer an extra CA, a pinned SHA-256 certificate fingerprint, or verification off
