---
title: Backups
description: What to back up, how to copy the SQLite database safely, and how to restore.
---

## What to back up

| Path | Contents | Back up |
|---|---|---|
| `data/panopticon.db` (and `-wal`, `-shm` while running) | Settings, accounts and sealed secrets, rules, issues and their events, the map, deliveries, folders, item values, their recent history and check results | Yes |
| `.env` | Secrets, including `PANOPTICON_SECRETS_KEY`, without which the sealed secrets cannot be read | Yes, encrypted, separately from the rest |
| `vault/` | Copy of your notes | No, the notes live in your vault |

The history of item values is short (`history.retention`, 7 days by default), so the database stays small. Back up the secrets key as described in [Configuration](../configuration/#back-up-the-secrets-key).

## Copying the database

The database runs in WAL mode. Copying `panopticon.db` alone while Panopticon writes can give an inconsistent file. Use one of:

**Stop, copy, start.** Simplest, a few seconds of downtime:

```sh
docker compose stop panopticon
cp -a data/panopticon.db "backup/panopticon-$(date +%F).db"
docker compose start panopticon
```

**Online copy with sqlite3.** On the host, with the `sqlite3` package installed:

```sh
sqlite3 data/panopticon.db ".backup 'backup/panopticon-$(date +%F).db'"
```

or `VACUUM INTO`, which writes a compacted copy:

```sh
sqlite3 data/panopticon.db "VACUUM INTO 'backup/panopticon-$(date +%F).db'"
```

Use these for an extra copy outside Panopticon, for example from a timer, and let your backup tool pick up the `backup/` folder.

## Built-in snapshots

Panopticon writes its own snapshot once a day. At `storage.snapshot.at` (default `03:30`, in `digest.timezone`) it runs `VACUUM INTO` on a separate connection, so ingest and the API keep running, and writes `panopticon-YYYY-MM-DD.db` into `snapshots/` next to the database file (`/data/snapshots/` in the container). The copy is written under a `.tmp` name and renamed when complete, so a half-written file never counts as a snapshot. A run on the same day replaces that day's file.

After each successful snapshot, Panopticon deletes the oldest files that match `panopticon-YYYY-MM-DD.db` until `storage.snapshot.keep` remain (default `7`). Other files in the folder are not touched. `keep: 0` switches snapshots off. Set `storage.snapshot.dir` to write somewhere else, for example a mount your backup tool reads.

A snapshot on the same disk does not protect against losing the disk. Let your backup tool copy the `snapshots/` folder off the host.

## Retention

The same daily run deletes resolved issues that resolved more than `storage.retention.resolved_days` ago (default `400`), together with their events, deliveries and delivery attempts, folded children, tracking rows and note links. Open, snoozed and acknowledged issues are never deleted. `resolved_days: 0` keeps everything. The snapshot is taken before the deletion.

The other stores, such as check results, SMART payloads and sign-in events, have their own keys under `storage.retention`, see [Configuration](../configuration/#storage). The history of item values is pruned by `history.retention`. The vault notes in your vault are not deleted.

## Before an upgrade

Database migrations are embedded in the binary and applied at start. Take a copy before each upgrade, named after the version you are leaving:

```sh
docker compose stop panopticon
cp -a data "data-backup-$(date +%F)"
```

## Restore

```sh
docker compose stop panopticon
cp backup/panopticon-2026-12-07.db data/panopticon.db
rm -f data/panopticon.db-wal data/panopticon.db-shm
sudo chown 65532:65532 data/panopticon.db
docker compose start panopticon
```

Restore a database together with the image version that wrote it, or a newer one. Migrations only run forward; there are no down migrations.
