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

Add checks in Settings > Probes. A check has an `id`, a `node`, a `type` (`tcp`, `http` or `tls`) and a `target`. Examples: an `http` check `web` on `host2` with target `https://files.example.com/status`, `expect_status` `200` and `keyword` `"installed":true`; a `tls` check `cert-web` on `host2` with target `files.example.com:443`; a `tcp` check `db` on `host3` with target `192.0.2.30:5432`. The fields are listed in [Configuration](../configuration/#probes).

`id` must be unique per node and contain no spaces or slashes. A check whose node is not on the map does not run. Probes never create nodes.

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
