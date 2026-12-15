---
title: Configuration reference
description: Every key of panopticon.yaml, its default, and how secrets are passed.
---

Panopticon reads one YAML file, passed with `-config`. In the container image the default command is `-config /config/panopticon.yaml`. The file holds no secret values: every key ending in `_env` names an environment variable, which you set in `.env` next to `compose.yaml`.

Panopticon checks the whole file at start and refuses to start with a message naming the key at fault, for example `auth.basic: environment variable PANOPTICON_HASH_ADMIN is empty`.

## Command line

```
panopticon -config panopticon.yaml [-addr :8080] [-demo] [-import-map file.json]
panopticon hash-password      reads a password on stdin, prints a bcrypt hash
panopticon health [url]       exits 0 when /api/health answers 200
```

| Flag | Meaning |
|---|---|
| `-config` | Config file. Without it the defaults apply: loopback only, no auth, no MQTT broker |
| `-addr` | Listen address, overrides `listen` |
| `-demo` | Serve fixed sample hosts and issues; probes do not run |
| `-import-map` | Import an `outage-dependencies.json` into the map at start, then serve. Safe to repeat |

`hash-password` refuses passwords shorter than 12 characters and uses bcrypt cost 12. `health` defaults to `http://127.0.0.1:8080/api/health` and is the image's container health check.

## Settings in the UI

Most keys below can also be edited in Settings. A value comes from the first of these that has it:

1. The environment
2. The config file: a key present in the YAML counts as set, even with its default value
3. The database, where Settings saves
4. The default

A key set by a higher source shows its value and the source in Settings, read only. A value stored in the database for a key the file later sets is overridden: the page says so and offers "Clear stored value". Clearing returns the key to the file, the environment or the default. Settings never writes the config file.

### Environment names

The environment name of a scalar key is `PANOPTICON_` plus the path in upper case with dots as underscores: `storage.retention.resolved_days` is `PANOPTICON_STORAGE_RETENTION_RESOLVED_DAYS`. A few keys have a shorter fixed name, listed in `GET /api/config/schema` as `envName`. Lists and maps (channels, probes, senders and so on) have no environment form.

### Reload classes

| Class | Keys | What a save does |
|---|---|---|
| bootstrap | `listen`, `database` | Read from the file or the environment only; shown read only |
| restart | timing keys such as `stale_after`, `settle_window`, `boot_grace`, `public_url`, `auth.basic.users`, `probes.concurrency`, `integrations.secrets_dir`, the vault folders | Saved in the database and read at the next start; the page shows "Restart needed" |
| hot | everything else: the sign-in settings (`auth.*` except the environment users), retention, snapshots, maintenance, digest, outbox, vault grace and poll, history, probe defaults, channels, the outbound allowlist | Applied within 5 seconds of saving |

A key that cannot change safely while running is restart, never forced hot. A hot reload does not drop an MQTT broker connection or the outbox. Saving an MQTT broker integration reconnects that broker only, without a restart. "Restart now" in Settings stops Panopticon with exit code 75; the container needs a restart policy (`restart: unless-stopped` or `on-failure`), otherwise it stays stopped.

If a stored database value fails its checks at start, that row is skipped and logged, the key falls back to the default and the page shows the error on the key. A bad value in the file or the environment still stops the start.

### Secrets

Secrets saved in Settings are stored in the database, sealed with AES-256-GCM. The key is derived from the environment variable `PANOPTICON_SECRETS_KEY`: 32 bytes or more, random. Only the length is checked, so use a random key:

```sh
openssl rand -base64 48
```

Without the variable no secret can be stored: the API answers `412` and Settings says "Secrets cannot be stored: PANOPTICON_SECRETS_KEY is not set. Set it in the environment, or name a variable here". There is no generated key file.

A secret is read from the first of these that has it: the variable the file names (`*_env`), the key's fixed variable, the database. A secret value never appears in an API response, a log line, an export, a triage bundle or the settings activity.

If the key changes, stored secrets read as unset and unreadable: "Stored with a key this Panopticon no longer has. Enter it again". Panopticon keeps running. If a feature the file enables has an unreadable stored secret as its only secret, the start fails with a message naming the secret; restore the old key, set the variable the file names, or remove the feature from the file.

#### Back up the secrets key

If the key is lost, every stored secret is lost: the database holds only sealed values. Settings, Data and retention has a card "Back up the secrets key" with the key id, the time and user of the last backup and a button "Download key backup". The button asks for a confirmation ("Anyone with this file can read every stored secret. Keep it in a password manager."), then downloads `panopticon-secrets-key-<key id>.txt`: the key, its id, the address of this instance and how to restore it. A banner stays on the page until a backup has been made once.

The download is `POST /api/config/secrets-key/export` with `{"confirm": true}`. It answers `400` without the flag, `403` when the request does not come from a page of the same host (Origin or Referer; the host of `public_url` also counts, so set it when a proxy rewrites the Host header) and when `auth.mode` is `none`, `405` for any other method, `412` when no key is set and `429` after three downloads in an hour. The answer is `text/plain` with `Cache-Control: no-store` and is never logged. Each download is written to the settings activity as `secrets-key-export` with the user, never the key, and its time, user and key id are kept as a settings entry of their own. With `auth.mode: none` the download is refused, because anyone who reaches the port could take it; copy `PANOPTICON_SECRETS_KEY` from the environment instead. Only administrators can download it, and the request needs proof: `currentPassword` for a local account or an environment user signed in at the form, a provider sign-in within the last 15 minutes for an OIDC administrator; HTTP basic of an environment user needs nothing more.

To restore, set `PANOPTICON_SECRETS_KEY` in the environment to the key in the file and restart; the key id in Settings must match the one in the file. A changed key is not converted: stored secrets read as unset and unreadable and each one is entered again, because there is no automatic re-encryption. The backup file is as sensitive as every secret stored with it. The "last backup" time is kept with the settings, so it stays when the retention of the settings activity deletes the entry. The limit of three downloads an hour also holds across a restart.

### List settings

Channels, ingest senders, probe checks and groups, and integration instances are lists. Rows saved in Settings are stored in the database; rows in the file stay read only and win over a database row of the same id. A row's secret field holds a reference:

| Reference | Reads |
|---|---|
| `secret:list:<list>/<id>/<field>` | A secret stored for that row in the database |
| `env:PANOPTICON_INT_<NAME>` | An environment variable; the `PANOPTICON_INT_` prefix is required, so a row cannot point at the secrets key or other variables |
| `file:<NAME>` | The file `<integrations.secrets_dir>/integrations/<NAME>` |

A `secret:` reference to any other stored secret is refused. `auth.basic.users` is a list-like setting that only the config file can set; Settings shows it read only. Channels have an editor on Settings > Channels (see [Channels](../channels/#the-channel-editor)); a saved channel is a row of the list `channels`, and a failed save names the row (`item`) and the field. A channel secret is stored as `secret:list:channels/<id>/settings.token_env` (Telegram) or `settings.secret_env` (webhook).

### Export and import

`GET /api/config/export` returns the values stored in the database as one YAML document (`?section=` limits it to one page). Secret values are never exported; stored secrets appear only as a trailing block of comments. "Copy as YAML" in the header of each Settings page copies that export for the page. "Import YAML", next to it on the configuration pages (`POST /api/config/import`), takes such a document and shows a plan first (`?dry_run=1`): added, changed, unchanged and skipped keys. A document holding a secret value (`api_key: sk-...`) is refused as a whole. A key is skipped, with its reason, when the file sets it, when the environment sets it, when it is a bootstrap key, or when it is a `*_env` variable name, which only the config file can set. An import never deletes rows it does not name.

To manage values that are in the config file from the web UI, use "Copy to the database" in the notice above the Settings pages (`POST /api/config/adopt`). It stores a copy of each file value the database can hold. Nothing changes while the file still sets the key; delete the copied lines from `panopticon.yaml` and restart, and the stored copies apply and can be edited. Variable names (`*_env`), bootstrap keys such as `listen` and `database`, `auth.mode: none`, AI targets (use "Move to database" on Settings > AI targets) and list rows that read a variable without the `PANOPTICON_INT_` prefix stay in the file.

### Data and retention

Settings > Data and retention lists nine stores: issues and events, history samples, notices, MCP activity, AI spend, settings activity, sign-in events, sessions and snapshots. Each has a retention key in days (snapshots: a count to keep). The keys added with the notices store default to `0`, which keeps everything, so an upgrade deletes nothing from those; sign-in events are kept 365 days and ended sessions 7 days. "Apply now" runs the deletion for one store at once. Snapshots can be taken at once unless `storage.snapshot.keep` is `0`.

"Compact the database" runs `VACUUM`. It needs free disk space in the database folder of twice the database plus its write-ahead log, and it blocks all reads and writes until it ends. SQLite's temporary files go to a `tmp` folder next to the database.

## Top level

| Key | Default | Meaning |
|---|---|---|
| `listen` | `127.0.0.1:8080` | Listen address. In the container use `:8080` and let Compose publish it |
| `database` | `panopticon.db` | SQLite file. In the container use `/data/panopticon.db` |
| `stale_after` | `5m` | A node or item with nothing received for this long is stale |
| `settle_window` | `180s` | How long a child's raise waits for a failure-passing ancestor to go down before opening its own issue. `0s` opens at once |
| `boot_grace` | `300s` | After a node comes back, delivery-failure raises on it and availability raises of the nodes that depend on it wait this long. `0s` switches it off |
| `maintenance.paging_channels` | every telegram and webhook channel | Channel ids a maintenance window holds and digests collect for. Only telegram and webhook channels can be listed |
| `maintenance.switch_for` | `2h` | How long a window opened by the Home Assistant switch lasts after the last "on" |
| `digest.timezone` | `vault.timezone` | IANA time zone of digest times (`digest: daily HH:MM` on a rule) and of the times in maintenance notices |
| `public_url` | none | Address of the UI, for links in messages and notes. Must start with `http://` or `https://` |

## mqtt (deprecated)

MQTT brokers are integrations now: they are added in Settings > Integrations, stored in the database, and a password is stored sealed or named by an `env:` or `file:` reference. The `mqtt:` block of the file is read only to migrate an old setup, and is not shown in Settings > General.

| Key | Default | Meaning |
|---|---|---|
| `mqtt.broker` | none | Old broker URL. Read once to create the broker instance |
| `mqtt.username` | none | Old broker user |
| `mqtt.password_env` | none | Old variable holding the password |
| `mqtt.client_id` | `panopticon` | Old client id; kept by the migration |
| `mqtt.server_status.base_topic`, `discovery_prefix`, `shutdown_grace` | `server-status`, `homeassistant`, `10m` | Old agent settings; moved into the instance |

Once an MQTT broker instance exists these keys are ignored. Panopticon logs the ignored keys once at start, and Settings asks you to delete the `mqtt:` block from the file. See [MQTT and server-status](../mqtt/) for the migration and [MQTT broker](../../integrations/mqtt-broker/) for the integration.

## ingest

| Key | Meaning |
|---|---|
| `ingest.senders` | List of webhook senders, each with its own bearer token |
| `ingest.senders[].name` | Sender name; items it sends get the source `webhook:<name>`. Unique |
| `ingest.senders[].token_env` | Variable holding the token, at least 16 characters |

Without senders, `POST /api/ingest` answers `404`. See [Webhook ingest](../webhook-ingest/).

## auth

| Key | Default | Meaning |
|---|---|---|
| `auth.mode` | unset | `local`, `oidc`, `both` or `none`. Unset means `oidc` when an `auth.oidc` block exists, else `local`. `none` switches sign-in off, which is allowed only on a loopback listen address. Switching sign-in on or off needs a restart; changes among `local`, `oidc` and `both` apply at once. Environment: `PANOPTICON_AUTH_MODE` |
| `auth.session_ttl` | `12h` | A session ends after this long without use. At least `60s` |
| `auth.session_max` | `720h` | A session ends this long after sign-in. At least `60s` |
| `auth.trusted_proxies` | none | Addresses and networks whose `X-Forwarded-For` and `X-Forwarded-Proto` are believed. Set it to the reverse proxy's address, or every client looks like the proxy and shares one failure limit |
| `auth.basic.users[].name` | | Optional. Environment user: administrator, never locked, works for scripts. No colons, unique |
| `auth.basic.users[].password_hash_env` | | Variable holding a bcrypt hash from `panopticon hash-password` |
| `auth.oidc.issuer` | | Issuer URL of the identity provider. Environment: `PANOPTICON_OIDC_ISSUER` |
| `auth.oidc.client_id` | | Client id. Environment: `PANOPTICON_OIDC_CLIENT_ID` |
| `auth.oidc.client_secret_env` | | Variable holding the client secret. Without a name in the file, `PANOPTICON_OIDC_CLIENT_SECRET`, or a secret stored sealed in Settings |
| `auth.oidc.redirect_url` | | `<public address>/auth/callback` |
| `auth.oidc.scopes` | `openid profile email` | Scopes to request |
| `auth.oidc.allowed_groups` | none | When set, one of these must appear in the `groups` claim |
| `auth.oidc.admin_groups` | none | When set, only these groups are administrators and the other allowed users are viewers. Unset: every allowed user is an administrator |
| `auth.oidc.name` | `single sign-on` | Provider name on the sign-in page button |

No key here is required for an install that has none of them: the default is local accounts, and the first administrator is created at `/auth/setup` with the token from the log. Environment users are optional. All `auth.*` keys can be saved in Settings > Sign-in except where the file or the environment sets them. See [Authentication](../authentication/).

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
| `probes.checks[].type` | | `tcp`, `http` or `tls` |
| `probes.checks[].target` | | `host[:port]` for tcp (port 22 by default) and tls (443 by default, an `https://` URL also works); a URL for http |
| `probes.checks[].interval`, `timeout`, `down_after`, `back_after` | from `defaults` | Per-check timing |
| `probes.checks[].expect_status` | `200` | http: expected status |
| `probes.checks[].keyword` | none | http: text that must appear in the first 1 MiB of the body |
| `probes.checks[].insecure` | `false` | http, tls: skip certificate verification |
| `probes.checks[].affects_node` | `true` for tcp, `false` otherwise | Whether the check decides the node's availability |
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
| `channels[].settings` | | Per type, see [Channels](../channels/). A key ending in `_env` names a variable, which must be set when the channel is enabled |

## vault

| Key | Default | Meaning |
|---|---|---|
| `vault.issues_dir` | none | Issues folder inside the vault copy, as mounted in the container. Required when a vault channel is enabled |
| `vault.poll_every` | `60s` | How often notes are read back; at least `1s` |
| `vault.timezone` | `Europe/Berlin` | IANA time zone for dates in notes and for `snooze 18:30` |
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
| `storage.retention.smart_payload_days` | `730` | The raw `smartctl` payload of SMART test results older than this many days is cleared, except on the 3 newest tests of each disk. The result rows stay. `0` keeps every payload |

Snapshots and retention run once a day at `storage.snapshot.at`, the snapshot first. The retention keys `storage.retention.notices_days`, `storage.retention.mcp_audit_days`, `storage.retention.spend_days` and `storage.retention.settings_audit_days` apply at the next run after they are saved; the upgrade deletes nothing because they start at `0`. See [Backups](../backups/).

## ai

AI targets are where AI tasks (triage, smart review) run. They are set in the file (`ai.targets`, read only in Settings) or saved in Settings > AI targets (stored in the database). A file target wins over a saved one with the same id. The old `triage:` block below still works: it is read as `ai.targets` entries and the start logs one deprecation line.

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

A `*_env` field holds a reference (`env:NAME`, `file:NAME`, or `secret:NAME` for a key stored in the database), never a value. Targets saved in Settings may only use `env:` names that start with `PANOPTICON_INT_`. A paid target (`anthropic`, `openai`, `openrouter`, `openai-compatible` with prices) needs `daily_cap_usd` above 0, `tokens_per_run` above 0 and prices unless the provider reports cost or the model has a built-in price (`claude-opus-5-5`: USD 4 in, 20 out per million tokens). `ollama`, `openai-compatible` without prices, `ssh-agent`, `webhook` and `mqtt` are unmetered: no cap is needed. A cap set on one is enforced only for a runner that reports its cost (an `ssh-agent` runner with `total_cost_usd`); for the others it is not. A stored API key stays with the endpoint it was stored for: changing scheme, host or port clears it. The order each task tries its targets in is saved in Settings > AI tasks, not in the file; without a saved list, triage uses `triage.order`, then the other enabled targets in file order.

Every target connection must pass `network.allow` (see below): add the provider host (`api.anthropic.com`) or the webhook receiver. A file target whose host is not listed logs one warning at start. The SSH connection of an `ssh-agent` target is not checked against `network.allow`.

```yaml
ai:
  targets:
    - id: runner
      type: ssh-agent
      enabled: true
      daily_cap_usd: 20
      ssh:
        host: 192.0.2.50
        user: triage
        command: /home/triage/bin/triage-run.sh --panopticon
        key_env: file:triage_ed25519
        known_hosts_env: file:triage_known_hosts
    - id: api
      type: anthropic
      daily_cap_usd: 5
      api: {model: claude-opus-5-5, key_env: env:PANOPTICON_INT_ANTHROPIC_KEY}
  tasks:
    triage:
      min_interval: 5m
network:
  allow: [api.anthropic.com]
```

## triage

**Deprecated:** use `ai.targets` above. The keys below are read as targets and still work.

Agent triage runs only for the targets you enable. See [Issues](../../user-guide/issues/) for how a run is asked for.

| Key | Default | Meaning |
|---|---|---|
| `triage.vault_dir` | two levels above `vault.issues_dir` | Root of the vault copy; a map node's doc path is relative to it |
| `triage.docs_dir` | parent of `vault.issues_dir` | Folder where notes are found |
| `triage.issues_dir` | `vault.issues_dir` | Issue notes |
| `triage.order` | `[claudecode, claudeapi, webhook, mqtt]` | Order the targets are tried in; only enabled ones count. The first answer becomes an agent note in the thread |
| `triage.min_interval` | `5m` | Shortest time between two runs for one issue |
| `triage.max_bundle_bytes` | `120000` | Cap of the context bundle; at least `8000` |
| `triage.claudecode.enabled` | `false` | Claude Code headless on another machine through an SSH gate |
| `triage.claudecode.host`, `port`, `user` | `22`, `triage` for port and user | SSH address. `host`, `key_file` and `known_hosts` are required when enabled |
| `triage.claudecode.key_file`, `known_hosts` | | Private key and the pinned host key, mounted into the container |
| `triage.claudecode.command` | `<triage home>/bin/triage-run.sh --panopticon` | The SSH command; the session id is appended |
| `triage.claudecode.model` | `opus` | `sonnet` or `opus` |
| `triage.claudecode.timeout` | `330s` | Covers the SSH round trip |
| `triage.claudecode.daily_cap_usd` | `0` | Cap from the cost Claude Code reports; `0` is no cap |
| `triage.claudeapi.enabled` | `false` | The Claude API, run by Panopticon. Needs the key variable, `tokens_per_issue` and `daily_cap_usd` |
| `triage.claudeapi.api_key_env` | `ANTHROPIC_API_KEY` | Variable holding the key |
| `triage.claudeapi.base_url` | the API's own | Overrides the API address (tests, proxies) |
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

The `history.home_assistant.*` and `history.openobserve.*` keys (url, token and password variables, timeout, registry refresh, step, map) are deprecated. They are read only to move them into instances, and Settings no longer shows them.

At the first start of this version, when `history.home_assistant.url` or `history.openobserve.url` is set, Panopticon:

- binds an existing instance of that type with the same address (and, for OpenObserve, the same organization). An enabled instance is preferred; when only a switched-off instance matches it is bound too, and the log warns that history needs it switched on. This works without `PANOPTICON_SECRETS_KEY`
- or creates one: `home-assistant` (`home-assistant-2` and so on when the id is taken) or `openobserve-1` (`openobserve-2`, ...). The id is never plain `openobserve`, because the type names in `history.sources` always mean every instance of that type. Creating needs `PANOPTICON_SECRETS_KEY` only when a token or password has to be stored: when the variable is empty there is nothing to seal and the instance is created without the key
- seals the token or password from the variable the old key named, as `secret:int.<id>.token` or `secret:int.<id>.password`. When the variable is empty, the instance is created with the reference and nothing stored, the log names the variable, and the instance shows an error until you enter the secret in Settings
- copies the OpenObserve organization, stream, user, step, timeout and key map. A moved Home Assistant instance gets only the address and the token: the old timeout and registry refresh are dropped
- adds the loopback or refused host to the instance's `allow_networks`, as the MQTT move does
- replaces `home_assistant` and `openobserve` in `history.sources`, when the list comes from the default or the database, by every instance of that type that served the group: the enabled instances by id, then the bound or created one, duplicates removed. An existing instance on another address keeps serving history. When the file sets `history.sources`, it is left alone, the type names keep working, and Settings lists the key as one to update

The new Home Assistant instance has no entities selected, so nothing comes in as items until you choose entities in the picker. It serves history for the entities it imports and for the agent's items.

Without `PANOPTICON_SECRETS_KEY`, nothing is created when a secret would have to be stored. The old keys keep working as before: the old sources are served under the type names, after the instances of that type, until a restart. Settings shows "History sources still come from the history settings of the config file. Set PANOPTICON_SECRETS_KEY and restart to move them into Settings > Integrations, or add them there by hand." The move runs once; after it the old keys are ignored, logged once at start and listed in Settings until you delete them from the file. While a source still runs from the old keys (the legacy mode above), its old keys are not listed, because they still drive history: `history.home_assistant.*` stays out of the list while Home Assistant is in that mode, and `history.openobserve.*` while OpenObserve is. `history.sources` is listed there too when the file sets a type name and an instance of that type exists.

An OpenObserve key map, with the queries, is described on the [OpenObserve](../../integrations/openobserve/#the-key-map) page. The old file form, for reference:

```yaml
history:
  sources: [openobserve, own]
  openobserve:
    url: http://<openobserve-host>:5080
    org: default
    user: panopticon@<domain>
    password_env: PANOPTICON_O2_PASSWORD
    map:
      - key: memory_used
        query: '100 * (1 - node_memory_MemAvailable_bytes{host="{node}"} / node_memory_MemTotal_bytes{host="{node}"})'
```

### Home Assistant token

Create a user in Home Assistant for Panopticon that is not an administrator, sign in as that user and create a long-lived access token on its profile page (Security). Home Assistant has no read-only role: a non-administrator user cannot change the configuration, but it can still call services, so keep the token on the Panopticon host only. Store it as the Home Assistant integration's token, see [Home Assistant](../../integrations/home-assistant/#create-the-home-assistant-user-and-token). Panopticon only reads the entity registry (websocket) and the recorder history (REST). The token never appears in a log line, an error or an API answer.

### Own history size

Rows are about 23 bytes each on disk (measured: 1.41 million rows of 140 items over 7 days in 32.7 MB). With 14 hosts of 100 items reporting every 60 s, the worst case is every item changing on every report: 1 400 items x 10 080 rows a week = 14.1 million rows, about 330 MB. Values that hold still cost one row per `sample_every`, 2 016 rows a week per item at 5 minutes; with about 40 % of items changing on every report the history holds about 7.3 million rows, about 170 MB. Rows older than `retention` are deleted every hour. SQLite reuses the freed pages, so the file stays near its peak instead of growing. Rows are written with the state flush every 5 s, in one transaction, off the ingest path.

## network

| Key | Default | Meaning |
|---|---|---|
| `network.allow` | `[10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, fc00::/7]` | CIDRs, single addresses and host names Panopticon may connect to, for integrations and AI targets. Host names only keep the private ranges and add the names (provider API hosts, a webhook receiver); a CIDR or single address replaces them. For AI targets, loopback and this host's addresses are reachable only through a single-address entry such as `127.0.0.1`, never a range or a host name. Loopback, link-local, this host's addresses and its default gateway need an entry in the instance's own `allow_networks`. A change saved in Settings applies at once to new connections. The old name `integrations.allow_networks` is still read from the file and logs one deprecation line; when the file sets both, `network.allow` wins |

```yaml
network:
  allow: [198.51.100.0/24, 203.0.113.0/24]
```

## integrations

Connections to other sources ([Integrations API](../../api-reference/integrations/)). Instances are usually added in Settings > Integrations and stored in the database. Instances declared here are applied at every start, shown with a "config file" stamp and read-only in the UI; one removed from the file is deleted at the next start and its nodes are kept as manual nodes. A bad entry stops the start with its index and the reason, as any other config error does.

| Key | Default | Meaning |
|---|---|---|
| `integrations.secrets_dir` | none | Folder of one-file-per-secret mounts. `file:<name>` reads `<secrets_dir>/integrations/<name>`. Empty switches `file:` references off. It must be writable for the "Paste key" button, which writes the key files there (folder mode `0700`, files `0600`). Keep it outside the database folder so backups never contain keys |
| `integrations.instances[]` | none | `id`, `type`, `name`, `enabled` (default `true`) and `config`, the same fields as the form. Secret fields hold `env:PANOPTICON_INT_<NAME>`, `file:<name>` or `secret:<name>` (a key stored sealed in the database; needs `PANOPTICON_SECRETS_KEY`) |

```yaml
integrations:
  secrets_dir: /int-secrets
  instances:
    - id: ha
      type: homeassistant
      name: Home Assistant
      config:
        url: http://203.0.113.20:8123
        token: file:ha_token
```

Settings > Integrations > Export YAML writes the instances made in the UI in this shape.

## Full example

```yaml
listen: ":8080"
database: /data/panopticon.db
stale_after: 5m
settle_window: 180s
public_url: https://panopticon.example.com

ingest:
  senders:
    - name: automation
      token_env: PANOPTICON_TOKEN_AUTOMATION

auth:
  session_ttl: 12h
  basic:
    users:
      - name: admin
        password_hash_env: PANOPTICON_HASH_ADMIN
  oidc:
    issuer: https://auth.example.com/application/o/panopticon/
    client_id: panopticon
    client_secret_env: PANOPTICON_OIDC_SECRET
    redirect_url: https://panopticon.example.com/auth/callback
    allowed_groups: [monitoring-users]

probes:
  from_map: true
  defaults:
    interval: 60s
    timeout: 5s
    down_after: 2
    back_after: 2
  checks:
    - id: files
      node: host2
      type: http
      target: https://files.example.com/status
      expect_status: 200
      keyword: '"ok":true'
    - id: cert-files
      node: host2
      type: tls
      target: files.example.com:443
  groups:
    - node: offsite
      min_down: 2

channels:
  - id: telegram
    type: telegram
    enabled: false
    events: [raised, worse]
    settings:
      chat_id: "-1001234567890"
      token_env: PANOPTICON_TELEGRAM_TOKEN
  - id: mqtt
    type: mqtt
    events: [all]
    settings:
      prefix: homelab
      broker: ""       # empty is the default MQTT broker
  - id: vault
    type: vault
    events: [all]

vault:
  issues_dir: /vault/Issues
  grace: 10m
  poll_every: 60s
  timezone: Europe/Berlin

storage:
  snapshot:
    keep: 7
    at: "03:30"
  retention:
    resolved_days: 400

outbox:
  backoff_base: 30s
  backoff_max: 30m
  max_attempts: 20

history:
  sources: [home, own]   # integration instance ids, in the order they are asked
  retention: 168h
  sample_every: 5m
```

## Environment file

`.env` next to `compose.yaml`, mode 600. Compose passes it to the container (`env_file`) and also reads `PANOPTICON_BIND` and `PANOPTICON_TAG` from it for the port and image tag.

```sh
PANOPTICON_BIND=127.0.0.1:8080
PANOPTICON_HASH_ADMIN='$2a$12$...'
PANOPTICON_OIDC_SECRET=...
PANOPTICON_TOKEN_AUTOMATION=...
PANOPTICON_TELEGRAM_TOKEN=...
PANOPTICON_INT_HA_TOKEN=...
PANOPTICON_SECRETS_KEY=...
```

Quote bcrypt hashes in single quotes, or Compose expands their `$` signs. Generate random keys with `openssl rand -base64 48`. `PANOPTICON_SECRETS_KEY` is needed only to store secrets in Settings.
