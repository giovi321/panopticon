---
title: First sign-in
description: What you see the first time, the default rules, and the first things to set up.
---

## Signing in

Panopticon shows its own sign-in page. With local accounts and no administrator yet, it sends you to the first-run page: paste the setup token from the log (`no administrator: open /auth/setup and enter setup token ...`) and choose the administrator's username and password. With OIDC configured, the browser is sent to the identity provider and comes back with a session cookie. A break-glass user (`PANOPTICON_BASIC_USER_<NAME>`) signs in at the form and works for scripts. See [Authentication](../../admin-guide/authentication/).

Add people in Settings > Accounts, as administrators or viewers. A viewer reads every screen and changes nothing.

`GET /api/me` returns who you are signed in as, by which method (`local`, `env`, `oidc`, `basic`, `token` or `none`), and the role.

## What is there on day one

- **Status** lists the hosts that report and the open issues. Without MQTT or webhook senders it is empty
- **Rules** holds the rules seeded on first start: the six base rules below, plus the rule sets for containers, disks, SMART reviews, the storage layout, the kernel log, integrations, webhooks and UniFi
- **Map** shows the nodes that sources have reported. Links are added by you or by an import
- **Checks**, **Storage** and **Maintenance** are empty until you add checks, an agent reports its disks, or you plan a window

The base rules:

| Rule | Watches | Raise | Clear | Severity |
|---|---|---|---|---|
| Disk usage | `fs_usage/*` | `> 90` for 5 min, worse at `> 95` | `< 85` for 5 min | warning |
| Memory usage | `memory_used` | `> 90` for 10 min | `< 80` for 10 min | warning |
| Failed systemd units | `systemd_failed_units` | `> 0` for 2 min | `== 0` for 2 min | warning |
| RAID failed devices | `*/raid_failed_devices` | `> 0` for 1 min | `== 0` for 5 min | critical |
| Machine unreachable | nodes of kind `host` or `vm` | down or stale for 2 min | up for 1 min | critical |
| Check down (off) | `probe/*/up` | false, at once | true, at once | warning |

The item keys match what server-status publishes. The other rule sets are described with their features: [Containers](../../user-guide/containers/#rules), [Disks](../../user-guide/disks/), [Storage](../../user-guide/storage/#issues-from-the-layout), [UniFi](../../integrations/unifi/) and [Webhook](../../integrations/webhook/). Edit, switch off or delete any of them on the Rules screen; each set is seeded only once, so a deleted rule stays deleted.

## First things to set up

1. **Dependencies.** Open the Map and drag a link from each VM to the host it runs on. Without links, a host outage opens one issue per VM. See [Map and dependencies](../../user-guide/map/)
2. **Probes.** With `probes.from_map` switched on in Settings > Probes, every map node with an address gets a TCP check on port 22. Add HTTP, certificate and DNS checks for your services on the Checks screen. See [Probes](../../admin-guide/probes/)
3. **A channel.** Until a channel is configured, issues stay in Panopticon. MQTT is the simplest first channel; add Telegram for paging. See [Channels](../../admin-guide/channels/)
4. **A health check from outside.** Point an external watcher at `GET /api/health` so you learn when Panopticon itself is down. See [Ingest and health](../../api-reference/ingest-health/)
