---
title: Proxmox VE
description: Proxmox nodes, virtual machines and containers as nodes on the map, read with a PVEAuditor API token. The token, the ids, the items and what happens when a node is offline.
---

Panopticon reads a Proxmox cluster through its API and puts the PVE nodes, the virtual machines and the containers on the map, each guest running on its PVE node, with their status and load as items. It never writes to Proxmox.

## Create the token

1. In Proxmox, Datacenter > Permissions > Users > Add: a user such as `panopticon` in realm `pve`, with no password
2. Datacenter > Permissions > API Tokens > Add: user `panopticon@pve`, token id `monitor`. Leave "Privilege Separation" on. Copy the secret; Proxmox shows it once
3. Datacenter > Permissions > Add > API Token Permission: path `/`, token `panopticon@pve!monitor`, role `PVEAuditor`, Propagate on

The role is needed on the token. With privilege separation on, giving it to the user alone leaves the token with no rights: the cluster list then comes back empty, and Test connection says so. `PVEAuditor` is read-only.

4. On the Panopticon host, put the secret in the environment under a name that starts with `PANOPTICON_INT_`, for example `PANOPTICON_INT_PVE_TOKEN`, or in a file in `secrets_dir/integrations/`, for example `pve_token`. Or open the integration form and use "Paste key" next to the field, which stores the key in `secrets_dir/integrations/` for you

## Add the integration

Settings > Integrations > Add integration > Proxmox VE. Fill in the address of any cluster node (`https://198.51.100.10:8006`), the token id (`panopticon@pve!monitor`) and the secret reference. Test connection reports the version and how many nodes, virtual machines and containers it sees, or what is wrong: a refused token, a missing role, an untrusted certificate.

Proxmox ships a self-signed certificate. Either set a CA certificate (a PEM file in `secrets_dir/integrations`), or pin the SHA-256 fingerprint of the node's certificate (Node > System > Certificates), or, last, switch verification off, which the list shows as a warning.

## What shows up

| Proxmox | Ext id | Kind | Node id |
|---|---|---|---|
| node | `node/<name>` | host | from the name |
| qemu guest | `qemu/<vmid>` | vm | from the name |
| lxc guest | `lxc/<vmid>` | lxc | from the name |

The vmid stays the same when a guest migrates or is renamed, so a guest keeps its node and its history. When it migrates, its `runs_on` link moves to the new PVE node; a link you drew yourself is left alone. Templates are skipped unless "Include templates" is on. "Ignore guests" skips guests by name or vmid, with wildcards (`debian-*`, `9*`): they get no node and no items, and one that was known is treated as gone. Write a vmid as text.

A guest named like a node already on the map (the agent's host `wren`) is proposed as the same node, and waits in the inbox for you to accept it. Where two guests, or a guest and a PVE node, share a name, the guest's node id becomes `<pve node>.<name>`, lower case, with a short hash added when that is taken too.

Items on a guest: `pve/status`, `pve/running`, `pve/cpu_pct`, `pve/mem_pct`, `pve/uptime`, `pve/lock`, `pve/ha_state`, and `pve/disk_pct` (a qemu guest reports no disk usage without the guest agent, so it reads 0). On a PVE node: status, online, cpu, memory, disk, uptime, `pve/quorate`, and with storage on, `pve/storage/<id>/used_pct` and `pve/storage/<id>/active`. A second or later Proxmox instance writes `pve/<instance id>/...` instead of `pve/...`.

A running guest is up. A stopped guest that does not start on boot (the `onboot` option is unset or 0) is switched off on purpose: it reads "off", not down, so "Machine unreachable" does not open an issue and the guest has no stack light lamp. A stopped guest with `onboot` set to 1 is down. Panopticon reads `onboot` from the guest's config, which the `PVEAuditor` role allows, on the first poll that sees the guest stopped and then every 10 minutes at most. If the config cannot be read, the last known value stays; with none known the guest reads down and one warning is logged. This is the lowest availability rank: the agent and the probes win when they report the node.

## When a node does not answer

A guest on a PVE node that is offline, or in state `unknown`, writes no items and no availability, so its items go stale instead of reading stopped. While any PVE node is offline the guest list may be incomplete, so nothing is declared gone and the instance shows degraded with the node's name. Once every node answers, a guest that is no longer listed is gone, and its node is forgotten after 7 days unless you edited it on the map.

## Settings

The common settings apply: poll interval (60 s), "New objects" (add to the map), "Name or address match" (bind, except to nodes you drew), forget time, health node and extra networks. Proxmox usually sits on the private ranges, which are allowed by default.
