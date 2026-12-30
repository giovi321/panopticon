---
title: Configuration reference
description: The startup environment variables, how Settings stores everything else, and every setting with its default.
---

Panopticon has no config file. Startup values come from the environment. Every other setting is edited in Settings in the web UI and stored in the database. A value comes from the environment (read only, and Settings says so), from the database, or from its default.

An older install that still has a `panopticon.yaml` imports it once at the first start of this version: see [Upgrades](../upgrades/#the-config-file-is-gone).

## Startup environment

In the container these go in `.env` next to `compose.yaml` (mode 600), which Compose passes to the container. Quote values in single quotes when they hold `$` signs, or Compose expands them.

| Variable | Default | Meaning |
|---|---|---|
| `PANOPTICON_LISTEN` | `127.0.0.1:8080` | Listen address. The image sets `:8080` |
| `PANOPTICON_DATABASE` | `panopticon.db` | SQLite file. The image sets `/data/panopticon.db` |
| `PANOPTICON_SECRETS_KEY` | none | Seals secrets saved in Settings: 32 bytes or more, random. See [Secrets](#secrets) |
| `PANOPTICON_BASIC_USER_<NAME>` | none | One break-glass user per variable. The user name is `<NAME>` lower-cased; the value is an argon2id hash from `panopticon hash-password`. See [Authentication](../authentication/#break-glass-users) |
| `PANOPTICON_AUTH_MODE` | `local` | `local`, `oidc`, `both` or `none`. With no variable and no stored mode, sign-in uses local accounts; only `none` switches it off, and it is allowed only on a loopback listen address. `-demo` keeps sign-in off |
| `PANOPTICON_OIDC_ISSUER` | none | Issuer URL of the identity provider |
| `PANOPTICON_OIDC_CLIENT_ID` | none | Client id |
| `PANOPTICON_OIDC_CLIENT_SECRET` | none | Client secret. Without it, a secret stored sealed in Settings is used |
| `PANOPTICON_INT_<NAME>` | none | A secret that an integration instance, a channel or an AI target reads with `env:PANOPTICON_INT_<NAME>`. The prefix is required: a saved row cannot name any other variable |
| `PANOPTICON_CONFIG` | none | Path of an old `panopticon.yaml` for the one-time import. Same as `-config`. Ignored once the import has run |

`PANOPTICON_BIND` and `PANOPTICON_TAG` are read by Compose only (published address and image tag).

Any other setting can be set from the environment too: see [Environment names](#environment-names). A setting set there shows its value in Settings, marked as set in the environment and read only.

`listen` and `database` are read at start only and cannot be changed in Settings. `PANOPTICON_LISTEN`, when set, wins over the `-addr` flag.

Panopticon checks its settings at start and refuses to start with a message naming the variable at fault, for example `PANOPTICON_BASIC_USER_ADMIN: not an argon2id or bcrypt hash`.

## Command line

```
panopticon [-addr :8080] [-demo] [-import-map file.json] [-config panopticon.yaml]
panopticon hash-password      reads a password on stdin, prints an argon2id hash
panopticon health [url]       exits 0 when /api/health answers 200
panopticon user | auth        manage accounts and the auth mode
panopticon record | replay | compare | vault-plan | runner-test
```

| Flag | Meaning |
|---|---|
| `-addr` | Listen address. `PANOPTICON_LISTEN`, when set, wins over it |
| `-demo` | Serve fixed sample hosts, issues and checks; probes do not run. Needs no database and no file |
| `-import-map` | Import an `outage-dependencies.json` into the map at start, then serve. Safe to repeat |
| `-config` | An old config file, read only for the one-time import; the default is `PANOPTICON_CONFIG`. A path that does not exist is not an error: Panopticon logs that there is nothing to import and starts. `-demo` never reads it |

`-demo` keeps sign-in off, which Panopticon allows only on a loopback address. When `-demo` is given without `-addr`, it listens on `127.0.0.1` with the port of the listen value, so `docker run <image> -demo` starts with the image's `PANOPTICON_LISTEN=:8080` and listens on `127.0.0.1:8080` inside the container. That address is not reachable through a published port. An explicit `-addr` is used as given, and a non-loopback one is refused while sign-in is off. To reach the demo from outside a container, turn sign-in on, because the guard then lets a non-loopback address through, and set the address in the environment, because `PANOPTICON_LISTEN` wins over `-addr`:

```bash
docker run --rm -p 8080:8080 -e PANOPTICON_AUTH_MODE=local -e PANOPTICON_LISTEN=0.0.0.0:8080 ghcr.io/giovi321/panopticon:main -demo -addr 0.0.0.0:8080
```

The demo then asks for sign-in like any other install; see [Authentication](/admin-guide/authentication/).

`hash-password` refuses passwords shorter than 12 characters and prints an argon2id hash. `health` defaults to `http://127.0.0.1:8080/api/health` and is the image's container health check. The subcommands take the database from `PANOPTICON_DATABASE` (default `panopticon.db`) unless a flag names it: `user` and `auth` take `--database <path>`, `record` and `replay` take only `-database <path>` and ignore `PANOPTICON_DATABASE`, so they never open the live database by default (`record` refuses to run without the flag; `replay` uses the default settings without it), and `vault-plan` takes `-db <path>` or `-database <path>`. `compare` reads files only. None of them reads `-config` or `PANOPTICON_CONFIG`.

## Settings in the UI

Most keys below are edited in Settings. A value comes from the first of these that has it:

1. The environment
2. The database, where Settings saves
3. The default

A key set by the environment shows its value, and says so, read only. Settings never writes the environment.

### Environment names

The environment name of a scalar key is `PANOPTICON_` plus the path in upper case with dots as underscores: `storage.retention.resolved_days` is `PANOPTICON_STORAGE_RETENTION_RESOLVED_DAYS`. A few keys have a shorter fixed name (the variables above, for example), listed in `GET /api/config/schema` as `envName`. Lists and maps (channels, probes, senders and so on) have no environment form.

### Reload classes

| Class | Keys | What a save does |
|---|---|---|
| bootstrap | `listen`, `database` | Environment only; shown read only |
| restart | timing keys such as `stale_after`, `settle_window`, `boot_grace`, `public_url`, `probes.concurrency`, `integrations.secrets_dir`, the vault folders | Saved in the database and read at the next start; the page shows "Restart needed" |
| hot | everything else: the sign-in settings (`auth.*`), retention, snapshots, maintenance, digest, outbox, vault grace and poll, history, probe defaults, channels, the outbound allowlist | Applied within 5 seconds of saving |

A key that cannot change safely while running is restart, never forced hot. A hot reload does not drop an MQTT broker connection or the outbox. Saving an MQTT broker integration reconnects that broker only, without a restart. "Restart now" in Settings stops Panopticon with exit code 75; the container needs a restart policy (`restart: unless-stopped` or `on-failure`), otherwise it stays stopped.

If a stored database value fails its checks at start, that row is skipped and logged, the key falls back to the default and the page shows the error on the key. A bad value in the environment still stops the start.

### Secrets

Secrets saved in Settings are stored in the database, sealed with AES-256-GCM. The key is derived from the environment variable `PANOPTICON_SECRETS_KEY`: 32 bytes or more, random. Only the length is checked, so use a random key:

```sh
openssl rand -base64 48
```

Without the variable no secret can be stored: the API answers `412` and Settings says "Secrets cannot be stored: PANOPTICON_SECRETS_KEY is not set. Set it in the environment, or name a variable here". There is no generated key file.

A secret is read from the first of these that has it: its fixed environment variable (for example `PANOPTICON_OIDC_CLIENT_SECRET`), the database. A secret value never appears in an API response, a log line, an export, a triage bundle or the settings activity.

If the key changes, stored secrets read as unset and unreadable: "Stored with a key this Panopticon no longer has. Enter it again". Panopticon keeps running. If a feature has an unreadable stored secret as its only secret, the start fails with a message naming the secret; restore the old key or enter the secret again in Settings.

#### Back up the secrets key

If the key is lost, every stored secret is lost: the database holds only sealed values. Settings, Data and retention has a card "Back up the secrets key" with the key id, the time and user of the last backup and a button "Download key backup". The button asks for a confirmation ("Anyone with this file can read every stored secret. Keep it in a password manager."), then downloads `panopticon-secrets-key-<key id>.txt`: the key, its id, the address of this instance and how to restore it. A banner stays on the page until a backup has been made once.

The download is `POST /api/config/secrets-key/export` with `{"confirm": true}`. It answers `400` without the flag, `403` when the request does not come from a page of the same host (Origin or Referer; the host of `public_url` also counts, so set it when a proxy rewrites the Host header) and when `auth.mode` is `none`, `405` for any other method, `412` when no key is set and `429` after three downloads in an hour. The answer is `text/plain` with `Cache-Control: no-store` and is never logged. Each download is written to the settings activity as `secrets-key-export` with the user, never the key, and its time, user and key id are kept as a settings entry of their own. With `auth.mode: none` the download is refused, because anyone who reaches the port could take it; copy `PANOPTICON_SECRETS_KEY` from the environment instead. Only administrators can download it, and the request needs proof: `currentPassword` for a local account or a break-glass user signed in at the form, a provider sign-in within the last 15 minutes for an OIDC administrator; HTTP basic of a break-glass user needs nothing more.

To restore, set `PANOPTICON_SECRETS_KEY` in the environment to the key in the file and restart; the key id in Settings must match the one in the file. A changed key is not converted: stored secrets read as unset and unreadable and each one is entered again, because there is no automatic re-encryption. The backup file is as sensitive as every secret stored with it. The "last backup" time is kept with the settings, so it stays when the retention of the settings activity deletes the entry. The limit of three downloads an hour also holds across a restart.

### List settings

Channels, ingest senders, probe checks and groups, and integration instances are lists. Rows are saved in Settings and stored in the database. A row's secret field holds a reference:

| Reference | Reads |
|---|---|
| `secret:list:<list>/<id>/<field>` | A secret stored for that row in the database |
| `env:PANOPTICON_INT_<NAME>` | An environment variable; the `PANOPTICON_INT_` prefix is required, so a row cannot point at the secrets key or other variables |
| `file:<NAME>` | The file `<integrations.secrets_dir>/integrations/<NAME>` |

A `secret:` reference to any other stored secret is refused. Break-glass users are not a setting: they come from `PANOPTICON_BASIC_USER_<NAME>` variables. Channels have an editor on Settings > Channels (see [Channels](../channels/#the-channel-editor)); a saved channel is a row of the list `channels`, and a failed save names the row (`item`) and the field. A channel secret is stored as `secret:list:channels/<id>/settings.token_env` (Telegram) or `settings.secret_env` (webhook).

### Data and retention

Settings > Data and retention lists the stores: issues and events, history samples, notices, MCP activity, AI spend, settings activity, sign-in events, sessions, SMART tests and reviews, notification gate, check results, check history, Telegram buttons and snapshots. Each has a retention key in days (snapshots: a count to keep), except Telegram buttons, whose rows are kept a fixed time. "Check results" holds the raw results of the probe checks; "Check history" holds their hourly totals and state changes. The keys added with the notices store default to `0`, which keeps everything, so an upgrade deletes nothing from those; sign-in events are kept 365 days and ended sessions 7 days. "Apply now" runs the deletion for one store at once. Snapshots can be taken at once unless `storage.snapshot.keep` is `0`.

"Compact the database" runs `VACUUM`. It needs free disk space in the database folder of twice the database plus its write-ahead log, and it blocks all reads and writes until it ends. SQLite's temporary files go to a `tmp` folder next to the database.

## Top level

| Key | Default | Meaning |
|---|---|---|
| `listen` | `127.0.0.1:8080` | Listen address. Environment only: `PANOPTICON_LISTEN`. The image sets `:8080`; Compose publishes it |
| `database` | `panopticon.db` | SQLite file. Environment only: `PANOPTICON_DATABASE`. The image sets `/data/panopticon.db` |
| `stale_after` | `5m` | A node or item with nothing received for this long is stale |
| `settle_window` | `180s` | How long a child's raise waits for a failure-passing ancestor to go down before opening its own issue. `0s` opens at once |
| `boot_grace` | `300s` | After a node comes back, delivery-failure raises on it and availability raises of the nodes that depend on it wait this long. `0s` switches it off |
| `maintenance.paging_channels` | every telegram and webhook channel | Channel ids a maintenance window holds and digests collect for. Only telegram and webhook channels can be listed |
| `maintenance.switch_for` | `2h` | How long a window opened by the Home Assistant switch lasts after the last "on" |
| `digest.timezone` | `vault.timezone` | IANA time zone of digest times (`digest: daily HH:MM` on a rule) and of the times in maintenance notices |
| `public_url` | none | Address of the UI, for links in messages and notes. Must start with `http://` or `https://` |

## mqtt (removed)

MQTT brokers are integrations: they are added in Settings > Integrations and stored in the database, and a password is stored sealed or named by an `env:` or `file:` reference. The old `mqtt:` block of a config file is moved into a broker instance by the one-time import. See [MQTT and server-status](../mqtt/) for the move and [MQTT broker](../../integrations/mqtt-broker/) for the integration.

## ingest

| Key | Meaning |
|---|---|
| `ingest.senders` | List of webhook senders, each with its own bearer token |
| `ingest.senders[].name` | Sender name; items it sends get the source `webhook:<name>`. Unique |
| `ingest.senders[].token_env` | Reference to the token, at least 16 characters: a token stored sealed (`secret:list:ingest.senders/<name>/token_env`) or `env:PANOPTICON_INT_<NAME>` |

Without senders, `POST /api/ingest` answers `404`. See [Webhook ingest](../webhook-ingest/).

## auth

| Key | Default | Meaning |
|---|---|---|
| `auth.mode` | `local` | `local`, `oidc`, `both` or `none`. `none` switches sign-in off, which is allowed only on a loopback listen address, and is set only through the environment. Switching sign-in on or off needs a restart; changes among `local`, `oidc` and `both` apply at once. Environment: `PANOPTICON_AUTH_MODE` |
| `auth.session_ttl` | `12h` | A session ends after this long without use. At least `60s` |
| `auth.session_max` | `720h` | A session ends this long after sign-in. At least `60s` |
| `auth.trusted_proxies` | none | Addresses and networks whose `X-Forwarded-For` and `X-Forwarded-Proto` are believed. Set it to the reverse proxy's address, or every client looks like the proxy and shares one failure limit |
| `auth.oidc.issuer` | | Issuer URL of the identity provider. Environment: `PANOPTICON_OIDC_ISSUER` |
| `auth.oidc.client_id` | | Client id. Environment: `PANOPTICON_OIDC_CLIENT_ID` |
| `auth.oidc.client_secret_env` | | The client secret: `PANOPTICON_OIDC_CLIENT_SECRET`, or a secret stored sealed in Settings |
| `auth.oidc.redirect_url` | | `<public address>/auth/callback` |
| `auth.oidc.scopes` | `openid profile email` | Scopes to request |
| `auth.oidc.allowed_groups` | none | When set, one of these must appear in the `groups` claim |
| `auth.oidc.admin_groups` | none | When set, only these groups are administrators and the other allowed users are viewers. Unset: every allowed user is an administrator |
| `auth.oidc.name` | `single sign-on` | Provider name on the sign-in page button |

No key here is required for an install that has none of them: the default is local accounts, and the first administrator is created at `/auth/setup` with the token from the log. Break-glass users are optional and come from `PANOPTICON_BASIC_USER_<NAME>` variables, not from a setting. All `auth.*` keys can be saved in Settings > Sign-in except where the environment sets them. See [Authentication](../authentication/).

## probes

| Key | Default | Meaning |
|---|---|---|
| `probes.from_map` | `false` | Add a TCP check for every map node with an address and no `probe:none` tag |
| `probes.from_map_port` | `22` | Port of those checks |
| `probes.concurrency` | `16` | Checks running at once |
| `probes.defaults.interval` | `60s` | Time between runs; at least `5s` |
| `probes.defaults.timeout` | `5s` | Timeout of one run |
| `probes.defaults.down_after` | `2` | Consecutive failures before a check is down |
| `probes.defaults.back_after` | `2` | Consecutive successes before it is up again |
| `probes.checks[].id` | | Check id, no spaces or slashes, unique per node |
| `probes.checks[].node` | | Map node the check belongs to. A check whose node is not on the map does not run |
| `probes.checks[].type` | | `tcp`, `http`, `tls` or `dns` |
| `probes.checks[].target` | | `host[:port]` for tcp (port 22 by default) and tls (443 by default, an `https://` URL also works); a URL for http; a name for dns (`_service._proto.name` for SRV, an address for PTR) |
| `probes.checks[].interval`, `timeout`, `down_after`, `back_after` | from `defaults` | Per-check timing |
| `probes.checks[].expect_status` | `200` | http: expected status |
| `probes.checks[].keyword` | none | http: text that must appear in the first 1 MiB of the body |
| `probes.checks[].json_path` | none | http: [JSON field](../probes/#json-field) of the body, such as `checks.db.ok` or `items[0].state` |
| `probes.checks[].json_expect` | none | http: the text the field at `json_path` must read; empty means the path must exist. Needs `json_path` |
| `probes.checks[].record` | `A` | dns: `A`, `AAAA`, `CNAME`, `MX`, `TXT`, `NS`, `SRV` or `PTR` |
| `probes.checks[].resolver` | the container's resolver | dns: server to ask, `host[:port]`, port 53 by default |
| `probes.checks[].expect` | none | dns: list of values that must all be in the answer; empty means at least one record |
| `probes.checks[].insecure` | `false` | http, tls: skip certificate verification |
| `probes.checks[].expect_failure` | `false` | Any type: healthy only while the target [does not answer](../probes/#checks-that-must-not-answer) |
| `probes.checks[].affects_node` | `true` for tcp without `expect_failure`, `false` otherwise | Whether the check decides the node's availability. `true` is refused with `expect_failure` |
| `probes.groups[].node` | | A network node whose state comes from its members |
| `probes.groups[].min_down` | `1` | Members that must be down for the group node to be down |
| `probes.groups[].members` | nodes tagged `group:<node>` | Member node ids |

See [Probes](../probes/).

## channels

| Key | Default | Meaning |
|---|---|---|
| `channels[].id` | | Lowercase letters, digits, `-` and `_`, up to 64 characters. Unique |
| `channels[].type` | | `telegram`, `mqtt`, `webhook` or `vault`. One vault channel at most |
| `channels[].enabled` | `true` | A disabled channel gets nothing |
| `channels[].events` | `[raised, worse]` for telegram, `[all]` otherwise | Event kinds the channel gets when a rule does not route that kind itself |
| `channels[].settings` | | Per type, see [Channels](../channels/). A key ending in `_env` holds a secret reference (stored sealed in Settings, or `env:PANOPTICON_INT_<NAME>`), which must resolve when the channel is enabled |

## vault

| Key | Default | Meaning |
|---|---|---|
| `vault.issues_dir` | none | Issues folder inside the vault copy, as mounted in the container. Required when a vault channel is enabled |
| `vault.poll_every` | `60s` | How often notes are read back; at least `1s` |
| `vault.timezone` | `UTC` | IANA time zone for dates in notes and for `snooze 18:30` |
| `vault.grace` | `10m` | How long an issue must have been active before it gets a note. From `1m` to `24h`. See [Issue notes](../../user-guide/issue-notes/#which-issues-get-a-note) |
| `vault.note_link` | none | URL template for the link to an issue's note, such as an `obsidian://open?vault=...&file=...` address. It must contain `{file}`, replaced by the note's file name without `.md`, percent-encoded with spaces as `%20`. Empty hides the link |

## outbox

| Key | Default | Meaning |
|---|---|---|
| `outbox.backoff_base` | `30s` | First retry delay; doubles on each failure |
| `outbox.backoff_max` | `30m` | Longest retry delay |
| `outbox.max_attempts` | `20` | Attempts before a delivery is marked failed |

## storage

| Key | Default | Meaning |
|---|---|---|
| `storage.snapshot.keep` | `7` | Snapshots kept. `0` switches snapshots off. Negative values are rejected |
| `storage.snapshot.at` | `03:30` | Time of day of the daily run, `HH:MM`, in `digest.timezone` |
| `storage.snapshot.dir` | `snapshots` next to the database | Snapshot folder, created when missing |
| `storage.retention.resolved_days` | `400` | Resolved issues, with their events, deliveries and note links, are deleted this many days after they resolved. `0` keeps everything. Negative values are rejected. Open issues are never deleted |
| `storage.retention.notices_days` | `0` | Notices that are sent or failed are deleted this many days after they were created. A notice still waiting to be sent stays. `0` keeps everything |
| `storage.retention.mcp_audit_days` | `0` | MCP activity rows older than this many days are deleted. `0` keeps everything. Independently of this key, the table holds at most the newest 5000 rows |
| `storage.retention.spend_days` | `0` | AI spend rows older than this many days are deleted. `0` keeps everything |
| `storage.retention.settings_audit_days` | `0` | Settings activity rows older than this many days are deleted. `0` keeps everything |
| `storage.retention.auth_events_days` | `365` | Sign-in events older than this many days are deleted. `0` keeps everything |
| `storage.retention.sessions_days` | `7` | Expired and revoked sessions are deleted this many days after they ended. `0` keeps everything |
| `storage.retention.gate_days` | `400` | Notification gate decisions and their feedback older than this many days are deleted, except decisions a held or waiting delivery still points to. `0` keeps everything. Telegram button rows are deleted 30 days after they expire, with no key |
| `storage.retention.smart_payload_days` | `730` | The raw `smartctl` payload of SMART test results older than this many days is cleared, except on the 3 newest tests of each disk. The result rows stay. `0` keeps every payload |
| `storage.retention.check_results_days` | `7` | Raw results of the probe checks older than this many days are deleted. `0` keeps everything |
| `storage.retention.check_rollups_days` | `400` | Hourly totals and state changes of the probe checks older than this many days are deleted. `0` keeps everything |

Snapshots and retention run once a day at `storage.snapshot.at`, the snapshot first. The retention keys `storage.retention.notices_days`, `storage.retention.mcp_audit_days`, `storage.retention.spend_days` and `storage.retention.settings_audit_days` apply at the next run after they are saved; the upgrade deletes nothing because they start at `0`. See [Backups](../backups/).

## ai

AI targets are where AI tasks (triage, smart review, notification gate) run. They are saved in Settings > AI targets and stored in the database. The old `triage:` block below is imported once into targets by the file import.

| Key | Default | Meaning |
|---|---|---|
| `ai.targets` | none | List of targets. Each has `id` (required), `name`, `type` (`ssh-agent`, `anthropic`, `openai`, `openrouter`, `ollama`, `openai-compatible`, `webhook`, `mqtt`), `enabled`, `timeout`, `daily_cap_usd`, `notes` and the section of its type |
| `ai.targets[].ssh` | | `host`, `port` (22), `user`, `command`, `agent_label`, `model_hint`, `key_env`, `known_hosts_env`, `pinned_host` (one known_hosts line) |
| `ai.targets[].api` | | `endpoint`, `model`, `key_env`, `effort`, `tokens_per_run`, `in_usd_per_mtok`, `out_usd_per_mtok`, `tools` (`off`, `read` default, `read-write`) |
| `ai.targets[].webhook` | | `url`, `secret_env` (HMAC-SHA256 signing secret) |
| `ai.targets[].mqtt` | | `prefix`, `broker` (id of an MQTT broker integration; empty is the default broker). A target saved in Settings with an id that is not an MQTT broker integration is refused; a target in this file with such an id logs a warning when it is built and each call fails with the broker error |
| `ai.tasks.triage.min_interval` | `5m` | Shortest time between two runs for one issue. Alias of `triage.min_interval`; the new key wins when both are set |
| `ai.tasks.triage.max_bundle_bytes` | `120000` | Cap of the context bundle, at least `8000`. Alias of `triage.max_bundle_bytes` |
| `ai.tasks.smart-review.cap_share` | `0.5` | Share of a target's daily cost cap (above 0, up to 1) that SMART reviews may spend, so triage keeps the rest. A target without a cap is not limited by it |
| `ai.tasks.smart-review.model` | `sonnet` | Model hint sent with each review. An explicit empty string uses the target's own model. Only `ssh-agent` targets use the hint |
| `ai.tasks.notify-gate.cap_share` | `0.2` | Share of a target's daily cost cap (0 to 1) that the notification gate may spend |
| `ai.tasks.notify-gate.model` | `sonnet` | Model hint sent to a runner with each gate request. API targets use their own model |
| `ai.tasks.notify-gate.max_bundle_bytes` | `40000` | Cap of what the gate reads for a batch, at least `4000` |

A `*_env` field holds a reference (`env:NAME`, `file:NAME`, or `secret:NAME` for a key stored in the database), never a value. Targets saved in Settings may only use `env:` names that start with `PANOPTICON_INT_`. A paid target (`anthropic`, `openai`, `openrouter`, `openai-compatible` with prices) needs `daily_cap_usd` above 0, `tokens_per_run` above 0 and prices unless the provider reports cost or the model has a built-in price (`claude-opus-5-5`: USD 4 in, 20 out per million tokens). `ollama`, `openai-compatible` without prices, `ssh-agent`, `webhook` and `mqtt` are unmetered: no cap is needed. A cap set on one is enforced only for a runner that reports its cost (an `ssh-agent` runner with `total_cost_usd`); for the others it is not. A stored API key stays with the endpoint it was stored for: changing scheme, host or port clears it. The order each task tries its targets in is saved in Settings > AI tasks; without a saved list, triage uses the other enabled targets in the order they were added.

Every target connection must pass `network.allow` (see below): add the provider host (`api.anthropic.com`) or the webhook receiver. The SSH connection of an `ssh-agent` target is not checked against `network.allow`.

## gate

The notification gate. All keys are hot and are edited in Settings > AI tasks. See [Notification gate](../notification-gate/) for what each does.

| Key | Default | Meaning |
|---|---|---|
| `gate.enabled` | `false` | The gate is on |
| `gate.paused_until` | empty | RFC 3339 time until which judged events page at once |
| `gate.kinds` | `raised`, `worse`, `reminder`, `unfolded` | Judged event kinds; an empty list means these four |
| `gate.batch_window` | `30s` | Wait for more events before asking, at least 1 s |
| `gate.timeout` | `2m30s` | A gated event is sent anyway after this |
| `gate.runner_deadline` | `1m30s` | Most a runner gets for one request, at least 15 s |
| `gate.availability.batch_window` | `0s` | Batch window for availability rules |
| `gate.availability.timeout` | `1m` | Send-anyway time for availability rules, at least 30 s |
| `gate.max_runs_per_day` | `300` | Gate requests per UTC day, at least 1 |
| `gate.max_hold` | `72h` | A held issue still open this long pages anyway, at least 1 h |
| `gate.max_hold_critical` | `12h` | The same for a critical issue, at least 1 h |
| `gate.hold_alarm_per_hour` | `10` | Holds in a rolling hour that start an alarm, at least 1 |
| `gate.instructions` | empty | The owner's words for the gate, appended to its prompt |
| `gate.feedback_examples` | `20` | Past verdicts the gate sees, 0 to 100 |
| `gate.bundle.related_max` | `20` | Related issues in the gate's bundle, 0 to 100. 0 shows none |
| `gate.bundle.related_max_bytes` | `16384` | Byte limit of the related issues section of the gate's bundle, 1024 to 65536 |
| `gate.late_review.at` | `07:30` | Daily late review, `HH:MM` in `digest.timezone` |
| `gate.late_review.critical_every` | `1h` | Late review of critical holds; `0` is off |
| `gate.summary.day` | `15` | Day of the month of the summary, 1 to 31 |
| `gate.summary.at` | `09:00` | Time of the summary, `HH:MM` in `digest.timezone` |
| `gate.summary.channels` | empty | Channels of the summary; empty means the paging channels |
| `gate.summary.send_empty` | `true` | Send a one-line summary when nothing was held |
| `gate.burst.max_pages` | `1` | Pages of one rule on one node per paging channel within the window, 0 to 50; `0` is off. Applies with the gate off too |
| `gate.burst.window` | `15m` | Sliding window of the burst cap, 1 min to 24 h |
| `gate.flood.max_per_hour` | `10` | Pages per paging channel per clock hour (in `digest.timezone`), 0 to 1000; `0` is off. Applies with the gate off too |

## telegram

Button settings for Telegram channels, in Settings > Channels. They are global; the token and `chat_id` are per channel. See [Channels](../channels/#buttons).

| Key | Default | Meaning |
|---|---|---|
| `telegram.buttons` | `true` | Send buttons and poll for presses |
| `telegram.inbound` | `poll` | How presses arrive; `poll` is the only value |
| `telegram.allowed_user_ids` | empty | Telegram user ids whose presses are accepted; empty switches the buttons off |
| `telegram.button_ttl` | `168h` | How long page buttons work, at least 1 min |
| `telegram.snooze_for` | `24h` | Length of the Snooze button, at least 1 min |

## triage

Agent triage runs only for the targets you enable. The first six keys below are live settings (Settings > AI tasks). The `triage.claudecode.*`, `triage.claudeapi.*`, `triage.webhook.*` and `triage.mqtt.*` keys are import-only: they are read only by the one-time import of an old config file, which turns them into `ai.targets` entries. Add targets in Settings > AI targets. See [Issues](../../user-guide/issues/) for how a run is asked for.

| Key | Default | Meaning |
|---|---|---|
| `triage.vault_dir` | two levels above `vault.issues_dir` | Root of the vault copy; a map node's doc path is relative to it. `docs_dir` and the issues folder must sit inside it: a note outside it, or a symlink that leaves it, is skipped and logged |
| `triage.docs_dir` | parent of `vault.issues_dir` | Folder where notes are found |
| `triage.issues_dir` | `vault.issues_dir` | Issue notes |
| `triage.order` | `[claudecode, claudeapi, webhook, mqtt]` | Order the targets are tried in; only enabled ones count. The first answer becomes an agent note in the thread |
| `triage.min_interval` | `5m` | Shortest time between two runs for one issue |
| `triage.max_bundle_bytes` | `120000` | Cap of the context bundle; at least `8000` |
| `triage.claudecode.enabled` | `false` | Claude Code headless on another machine through an SSH gate |
| `triage.claudecode.host`, `port`, `user` | `22`, `triage` for port and user | SSH address. `host`, `key_file` and `known_hosts` are required when enabled |
| `triage.claudecode.key_file`, `known_hosts` | | Private key and the pinned host key, mounted into the container |
| `triage.claudecode.command` | `/home/ops/bin/triage-run.sh --panopticon` | The SSH command; the session id is appended |
| `triage.claudecode.model` | `opus` | `sonnet` or `opus` |
| `triage.claudecode.timeout` | `330s` | Covers the SSH round trip |
| `triage.claudecode.daily_cap_usd` | `0` | Cap from the cost Claude Code reports; `0` is no cap |
| `triage.claudeapi.enabled` | `false` | The Claude API, run by Panopticon. Needs the key variable, `tokens_per_issue` and `daily_cap_usd` |
| `triage.claudeapi.api_key_env` | `ANTHROPIC_API_KEY` | Variable holding the key |
| `triage.claudeapi.base_url` | the API's own | Overrides the API address (tests, proxies). The settings page refuses a change to another host, because the key would follow it: use a Claude API target in the target editor |
| `triage.claudeapi.model` | `claude-opus-5-5` | Model |
| `triage.claudeapi.effort` | `high` | `low`, `medium`, `high`, `xhigh` or `max` |
| `triage.claudeapi.timeout` | `10m` | One run |
| `triage.claudeapi.tokens_per_issue` | none, required | Input plus output tokens one run may use |
| `triage.claudeapi.daily_cap_usd` | none, required | Daily spend cap |
| `triage.claudeapi.input_usd_per_mtok`, `output_usd_per_mtok` | `4`, `20` | Prices the cap is counted with |
| `triage.claudeapi.fallbacks` | `true` | The API's server-side refusal fallback |
| `triage.webhook.enabled` | `false` | POST the payload to a URL |
| `triage.webhook.url`, `secret_env`, `timeout` | `60s` timeout | http or https URL, the variable holding the HMAC-SHA256 secret (required), timeout |
| `triage.mqtt.enabled` | `false` | Publish requests on MQTT |
| `triage.mqtt.prefix`, `timeout` | `homelab/triage`, `10m` | Requests go to `<prefix>/requests/<id>`, replies come on `<prefix>/replies/<session>` |
| `triage.mqtt.broker` | none | Id of the MQTT broker integration to publish on; empty is the default broker. Saving an id that is not an MQTT broker integration in Settings is refused; a stored id whose broker was deleted later is kept and reported when it is used |

The `claudeapi` target and the `triage` MCP actor get the read tools and the [write tools](../mcp-write-tools/); every write is recorded with the actor `triage`.

## history

The sources of "Test against last 7 days" on the Rules screen ([POST /api/rules/{id}/test](../../api-reference/rules-issues/)) and of the dashboard time series. Per item, the first source in `history.sources` that is reachable and covers the item wins; the Rules screen can also force one source.

A source is an integration instance that serves history, or the own history. Add the instances in Settings > Integrations: a [Home Assistant](../../integrations/home-assistant/) instance and an [OpenObserve](../../integrations/openobserve/) instance both serve history. Then choose and order them in Settings > History sources, which lists every instance that can serve history, switched on or off, and `own`. Instances added, changed or removed there count without a restart.

| Key | Default | Meaning |
|---|---|---|
| `history.sources` | `[home_assistant, own]` | Order the sources are asked in. Each entry is an integration instance id, or `own`. An entry must match `^[a-z0-9][a-z0-9_-]{0,31}$`; duplicates are refused. A listed instance that does not exist, is switched off or does not serve history is skipped, and Settings lists it as missing with the reason. The type names `home_assistant` and `openobserve` are still accepted in a file: each means every enabled instance of that type, by id |
| `history.retention` | `168h` | How long the own history keeps item values; at least `1h`, or `0s` to switch it off |
| `history.sample_every` | `5m` | The own history stores every value change and an unchanged value at most once per this interval; at least `10s` |

The source names in answers (`series[].source`, the rule test's `sources`) are the instance ids, `own` or `none`.

### Old keys

This list of old keys is not exhaustive: every `history.home_assistant.*` and `history.openobserve.*` key, and `mqtt.server_status.*`, is import-only. The `history.home_assistant.*` and `history.openobserve.*` keys of an old config file (url, token and password variables, timeout, registry refresh, step, map) are not settings any more. The one-time import ([Upgrades](../upgrades/#the-config-file-is-gone)) moves them into integration instances: it binds an existing instance of that type with the same address (and, for OpenObserve, the same organization), or creates `home-assistant` or `openobserve-1`. The token or password is read from the variable the old key named and stored sealed as `secret:int.<id>.token` or `secret:int.<id>.password`. The OpenObserve organization, stream, user, step, timeout and key map are copied; the old Home Assistant timeout and registry refresh are dropped. `history.sources` is rewritten to name the instances. Without `PANOPTICON_SECRETS_KEY` nothing is written and the file keeps being read until a restart with the key.

The new Home Assistant instance has no entities selected, so nothing comes in as items until you choose entities in the picker. An OpenObserve key map, with the queries, is described on the [OpenObserve](../../integrations/openobserve/#the-key-map) page.

### Home Assistant token

Create a user in Home Assistant for Panopticon that is not an administrator, sign in as that user and create a long-lived access token on its profile page (Security). Home Assistant has no read-only role: a non-administrator user cannot change the configuration, but it can still call services, so keep the token on the Panopticon host only. Store it as the Home Assistant integration's token, see [Home Assistant](../../integrations/home-assistant/#create-the-home-assistant-user-and-token). Panopticon only reads the entity registry (websocket) and the recorder history (REST). The token never appears in a log line, an error or an API answer.

### Own history size

Rows are about 23 bytes each on disk (measured: 1.41 million rows of 140 items over 7 days in 32.7 MB). With 14 hosts of 100 items reporting every 60 s, the worst case is every item changing on every report: 1 400 items x 10 080 rows a week = 14.1 million rows, about 330 MB. Values that hold still cost one row per `sample_every`, 2 016 rows a week per item at 5 minutes; with about 40 % of items changing on every report the history holds about 7.3 million rows, about 170 MB. Rows older than `retention` are deleted every hour. SQLite reuses the freed pages, so the file stays near its peak instead of growing. Rows are written with the state flush every 5 s, in one transaction, off the ingest path.

## network

| Key | Default | Meaning |
|---|---|---|
| `network.allow` | `[10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, fc00::/7]` | CIDRs, single addresses and host names Panopticon may connect to, for integrations and AI targets. Host names only keep the private ranges and add the names (provider API hosts, a webhook receiver); a CIDR or single address replaces them. For AI targets, loopback and this host's addresses are reachable only through a single-address entry such as `127.0.0.1`, never a range or a host name. Loopback, link-local, this host's addresses and its default gateway need an entry in the instance's own `allow_networks`. A change saved in Settings applies at once to new connections |


## integrations

Connections to other sources ([Integrations API](../../api-reference/integrations/)). Instances are added in Settings > Integrations and stored in the database.

| Key | Default | Meaning |
|---|---|---|
| `integrations.secrets_dir` | none | Folder of one-file-per-secret mounts. `file:<name>` reads `<secrets_dir>/integrations/<name>`. Empty switches `file:` references off. It must be writable for the "Paste key" button, which writes the key files there (folder mode `0700`, files `0600`). Keep it outside the database folder so backups never contain keys |
| instances | none | `id`, `type`, `name`, `enabled` (default `true`) and `config`, the same fields as the form. Secret fields hold `env:PANOPTICON_INT_<NAME>`, `file:<name>` or `secret:<name>` (a key stored sealed in the database; needs `PANOPTICON_SECRETS_KEY`) |

## Example `.env`

`.env` next to `compose.yaml`, mode 600. Compose passes it to the container (`env_file`) and also reads `PANOPTICON_BIND` and `PANOPTICON_TAG` from it for the port and image tag. `deploy/.env.example` in the repository has the same variables with comments.

```sh
PANOPTICON_BIND=127.0.0.1:8080
PANOPTICON_SECRETS_KEY=...
PANOPTICON_BASIC_USER_ADMIN='$argon2id$v=19$m=65536,t=3,p=4$...'
PANOPTICON_AUTH_MODE=both
PANOPTICON_OIDC_ISSUER=https://auth.example.net/application/o/panopticon/
PANOPTICON_OIDC_CLIENT_ID=panopticon
PANOPTICON_OIDC_CLIENT_SECRET=...
PANOPTICON_INT_HA_TOKEN=...
```

Quote hashes in single quotes, or Compose expands their `$` signs. Generate random keys with `openssl rand -base64 48`. `PANOPTICON_SECRETS_KEY` is needed only to store secrets in Settings. Everything else, such as probes, channels, retention and the vault, is edited in Settings.
