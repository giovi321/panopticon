---
title: Disks
description: The disk health score item, its formula, the default rule, GET /api/disks and the retirement endpoints.
---

Every physical disk that a server-status agent reports (component `disk-<serial slug>` on the host node) gets a health score. The agent's items are `disk-<slug>/<leaf>` with the leaves `disk_health` (bool, true means the SMART overall status failed), `disk_temperature` (°C), `disk_power_on_hours`, `disk_power_cycles`, `disk_reallocated_sectors`, `disk_pending_sectors`, `disk_offline_uncorrectable`, `disk_crc_errors`, `disk_percentage_used`, `disk_available_spare`, `disk_media_errors`, `disk_unsafe_shutdowns`, `disk_data_written`, `disk_model`, `disk_serial`, `disk_firmware`, `disk_capacity`, `disk_rotation` (`SSD` or `<n> rpm`) and, from agent 1.4.0, `disk_self_test_status` (`passed`, `failed`, `aborted`, `in progress`, `none`), `disk_self_test_type`, `disk_self_test_power_on_hours` and `disk_self_test_age_hours`. Items an agent or a disk does not have are absent.

## Score item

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

## Default rule

Seeded once per database, also into a database seeded before it existed, without touching other rules (meta key `rules_seeded_disks`; a deleted one is not recreated):

| Rule | Selector | Raise, clear | Default |
|---|---|---|---|
| Disk health low | kind `host`, `disk-*/disk_health_score` | `< 60` for 5 min, `>= 60` for 5 min, warning; worse `< 30` for 5 min, critical | on |

## GET /api/disks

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
  "seen": "2026-12-09T10:00:00Z", "scoreItem": "disk-zr5def34/disk_health_score",
  "smartTests": true, "label": "ZR5DEF34 (sdc)"
}]
```

`name` is the agent's name for the disk. `failed`, the temperature, wear, spare and capacity fields are null when the agent does not report them, and `selfTest` is null for an agent without the self-test items. `hostState` is the node state of the host (`up`, `down`, `stale`, `unknown`). `seen` is the newest time an item of the disk arrived.

A row also carries `smartTests` (boolean, camelCase): true when the host's agent reports the `smart-tests` feature, so a client knows whether it can ask for a test without reading `GET /api/smart/hosts`. With SMART diagnostics on, a row also carries `verdict` (the verdict of the newest finished review: `healthy`, `watch`, `replace_soon` or `replace_now`), `verdict_at` (when that review finished) and `last_test` (`{"type", "result", "at"}`, the newest self-test whatever its result). Each is left out when there is none, for example `"verdict": "watch", "verdict_at": "2026-12-12T03:10:00Z", "last_test": {"type": "long", "result": "passed", "at": "2026-12-12T02:58:00Z"}`.

`label` names the disk serial first, `"ZR5DEF34 (sdc)"`, or the device alone without a serial. `silent` is true when the host is up but the disk has sent nothing for longer than the host's stale time; `label` then reads `"ZR5DEF34 (was sdc)"`, since the device name may already belong to another disk. `replaces` lists the retired disks this one was named as the replacement of, newest first: `[{"component": "disk-zr5abc12", "serial": "ZR5ABC12", "device": "sdf", "retiredAt": "2026-12-20T09:00:00Z"}]`; it is left out when there are none.

With a storage layout, a row also carries `holds` and `chains`, see [Holds on GET /api/disks](../storage/#holds-on-get-apidisks).

## POST /api/disks/{component}/retire

Marks a disk removed. Admin only. The body is optional: `{"replacedBy": "disk-zr5xyz90", "note": "swapped in bay 3"}`; `replacedBy` is the component of another disk of the same host, and `note` is at most 500 characters. A component that is on more than one host also needs `"host": "<node id>"`.

What it does:

- the disk's items, the agent's and the derived ones (score, SMART verdict, test overdue, storage layout items), leave the state and the database at once, as the 48 h silence rule would retire them
- each of its issues that is open, snoozed or ignored gets the comment "Disk removed by alex; replaced by ZR5XYZ90" (plus the note) by the caller and then recovers ("Recovered: disk removed"), so the channels route it as any other recovery
- the retirement is stored: component, serial, device and model, host, when, who, the replacement (component, serial and device as they were) and the note

The answer is `{"retirement": {...}, "resolvedIssues": [12], "removedItems": 18}`. `404` for a component no host reports; `409` when the disk already has a retirement in force; `400` for a bad body, a `replacedBy` that is the disk itself or not a disk of the host, or a component on several hosts without `host`; `503` when the service is off.

The broker may replay retained values of the removed disk after a reconnect or a restart. Those values (they carry no time) are dropped again, every minute, and so are derived items written again for the disk; an issue raised on them in between resolves with the same note, by `core`. A disk that really reports again, with an agent value newer than its last report before the retirement (`lastSeen` in the record), ends the retirement: the record gets `returnedAt` and the disk comes back as a normal disk, its items starting from the new values (its SMART verdict comes back from its latest stored review).

## GET /api/disks/retired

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
