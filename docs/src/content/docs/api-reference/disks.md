---
title: Disks
description: The disk health score item, its formula, the default rule and GET /api/disks.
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
  "seen": "2026-12-09T10:00:00Z", "scoreItem": "disk-zr5def34/disk_health_score"
}]
```

`name` is the agent's name for the disk. `failed`, the temperature, wear, spare and capacity fields are null when the agent does not report them, and `selfTest` is null for an agent without the self-test items. `hostState` is the node state of the host (`up`, `down`, `stale`, `unknown`). `seen` is the newest time an item of the disk arrived.
