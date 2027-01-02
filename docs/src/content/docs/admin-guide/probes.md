---
title: Probes
description: Panopticon's own TCP, HTTP, certificate and DNS checks, map probes and group nodes.
---

Panopticon runs its own checks from the host it runs on. They tell you whether a host answers at all, which matters when its agent is dead, whether a web service answers and its certificate is valid, and whether a DNS name resolves as it should.

## No ICMP

The container runs as a non-root user without `NET_RAW`, so there is no ping. Reachability is a TCP connect, to port 22 unless you say otherwise. A host that answers neither SSH nor a configured port counts as down.

## Check types

| Type | Target | Up when | Items |
|---|---|---|---|
| `tcp` | `host[:port]`, port 22 by default | The connection opens within the timeout | `up`, `latency_ms` |
| `http` | `http://` or `https://` URL | The status equals `expect_status` (default 200), `keyword`, if set, appears in the first 1 MiB of the body, and the [JSON field](#json-field), if set, passes | `up`, `latency_ms`, `json_value` |
| `tls` | `host[:port]` (443 by default) or an `https://` URL | The handshake succeeds | `up`, `latency_ms`, `cert_days` |
| `dns` | A name; `_service._proto.name` for SRV; an address for PTR | The lookup returns records, and every value of `expect` is among them | `up`, `latency_ms` |

The certificate chain is verified unless `insecure: true`. An expired certificate still reports its days, as a negative number.

Items are written on the check's node with the source `probe`:

- `probe/<id>/up`, a yes/no value after the `down_after` and `back_after` thresholds; absent until the state is known
- `probe/<id>/latency_ms`
- `probe/<id>/cert_days`, for tls checks
- `probe/<id>/json_value`, for http checks with a `json_path` that names a number

A reading that stops being a number is removed, not kept at its last value: `cert_days` when a tls check gets an answer without a certificate, `json_value` when the body is read and the field is not a number or is missing. A run that reaches nothing, or an http run with the wrong status, keeps the last value; `up` shows that outage.

Write rules on them like on any item. For certificate expiry:

```json
{"name": "Certificate expiry", "selector": {"node": "*", "key": "probe/*/cert_days"},
 "raise": "[VALUE] < 14", "raiseFor": "0s", "clear": "[VALUE] > 21", "clearFor": "0s",
 "worse": "[VALUE] < 3", "severity": "warning", "enabled": true}
```

## DNS checks

`record` is `A` (default), `AAAA`, `CNAME`, `MX`, `TXT`, `NS`, `SRV` or `PTR`. `resolver` is the server to ask, as `host[:port]` with port 53 by default; empty means the resolver of the container. Names are looked up as absolute names, so the search list of the container does not apply.

Every value of `expect` must be in the answer; other values in the answer are allowed. Values are compared in one spelling: addresses as parsed, names in lower case without the trailing dot, an MX value as its host and an SRV value as `host:port`. TXT values are compared as they are. With no `expect`, at least one record is enough. A `CNAME` check on a name that has addresses and no alias fails with `empty answer`.

A failed check reads `no such name`, `empty answer`, `missing <value> in the answer`, or the error of the resolver. With the resolver of the container, a name that has no record of the type can read `no such name`.

The hosts file of the container still answers `A`, `AAAA` and `PTR` lookups before a set `resolver` is asked.

For example, a check `dns-files` on `host1` with target `files.example.org`, `resolver` `192.0.2.53` and `expect` `192.0.2.30`.

## JSON field

An `http` check can read one field of a JSON body. `json_path` names it: keys joined by dots, `[n]` for an array element (from 0), and `\.` for a dot inside a key, as in `checks.db.ok`, `items[0].state` or `[2]`.

`json_expect` is compared as text:

- A string is taken as it is
- A number is written in its shortest form, so `1.0` reads `1` and `1e3` reads `1000`. A number in `json_expect` is read the same way
- A large integer that would lose digits, and a number longer than 40 characters, stay as written
- `true`, `false` and `null` are those words
- An object or an array is compact JSON

With no `json_expect`, the path only has to exist. The status is checked first; then `keyword` and the JSON field must both pass. A body over 1 MiB fails with `body over 1 MiB`. The other errors are `body is not JSON`, `path a.b not found` and, for a wrong value, `value false, expected true`.

When the field is a number, the check writes it as `probe/<id>/json_value`, named `<id> JSON value`, also when the comparison fails. When a later run reads the body and the field is no longer a number, the item is removed.

## Checks that must not answer

Set `expect_failure: true` on a check of any type to make it healthy only while the target does not answer, for example a port that must stay closed. `up` then means healthy. Every run falls in one of three classes:

| Class | When | Check |
|---|---|---|
| No answer | Connection refused, timeout, no route, reset or close before any reply, a TLS handshake cut off or closed with no reply, a DNS lookup with `no such name` or `empty answer` | Healthy |
| Answered | A `tcp` check's connection opens, any HTTP response, a completed TLS handshake, a certificate the probe does not trust, a TLS alert or a reply that is not TLS, a TLS handshake that fails after the server sent data (such as a server that offers TLS 1.0 only), a DNS answer with records | Unhealthy, with an error such as `answered: connection opened`, `answered: HTTP 200`, `answered: TLS handshake` or `answered: 2 records` |
| Cannot tell | The name of the target does not resolve or the lookup stalls, an invalid URL or target, the DNS resolver fails, a failure Panopticon does not recognise, such as a TLS handshake that fails that way before the target sent anything | Unhealthy, with an error that starts `cannot tell:` |

For `http` and `tls` checks, a connection that opens and then closes or stays silent is no answer. To prove a port is closed, use a `tcp` check.

A run that cannot tell is unhealthy. For a `tcp`, `http` or `tls` check, a target name that does not resolve therefore never reads as closed.

A `dns` check is different: `no such name` and `empty answer` are no answer, so a flagged `dns` check with a misspelt name reads healthy. Before you set `expect_failure`, run a test without it: a name that is spelt right and has records passes and lists them.

A timeout or a missing route counts as no answer whatever the cause, so a healthy result also appears while the whole host is down or cut off. Pair the check with a normal one on the same host.

`expect_failure` cannot be combined with `affects_node: true`, and such a check never decides the availability of its node. Turning the flag on or off resets the state of the check to unknown.

The Checks screen marks these checks "must not answer". A test run shows both the raw outcome and whether it counts as healthy.

A probe that runs inside your network cannot test what is exposed to the internet. A request to your public address from inside goes through the router (hairpin NAT) and says nothing about what a host outside sees.

## Timing

Set these in Settings > Probes: `interval` (default `60s`, at least `5s`), `timeout` (`5s`), `down_after` (`2`, consecutive failures before down), `back_after` (`2`, consecutive successes before up) and `concurrency` (`16`).

Each check can override any of the four. The first run of each check is delayed by a random part of its interval, so checks do not all fire at once.

## Explicit checks

Add, test, edit and delete checks on the [Checks screen](#checks-screen). Settings > Probes keeps the defaults, `from_map` and the groups. A check has an `id`, a `node`, a `type` (`tcp`, `http`, `tls` or `dns`) and a `target`. Examples: an `http` check `web` on `host2` with target `https://files.example.org/status`, `expect_status` `200`, `json_path` `installed` and `json_expect` `true`; a `tls` check `cert-web` on `host2` with target `files.example.org:443`; a `tcp` check `db` on `host1` with target `192.0.2.30:5432`. The fields are listed in [Configuration](../configuration/#probes).

`id` must be unique per node and contain no spaces or slashes. A check whose node is not on the map does not run. Probes never create nodes.

## Checks screen

The Checks tab (`#/checks`) lists every check, the explicit ones and those made from the map; [Folders and filters](../../user-guide/folders-and-filters/) describes how to group and narrow the list. It reads the list again every 10 s. Viewers see everything; only administrators add, edit, delete, test, pause and resume.

### List

Each row shows the state, id and node name in one cell, then type, target, beat strip, uptime over 24 h and 30 d, and the latency of the last result; a narrow list drops columns. Down checks come first, then unknown, up and paused. Search, the state and origin chips, and the Node, Type and Folder pickers are described in [Folders and filters](../../user-guide/folders-and-filters/).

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

"New check" opens a form with the fields of a `probes.checks` row, and "Edit" does the same for an existing check. The form shows the fields that apply to the chosen type; "Skip certificate check" is there for `http` and `tls` only. Expected DNS answers go one per line. The Folder field files the check (see [Folders and filters](../../user-guide/folders-and-filters/)); a new check starts in the folder the list is narrowed to. The node and id of a saved check cannot be changed. A check set in the environment is read only. A map check cannot be edited: change its node on the map or `from_map` in Settings > Probes. "Delete", at the foot of the edit form, removes a saved check after you confirm. A check set in the environment has no "Delete": remove it there. A map check has none either: it goes when its node loses its address or gets the tag `probe:none`, when the node gets an explicit check, or when `from_map` is switched off.

A saved check that Panopticon refuses to load, because a field is not valid, does not run and is not in the list. Administrators see such checks in a "Not used" list above it, each with the reason and with "Edit" and "Remove".

"Test" runs the form as it stands, once, and shows the outcome: passed or failed with the reason, the latency, for `http` the status, the start of the body and the value at `json_path`, for `tls` the certificate, and for `dns` the answers. It stores nothing, writes no item and raises no issue. The timeout of a test is capped at 30 s, and each user can run one test at a time and 10 a minute. A check can be saved after a failed test, for example when the target is down on purpose.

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

A node is offline when none of its availability-deciding checks is up and at least one is down. `tcp` checks decide by default; `http`, `tls`, `dns` and checks with `expect_failure` do not, so a failing web page does not mark its host offline. Set `affects_node: true` on a check to change that, except with `expect_failure`.

The probe sets the node's availability through the same state as the other sources, so the "Machine unreachable" rule and root-cause folding work for probed nodes. A probe writes online only for a node it set offline itself, so a host that another source reports offline stays offline. Probe results move the node's last-seen time, so a host that answers on port 22 but whose agent died shows as up with stale items.

## Group nodes

A network node, such as a VPN tunnel, has no host to probe. Derive its state from its members:

Add a group in Settings > Probes with the network node (for example `offsite`), `min_down` (`2`) and, optionally, `members` (for example `host4`, `host5`, `host6`).

The group node is offline when at least `min_down` members are offline by their own probes. Members default to the nodes tagged `group:offsite`. The group node gets the items `probe/group/up` and `probe/group/down_members`.

A group node can also have a direct check, for example a TCP check on an address inside the tunnel. It is offline when either the group rule or the direct check says so.
