---
title: Rules and issues
description: The rules endpoints, the issue list and detail, and decisions.
---

## Rule object

```json
{
  "id": 1,
  "name": "Disk usage",
  "type": "threshold",
  "selector": {"node": "*", "key": "fs_usage/*"},
  "raise": "[VALUE] > 90",
  "raiseFor": "5m",
  "clear": "[VALUE] < 85",
  "clearFor": "5m",
  "worse": "[VALUE] > 95",
  "staleAfter": "",
  "severity": "warning",
  "enabled": true,
  "routes": {"raised": ["telegram", "mqtt"], "recovered": ["mqtt"]},
  "track": "lasting",
  "gate": "ai"
}
```

| Field | Rule |
|---|---|
| `name` | Required |
| `type` | `threshold` (default) or `availability` |
| `selector.node` | Glob on the node id; empty means `*` |
| `selector.key` | Glob on the item key. Required for threshold; cleared for availability |
| `selector.kinds` | List of node kinds; a node matches when its kind is any of them. Empty or left out means every kind; an availability rule then takes `["host"]`. Duplicates are dropped; at most 32 entries of up to 64 characters |
| `selector.tags` | List of node tags; a node matches when it carries all of them. Empty or left out means no tag is required. Same limits as `kinds` |
| `selector.kind` | Input only, the older single form: `"kind": "vm"` means `"kinds": ["vm"]` and `"kind": ""` clears the list. Sending it together with `kinds` is a `400`. Responses carry `kinds`, never `kind` |
| `raise`, `clear` | `[VALUE] <op> <number, true or false>` with op `>`, `>=`, `<`, `<=`, `==`, `!=`. Required for threshold; cleared for availability |
| `worse` | Optional, same form; threshold only |
| `raiseFor`, `clearFor` | Go durations. Default `0s` for threshold, `2m` and `1m` for availability |
| `worseFor` | Default: `raiseFor` |
| `staleAfter` | Default: the global `stale_after` |
| `severity` | `warning` (default for threshold) or `critical` (default for availability) |
| `enabled` | Boolean |
| `routes` | Event kind to channel ids. Left out or `null`: channel defaults. An unknown kind or channel id is a `400` |
| `track` | `lasting` (default), `always` or `never` |
| `gate` | The notification gate's mode for this rule: `ai` (default; an empty or missing value reads as `ai`), `always` (page without asking) or `never` (hold without asking). Any other value is a `400`. It applies to judged event kinds only. The triage actor cannot set it |
| `mutedUntil` | RFC 3339 time or `null`. While it lies in the future the paging channels get none of the rule's events; the rule still evaluates. Must be in the future and within 366 days when set. Unmute with `null` |
| `mutedBy` | Read only: the signed-in user who set the mute |
| `overrides` | Read only, `[]` when none: the rule's per-node limits, see Per-node limits below. A patch never changes them |

The server normalises what it stores: `300s` comes back as `5m`.

See [Rules and hysteresis](../../user-guide/rules/) for what the fields do.

### GET /api/rules

All rules.

### GET /api/rules/{id}

One rule, as `GET /api/rules` lists it. `404` for an unknown id, `400` when the id is not a positive number. A viewer can read it.

### POST /api/rules

Creates a rule from the object without `id`. `201` with the stored rule. `400` names the field at fault, for example `raise is required, for example [VALUE] > 90`.

### PATCH /api/rules/{id}

Changes the fields sent. A `routes` in a patch replaces the whole object. `{"mutedUntil": "<RFC 3339>"}` mutes the rule and `{"mutedUntil": null}` unmutes it; when a mute ends or is lifted, each paging channel gets one `mute_ended` notice per issue of the rule that is still open. `200` with the rule.

### DELETE /api/rules/{id}

`204`. The rule's open issues are closed with a `closed` event ("rule deleted"); they stay in the database. Switching a rule off (`enabled: false`) closes its issues the same way.

### Per-node limits

An override gives one node, or one item on it (`key`), its own `raise`, `raiseFor`, `clear`, `clearFor`, `worse` and `worseFor`. A field it leaves out is the rule's. Each override carries `node`, `key` (optional), the limits it sets, `setBy`, `setAt`, `source` (`web`, `mcp` or `triage`) and `selected`, which is `false` when the rule's selector no longer selects the node; such an override stays stored, has no effect and applies again once the node is selected.

An override is accepted only for a node the rule selects now, and a keyed one only for an item of that node that the rule matches. For a threshold rule the clear value must not lie beyond the raise value (raise `> 90` with clear `< 95` is refused); this check applies to overrides only. An availability rule's override may set only `raiseFor` and `clearFor`. A rule edit that would make a node's own limit invalid is refused with the reason, and nothing changes a node silently. "Out of force" means an override that no longer compiles; it does not block an edit, while an override whose node is no longer selected still counts. The check and the test refuse the same draft with the same reason.

#### PUT /api/rules/{id}/overrides/{node}

Body: `{"key": "fs_usage/root", "raise": "[VALUE] > 95", "raiseFor": "10m"}`, at least one limit, `key` optional. Replaces the override of that node and key. `200` with the rule; `400` with the reason; `404` for an unknown rule.

#### DELETE /api/rules/{id}/overrides/{node}

Removes the override. Query `key=<item key>` picks a keyed one. `200` with the rule; `404` when there is none.

#### POST /api/rules/{id}/check

Says what a draft means now, and stores nothing. Body, every part optional: `rule` (fields over the stored rule, for every node), `override` (a draft override, in place of the stored one of its node and key, whole: an edit sends every field the override keeps), `removeOverrides` (`[{"node": ..., "key": ...}]`) and `issue` (the ref of the issue the owner is on). Answer:

```json
{"items": [
  {"node": "orion", "nodeName": "ORION", "key": "memory_used", "value": 93.1, "unit": "%",
   "issue": {"ref": "#262", "state": "open"}, "own": true,
   "verdict": "stays_open", "text": "stays open: 93.1 is between the limits"},
  {"node": "nimbus", "nodeName": "NIMBUS", "key": "memory_used", "value": 76.2, "unit": "%",
   "issue": {"ref": "#263", "state": "open"}, "own": false,
   "verdict": "would_resolve", "text": "would resolve after 10m below 80"},
  {"node": "kestrel", "nodeName": "KESTREL", "key": "memory_used", "value": 91.5, "unit": "%",
   "issue": null, "own": false,
   "verdict": "would_open", "text": "would open after 10m above 90"}],
 "matched": 3, "above": 1, "opens": ["kestrel"], "closes": ["#263"], "summary": "Opens on kestrel. Closes #263 on nimbus."}
```

`verdict` is `would_open`, `would_resolve`, `would_worsen`, `stays_open`, `stays_clear` or `no_value`. It reads the draft limits against the value now and ignores the engine's hold clocks, so it shows no time already held. `matched` counts the nodes the draft matches now (for a threshold rule, the selected nodes that report a matching item); `closes` lists every issue that would resolve; `summary` leaves out the request's `issue`. Availability rules and `== 1` rules on a bool item answer per node with a verdict and no value. `400` for a draft that does not compile, an override for a node the rule does not select or a malformed `issue`; `404` for an unknown rule.

### POST /api/rules/{id}/test and POST /api/rules/test

Replays a rule over the last days of history of the items it matches now, with the real rule engine on a fake clock, and answers when issues would have opened and closed. Read-only: the run has its own engine, state and in-memory store, so it creates no issue, event, fold or delivery and never touches the live engine.

`POST /api/rules/{id}/test` tests the stored rule. The body is optional:

```json
{"rule": {"name": "Disk usage", "selector": {"node": "*", "key": "fs_usage/*"}, "raise": "[VALUE] > 92", "raiseFor": "5m", "clear": "[VALUE] < 85", "clearFor": "5m"},
 "days": 7, "source": "auto"}
```

- `rule`: fields laid over the stored rule, as in the check, so the editor can test an edited rule before saving it; a full rule body works too, and fields left out stay. `overrides` inside it is ignored. It is validated like a saved rule, except that a missing name is allowed
- `override`, `removeOverrides`: as in the check; a draft override replaces the stored one of its node and key whole
- `days`: 1 to 14, default 7
- `source`: `auto` (default) asks the sources in the configured order (`history.sources`); `home_assistant`, `openobserve` or `own` forces that one source. A source that is not configured is a `400`

`POST /api/rules/test` tests a rule that is not saved yet; the body must carry `rule`, the whole rule.

The rule is tested as if it were switched on. Each item's history comes from the first source in the order that is reachable and covers it:

- `home_assistant`: the recorder, through `/api/history/period` with `minimal_response` and `no_attributes`. The source is served by every running `home_assistant` integration instance (by id), then by `history.home_assistant` when its `url` is set; per item the first that covers it wins, and the source is listed only while one of them exists. An instance covers the items it imports under its own key prefix (`ha/<entity>`, or `ha/<instance id>/<entity>` for a later instance) and agent items through its entity registry: the MQTT discovery `unique_id` the ingest saw, else `server-status-<node>-<key with / as ->`, MQTT platform only. `history.home_assistant` maps an item to its entity by the MQTT discovery config Panopticon ingests: the `unique_id` looked up in Home Assistant's entity registry (websocket `config/entity_registry/list`, cached for `registry_refresh`), else the config's `default_entity_id` or `<component>.<object_id>`. A value holds until the next recorded state; `unavailable` and `unknown` have no value, so they neither raise nor clear
- `openobserve`: the PromQL `query_range` endpoint, with the query from `history.openobserve.map`. An item whose key matches no entry is not covered. A value counts as reporting for two steps
- `own`: Panopticon's own rolling history. A value counts as reporting for `history.sample_every` after its row, so an item that stopped reporting goes stale as it would have live

An item no source covers is listed with `source: "none"` and a note. Answer, `200`:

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

Errors: `400` for an invalid rule, an availability rule (node state has no history), `days` out of range or an unknown source; `404` for an unknown id; `429` when two tests already run; `503` when no history source is available (none configured, or the Home Assistant source has no running instance); `504` after 2 minutes.

### GET /api/history/sources

The configured sources in the order they are asked, for the source picker: `{"enabled": true, "order": ["home_assistant", "own"]}`. `enabled` is false when there is none.

### GET /api/history/series

The values of items over a span, downsampled on the server, for the dashboard's sparklines and time series. It reads the same sources as the rule test, in the same order (`history.sources`); per item the first source that is reachable and covers it wins.

`GET /api/history/series?node=orion&node=kestrel&key=cpu_usage&range=6h&points=180&source=auto`

- `node` and `key`: repeat either; the answer has one series per node and key, nodes first. At most 32 of them
- `range`: a duration back from `to`, such as `1h`, `24h` or `7d` (default 24 h); or `from` as an RFC 3339 time. The span is at most 14 days
- `to`: an RFC 3339 time, default now
- `points`: buckets per series, 2 to 500, default 240
- `source`: `auto` (default), or `home_assistant`, `openobserve` or `own` for that one source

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

`source` is the source each series came from, or `none` with a `note` and no points; `ref` names the Home Assistant entity or OpenObserve query when one was read; `name` and `unit` come from the live item. `notes` lists sources that could not be read.

Errors: `400` for a missing node or key, more than 32 items, a bad time, range or point count, a span over 14 days, or an unknown or unconfigured source; `503` when no history source is configured. Behind sign-in like every `/api` path.

## Issue object

```json
{
  "id": 42,
  "title": "host1 unreachable",
  "severity": "critical",
  "root": "host1",
  "children": ["vm1", "vm2"],
  "opened": "2026-12-07T10:02:00Z",
  "triage": "idle",
  "ref": "#256",
  "local": "L42",
  "number": 256,
  "note": "256 host1 unreachable.md",
  "noteLink": "obsidian://open?vault=<vault name>&file=Issues%2F256%20host1%20unreachable",
  "state": "open",
  "fingerprint": "5|host1|",
  "ruleId": 5,
  "node": "host1",
  "itemKey": "",
  "events": [
    {"at": "2026-12-07T10:02:00Z", "kind": "raised", "who": "core", "text": "host1 is down"},
    {"at": "2026-12-07T10:05:00Z", "kind": "folded", "who": "core", "text": "folded in: vm1"}
  ]
}
```

| Field | Meaning |
|---|---|
| `ref` | `#<number>` when the issue has a vault note, else `L<id>`. Routes take it as `{ref}`: `L27` (capital or small L, leading zeros allowed), `256` or `#256` (`%23256` in a path). A number resolves to the newest issue row with it |
| `local` | Always `L<id>` |
| `number` | The vault note number, `0` without a note |
| `note` | The note's file name; left out without a note |
| `noteLink` | The link built from `vault.note_link`; left out when unset or without a note |
| `noteFields` | `GET /api/issues/{ref}` only: `status`, `priority` and `nextAction` read from the note |
| `rule` | `GET /api/issues/{ref}` only: the rule as the Actions section reads it. `inForce` are the limits that evaluate this node and item, `ruleLimits` the rule's own, `own` the override in force (`null` for none), plus `nodeOverride`, `numeric`, `value`, `unit`, `matched` (nodes the rule matches now: for a threshold rule, nodes that report a matching item), `itemsOnNode`, `routes` (a summary: the kinds `raised`, `worse`, `reminder` and `recovered`, each with the enabled channels that would get it), `digest` (left out when empty) and `mutedUntil`. `{"id": 5, "deleted": true}` when the rule is gone |
| `nodeFacts` | `GET /api/issues/{ref}` only: `openIssues` (non-informational, open or snoozed, on the issue's node), `others` (their refs, this issue left out) and `heldUntil` (end of the node's hold, or `null`). Not called `node`, which is the node id |
| `state` | `open`, `snoozed`, `ignored` or `resolved` |
| `root` | Name of the root-cause node |
| `children` | Names of the nodes folded into this issue |
| `snoozedUntil` | Set while snoozed |
| `resolved` | Set once resolved |
| `triage` | Triage state: `idle`, `thinking`, `answered` or `failed`, from the latest triage event. See the Triage section of `docs/API.md` |
| `gate` | `GET /api/issues/{ref}` only, and only once the notification gate has decided on the issue: the newest applied decision, `{"decisionId", "decision", "reason", "source", "confidence", "at", "feedback"}` (`feedback` lists the verdict names and is left out when there are none). See the Notification gate section of `docs/API.md` |
| `events` | The thread, oldest first. `who` is `core`, `me`, `vault` or `gate`. The kind `gate_hold` is the gate's "Held: <reason>" line and never pages |

### GET /api/issues

Open and snoozed issues. `?all=1` adds ignored and resolved ones. `?number=<n>` returns every row with that vault number.

### POST /api/issue-numbers

Reserves the next vault number for a hand-written note. Body `{"seen": 256}` (optional, 0 to 999999999). Needs a signed-in user; `503` when there is no vault channel. A reservation lasts 1 hour or until a file with its number appears. The MCP tool `reserve_issue_number` does the same. See `docs/API.md`.

### GET /api/issues/{ref}

One issue with its events. `404` when it does not exist.

### POST /api/issues/{ref}/decisions

```json
{"kind": "snooze", "until": "2026-12-08T09:00:00Z"}
```

| `kind` | Rule |
|---|---|
| `snooze` | `until` required, RFC 3339, in the future |
| `unsnooze` | Only on a snoozed or ignored issue; otherwise `409` |
| `ignore` | |

`200` with the issue. `409` when the issue is resolved. The decision is recorded as a `decision` event by `me`.
