---
title: Root-cause folding
description: How a child's issue folds into its ancestor's, the settle window, and what happens when either recovers.
---

Folding keeps one outage to one issue. When a host goes down, its VMs and services would each raise an issue; with links on the map, they fold into the host's issue instead.

## Inputs

- **Failure-passing ancestors** of a node: the nodes reachable by following links with `failurePasses: true` from the node towards what it depends on. The map answers this
- **Settle window**: `settle_window`, default 180 s

## The rule

When a raise on a node becomes due (its condition held for `raiseFor`) and the node has failure-passing ancestors:

1. If an ancestor has an open or snoozed issue **from an availability rule**, the raise folds into that issue. With several, the farthest ancestor wins: a VM on a host behind a down tunnel folds into the tunnel's issue
2. If an ancestor's availability raise is holding but has no issue yet, the child waits, even past the settle window, so the parent gets its verdict first
3. Otherwise the child waits up to the settle window for an ancestor to go down. If none does, it opens its own issue

Issues from threshold rules on an ancestor never fold anything: a full disk on a host is not a reason to hide a VM's issues.

A node without failure-passing ancestors opens at once when its raise is due.

## What folding records

- A `folded` event "folded in: ..." on the root issue
- The child's name in the root issue's `children`
- The fold itself in the database, so it survives a restart
- On the map, the child's `foldedInto` is the root issue's id

The child's issue is never opened while folded. It is not delivered to any channel; the root issue's `folded` event is.

## Recovery

| What recovers | Result |
|---|---|
| The child, while folded | Its fold ends with an `unfolded` event on the root issue |
| The root issue, while the child's raise still holds | The child opens its own issue at once, with events on both, because it now has its own cause |
| Both | The root issue resolves; nothing opens |

## Restarts

The settle clock lives in memory like the other hold clocks. A restart during a settle window delays the child's raise by up to its `raiseFor` plus the window; it never duplicates an issue, because folds are stored.

## Why a missing link is safe

Without a link, the child simply opens its own issue. A missing link costs a duplicate issue, never a missed one. Add links as you notice duplicates.

## Not built yet

- Re-folding a child whose own issue opened before its parent went down

Mixed alerts, the boot grace and maintenance windows are built: see [Webhook ingest](../../admin-guide/webhook-ingest/) and [Maintenance windows](../../admin-guide/maintenance/).
