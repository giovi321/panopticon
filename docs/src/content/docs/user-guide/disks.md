---
title: Disks
description: The disk health score, the Disks card on the Status screen and the "Disk health low" rule.
---

Every physical disk that a host's server-status agent reports with SMART data gets a health score from 0 to 100. The disks of a virtual machine as the guest sees them (QEMU, virtio, VMware, VirtualBox, Hyper-V, Xen and cloud disks) are not physical: they get no score, no SMART review and no self-test, and the Storage screen lists them apart. The score is an item like any other, `disk-<slug>/disk_health_score` on the host, so a rule, a gauge or a chart can use it. Agents from 1.4.0 also report the latest self-test, which the score and the card use; older agents work without it and the card shows a dash.

## The Disks card

Add it with Add card on a dashboard you edited. It lists one row per disk, worst first.

| Column | Meaning |
|---|---|
| Disk | Name and model of the disk; the name links to the disk on the [Storage screen](../storage/). The marker in front is the state of the host. Under the name, in ochre, what took points off the score, with the points |
| Holds | What the disk is used for: its array, pool or mount point, or "not mounted". Shown while the card setting Holds is on (the default) |
| Host | The host the disk sits in, linked to the map (left out when the card is limited to one host) |
| Health | The score. Ink from 60, ochre below 60, red below 30, with a small meter under the figure |
| Temp | Ochre or red when too warm for the kind of disk: an SSD from 70 and 80 degrees, a spinning disk from 45 and 55 |
| Power on | Time powered on, as "36 h", "212 d" or "3 y 40 d" |
| Wear | SSD wear, the percentage of the rated writes used. Ochre from 80. A dash for a spinning disk |
| Self-test | Result and age of the latest self-test. Ochre when it is older than 30 days or never ran, red when it failed |

The card setting Host limits it to one host, and Holds switches the Holds column off. On a phone each row keeps the disk and its score; host, temperature and power-on time sit under the name.

## What lowers the score

The score starts at 100. Pending and offline uncorrectable sectors cost the most (20 for the first, 2 for each further one, at most 45), then media errors, reallocated sectors, SSD wear, a falling spare, heat, CRC errors (small, because a bad cable causes them) and a self-test older than 30 days. A failed SMART status caps the score at 5 and a failed self-test at 10. The exact table is in the [API reference](../../api-reference/disks/).

## The rule

"Disk health low" is seeded on. It raises a warning when a disk's score is below 60 for 5 minutes, turns critical below 30, and closes at 60 or more. It is seeded once; you can edit, mute or delete it on the Rules screen, and a deleted rule is not created again.

Issue titles name a disk by its serial first, "host1 Disk ZR5XYZ90 (sdf) health score at 42", so a title still points at the right disk after a swap gives its device name to another one. An open issue keeps the title it was raised with until it gets worse, when the title is built again.

## SMART review rules

The agent's SMART reviews (see [SMART tests on the Storage screen](../storage/#smart-tests)) write items on the host: `disk-<slug>/smart_verdict` (0 healthy, 1 watch, 2 replace soon, 3 replace now, -1 when the review failed), `disk-<slug>/smart_test_overdue`, `smart-tests/runner_failed` and, on an array, `smart_group_at_risk`. Five rules are seeded on them, all on and with triage off, because the review is already the analysis:

| Rule | Opens when |
|---|---|
| SMART replace verdict | The verdict is replace soon (warning) or replace now (critical); closes when a later review gives a lower verdict |
| SMART review failed | The latest review failed |
| SMART test overdue | The drive's scheduled self-test is overdue for 1 hour |
| SMART test runner failed | The agent's test runner failed for 5 minutes |
| SMART redundancy at risk | Critical: as many members of an md array (raid1, raid5, raid6) or ZFS vdev (mirror, raidz1 to raidz3) as it can lose have a verdict of replace soon or worse, or are failing |

The exact selectors are in [API.md](https://github.com/giovi321/panopticon/blob/main/docs/API.md#default-rule).

## A removed disk

The items of a disk that was taken out are retired once it has been silent for 48 hours while its host reports other disks; that closes its issues. To do it at once, use Disk removed on the [Storage screen](../storage/#disk-removed), which also records the disk that replaced it. A retired disk that reports again comes back as a normal disk.

## Kernel log rules

Three more rules are seeded on the items the server-status agent builds from the kernel log (agent version 1.8.0 or later). All are enabled, with no routes: set the channels on each rule.

| Rule | Opens when |
|---|---|
| Disk link errors | A disk had ATA exceptions or link resets within the agent's recent window; closes after 5 minutes at 0 |
| Disk dropped by kernel | The kernel disabled an ATA link within the window; critical; closes after 5 minutes at 0 |
| Kernel log unreadable | The agent could not read the kernel log for 15 minutes |

A port with no disk mapped raises under the name `ata-<port>`. The issue title names the disk, the port and the counts. These counts do not change the health score above.

