---
title: Upgrades
description: Moving to a new image, pinning by digest, and rolling back.
---

Panopticon ships as a container image. An upgrade is a new image plus a restart; database migrations are embedded in the binary and run at start.

## Steps

1. Read what changed: the pull requests merged since your version, and the commit messages of the releases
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

## The config file is gone

Panopticon has no config file any more. Startup values come from the environment and everything else is stored in the database and edited in Settings. An install that still has a `panopticon.yaml` moves it into the database once, at the first start of this version.

### What the import does

At start, when a config file is given (`-config`, `PANOPTICON_CONFIG`, or the image's default `/config/panopticon.yaml`) and the import has not run, Panopticon writes everything the file holds into the database:

- scalar settings, as if saved in Settings
- the lists: channels, probe checks and groups, ingest senders, and integration instances declared under `integrations.instances`
- AI targets, including the old `triage:` block; a `known_hosts` file path becomes the pinned host key
- MQTT brokers and history sources, by the earlier moves ([MQTT and server-status](../mqtt/), [Old keys](../configuration/#old-keys))
- every secret that a `*_env` field names, read once from the environment and stored sealed, including a variable a saved row may not name, such as `PANOPTICON_TELEGRAM_TOKEN`. An empty variable imports the row without the secret and the log names the variable

When the settings, lists, secrets and integration instances are written Panopticon sets the marker `config_file_imported` in the database. From then on the file's settings are not read or written again. Each start logs one line, `config file <path> is ignored: its settings were imported into the database; it can be deleted`.

The old `mqtt` and `history` blocks move into integrations by their own start migrations, each with its own marker (`mqtt_keys_migrated`, `history_keys_migrated`). The import marker does not wait for them. While one of them has not finished, for example because its password or token needs `PANOPTICON_SECRETS_KEY` or the instance could not be created, each start reads only that block of the file to feed it, and logs `config file <path>: its mqtt block is still read until ...` with what is missing. Keep the file until the ignored line appears.

### What you must do first

1. Set `PANOPTICON_SECRETS_KEY` in `.env` before the first start of this version. Without it, when the file holds a secret to store, the import stops before writing anything and says why in the log. The file keeps being read (its values report as defaults, its list rows are used but not shown in the editors) and Settings shows a notice, until a restart with the key. Back the key up afterwards: [Secrets](../configuration/#secrets)
2. Make `database` match. Panopticon does not import into a database other than the one the next start opens, so when the file sets `database` to a value different from the effective one (environment or the default), the import waits and the log and the notice name the `PANOPTICON_DATABASE` value to set. A different `listen` does not hold the import back: the log says `set PANOPTICON_LISTEN=<value>` and the import runs. The image sets `PANOPTICON_LISTEN=:8080` and `PANOPTICON_DATABASE=/data/panopticon.db`
3. Set the break-glass users. Every entry of `auth.basic.users` needs a `PANOPTICON_BASIC_USER_<NAME>` variable holding its hash. The import writes nothing for them: it logs one line per user, `auth.basic.users <name>: set PANOPTICON_BASIC_USER_<NAME> to its hash`, without any value. A user name with characters other than letters, digits and underscores cannot form the variable: the log says to rename the user. Reuse the hash from the variable the entry named (`password_hash_env`), or make a new one with `panopticon hash-password`. See [Authentication](../authentication/#break-glass-users)
4. Set `PANOPTICON_AUTH_MODE=none` yourself if you used `auth.mode: none`: the import does not carry it over, because only the environment switches sign-in off. A file with an `auth.oidc` block and no `auth.mode` is imported as `auth.mode: oidc`, and a file with neither as `local`

A config path that does not exist is not an error: the start logs `no config file at <path>: nothing to import` and goes on.

### When the file is still read

The import writes nothing and the file is read as the base under the environment and the database, with a warning `config file not imported, still read: <reason>` and a notice at the top of Settings, in three cases:

- the file holds a secret to store and `PANOPTICON_SECRETS_KEY` is not set. The secrets the MQTT and history migrations would read count too, including the fixed variables `PANOPTICON_MQTT_PASSWORD` and `PANOPTICON_HA_TOKEN`
- the file sets `database` to a value different from the effective one
- the settings the file would store fail the same checks as a save in Settings; the notice carries the error, with secret values removed

The next start with the cause removed imports the file. While the file is read, its `auth.basic.users` stay usable next to the break-glass variables, so the way in is not lost.

While the file is read:

- its integration instances are created only when no stored instance has the same id; a stored one, edited in Settings or not, is left as it is. An instance of the file deleted in Settings comes back at the next start, until the import has run
- a list item or AI target whose id an item of the file uses cannot be saved: Settings answers that the config file still declares that id. Pick another id, or wait for the import. An import of YAML in Settings skips such items with the same reason

### Details of the import

- A key the environment also sets is still stored, hidden behind the environment, so unsetting the variable later keeps the file's value
- An AI target whose key or host key cannot be read on this host, or that the rules for saved targets refuse while switched on, is imported switched off, with a warning naming it. Complete it in Settings
- Integration instances in the file become ordinary instances on the import start: created, or replaced when the id exists, never deleted. They can be edited in Settings
- The old `triage:` block becomes AI targets and the task order

### What to delete afterwards

After a start that logged the ignored line:

- delete `panopticon.yaml`
- remove its mount (`./panopticon.yaml:/config/panopticon.yaml:ro`) from `compose.yaml`
- delete from `.env` the variables the old file named with `*_env` keys, now stored sealed in the database (a Telegram token, a webhook secret, a Home Assistant or OpenObserve password, the MQTT password and so on). Keep `PANOPTICON_SECRETS_KEY`, the break-glass `PANOPTICON_BASIC_USER_<NAME>` variables and `PANOPTICON_INT_*` variables that rows still reference with `env:`
- keep a copy of the file somewhere private if you want one: it is not read again, and rows later edited in Settings are the only truth

Check Settings afterwards: no page offers "Copy to the database" or "Move to database" and no value is marked as set in the config file. Settings > General shows the import notice only while an import is still pending.

## Moving from "problems" to "issues"

Migration 0028 renames the `problems` table to `issues`, the column `problem_id` to `issue_id` on six tables, and rewrites stored dashboard layouts. Copy the database first. An older image looks for `problems`, so going back needs that copy restored; events since the copy are lost.

Nothing answers under the old names: `#/problems`, `/api/problems`, the MQTT topics under `<prefix>/problems/`, the MCP tool names and the triage payload key `problem` are gone, and the config key `tokens_per_problem` is no longer read. At the first start with the broker connected, Panopticon clears the retained `<prefix>/problems/<id>` message of every unresolved issue once. A browser tab left open across the upgrade runs the old page and needs one manual reload; later upgrades reload it by themselves.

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
| 0037 | Notification gate: decisions, feedback, Telegram actions, the statuses `gated` and `held`, `rules.gate` | Restore the copy, or set `gated` deliveries to `pending` first, see [Notification gate](../notification-gate/#switching-off-and-rollback) |
| 0038 | Burst cap and flood guard: the statuses `capped`, `flooded` and `covered`, two columns and two indexes | Restore the copy; rows still waiting are never sent by an older binary |

## Vault numbers on the first start

From migration 0029 the vault is the issue database: an issue gets a note once it has been active for `vault.grace`, and is then referred to as `#<number>`; an issue without a note is `L<id>`. On the first start Panopticon renumbers its own notes that clash with hand-written ones, writes notes for active issues that are past the grace and rewrites the link rows of existing notes. To see what it would do, run `panopticon vault-plan` against a copy of the database and the vault folder, never the live database:

```sh
cp -a data data-plan
docker run --rm -e PANOPTICON_DATABASE=/data/panopticon.db -v ./data-plan:/data -v ./vault:/vault:ro \
  ghcr.io/giovi321/panopticon@<digest> vault-plan -issues-dir /vault/Issues
```

The database comes from `PANOPTICON_DATABASE` (the flag `-db` overrides it) and the Issues folder from the flag `-issues-dir`, so mount the copy and the vault at those paths. The command opens and migrates the database it is given, reads the vault folder without writing and prints the renumbers, the backfill list and the link rows.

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

### Checks with DNS or the newer fields

An image from before the `dns` check type and the fields `record`, `resolver`, `expect`, `json_path`, `json_expect` and `expect_failure` cannot read a check row that uses any of them. The start goes on and the other checks keep running. Each such row shows with an error in the list, and its check stops until you upgrade again or edit the row. Rows that do not use the new type or fields are not affected.

## After an upgrade

- New settings have defaults; an existing database keeps working unless the release notes say otherwise
- New rules are not seeded into a database that already has rules. Add them on the Rules screen if you want them
- Hold clocks (raise for, clear for, settle window) restart, so a raise that was due may come a few minutes later. Nothing is duplicated
