---
title: Storage
description: GET /api/storage, the layout payload, the derived items and the seeded rules.
---

What the disk layout view reads and serves: the block device topology a `server-status` agent (v1.5.0 or later) publishes on the `panopticon/storage` topic, joined with the disk health scores, array and pool items and filesystem usage Panopticon already holds. The latest layout of each host is kept in memory and in SQLite (migration 0027, table `storage_layouts`, one row per node). Panopticon reads it and shows it; it is a view of the host's own report, never a source of truth for what the host should have.

A host with an agent but no layout yet is listed with `reported: false`; the host (`GET /api/storage/{node}` and `?detail=1`) then carries its physical disks in `disks` (the `GET /api/disks` rows) so the screen has something to show. Every host also carries `virtualDisks`, its virtual disks (the `GET /api/disks` rows with `"virtual": true`, which have no score or SMART fields); it is left out when there are none. The counts are `diskCount`, `stackCount` and `mountCount`, so they do not clash with the host's `disks` and `stacks` lists.

## GET /api/storage

One summary per host that has a layout or an agent, in a stable order (guests after their hypervisor). An empty list when no layout tracker is wired. `?detail=1` returns the full hosts (the `GET /api/storage/{node}` shape) in the same order, so the screen can filter them without a request per host.

```json
[{
  "node": "host1", "name": "host1", "kind": "host", "state": "up",
  "reported": true, "asOf": "2026-12-10T10:00:00Z", "complete": true,
  "diskCount": 5, "stackCount": 4, "mountCount": 6, "worstScore": 92, "attention": 1
}]
```

`state` is the node state as `GET /api/hosts` gives it. `parent` (the hypervisor) is left out for a host with none. `asOf` is the payload's `at` (clamped to one minute ahead of now) and moves on every arrival, also when the layout is unchanged; it is left out until a payload arrived. `complete` is false when the newest payload is incomplete, and `error` then carries its message. `diskCount` counts distinct physical disks, `virtualDiskCount` the virtual ones (left out when there are none; a virtual disk is a disk row marked `virtual`, see below), `stackCount` the stacks without network mounts, `mountCount` the mounts of the payload (the host's own `stacks` and `disks` are lists, see below), `worstScore` the lowest health score of the host's disks (left out when none has one) and `attention` the stacks that need attention.

## GET /api/storage/{node}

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

## Derived items and issues

Each layout writes items on the host node with source `disklayout`, so the rules engine treats them like any other:

| Item | Type | Meaning |
|---|---|---|
| `disk-<slug>/zfs_device_errors` | number | READ + WRITE + CKSUM summed over the disk's pool devices; 0 while the pool is not `ONLINE` |
| `disk-<slug>/md_member_faulty` | bool | the disk's partition is a faulty member of an md array that still reads clean (a spare took over); false while the array is `degraded` |
| `raid-<md>/array_member_left` | bool | a member left the array and is not back in a complete report |
| `pool-<pool>/<vdev>/array_member_left` | bool | the same for a ZFS vdev; a pool of plain-disk vdevs uses `pool-<pool>/array_member_left` |

Items carry the attribute `{"title": "<text without the host>"}`, and an issue title is the host's name plus that text: "host1 Disk sdd: 12 ZFS errors (tank mirror-0)", "host1 md0: sdb1 faulty, array clean on spare", "host1 tank mirror-0: sdd1 left the pool", "host1 md0: sdb1 left the array". A derived item follows its host's freshness: it goes stale when the host does. While an array or pool is degraded (md `degraded`, pool state other than `ONLINE`) its three items read 0 or false, because the state items already raise an issue.

`array_member_left` compares members by a stable key (the disk's component plus the partition suffix), so a member that came back as `sdc` after being `sdb` is not left. The left members are stored in `members_left` of the `storage_layouts` row, so a restart between the report that drops a member and the next one forgets nothing. An incomplete payload never raises or resolves it. It resolves when the member is back in a complete report, or 24 hours after its issue was acknowledged (opening its page or taking a decision on it acknowledges it); the release is per member and applies to those that left before the acknowledgement.

Rules seeded once per database, also into one seeded before they existed (meta key `rules_seeded_storage`; a deleted one is not recreated). All are warning, enabled, with no kind filter (agent nodes may be `host`, `vm` or `container`), raise and clear immediately (`0s`):

| Rule | Selector | Raise, clear |
|---|---|---|
| ZFS device errors | `disk-*/zfs_device_errors` | `[VALUE] > 0`, `[VALUE] == 0` |
| md member faulty | `disk-*/md_member_faulty` | `[VALUE] == 1`, `[VALUE] == 0` |
| Array member left | `*/array_member_left` | `[VALUE] == 1`, `[VALUE] == 0` |

A ZFS device error issue is open while READ + WRITE + CKSUM is above 0 and closes after `zpool clear`.

## Holds on GET /api/disks

Each row of [GET /api/disks](../disks/#get-apidisks) gains `holds` and `chains`. `chains` lists everything the disk holds, one chain for each array or pool it is part of, found by walking up from the disk through its partitions, arrays, vdevs, encryption and LVM layers to the mounts: `{array, level, component, layers, mounts, stateLevel, passed}`. `array` and `level` are the md name and level ("md0", "raid1") or the pool and vdev ("tank", "mirror-0"); `component` is the array's or pool's item component ("raid-md0", "pool-tank"); `layers` are "encrypted" and "lvm <name>" from the bottom up; `usage` is the chain's one usage figure, `{mount, usedPct, totalBytes, freeBytes}` (a pool chain: the pool's `pool_capacity` as `usedPct`, no `mount`; any other chain: the filesystem with the largest total), and `mountUsage` lists the same for every mounted filesystem of the chain that has one. `usedPct` is the item `fs_usage/<mount slug>`, `totalBytes` is `fs_total_bytes/<mount slug>` (a pool: the size of the pool device in the storage payload) and `freeBytes` is `totalBytes` times (100 minus `usedPct`) divided by 100; the agent has no free-bytes item. A mount whose slug is shared with another mount (and is not `/`) has no figure, and a figure with no total has no `totalBytes` or `freeBytes`. `mounts` are the mount points at the top of the chain (a chain of several logical volumes lists them all; a zfs pool lists its mounted datasets); `stateLevel` is the level of the array's own row (`ok`, `warning`, `critical`); `passed` names the guest a disk is passed through to. A disk or partition mounted directly has a chain with no `array`; a disk in two arrays has two chains; a disk with nothing mounted has one chain with no mounts. `holds` is a short text built from the same chains, at most 60 characters: "md0 raid1 /, md7 raid1 /mnt/data", "tank mirror-0 /tank/media", "passed through to vm101", "/boot /data" or "not mounted" (three or more mounts read "3 mounts"). Both are left out when the disk is in no layout, and also when the chains of one request pass their cap (about 16 MB of strings per host, 64 MB over all hosts) or a crafted layout stops the walk; Panopticon then logs "storage layout chains cut short by the walk limit", at most once per host every 10 min. The disks card shows `holds` in a Holds column (setting `holds`), and the issue page of a disk, array, pool or filesystem item shows the stack the item belongs to.
