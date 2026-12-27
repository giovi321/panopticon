---
title: Probes
description: Panopticon's own TCP, HTTP and certificate checks, map probes and group nodes.
---

Panopticon runs its own checks from the host it runs on. They tell you whether a host answers at all, which matters when its agent is dead, and whether a web service answers and its certificate is valid.

## No ICMP

The container runs as a non-root user without `NET_RAW`, so there is no ping. Reachability is a TCP connect, to port 22 unless you say otherwise. A host that answers neither SSH nor a configured port counts as down.

## Check types

| Type | Target | Up when | Items |
|---|---|---|---|
| `tcp` | `host[:port]`, port 22 by default | The connection opens within the timeout | `up`, `latency_ms` |
| `http` | `http://` or `https://` URL | The status equals `expect_status` (default 200) and `keyword`, if set, appears in the first 1 MiB of the body | `up`, `latency_ms` |
| `tls` | `host[:port]` (443 by default) or an `https://` URL | The handshake succeeds | `up`, `latency_ms`, `cert_days` |

The certificate chain is verified unless `insecure: true`. An expired certificate still reports its days, as a negative number.

Items are written on the check's node with the source `probe`:

- `probe/<id>/up`, a yes/no value after the `down_after` and `back_after` thresholds; absent until the state is known
- `probe/<id>/latency_ms`
- `probe/<id>/cert_days`, for tls checks

Write rules on them like on any item. For certificate expiry:

```json
{"name": "Certificate expiry", "selector": {"node": "*", "key": "probe/*/cert_days"},
 "raise": "[VALUE] < 14", "raiseFor": "0s", "clear": "[VALUE] > 21", "clearFor": "0s",
 "worse": "[VALUE] < 3", "severity": "warning", "enabled": true}
```

## Timing

Set these in Settings > Probes: `interval` (default `60s`, at least `5s`), `timeout` (`5s`), `down_after` (`2`, consecutive failures before down), `back_after` (`2`, consecutive successes before up) and `concurrency` (`16`).

Each check can override any of the four. The first run of each check is delayed by a random part of its interval, so checks do not all fire at once.

## Explicit checks

Add, test, edit and delete checks on the [Checks screen](#checks-screen). Settings > Probes keeps the defaults, `from_map` and the groups. A check has an `id`, a `node`, a `type` (`tcp`, `http` or `tls`) and a `target`. Examples: an `http` check `web` on `host2` with target `https://files.example.org/status`, `expect_status` `200` and `keyword` `"installed":true`; a `tls` check `cert-web` on `host2` with target `files.example.org:443`; a `tcp` check `db` on `host1` with target `192.0.2.30:5432`. The fields are listed in [Configuration](../configuration/#probes).

`id` must be unique per node and contain no spaces or slashes. A check whose node is not on the map does not run. Probes never create nodes.

## Checks screen

The Checks tab (`#/checks`) lists every check, the explicit ones and those made from the map. It reads the list again every 10 s. Viewers see everything; only administrators add, edit, delete, test, pause and resume.

### List

Each row shows the state, id, node, type, beat strip, uptime over 24 h and 30 d, and the latency of the last result. Down checks come first, then unknown, up and paused. Search matches the node, node name, check id and target. The filter shows all checks, only down, up or paused ones, or only explicit or map checks.

A row opens the check at `#/checks/<node>/<id>`. An issue on a node with checks, and the Checks section of the map's node panel, link there too.

### Beat strip

One bar per result, the newest on the right: the last 60, or 30 on narrow screens and in the map's node panel. Hover a bar to read its time, outcome, latency and error.

| Bar | Meaning |
|---|---|
| Green | The run succeeded |
| Red | The run failed |
| Short grey | No result for more than two intervals |
| Outlined | The check was paused; one bar stands for the whole pause |
| Dot over a shorter grey bar | The result was taken while a maintenance window or a node hold covered the node |

The bars show each result as it came. The state of the check, and the `up` item, change only after `down_after` failures or `back_after` successes, so one red bar does not make a check down.

### Uptime

Uptime is successful results divided by all results. Results under a maintenance window or a node hold are left out of both and drawn as maintenance bars. A paused check has no results, so the pause does not count either. A range with no counted result shows "no data", never 100%. The percentage is cut to two decimals and not rounded up.

### Check detail

The detail shows the target, the state and since when, the uptime over 24 h, 30 d and 1 y, and the rule that pages for the check. For a range of 24 h, 7 d, 30 d or 1 y it draws the response time (minimum, average and maximum) and the uptime of each slice. The response time of a failed run is the time until it failed, and it counts too. Below are the state changes, newest first, and the open issues of the node.

The 24 h and 7 d ranges are drawn from the raw results, kept for 7 days by default, and the longer ones from hourly totals, kept for 400 days. See [`storage.retention`](../configuration/#storage). History starts with the first result: nothing is filled in from before.

### Add, edit and test

"New check" opens a form with the fields of a `probes.checks` row, and "Edit" does the same for an existing check. The node and id of a saved check cannot be changed. A check set in the environment is read only. A map check cannot be edited: change its node on the map or `from_map` in Settings > Probes. "Delete", at the foot of the edit form, removes a saved check after you confirm. A check set in the environment has no "Delete": remove it there. A map check has none either: it goes when its node loses its address or gets the tag `probe:none`, when the node gets an explicit check, or when `from_map` is switched off.

A saved check that Panopticon refuses to load, because a field is not valid, does not run and is not in the list. Administrators see such checks in a "Not used" list above it, each with the reason and with "Edit" and "Remove".

"Test" runs the form as it stands, once, and shows the outcome: passed or failed with the reason, the latency, for `http` the status and the start of the body, and for `tls` the certificate. It stores nothing, writes no item and raises no issue. The timeout of a test is capped at 30 s, and each user can run one test at a time and 10 a minute. A check can be saved after a failed test, for example when the target is down on purpose.

### Pause

"Pause", in the check detail or in the menu of a list row, stops the check until a time, or until you resume it, with an optional note. "Resume" is in the same two places. A paused check:

- Does not run, and has no items
- Resolves the open issues of its items with the note `Check paused by <who>`. The channels send this as a normal recovery
- Releases the node: a node that only this check held offline is online again
- Starts from the state unknown when it is resumed

A pause is not a mute. To stop the pages of a node and keep its checks running, hold the node (see [Map and dependencies](../../user-guide/map/)) or open a [maintenance window](../maintenance/); the pause form links to "Hold the node instead". Map checks can be paused too. A pause is dropped when its check leaves both the settings and the map.

The [MCP tools](../mcp-write-tools/) `pause_check` and `resume_check` do the same. A pause set by a triage run needs an end at most 30 days ahead.

### The "Check down" rule

New installs get a seeded rule "Check down": a warning on `probe/*/up` of every node. It is switched off. Switch it on under Rules to page for failing `http` and `tls` checks. An install that already had rules does not get it; write the rule yourself if you want it.

Its key matches every probe check, so it also raises for `tcp`, map and group checks. A check that decides the availability (`tcp` and map checks by default) of a `host` or `vm` node already pages through "Machine unreachable", so with "Check down" on its failure raises a second issue. "Machine unreachable" does not select a `network` node, so a group on one is paged by "Check down" or a rule of your own.

A check that no enabled rule covers shows "No rule pages for this check", with an "Add a rule" link for administrators.

## Probes from the map

Switch on `probes.from_map` in Settings > Probes and set `probes.from_map_port` (default `22`).

Every map node with an address and without the tag `probe:none` gets a TCP check on `from_map_port`. The map is re-read on every tick, so a node added on the Map screen is probed without a settings change. A node with an explicit check is left out of map probes.

## Availability

A node is offline when none of its availability-deciding checks is up and at least one is down. `tcp` checks decide by default; `http` and `tls` do not, so a failing web page does not mark its host offline. Set `affects_node: true` on a check to change that.

The probe sets the node's availability through the same state as the other sources, so the "Machine unreachable" rule and root-cause folding work for probed nodes. A probe writes online only for a node it set offline itself, so a host that another source reports offline stays offline. Probe results move the node's last-seen time, so a host that answers on port 22 but whose agent died shows as up with stale items.

## Group nodes

A network node, such as a VPN tunnel, has no host to probe. Derive its state from its members:

Add a group in Settings > Probes with the network node (for example `offsite`), `min_down` (`2`) and, optionally, `members` (for example `host4`, `host5`, `host6`).

The group node is offline when at least `min_down` members are offline by their own probes. Members default to the nodes tagged `group:offsite`. The group node gets the items `probe/group/up` and `probe/group/down_members`.

A group node can also have a direct check, for example a TCP check on an address inside the tunnel. It is offline when either the group rule or the direct check says so.
