# Status

Updated 2026-12-21.

Panopticon is in active development and runs in production on its author's lab. Decision numbers refer to [DECISIONS.md](DECISIONS.md), milestones to [PLAN.md](PLAN.md). The full reference is the [documentation site](https://giovi321.github.io/panopticon/).

## What is built

Core, milestones M0 to M7

- M0 scaffold: Go server, React front end, demo mode with an invented sample estate, container image
- M1 ingest and state: MQTT ingest of server-status agents (status, manifest, events, maintenance), the node refresh command
- M2 rules: rules with raise and clear thresholds, hysteresis and hold times, the Rules screen, rule tests against history (own 7-day history, Home Assistant recorder and OpenObserve as sources, chosen through `history.sources`)
- M3 map: nodes, dependency links, root-cause folding, the Map screen, own probes (decision D6)
- M4 channels: outbox, MQTT, webhook and Telegram channels, vault issue notes with read-back, the issue page (`#/issues/<ref>`)
- M5 triage: context bundle, the `claudecode` and `claudeapi` targets, webhook and MQTT targets, the MCP server
- M6 operations: maintenance windows, boot grace, mixed alerts, digests, `record`, `replay` and `compare` for comparing against another alerting system
- M7 storage and self-metrics: nightly `VACUUM INTO` snapshots (`storage.snapshot.*`), retention of resolved issues (`storage.retention.resolved_days`, default 400), richer `/api/health`, `GET /metrics`, the Settings page with channel deliveries, the Maintenance screen

Later features

- Integrations: read-only Home Assistant, Proxmox, NUT UPS (UPS units as `device` nodes with status flag items, read from upsd), Syncthing (a daemon as one `service` node with its folders and peers as items) and UniFi (gateways, switches and access points as `device` nodes, uplinks as `network_via` links, firmware updates informational), REST and MQTT JSON sources, a webhook type for script reports, push ingest. Integration keys can be pasted in Settings > Integrations
- MCP: bearer tokens (Settings > MCP, migration 0023), write tools with dashboard layout versions and an activity log (migration 0022), read-write tools for the `claudeapi` target, acting as `triage` (decisions 57 to 60), and tools for the API endpoints that had none: history, deliveries, channels, maintenance windows, the integration inbox, the stack light, containers, disks and about for reading, and issue acks, ignores and notes, maintenance windows, map edits, the inbox, integration reload and test, and SMART tests and reviews for writing; `mute_rule`, `ignore_issue`, `delete_rule`, map deletes, rule patches that mute, disable or change routing, and snoozes over 30 days are refused for `triage`, maintenance windows are open to it (decisions 255 to 257)
- Dashboards: several pages as tabs, each with its own layout, card CSS and layout history (decision 71, migration 0026); card heights as a cap in view mode (decision 70); a data-driven time-series axis; stat tiles with `hideZero`; the `figures` card; stack light text that wraps and links to the issue; a picker that replaces every node and item dropdown; gauge cards with any node per gauge, as many dials as fit, and Duplicate card in edit mode (decisions 117 to 120)
- Disk health: each physical disk gets a score from 0 to 100 as the item `disk-<slug>/disk_health_score`, the `disks` card, `GET /api/disks` and the seeded rule "Disk health low" (decisions 62 and 63)
- Map holds: a node can be put on hold until a time (migration 0025, `/api/holds`, MCP tools `list_holds`, `set_node_hold`, `end_node_hold`), with a paused look on the map and a `hold_ended` notice; the map panel lists a node's issues with their deliveries and the actions snooze, ignore and open thread
- Storage layout view (decisions 75 to 87, 123, 124, 127, migration 0027): the topology that a server-status agent publishes on `panopticon/storage` is kept per host and joined with disk scores, arrays, pools and filesystem usage. The Storage screen (`#/storage`) has one sheet per machine, a cross-host filter, a "Physical drives only" switch, phone layout and older-agent states. It adds the `storage` dashboard card, a Storage line on the map panel, disk links from the disks card and a Storage panel on issues about disks, arrays, pools and filesystems. It derives the items `zfs_device_errors`, `md_member_faulty` and `array_member_left` with three seeded rules. Hosts publish the topic only from server-status v1.5.0
- Per-node rule limits (decisions 101 and 109, migration 0031 `rule_overrides`): `overrides` on every rule answer, `PUT` and `DELETE /api/rules/{id}/overrides/{node}`, `POST /api/rules/{id}/check` for a draft, `rule` and `nodeFacts` on `GET /api/issues/{ref}`, the event kind `rule_changed` (never paged) and the MCP tools `set_rule_override`, `remove_rule_override` and `check_rule_change`. The issue page has an Actions section (Notifications, Node, Rule and Agent groups above the thread), and the Rules screen shows per-node limits under each rule. The demo gives orion its own raise on Memory usage
- Issues (decisions 96 to 113, migrations 0028 and 0029): what Panopticon raises is called an issue everywhere (routes `/api/issues/{ref}`, pages `#/issues`, MCP tools `list_issues`, `get_issue`, `snooze_issue`, `unsnooze_issue`, MQTT `<prefix>/issues/...`, metrics `panopticon_open_issues`). The vault is the issue database: a note is written once an issue has been active for `vault.grace` (default 10 minutes), at once for `track: always`, the third opening in 7 days and a reopen within 24 hours of a noted issue, and never for informational rules. An issue is `#<number>` with a note and `L<id>` without. `POST /api/issue-numbers` and the MCP tool `reserve_issue_number` hand out numbers for other writers, held for 1 hour. Clashes with other writers' files are repaired by renumbering Panopticon's own note. The `panopticon vault-plan` command is a dry run on a copy of the database
- Settings in the web UI (decisions 167, 172, 177 to 184, migrations 0032 and 0033): every setting shows its effective value and source (environment, stored or default) and can be edited unless the environment sets it; secrets stored sealed with `PANOPTICON_SECRETS_KEY`; list settings with a row editor; import and export as YAML; a settings search above the section list; Restart now; Data and retention with per-store retention; Settings activity; typed controls (switches, unit fields, steppers, chips, channel and time-zone pickers); the config file is discontinued (decision 218): startup values come from the environment and an old `panopticon.yaml` is imported once
- MQTT brokers as integrations (decisions 201 to 203): the type `mqtt` ("MQTT broker") in Settings > Integrations, several instances with one default, settings in the database, the password stored sealed (`secret:`), live reconnect on save and Test connection before saving. The server-status agent ingest, the mqtt channel, the stack light, MQTT JSON and the MQTT AI target each choose a broker (empty is the default). `GET /api/brokers`, `PUT /api/brokers/default`, `mqttBrokers` in `/api/health`, per-broker metrics. The old `mqtt:` keys are migrated at start and then ignored
- AI targets and tasks (migration 0034): targets of eight types edited in Settings, with daily caps, prices and spend; SSH agent targets with a generated key and a pinned host key; per-task ordered target lists for Triage and SMART review; the shared outbound allowlist `network.allow`
- Local accounts and sign-in (decisions 170 to 176, migration 0035): local accounts with administrator and viewer roles, OIDC with group-based roles, sessions, sign-in events, cross-origin protection on every mutating request
- SMART diagnostics (decisions 155 to 166 and 188, migration 0036): long self-tests run by the server-status agent (1.7.0 or later), an AI review of each result, verdict items, the redundancy rule per array, and Settings > SMART diagnostics with the per-host state and config snippet

The UI follows the trail-sign direction in [DESIGN.md](../DESIGN.md); the logo is in `assets/logo/`.

## MQTT brokers as integrations (2026-12-13)

- MQTT brokers moved from the `mqtt:` block of the config file into integration instances. Several brokers can exist; one is the default. Everything configurable is stored in the database; the password is an integration secret, sealed with `PANOPTICON_SECRETS_KEY` (the `secret:` reference kind now works for every integration)
- Saving a broker reconnects only that broker. Consumers look up their broker at each use, so a reconnect needs no restart of the channel, the stack light or the agent ingest. A node's commands go to the broker its messages came from
- Migration at start: the old keys create the instance `mqtt` (the default) when the secrets key is set; without it the old keys keep working and Settings shows a notice, until a broker is added in Settings > Integrations, which stops the old connection without a restart. The migration runs once, so a deleted migrated broker stays deleted. After the instance exists, delete the `mqtt:` block from the file
- Deploying: no schema migration. Set `PANOPTICON_SECRETS_KEY` before the first start of this version if the broker has a password, then check Settings > Integrations and delete the `mqtt:` block and `PANOPTICON_MQTT_PASSWORD`
- Known limits: the legacy connection (no secrets key) is not checked against `network.allow`; the shutdown grace is one value taken from the default broker; the mqtt channel's broker is set in the file, not in the console

## Channel editor and history sources as integrations (2026-12-13)

- Settings > Channels has an editor for every channel type: add, edit, on and off, delete, test. Saved channels live in the database; file channels are read only. Secrets are references (`secret:list:channels/<id>/settings.token_env`, `env:PANOPTICON_INT_*`, `file:NAME`). `GET /api/channels/events` lists the event names; `GET /api/channels` items carry `source`; a failed row save returns `item` and `field` (decision 204)
- OpenObserve is an integration type with a key map editor. History sources are integration instances chosen and ordered in Settings > History sources, next to `own`; the old `history.home_assistant.*` and `history.openobserve.*` keys are moved into instances at the first start and then ignored (decision 205)
- Fixes: "Move to database" for an AI target resolves a `known_hosts` file path into the host key; the Settings file notice counts an alias pair once and as copied
- Deploying: no schema migration. Set `PANOPTICON_SECRETS_KEY` before the first start if the history keys name a token or password, then check Settings > Integrations and History sources and delete the old `history` keys from the file

## Config file discontinued (2026-12-15)

- The YAML config file is gone for every install (decision 218). Startup values come from the environment (`PANOPTICON_LISTEN`, `PANOPTICON_DATABASE`, `PANOPTICON_SECRETS_KEY`, `PANOPTICON_AUTH_MODE`, the OIDC variables, `PANOPTICON_BASIC_USER_<NAME>`); everything else is stored in the database and edited in Settings. Precedence is environment, database, default, and `GET /api/config` reports only those three sources
- One-time import at the first start with an old file (`-config` or `PANOPTICON_CONFIG`): scalar settings, lists (channels, probe checks and groups, ingest senders, integration instances), AI targets (a `known_hosts` path becomes the pinned key), and the MQTT broker and history sources by their earlier moves. Secrets named by `*_env` fields are read once and stored sealed, so the import needs `PANOPTICON_SECRETS_KEY` when the file holds one (decision 216). The meta key `config_file_imported` marks it done; after that the file is ignored and can be deleted
- The import waits, and the file keeps being read as the base layer, when the secrets key is missing or when `listen` or `database` in the file differ from the effective values; `GET /api/config` carries `importNotice` and Settings shows it (decisions 219 and 220)
- Sign-in defaults to local accounts when `PANOPTICON_AUTH_MODE` and the stored mode are both unset; only `PANOPTICON_AUTH_MODE=none` switches it off (the demo keeps it off)
- Break-glass users are `PANOPTICON_BASIC_USER_<NAME>` variables with an argon2id hash (decision 215); bcrypt hashes are still accepted. `panopticon hash-password` prints argon2id
- Removed: `POST /api/config/adopt`, `POST /api/ai/targets/{id}/move-to-db`, the "Copy to the database" notice, the "Move to database" button and every "set in the config file" state. The subcommands `record`, `replay`, `vault-plan`, `user` and `auth` read the database from `PANOPTICON_DATABASE` (decision 225)
- Deploying: no schema migration. Before the first start of this version set `PANOPTICON_SECRETS_KEY` and the break-glass variables in `.env`, make `PANOPTICON_LISTEN` and `PANOPTICON_DATABASE` match the file (the image sets both), start once, then delete `panopticon.yaml`, its mount and the old `*_env` variables. See the Upgrades page

## Webhook collector (2026-12-18)

- New integration type `webhook` ("Webhook (JSON)"): `POST /api/integrations/{id}/webhook` takes a script's own JSON with the instance secret (bearer, a named header or an HMAC signature), maps it with the `mqtt_json` mapping block and an item `message` template, and a seeded rule raises one issue per script and node whose title carries the message (decisions 258 to 269)
- New event kind `reported` for a changed message on an active issue, to the vault and MQTT only. Seeded rules "Script reports failure" (on) and "Script silent" (off), the latter fed by `stale_after`
- Forward mode (`mode: forward`): each post becomes a `webhook_forward` notice to `forward_channels` (default the paging channels) with no item and no issue; `forward_node` ties a post to a node so maintenance holds it (decisions 270 to 273)
- Deploying: no schema migration. The route is public; put a location for `/panopticon/<id>` on the hooks host that proxies to it

## Kernel log rules (2026-12-20)

- Three seeded rules on the server-status agent's kernel items, meta key `rules_seeded_kernel`: "Disk link errors" (`*/ata_link_errors_recent`, warning), "Disk dropped by kernel" (`*/ata_disabled_recent`, critical) and "Kernel log unreadable" (`kernel_log/readable`, warning after 15 minutes). They carry no routes (decisions 274 to 279)
- The two `_recent` leaves join the storage title path, so an issue is titled from the item's `title` attribute. The `ata_*` items do not feed the disk health score
- Deploying: no schema migration. The rules are inert until server-status v1.8.0 publishes the items; set the routes on the three rules after the deploy

## Notification gate (2026-12-21)

- An AI step before the paging channels: an event of a judged kind to Telegram or a webhook is stored `gated`, an AI task (`notify-gate`, the runner first and an API target as fallback) answers `notify` or `hold` with a reason, and a hold stays in the thread, the vault and MQTT (decisions 290 to 304 are the owner's answers, the rest are the build's own calls). Fail-open everywhere: the outbox pages a gated row at its deadline whether or not the gate runs
- Backstops for a wrong hold: a daily late review (07:30) and an hourly one for critical holds, a maximum hold of 72 h (12 h for critical), a hold-rate alarm and a monthly summary on the 15th. A per-rule `gate` field (`ai`, `always`, `never`), feedback from the issue page, the Gate list (`#/gate`), the API and MCP, and Telegram buttons by long polling for a private chat and an allowed user id
- Migration 0037 adds `gate_decisions`, `gate_feedback`, `telegram_actions`, the `gated` and `held` delivery statuses and `rules.gate`. The gate is off until `gate.enabled` is set; there is no shadow mode
- Deploying: back up the database first. Going back to an older image needs `UPDATE deliveries SET status = 'pending', next_ms = <now ms> WHERE status = 'gated'` first, because an older binary sends `pending` rows only. See [Notification gate](src/content/docs/admin-guide/notification-gate.md) for the order of a deploy and the rollback
- Known limits: `attach` is stored as `hold` and `attach_to` is dropped; no decision cache and no re-check of open holds before the late review; the weekly summary is not built; the poller and the channel's sends are not checked against `network.allow`; the AI task's target list is not in the settings export; switching the gate off or pausing it does not cancel a request already in flight

## What is next

- Compare Panopticon against an existing alerting system with `record`, `replay` and `compare` before moving channels over
- Remove the old `problem` payload key from triage runners once every runner reads `issue` (decision 114)
- More integrations and more agent facts on the map, driven by what the sample estates and real labs need
- Later: a hardware inventory (installed parts, purchase date and price, estimated useful life, datasheet lookup through a runner), linked to disks by serial. Parked; an inventory note outside Panopticon covers it for now

## Deploying a new version

1. Merge to main. CI tests, builds and pushes `ghcr.io/giovi321/panopticon:sha-<short>` and `:main`. A pushed `v*` tag also pushes an image tagged with the release
2. Pin the image by digest in your Compose file and redeploy. Panopticon runs its migrations at start
3. Back up the database before every migration that cannot be rolled back (below)

Back up the database before migrations 0025 to 0029, 0031 and 0037. Copy the data folder while the service is stopped, or take a snapshot from `storage.snapshot.dir`.

- 0025 (node holds): back up first
- 0026 (dashboard pages): going back to an older image needs the backup restored, because an older binary fails on the `home` row with an empty layout
- 0027 (storage layouts): going back needs the backup restored. Ship it only after server-status v1.5.0 is on the hosts, because no host publishes the topic before that
- 0028 (issues): going back needs the backup restored, because an older binary looks for the `problems` table. Deploy together with 0029, and only after any triage runner accepts both the `issue` and the old `problem` payload key. The first start with the broker connected clears the old retained `<prefix>/problems/<id>` topics once. A browser tab left open across this deploy runs the old bundle, which has no reload code: reload it once by hand; later deploys reload open tabs by themselves
- 0029 (issue numbers): going back needs the backup restored. Before deploying, run `vault-plan` against a copy of the database and read its output: `docker run --rm -e PANOPTICON_DATABASE=/data/panopticon.db -v <copy of data>:/data -v <vault>:/vault:ro ghcr.io/giovi321/panopticon@<digest> vault-plan -issues-dir /vault/Issues`. It opens and migrates the database it is given, so never point it at the live one. It reads the vault folder only. Expected output: the renumbers of clashing notes, the backfill list for active issues past the grace, and the link rows of existing notes
- 0037 (notification gate): back up first. An older binary ignores the new tables and columns but never sends a delivery that is `gated` or `held`; run the `UPDATE` above before going back

## Working rules

- Branch from `main`, one pull request per change, squash merge
- Stage explicit paths, never `git add -A`
- Secrets never enter the repository; `.env` files are ignored. The domain is written `<domain>` in docs
- Tests for anything time-based advance a fake clock through the wait; they never disable the wait
- In `.env`, password hashes are single-quoted, or Compose expands their `$` signs
- UI work is rendered in demo mode (`-demo -addr 127.0.0.1:<port>`) and screenshotted at 1440x900 and 390x844
- Before merging a pull request, wait for every check to pass
