---
title: Upgrades
description: Moving to a new image, pinning by digest, and rolling back.
---

Panopticon ships as a container image. An upgrade is a new image plus a restart; database migrations are embedded in the binary and run at start.

## Steps

1. Read what changed: the pull requests merged since your version, and the [Status](https://github.com/giovi321/panopticon/blob/main/docs/STATUS.md) document
2. Copy the database, see [Backups](../backups/#before-an-upgrade)
3. Get the new image, either built yourself:

   ```sh
   git pull
   docker build --build-arg VERSION="$(git describe --tags --always)" -t panopticon:latest .
   ```

   or pulled from the registry CI pushes to (see [Releases](../../development/releases/))
4. Restart:

   ```sh
   docker compose up -d
   docker compose logs -f panopticon
   ```

5. Check `GET /api/health`: `status` is `ok` and `version` is the new one

## Moving from "problems" to "issues"

Migration 0028 renames the `problems` table to `issues`, the column `problem_id` to `issue_id` on six tables, and rewrites stored dashboard layouts. Copy the database first. An older image looks for `problems`, so going back needs that copy restored; events since the copy are lost.

Nothing answers under the old names: `#/problems`, `/api/problems`, the MQTT topics under `<prefix>/problems/`, the MCP tool names and the triage payload key `problem` are gone, and the config key `tokens_per_problem` is no longer read. A config with `claudeapi.enabled: true` and only the old key fails to start with `triage.claudeapi: tokens_per_issue and daily_cap_usd must be set and positive`; rename the key to `tokens_per_issue`. At the first start with the broker connected, Panopticon clears the retained `<prefix>/problems/<id>` message of every unresolved issue once. A browser tab left open across the upgrade runs the old page and needs one manual reload; later upgrades reload it by themselves.

## Migrations that cannot be rolled back by image alone

An older image fails on a database that a newer migration changed, so copy the database before an image that brings one of these:

| Migration | Adds | Going back |
|---|---|---|
| 0025 | Node holds (`node_holds`) | Restore the copy |
| 0026 | Dashboard pages; the `home` row may hold an empty layout | An older binary fails on that row: restore the copy |
| 0027 | Storage layouts (`storage_layouts`). Hosts publish the topic only from server-status v1.5.0 | Restore the copy |
| 0028 | Issues rename, see above | Restore the copy |
| 0029 | Issue numbers: a reservation table, an index on vault note numbers and the status the notes were last written with | Restore the copy |
| 0034 | AI targets, the task lists, the daily spend per target and task (replacing `triage_spend`) and the agent configs | Restore the copy taken before the upgrade; an older binary needs `triage_spend` |

## Vault numbers on the first start

From migration 0029 the vault is the issue database: an issue gets a note once it has been active for `vault.grace`, and is then referred to as `#<number>`; an issue without a note is `L<id>`. On the first start Panopticon renumbers its own notes that clash with hand-written ones, writes notes for active issues that are past the grace and rewrites the link rows of existing notes. To see what it would do, run `panopticon vault-plan` against a copy of the database and the vault folder, never the live database:

```sh
cp -a data data-plan
docker run --rm -v ./panopticon.yaml:/config/panopticon.yaml:ro -v ./data-plan:/data -v ./vault:/vault:ro \
  ghcr.io/giovi321/panopticon@<digest> vault-plan -config /config/panopticon.yaml
```

The database and the Issues folder default to the config's `database` and `vault.issues_dir` (the flags `-db` and `-issues-dir` override them), so mount the copy and the vault at those paths. The command opens and migrates the database it is given, reads the vault folder without writing and prints the renumbers, the backfill list and the link rows.

## Pin by digest

A tag such as `main` moves. For a deployment you can reproduce, pin the image by digest in `compose.yaml`:

```yaml
services:
  panopticon:
    image: ghcr.io/giovi321/panopticon@sha256:4f1c...
```

CI prints the digest of each image it pushes. Changing the digest is then the upgrade, and the old digest is the rollback.

## Roll back

1. Stop the container
2. Restore the database copy taken before the upgrade, if a migration ran
3. Put back the previous image or digest and start

A newer database with an older image is not supported: migrations only run forward.

## After an upgrade

- New config keys have defaults; an old config keeps working unless the release notes say otherwise
- New rules are not seeded into a database that already has rules. Add them on the Rules screen if you want them
- Hold clocks (raise for, clear for, settle window) restart, so a raise that was due may come a few minutes later. Nothing is duplicated
