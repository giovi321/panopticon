---
title: Storage
description: The Storage screen, the Storage card and the issues the disk layout raises.
---

The Storage screen (`#/storage`, the tab between Map and Rules) shows the block devices of every machine that reports them: arrays, pools, volume groups and lone disks, with the partitions, datasets and mount points built on them. The data comes from the layout a [server-status](../../admin-guide/mqtt/) agent (v1.5.0 or later) publishes. Panopticon shows what the host reports; it does not know what the host should have.

![The Storage screen: one sheet per machine with pools, arrays, disks and mounts](/panopticon/screenshots/storage.png)

## The screen

Each machine is a sheet with its name, a summary ("5 disks · 4 stacks · 6 mounts"; a machine with virtual disks adds them as a separate count, such as "1 virtual disk · 1 stack · 2 mounts"), its state and the time of its last report. A stack is one group of devices built on each other, headed by an md array, a ZFS pool, an LVM volume group, an encrypted device or a bare disk, drawn as an indented tree.

| Column | Meaning |
|---|---|
| Device | Name of the device. Under a disk, a strip shows its partitions by size |
| Type | disk, partition, md, zpool, vdev, dataset, zvol, volume group, logical volume and so on, as a word |
| Size | Decimal units (1 TB is 10^12 bytes) |
| Used | Percentage with a meter; a ZFS error count replaces it when above zero |
| Health | The disk's health score (0 to 100) and the state word of the array or pool |
| Mounted at | Mount points, and links to the guest or the remote dataset behind a device |

Colours follow levels the server sets: a score is ochre below 60 and red below 30, a degraded array or pool is ochre, a failed one red, usage is ochre from 90 %.

- Order: machines that are down come first, then those with something to look at, then the rest. A guest follows its hypervisor
- Folding: when a machine has more than three stacks, a healthy stack folds to two lines. A stack that needs attention stays open, and so does every stack while the filter is set
- Filter: the search field matches device names, disks, serials, models and mount points. Matching rows are marked
- Passed-through disks: a disk passed through to a VM shows in full under the VM and as a one-line reference under the hypervisor
- Links: a zvol, dataset or logical volume named after a Proxmox guest (`vm-101-disk-0`) links to that guest. A network mount links to the machine and dataset it comes from
- Older agents: a machine whose agent does not report a layout shows its physical disks as a flat list and says it needs server-status v1.5 or later
- Incomplete reports: when the newest report is incomplete, the sheet shows the error and "Showing the last full report from ...", and fills the missing parts from the last complete report
- Pseudo mounts that older agents report (pmxcfs, nfsd, lxcfs and similar) are dropped and not counted

`#/storage/<node>` opens one machine, and `#/storage/<node>/<component>` also marks the rows of one component.

### Virtual disks

A VM's disks as the guest sees them (QEMU, virtio, VMware, VirtualBox, Hyper-V, Xen and cloud disks) are not hardware. In the stacks they are disk rows with a "virtual" tag, with no health score, temperature, verdict or SMART tests, and they do not count in the machine's disk count. A virtual disk the stacks do not show is listed in a "Virtual disks" group under them, with name, model and size. The arrays, volumes and mounts on top of them show as usual. A disk passed through to the VM keeps its own model and serial and stays a physical drive.

### Physical drives only

The switch next to the filter lists only real hardware, one flat list per machine with the columns Drive, Model, Serial, Size, Health, Temp and Holds. A VM's virtual disks are left out (they are always shown under "Virtual disks" in the normal view), and a passed-through disk shows once, under its VM. A machine with no physical drives is one line, such as "name: no physical drives, 3 virtual disks". The switch is remembered per browser.

A drive is named by its serial first, with the device in brackets: `ZR5XYZ90 (sdf)`. Device names move between disks when one is swapped, the serial does not. A drive that has gone silent while its machine still reports reads `ZR5ABC12 (was sdf)`. The filter still finds a drive by its device name.

### Disk removed

When you take a disk out, its items would otherwise stay until it has been silent for 48 hours, with its old device name and health. To retire it at once, open the drive's block (the arrow in front of its name) and choose Disk removed. This is for administrators; a viewer does not see the button.

- Replaced by: pick the disk that took its place from the machine's other disks, listed by serial, model and size, or leave No replacement
- Note: optional, at most 500 characters
- Continue shows what will happen; Mark ... removed does it. For a disk that still reports, the confirmation warns that its next report brings it back

The disk's items leave Panopticon, and each of its open or snoozed issues gets the note "Disk removed by you; replaced by ZR5XYZ90" and recovers. The replacement's block then says "Replaces ZR5ABC12 (retired 2026-12-20)", and the machine's sheet lists the retired drive under "1 retired drive" with the date, who retired it and "Replaced by ZR5XYZ90 (sdf)".

If a retired disk reports again, for example because it went back in, it comes back as a normal disk: its new values start fresh and it leaves the retired list. Values the MQTT broker replays from before the removal do not bring it back.

## The Storage card

The `storage` dashboard card shows one host's layout as compact stacks, or, with no host set, one summary row per machine, troubled machines first. Settings: `title` and `host`. See [Status dashboard](../../api-reference/dashboard/).

The [Disks card](../disks/) shows what each disk holds (its array, pool or mount point) in a Holds column and links each row to the disk on this screen. A node panel on the [map](../map/) has one Storage line with the disk and stack counts, and an issue on a disk, array, pool or filesystem item shows its stack in a Storage panel on the issue page.

## Issues from the layout

Three rules are seeded, all warning and enabled; you can edit, mute or delete them.

| Rule | Opens when |
|---|---|
| ZFS device errors | READ + WRITE + CKSUM of a pool device is above 0; closes after `zpool clear` |
| md member faulty | A partition is a faulty member of an md array that still reads clean because a spare took over |
| Array member left | A member left its md array or ZFS vdev and is not back in a complete report. Closes when the member returns, or 24 hours after you open or decide on the issue |

While an array or pool is degraded these three stay quiet, because the state items already raise an issue. An incomplete report never opens or closes them. The items behind them are in the [API reference](../../api-reference/storage/).
