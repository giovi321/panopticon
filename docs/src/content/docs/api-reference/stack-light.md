---
title: Stack light
description: The stack light towers, acknowledgement, the settings and the MQTT topics.
---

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

## Tower

```json
{
  "lamps": [
    {"color": "red", "state": "blink", "why": "1 critical, 1 down", "detail": "KESTREL temperature at 86 °C, WREN"},
    {"color": "yellow", "state": "on", "why": "2 warnings", "detail": "nimbus / at 91 %, gitea restarting"},
    {"color": "green", "state": "off"},
    {"color": "blue", "state": "blink", "why": "1 to decide", "detail": "nimbus / at 91 %"},
    {"color": "white", "state": "on", "why": "1 in maintenance", "detail": "WREN unreachable"}
  ],
  "rateHz": 1
}
```

`lamps` has 3, 4 or 5 entries, as many as the tower has. `why`, `detail` and `items` are set on lit lamps only; `detail` names at most three issues or nodes and says how many more. `items` lists up to five of them as `{"issue", "ref", "title"}`, where `issue` and `ref` are left out for a node. The tower appears as `light` on every issue from `GET /api/issues`, `GET /api/issues/{ref}`, the decision and ask-the-agent answers, and on every host from `GET /api/hosts` while `hostRows` is on.

## Acknowledgement

`acknowledgedAt` on an issue (RFC3339, left out until set) is when the owner last saw it. It is stored in `issues.acknowledged_at` (migration 0010).

- `POST /api/issues/{ref}/ack`: the issue page calls it once when it opens; reading the issue with GET does not acknowledge. With `ackOnOpen` off it changes nothing. Answers the issue with its `light`; `404` for an unknown id. It adds no thread event
- Every decision (`POST /api/issues/{ref}/decisions`: snooze, unsnooze, ignore) and `POST /api/issues/{ref}/triage` acknowledge the issue too, while `ackOnDecision` is on

## GET /api/settings/stacklight and PUT /api/settings/stacklight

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

These are the defaults. `PUT` takes the whole object or only the fields it changes and answers the saved settings. `unlit` is read only: the signals given to blue or white whose lamp the chosen count leaves out (with 4 lamps, white's). `400` names the field (`white: "decision_waiting" is already on blue; give each lamp its own state`); an unknown field is a `400` too. The settings are stored as JSON in the generic `settings` table under the key `stacklight`.

| Field | Values |
|---|---|
| `lamps` | 3, 4 or 5 |
| `blue`, `white` | `decision_waiting`, `maintenance`, `agent_thinking`, `snoozed`, `none` |
| `mode` | `all` (every lamp that applies) or `most_severe` |
| `blink.red`, `blink.yellow`, `blink.blue` | `until_seen` or `never` |
| `rateHz` | 1 or 2 |
| `ackOnOpen`, `ackOnDecision`, `hostRows`, `greenOnHealthy` | true or false |
| `broker` | Id of the MQTT broker instance the towers are published on; empty is the default broker. An id that is not an MQTT broker instance is a `400` |

## GET /api/stacklight and POST /api/stacklight/preview

`GET` answers `{"settings": {...}, "estate": Tower, "nodes": {"orion": Tower}}`, the estate tower now and the tower of each host of the fleet table by node id (the dashboard's stack light card set to one node reads it; left out when there is none). `POST /api/stacklight/preview` takes draft settings (whole or partial, as for `PUT`) and answers the same shape computed with them, without saving: the Settings screen's preview. Both answer `503` when the stack light is off.

## MQTT

With an enabled `mqtt` channel, Panopticon publishes the towers retained through the stack light's MQTT broker (the `broker` setting, empty is the default broker), under that channel's `prefix` (default `homelab`):

- `<prefix>/stacklight/estate`: the estate tower
- `<prefix>/stacklight/<node>`: one per host of the fleet table, the node id lowercased with `/`, `+` and `#` replaced by `_`

```json
{"v": 1, "scope": "node", "node": "wren", "name": "WREN", "lamps": 5, "rateHz": 1,
 "red": "on", "yellow": "off", "green": "off", "blue": "off", "white": "on"}
```

The estate payload has `"scope": "estate"` and no `node` or `name`. Each lamp is `off`, `on` or `blink`; lamps the tower does not have are left out, so a 3-lamp tower has no `blue` or `white` key. Messages go out at start and then only when a payload changes, checked on every issue, state, maintenance or settings change and every 15 s (a host going stale, a window starting). A failed publish is retried on the next check. A host that leaves the fleet table gets its retained message cleared with an empty payload. The prefix comes from the channel and the broker from the stack light setting: no mqtt channel, no publishing. A stack light whose broker does not exist or is disabled logs that and retries on the next check.
