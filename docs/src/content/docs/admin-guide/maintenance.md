---
title: Maintenance windows
description: Planned windows that hold paging for a scope while work is done, the Maintenance screen and the endpoints.
---

The Maintenance screen (`#/maintenance`) lists the windows in three groups: active now, scheduled, and ended in the last 7 days. New window opens a panel with a scope picker (every node, a node id or glob, a kind or a tag, with the number of nodes the scope covers now), a start, an end (presets or a set time) and a reason. An active window can be extended or ended early, a scheduled one edited or dropped; a dropped window sends no notices. Windows opened by the Home Assistant switch or by a host agent are listed too and are marked as such.

Because folding still runs, rebooting a hypervisor inside a window opens one issue for the hypervisor with its VMs folded in, and nothing pages. A [node hold](../../api-reference/holds/) pauses paging for one map node and is independent of windows.

## Related settings

| Key | Default | Meaning |
|---|---|---|
| `maintenance.paging_channels` | every telegram and webhook channel | Channel ids a window holds and digests collect for. Only telegram and webhook channels can be listed |
| `maintenance.switch_for` | `2h` | How long a window opened by the switch lasts after the last "on" |
| `digest.timezone` | `vault.timezone` | Zone of digest times and of the times in maintenance notices |
| `boot_grace` | `300s` | After a node comes back, delivery-failure raises on it and availability raises of the nodes behind it wait this long; `0s` switches it off. See [Webhook ingest](../webhook-ingest/) |

A rule with `digest: daily HH:MM` sends one message a day to the paging channels at that time instead of one per issue.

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

An issue still open at the end pages again only with its 24 h reminder; the summary is its announcement. Notices are stored and retried like deliveries; times in them use `digest.timezone`.

## Window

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
| `source` | `api`; `switch` for a window the switch opened; `agent` for a window opened by a `server-status` maintenance request (scope `node:<node>`, matched against that one node id exactly, never as a glob; ended when the host turns it off, see the [server-status integration](https://giovi321.github.io/server-status/integrations/panopticon/)) |
| `createdBy` | The signed-in user; `sender:<name>` for the switch with an ingest token; `agent:<node>` |
| `state` | `scheduled`, `active` or `ended`, now |

## GET /api/maintenance

Every window, newest first. `?active=1`: only scheduled and active ones.

## GET /api/maintenance/{id}

One window; `404` when there is none.

## POST /api/maintenance

```json
{"scope": "node:sw-*", "duration": "2h", "reason": "UPS work"}
```

`scope` defaults to `all`; `from` (RFC 3339) defaults to now and may lie at most 5 minutes in the past; `until` (RFC 3339) or `duration` (`90m`, `2h`) is required, not both. A window lasts at most 30 days and must end in the future. `201` with the window. Unknown fields and invalid values are a `400`.

## PATCH /api/maintenance/{id}

Changes `until` or `duration` (counted from `from`), `reason`, `scope`, and `from` while the window has not started. `200` with the window; `409` when it has ended.

## DELETE /api/maintenance/{id}

Ends the window now: `200` with the window, `state: ended`. Its summary follows. A window that had not started is dropped without notices. `409` when it has ended already.

## POST /api/maintenance/switch

The trigger for Home Assistant's `input_boolean.homelab_maintenance`. Accepts a sign-in, or an ingest sender's bearer token (only on this path; the token opens nothing else).

```json
{"on": true, "reason": "planned shutdown"}
```

- `on: true` opens an `all` window from now for `maintenance.switch_for` (default 2 h): `201 {"on": true, "created": true, "windows": [window]}`. While the switch's window is open, another `on: true` moves its end to `switch_for` from now and answers `200` with `created: false`, so the repeated "on" Home Assistant sends keeps it open, and a Home Assistant that goes down with it ends it `switch_for` after the last push
- `on: false` ends every window the switch opened: `200` with them (an empty list when none was open). Windows opened through `POST /api/maintenance` are left alone
- `on` missing: `400`

Home Assistant side (set up in Home Assistant, not in Panopticon). A sender `home-assistant` in `ingest.senders` gives the token, kept in Home Assistant's `secrets.yaml`:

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
