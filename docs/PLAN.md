# Plan

This is the design of the software. Milestones at the end give the order of work.

## Requirements

| # | Requirement |
|---|---|
| R1 | Monitor status of hosts, services and devices on one page |
| R2 | Decide per issue: ignore, ignore for X hours, send to triage |
| R3 | Alert dependencies (a host offline, so the service on it is offline), also drawn |
| R4 | Hardware and software map |
| R5 | Notification channels: webhook, MQTT, Telegram, issue trackers, email |
| R6 | Issue tracking in the operator's notes and/or a git forge |
| R7 | Collect statuses, KPIs and warnings from everything |
| R8 | Limits and hysteresis set in one place |
| R9 | Threaded notifications: an issue and its follow-ups stay together, with a conversation |
| R10 | Claude, or any agent, triages and diagnoses with the operator's docs as context |
| R12 | The map defines the dependencies: a parent failure opens one issue, not one per child |

R11 is unassigned. The numbering is kept as it was used in the discussion.

## Constraints

- No paid software
- The notification transport must not live inside the fleet it watches. Telegram pages; the issue threads live off-site
- At least one watcher outside Panopticon keeps paging when Panopticon or the home site is down
- Changes to hosts go through your configuration repository, not hand patches
- Secrets stay on the host that uses them and never enter a repo or the docs

## A1. What Panopticon is

One Go service with an embedded web UI and a SQLite database. It holds current state, rules, the map, open issues and their event history. It does not store logs, which stay in OpenObserve. Metric history stays where it is today (Home Assistant's recorder, OpenObserve), with one exception decided on 2026-12-07: a bounded rolling history of item values (7 days by default) that rule tests fall back on, see A12 and [DECISIONS](DECISIONS.md).

```
sources ──► ingest ──► state ──► rules ──► issues ──► channels ──► Telegram, MQTT, webhook, email
  MQTT                   │         │          │    └──► vault issue notes (Issues/)
  webhook                │         │          └──► triage targets ──► Claude API, Claude Code, webhook, MQTT
  own probes            map ──► dependencies
                         │
                        docs (read-only copy) ──► context bundles
```

## A2. Data model

| Entity | Fields | Notes |
|---|---|---|
| Node | id, name, kind (site, host, vm, container, service, device, network), parent, doc path, tags, address, origin (reported, manual), position | Everything on the map. `doc path` names the vault note, for example `ops-notes/wren.md`. A reported node was created by a source; a manual node on the map or by the import, and becomes reported once a source reports it |
| Link | id, from, to, type (runs on, powered by, network via, feeds, watches), failure passes (bool), note, origin (manual, import) | A link from A to B means A depends on B. `runs on`, `powered by` and `network via` pass failure by default; `feeds` and `watches` do not. Failure-passing links form a DAG |
| Item | id, node, key, unit, source, last value, last seen, stale after | One measured value, for example `ORION / disk / /` |
| Rule | id, name, selector, raise condition, raise for, clear condition, clear for, stale after, severity, routing, triage target, enabled | Selector picks items by node, kind, tag and key, with exclusions |
| Issue | id, fingerprint, rule, node, root issue, state (open, snoozed, ignored, resolved), severity, opened, resolved, thread ref | Fingerprint is rule plus node plus item key; one open issue per fingerprint |
| Event | issue, at, kind (raised, worse, better, folded in, paged, comment, agent note, decision, recovered, closed), actor, body | The thread. Mirrored to the issue tracker |
| Channel | id, type, config, secret ref, enabled | Telegram, MQTT, webhook, email, vault issue note |
| Triage target | id, type, config, secret ref, enabled | Claude API, Claude Code, webhook, MQTT |
| Maintenance | id, scope selector, from, until, reason | Mutes paging inside the scope; issues are still recorded |
| Decision | issue, kind (snooze, ignore, triage, unsnooze), until, source (UI, label, comment) | Read back from the issue tracker as well as set in the UI |

## A3. Ingest

- **MQTT:** subscribes to the `server-status` topics on Mosquitto (198.51.100.65:1883) directly, with no Home Assistant in between, and to any further topic patterns set in the config. A topic mapping turns each payload field into an item. The `server-status` mapping ships built in
- **Webhook:** `POST /api/ingest` with a bearer token per sender. Body: node, key, value or state, optional message and timestamp. Used by workflow pollers, OpenObserve log alerts, the systemd `OnFailure=` handler and anything else
- **Own probes:** TCP connect, HTTP(S) with expected status and keyword, and TLS certificate expiry, run from the Panopticon host. They replace external reachability scripts (decision D6)
- **Absence:** every item has `stale after`. When an item stops reporting, the rule can raise a "stale" issue. This replaces the OpenObserve absence alerts for anything that reports to Panopticon

Probes as built (`internal/probe`, settings in Settings > Probes, stored in the database):

- **No raw ICMP.** The container runs as nonroot without `NET_RAW`, so reachability is a TCP connect, port 22 by default. A host that answers neither SSH nor a configured port counts as down
- **Types:** `tcp` (`host[:port]`), `http` (URL, `expect_status` default 200, optional `keyword` in the first 1 MiB of the body), `tls` (certificate expiry). The chain is verified unless `insecure: true`; an expired certificate still reports its negative days
- **Timing:** `interval` 60 s, `timeout` 5 s, `down_after` 2 and `back_after` 2 consecutive results, the defaults; each check can override them. First run of each probe is delayed by random jitter within its interval; concurrency is bounded (default 16)
- **`from_map: true`** adds a TCP 22 check (`from_map_port` to change) for every map node with an address and no `probe:none` tag, re-read every tick, so nodes added by the import or on the Map screen are probed without config. A node with an explicit check is left out of it
- **Items on the node, source `probe`:** `probe/<id>/up` (bool, after the thresholds; absent until the state is known), `probe/<id>/latency_ms`, `probe/<id>/cert_days`. A group node also gets `probe/group/up` and `probe/group/down_members`
- **Availability:** a node is offline when none of its availability-deciding checks is up and one is down; `tcp` checks decide, `http` and `tls` do not unless `affects_node: true`. The probe sets the node's availability through the state, so the "Host unreachable" rule and the M3 folding work as for any source. It writes online only for a node it set offline (also after a restart, read from its `up` items), so a host another source reports offline stays offline. Probe observations move the node's last seen, so a pingable host whose `server-status` agent died shows up, with stale items
- **Groups (`probes.groups`):** a network node is offline when at least `min_down` member hosts are offline by their own probes. Members default to the nodes tagged `group:<node>` (set by the import), or are listed in `members`. This is `groups.min_down` of `outage-dependencies.json`. A network node can also carry a direct check: probe a TCP port of a representative address inside the tunnel, for `vpn-remote` the WireGuard hub's address from the map file. The node is offline when the group rule or the direct check says so
- A check whose node is not on the map is not run, and no probe creates a node or turns a map node into a reported one

### server-status agent contract

`server-status` is Panopticon's agent, the way a Wazuh agent reports to its manager. The contract is a few MQTT topics, opt-in on the agent through a `panopticon:` section in its config (off by default, so a Home Assistant-only host changes nothing) and read by `internal/ingest/panopticon.go`. An agent without it is read as before: discovery, values, availability and `last_seen`. The agent's half is the [Panopticon integration](https://giovi321.github.io/server-status/integrations/panopticon/) page of the server-status docs.

| Topic | Retained | From | Payload |
|---|---|---|---|
| `<base>/<node>/panopticon/manifest` | yes | agent, on every connect | version, hostname, kind (host, vm, container), parent, address, tags, doc, `interval` (s), `boot`, `started`, accepted `commands`, optional `features` (`containers`) |
| `<base>/<node>/panopticon/event` | no | agent | `start` (with `boot`, `started`, `version`), `shutdown` (with `system`: the host is going down, not only the agent) |
| `<base>/<node>/panopticon/maintenance` | yes | `server-status maintenance on\|off` | `on`, `until`, `reason` |
| `<base>/<node>/cmd/refresh` | no | Panopticon | `1`; the agent answers on `.../cmd/refresh/result` with `{ok, message}` |
| `<base>/<node>/<item>/attributes` | as the agent's `retain` | agent | JSON object with the item's detail |

Every payload carries `"v": 1`. Unknown fields are ignored; a payload with a higher `v` than Panopticon knows is ignored whole; adding an optional field keeps `v`, removing or redefining one raises it. Example manifest:

```json
{"v":1,"agent":"server-status","version":"v1.5.0","node":"wren","hostname":"wren","kind":"vm",
 "parent":"orion","address":"203.0.113.20","tags":["ha"],"doc":"ops-notes/wren.md",
 "interval":60,"boot":"2026-12-07T08:12:40Z","started":"2026-12-07T08:13:05Z",
 "commands":["refresh","restart","update"],"features":["containers"],"at":"2026-12-07T08:13:06Z"}
```

What Panopticon does with it:

- **Map:** the manifest fills the node like the import does, each declaration once, recorded in `map_imported` under `agent:<node>:<field>=<value>`, so the map wins. Kind is set when the node has none or still the reported default `host`; address and doc when empty; each tag when missing; `parent` draws a `runs_on` link (origin `agent`, failure passes) and creates the parent as a manual host node if needed, unless the node already runs on something. An edit or a deleted link on the map is never undone by a later manifest; a changed declaration (new parent, new tag) is applied once under the same rules. The parent also sets the node's reported parent, as `via_device` does
- **Per-host stale time:** a node whose manifest gives an interval is stale after 3 times the interval, at least 60 s, instead of the global `stale_after` (`State.StaleAfterFor`). It applies to the node state (Status, Map, availability rule). Threshold rules still judge item freshness by the global `stale_after` or the rule's own until the engine reads `StaleAfterFor` (follow-up below)
- **Planned shutdown:** an `offline` that follows a `shutdown` event reads `unknown` instead of `down` for `mqtt.server_status.shutdown_grace` (default 10m), so a planned reboot opens no "unreachable" issue; a host still offline after the grace is `down` and pages after the rule's `raiseFor`. A `start` event or an `online` ends it. A crash sends no event: the last will's `offline` is `down` at once. Events are not stored: a Panopticon restart during a planned reboot forgets it
- **Boot time:** `boot` from the manifest or a `start` event is kept per node and exposed as `State.LastBoot(node)`, the "node came back" signal for the boot grace (A5)
- **Maintenance:** the request is kept per node and listed by `State.AgentMaintenanceRequests()`; it has no effect until the maintenance windows of M6 read it (follow-up below)
- **Attributes:** the JSON object on an item's `attributes` topic is kept on the item (`attributes` in `GET /api/items`), in memory only, so an issue can show which units failed (`systemd_failed_list`) or which containers run. Attributes of an item with no value yet are dropped until the next cycle
- **Refresh:** `POST /api/nodes/{id}/refresh` publishes the refresh command; the agent's answer is recorded as `lastCommand` in `GET /api/nodes/{id}/agent`. Contract in [API.md](API.md#agents)

Wired in M6:

- Boot grace: the agent's boot time (`State.LastBoot`) counts as "node came back", besides the down-to-up transition and an `uptime` drop. It is exact and survives the `unknown` state of a planned reboot
- Item freshness: threshold rules judge an item stale after `State.StaleAfterFor(node)`, unless the rule sets its own `staleAfter`
- Maintenance: each entry of `State.AgentMaintenanceRequests()` becomes a window with scope `node:<node>`, source `agent`, created by `agent:<node>`, until the request's `until` or, without one, `maintenance.switch_for` moved along while the request stays. The window ends when the request goes off or disappears. A window of a request that is still on and is ended through the API is opened again on the next tick: end it on the host

## A4. Rule engine

- Evaluated on each new value and on a 15 s tick, so staleness and durations fire without new data
- **Raise:** condition true continuously for `raise for`
- **Clear:** clear condition true continuously for `clear for`. The gap between raise and clear levels is the hysteresis; an issue opens once and stays open while the value hovers
- **Worse:** a second, higher condition on the same rule escalates severity and can page again
- **Reminder:** an open issue re-announces every 24 h with its age, as external alert workflows commonly do
- **Testing a rule:** "Test against last 7 days" replays history from Home Assistant's recorder, OpenObserve or Panopticon's own rolling history, in the order set in `history.sources`, through the real engine on a fake clock, and shows when issues would have opened and closed. Read-only. Contract in [API.md](API.md#rule-test)

M2 as built: the rule type is `threshold` or `availability`. An availability rule watches the node state (down or stale) instead of an item. A stale item satisfies neither condition, so it neither raises nor clears. `worse` has its own `worseFor` (default `raiseFor`). Muting by snooze or ignore changes state only until channels exist (M4); an ignored issue stays the fingerprint's issue until it clears. Rules have no tag selector or exclusions yet, and no `notes` endpoint. "Test against last 7 days" was added later (`POST /api/rules/{id}/test`); it replays threshold rules only, since node availability has no history.

M6 as built: a rule can carry `digest: "daily HH:MM"`. Its events then reach the paging channels as one digest notice per channel per day at that time (`digest.timezone`, default `vault.timezone`); each event waits for the first such time after it. Vault and MQTT still get every event; a day without events sends nothing. Held events are stored (`digest_events`, migration 0005), so a restart loses none. A digest is per rule, not per-line dropping; that per-line logic belongs to the mixed-alert handling below.

The rule format is data, not code: a selector, comparisons on the latest value, durations. Conditions follow the shape used by Gatus (`[VALUE] > 90`), so they read the same in the UI and in exported YAML.

## A5. Dependencies and the outage logic

- **Root cause:** when a node's issue raises, Panopticon walks up the links whose `failure passes` is true. If an ancestor has an open issue or turns down within the settle window, the child is folded into the ancestor's issue as an event, not a new issue
- **Settle window:** 180 s by default, from the current outage gate. A child alert waits that long for its parent's probe to catch up before it opens its own issue. Tests must exercise the wait itself, not a mocked verdict
- **Parent recovers, child still down:** the child gets its own issue, because it now has its own cause
- **Mixed alerts:** an alert naming a down node and something else is not folded; it opens with a note naming the down node
- **Maintenance:** a scope selector and an end time; paging inside the scope is held and summarised when the window ends. Replaces an external maintenance switch, which can stay as a trigger that calls the API
- **Boot grace:** after a node boots, delivery-failure alerts (HTTP 000, 502, 503, 504) are held for 300 s
- **Digest mode:** a rule can send one daily line instead of a message per issue
- **Dependency source:** the map. `outage-dependencies.json` is imported once into links, then retired
- **Missing link:** costs a duplicate issue, never a missed one

M3 as built: any rule's raise on a node with failure-passing ancestors is due after its `raiseFor` and then settles. It folds when an ancestor has an open or snoozed issue from an availability rule; with several, the farthest ancestor wins (ORION over the VM). Issues from threshold rules on an ancestor never fold. It waits while an ancestor's availability raise is holding without an issue yet, even past the window, so a parent that turns down inside the window gets its verdict first. Otherwise it opens after the settle window (`settle_window`, default 180 s). Folding writes a `folded` event "folded in: ..." on the root issue and lists the child in `children`; the fold is stored, so it survives a restart. A folded child that recovers ends its fold with an `unfolded` event. When the root issue resolves and the child's raise still holds, the child opens its own issue at once, with events on both. Not built in M3: re-folding a child whose own issue opened before its parent went down; mixed alerts, maintenance, boot grace and digest mode came in M6 (below). The pending settle clock lives in memory like the other hold clocks, so a restart delays a raise but never duplicates it.

M6 as built (API contracts in [API.md](API.md)):

- **Maintenance windows** (`internal/maint`, migration 0005): scope `all`, `node:<glob>`, `kind:<kind>` or `tag:<tag>`, from, until, reason, created by. Inside a window issues are recorded; the paging channels (`maintenance.paging_channels`, default every Telegram and webhook channel, never vault or MQTT) get none of the core's events for issues on nodes in scope at the event's time; decisions, comments and triage requests still go out. A start notice and an end summary (opened, still open, recovered) go to each paging channel, stored as notices and retried like deliveries; flags on the window and a unique notice reference keep a restart from sending either twice. A window ended before it started sends nothing. `POST /api/maintenance/switch {on, reason}` is the Home Assistant trigger: it accepts an ingest sender's token, opens an `all` window for `maintenance.switch_for` (2 h), each further "on" moves its end, "off" ends the windows the switch opened. Not built: a 30-minute push staleness of an external session (here the window simply lasts `switch_for` after the last push). The Maintenance screen is in [UI.md](UI.md)
- **Boot grace** (`internal/engine/grace.go`): a node comes back when its state turns up after down or stale, or when its `uptime` item drops (boot time = time of the value minus the uptime). For `boot_grace` (300 s) after that, two kinds of raise wait: threshold raises on items the webhook marked `delivery_failure` (`kind: delivery_failure` with status 000, 502, 503, 504 or none), on the node or on any node depending on it, and availability raises of the nodes that depend on it. The raise counts as due from the start, so the settle window runs during the grace. After the grace a raise that still holds opens, with "Held by the boot grace of ..." in its raised event; one that cleared opens nothing. A child that was folded into the parent's outage and is still down when that issue recovers waits out the grace instead of opening at once. Boot times live in memory: a restart forgets them, so a delivery failure right after a Panopticon restart can page. An external rule's "original event time" of a spooled alert maps to the entry's `at`
- **Agent hooks** (A3 contract): the agent's boot time is a boot for the grace, items use the per-host stale time, and agent maintenance requests become `node:<node>` windows with source `agent`
- **Mixed alerts:** an ingest entry with `nodes: [...]` is an alert naming those nodes; they replace the item's node for folding. All down: fold into the first named node's root issue. Some down: open at once, not folded, with "Mixed alert: X down, not folded because Y is not". None down: settle window, then open
- **Digest mode:** see A4

### Import of outage-dependencies.json

`POST /api/map/import` with the file as the body, or `panopticon -import-map <file>` at start. Each node and link the import creates, or finds already there, is recorded by key (`node:<id>`, `link:<from>><to>:<type>`), and a recorded key is never applied again: a re-run neither duplicates nor overwrites edits or deletions made on the map since. A node that a source already reports keeps its name, kind and origin; the import fills only its empty address, tags and kind. Imported links carry `origin: import` and a note naming the file entry.

| File entry | Becomes | Notes |
|---|---|---|
| `hosts.<key>` | node `<key>`, kind `host`, `address` | The key is lowercase, as server-status reports it. Kind stays `host` for VMs too, because the seeded "Host unreachable" rule selects kind `host` |
| `hosts.<key>.path` | tag `path:<lan, vmnet, wg, hop>` | |
| `hosts.<key>.probe` | tag `probe:local` or `probe:none` | `tcp22` is the default and adds no tag |
| `hosts.<key>.parent` | link `<key>` runs_on `<parent>` | The nine VMs on orion; marlin on kestrel |
| `hosts.<key>.via` | link `<key>` network_via `<via>` | Only when via differs from parent; in the old file it never does |
| `hosts.<key>.group`, `groups.<g>` | node `<g>`, kind `network`, named by the group label; link `<key>` network_via `<g>`; tag `group:<g>` | `vpn-remote`: finch, kestrel, heron. marlin reaches it through kestrel |
| `services.*` with `depends_on` | node `<service>`, kind `service`; link `<service>` runs_on each host | home-assistant and mqtt on wren, openobserve on nimbus |

Not carried over:

| File entry | Why |
|---|---|
| `defaults` | Probe timing of the external reachability script. `hold_s` 180 matches the settle window; the rest belongs to Panopticon's own probes (D6), whose defaults copy `probe_interval_s`, `down_after`, `back_after` and `tcp_timeout_s` |
| `hosts.*.public`, `ssh_opts`, `down_after`, `why` | Probe and recovery settings, not dependencies |
| `hosts.*.rows`, `evidence`, `ref` | Provenance of the file |
| `groups.*.min_down` | Not imported. Set it in `probes.groups` (A3): the probes derive the group node's state from its members going down together |
| wg hosts without a group (heron, phone, laptop) | No group in the old file, so no network_via link; they are not probed |
| `rules` | They tie alert texts to hosts. In Panopticon an issue belongs to a node, so the node's own links replace them. |
| `services` as such | Only the services become nodes |
| `delivery_dependencies` | Paths on which alerts are lost, not failure parents; nothing to fold |

## A6. Channels

Every output implements one interface: `Send(ctx, event) error`, with `event` carrying the issue, the event kind and the rendered text. A delivery outbox in SQLite retries with backoff and records every attempt.

| Type | Use | Notes |
|---|---|---|
| Vault issue note | The thread | A note in `ops-notes/Issues/`, see A7. Created for issues worth tracking, appended on every event, closed on recovery. Reads decisions back from the note |
| Telegram | Paging | Short message with a link to the issue. Bot and forum topics as today |
| MQTT publish | Integrations | `panopticon/issues/<id>` retained state plus `panopticon/issues/events`. Home Assistant can show issues by listening |
| Webhook | Integrations | JSON, HMAC-signed |
| Email | Fallback | SMTP |

**Routing:** each rule names channels per event kind: opened, worse, reminder, recovered, triage result. Defaults: the vault note gets everything for tracked issues, Telegram gets opened and worse, MQTT gets everything. Channel libraries: Shoutrrr for Telegram, generic webhook and email if its formats fit; own adapters for the vault and MQTT.

M4 as built: the interface is `Send(ctx, Delivery) error`; a delivery carries the issue as it is now, the event and a link. Routing keys are the engine's event kinds (`raised`, not "opened"); each channel's defaults are its config `events`, and a kind a rule routes goes only to the channels it names. Telegram is a paging channel: while an issue is snoozed or ignored it gets only decisions, recovery and close. Retries: 30 s doubling to 30 min, 20 attempts; a channel never holds up the engine or another channel. MQTT clears an issue's retained state when it resolves. Own adapters throughout, no Shoutrrr. Email, triage results and `POST /api/channels` (channels are set in the config file) are not built.

## A7. Issue tracking in the vault

Decided 2026-12-07: the tracker of record and the thread store are the vault's issue notes, `ops-notes/Issues/`, the same notes the operator already uses (frontmatter `hosts`, `status`, `priority`, `next_action`; index in `Appendix C`). No forge.

- **Which issues get a note:** set per rule, `track: lasting` by default, meaning an issue open longer than 1 h, a critical issue, or one that recurs three times in a week. `always` and `never` are the other values. Short blips keep their thread in Panopticon only
- **Creating a note:** the next free number is the highest number in `Issues/` plus one. Name `<number> <host> <title>.md`, frontmatter as the existing notes plus `panopticon: <issue id>`. Body: a summary (node, rule, value, opened, link to the issue in Panopticon), then a `## Thread` section
- **Writing:** Panopticon only appends to `## Thread` (one dated line per event) and updates `status` in the frontmatter. It never rewrites text it did not write. Agent notes from triage go into the thread as well (D2: allowed, since the vault is not a repository)
- **Reading back:** The operator replies by adding a line under `## Thread`. A line starting `snooze <time>`, `ignore` or `triage` is a decision; a line mentioning `@agent` goes to the triage target with the thread so far. Panopticon answers in the thread that it applied the decision
- **Close:** on recovery a "recovered" line and `status: resolved`. A reopen within 24 h appends to the same note
- **Index:** `Appendix C` is generated from the notes; Panopticon does not edit it
- **Conflicts:** Obsidian can overwrite a file changed on disk while the note is open in the editor, so writes are append-only and each write re-reads the note first; a lost line is detected on the next read and written again

M4 as built: the directory is `vault.issues_dir` (`/vault/ops-notes/Issues` in the container). The number is taken under a lock file in the directory (`.panopticon.lock~`; temporary files also end in `~`, which file sync tools skip) and checked again after writing; if another file took the number meanwhile, the note moves to the next one. Frontmatter as the existing notes, with `priority: high` for critical and `normal` otherwise, `verify: live`, `source: panopticon`, `panopticon: <issue id>`; Panopticon sets only `status`, `closed` and `updated`. Thread lines read `- 2026-12-07 11:02 panopticon: <event>` in the configured time zone; a note created after its issue recovered starts as resolved. Read-back runs every 60 s and after each write, for notes whose issue is open or resolved within 30 days. A line under `## Thread` (list marker and a leading date are ignored) `snooze <2h | 90m | 3d | 18:30>`, `ignore` or `unsnooze` becomes a decision by `vault`, answered by an `applied: ...` line; a line containing `@agent`, or starting with `triage`, records a `triage_requested` event, answered `triage requested` (M5 runs it, see A8); a line that cannot be applied is answered `not applied: ...`. Consumed lines are stored by hash and occurrence, so each applies once; lines in Panopticon's own format never apply. A note renamed in Obsidian is found again by its `panopticon:` id. If the directory is missing or not writable, `/api/health` shows `vault: unavailable` and vault deliveries retry.

## A8. Triage

Triage is a channel too. A rule names a target and when to use it: on open, on the `triage` label, or on a comment that mentions the agent. The answer comes back through the API and lands as an `agent note` event, mirrored to the issue.

### Context bundle

Built per issue, the same for every target:

- The issue, its events so far, and the rule that fired, with its thresholds
- The node, its parents and children from the map, and their current states
- The last values of the affected items
- The docs: the vault note each involved node names, plus open `Issues/` notes whose `hosts:` frontmatter matches. Read from the read-only docs copy on the Panopticon host
- The runbook hints from the note sections named in the rule, when set

Large notes are passed whole when they fit; the bundle records which files were included so the answer can cite them.

### Targets

| Target | How | Can do | Cannot do |
|---|---|---|---|
| Claude API | Panopticon runs the loop with the Anthropic Go SDK: Messages API with tool use, model Claude Opus 5.5 by default, adaptive thinking, streaming. Tools are defined by Panopticon | Read docs, search docs, read issues, state and history, run allowlisted read-only checks over the existing `triage` SSH account | Change a host. Every tool is read-only |
| Claude Code | Panopticon sends the bundle to the triage host through a confined SSH gate script that accepts a Panopticon payload. Claude Code runs headless with the vault, the `triage` SSH account and Panopticon's MCP server | Everything above, plus open a pull request in your configuration repository that references the issue, and run an action on a host after Giovanni replies "go" in the thread | Act without "go" |
| Webhook | POST the bundle as JSON, read the answer from the response or from a later `POST /api/issues/{ref}/notes` | Whatever the receiver does | |
| MQTT | Publish the bundle; answer arrives on a reply topic | Same | |

Guardrails for both Claude targets: a per-issue token budget, a daily spend cap per target, no secrets in bundles, and a timeout after which the issue records "triage failed" and pages as usual. The API key lives in `/opt/panopticon/.env` on the Panopticon host only.

M5 as built (contract in [API.md](API.md#triage)): `internal/triage` holds the bundle, the targets, the service and the read-only tools; `internal/mcp` serves those tools. A rule's `triage` is `on_open`, `on_request` (default) or `off` (migration 0006); "Ask the agent" (`POST /api/issues/{ref}/triage`, optional question) and a vault `@agent` or `triage` line record a `triage_requested` event, which the service picks up from the events table behind its own cursor, as the outbox does. A run records `triage_started`, then `agent_note` by the answering target or `triage_failed` with every target's reason; these events drive the orb (`idle`, `thinking`, `answered`, `failed`, derived from the latest of them) and reach the vault thread and MQTT through the outbox. One run per issue at a time, at most one start per 5 min; a run cut off by a restart is closed as failed at start. Targets in the configured order, each with its timeout: `claudecode` (SSH from the container to the triage host with its own key and pinned host key, payload on stdin to the gate script), `claudeapi` (off until a key, `tokens_per_issue` and `daily_cap_usd` are set; streaming, adaptive thinking, the bundle cached in the system prompt, server-side refusal fallback; tools: the MCP tools), `webhook` and `mqtt`. Daily caps apply per target from the cost each run reports. The bundle: issue, events, rule, node with every neighbour on the map and their states, last values with attributes, the nodes' vault notes and the open `Issues/` notes whose `hosts` name them, a file list, a 120000-byte cap with truncation, secrets stripped. Not built: runbook hints from rule sections, a per-rule target choice, the Claude Code "go" actions and your configuration repository pull requests (the runs are read-only), allowlisted checks over the `triage` account from the API target, a rule editor control for `triage` (the field is in the API).

## A9. MCP server

`/mcp`, bearer token, read-only by default:

- `list_issues`, `get_issue`, `get_thread`
- `get_state` (nodes and items), `get_map`, `get_rules`
- `read_doc`, `search_docs`
- `add_note` (write, scoped to agent notes on an issue)

Used by the Claude Code target and by interactive Claude Code sessions.

M5 as built: streamable HTTP at `/mcp`, stateless JSON answers, behind the same sign-in as the API (basic auth for clients; no separate bearer token). Read-only only: `list_issues`, `get_issue` (with its thread and rule, so no separate `get_thread` or `get_rules`), `get_map`, `get_node`, `get_items`, `read_doc`, `search_docs`. `add_note` is not built; agents that answer later use `POST /api/issues/{ref}/notes`. No stdio subcommand. Registration for Claude Code in [API.md](API.md#mcp-server). Since 2026-12-09 the server can also change things: a write toolset for dashboards, rules, mutes and map bindings, with layout versions and an audit (API.md, "MCP server").

## A10. Web UI

React, Vite, TypeScript, Tailwind CSS 4 and shadcn/ui, built into the Go binary. Visual direction since 2026-12-07: Swiss trail signage. Sign yellow for wayfinding only, blaze red for down and critical, ochre for warning and stale, alpine blue for the agent; Atkinson Hyperlegible Next and Mono; light and dark themes following the OS. Details in [DESIGN](../DESIGN.md) and [UI](UI.md).

| Screen | Content |
|---|---|
| Status | Host table (state, CPU, memory, disk, temperature, last seen), open issues with their thinking orbs |
| Map | Node graph (xyflow, auto-layout with elkjs) with live colours; link types; editing a link edits a dependency |
| Rules | Rule list and editor: selector, raise and clear levels, durations, stale after, routing, triage target; hysteresis preview chart; "test against last 7 days" |
| Issues | Thread view: events, agent notes, decisions; snooze, ignore, triage buttons that also set labels on the issue |
| Channels | Channels and triage targets with "send a test event" |
| Maintenance | Active and scheduled windows |

The thinking orb shows the triage state of an issue: idle, thinking, answered, failed.

## A11. API

- `GET /api/health`: liveness, version, last ingest age, database status. The watchdog reads it
- `GET /api/hosts`, `/api/nodes`, `/api/items`
- `GET|POST /api/rules`, `PATCH|DELETE /api/rules/{id}`, `POST /api/rules/{id}/test`, `POST /api/rules/test`, `GET /api/history/sources`
- `DELETE /api/nodes/{id}` forgets a node and closes its issues
- `GET /api/nodes/{id}/agent`, `POST /api/nodes/{id}/refresh`: the `server-status` agent contract (A3). Contract in [API.md](API.md#agents)
- `GET /api/issues`, `GET /api/issues/{ref}`, `POST /api/issues/{ref}/decisions`, `POST /api/issues/{ref}/notes`
- `POST /api/ingest`
- `GET /api/map`, `POST /api/map/nodes`, `PATCH|DELETE /api/map/nodes/{id}`, `POST /api/map/links`, `PATCH|DELETE /api/map/links/{id}`, `POST /api/map/import`. Contract in [API.md](API.md)
- `GET /api/channels`, `POST /api/channels/{id}/test`, `GET /api/issues/{ref}/deliveries` (channels are saved through `PUT /api/config/channels`; there is no `POST /api/channels`)
- `GET /api/events` (server-sent events for the UI)

## A12. Storage

SQLite in WAL mode through `modernc.org/sqlite`, so the binary stays free of cgo. Migrations embedded and applied at start. Nightly `VACUUM INTO` snapshot next to the database, picked up by the existing rsnapshot chain. Retention: resolved issues and their events kept 400 days; items keep their last value in `items`. Since 2026-12-07 the own rolling history (`history`, migration 0009) keeps every value change and one unchanged sample per `history.sample_every` (5 min) for `history.retention` (7 days), pruned hourly by its own goroutine. About 23 bytes a row: at 14 hosts x 100 items every 60 s it holds about 170 MB, 330 MB if every item changed on every report. It is written with the state flush every 5 s, off the ingest path.

## A13. Security

- **UI and API:** Panopticon signs people in itself, no auth at the proxy. OIDC (authorization code with PKCE) against the authentik application `panopticon`, restricted to the group `monitoring-users`, then a signed session cookie. Basic auth with bcrypt hashes for scripts and as a way in when authentik is down. Either or both can be on; `auth.mode: none` is refused unless the listen address is loopback
- **Open endpoints:** `/api/health` (the watchdog reads it) and `/api/ingest` and the tracker hooks, which check their own per-sender bearer tokens or signatures
- **Secrets:** `/opt/panopticon/.env` on the host, mode 600, loaded at start. The database stores secret references, never values
- **Network:** the container port is published on the VM-network address only and reached through the ORION proxy, which allows VPN and home addresses; MQTT and SSH outbound only
- **Agent actions:** only the Claude Code target can act, only after a "go" from the operator in the thread, and only through the paths its account allows

## A14. Repository layout

```
cmd/panopticon        entry point
internal/config       environment, the settings model and the one-time config file import
internal/store        SQLite, migrations
internal/ingest       MQTT, webhook, probes
internal/engine       state, rules, dependencies, outage logic
internal/channels     channel adapters and outbox
internal/tracker      vault issue notes
internal/triage       context bundle, targets
internal/mcp          MCP server
internal/api          HTTP API
internal/webui        embedded front end
web                   front end source
deploy                compose file and example config
docs                  plan, decisions, inspiration, UI, status
```

## A15. Build and CI

- **Build:** the multi-stage `Dockerfile` (Node for the front end, Go for the server, distroless runtime). The build host needs Docker only
- **Build host:** a Docker host. Docker CE is installed there; Go is not, and the image build needs no host toolchain
- **CI:** a GitHub Actions workflow. Steps: front-end build, `go vet`, `go test`, image build, push to the chosen registry
- **Versioning:** tags `vX.Y.Z`; the image carries the version in `/api/health`

## A16. Testing

- **Rule engine:** table tests for raise, clear, hysteresis, `for` durations, staleness and reminders, with a fake clock
- **Waiting:** tests that exercise the settle window and the boot grace by advancing the clock through them, not by disabling the delay
- **Dependencies:** a fixture map of the demo estate; scenarios such as wren down, orion down (folds every VM), VPN down (folds off-site nodes)
- **Vault tracker:** a temporary vault folder: create, append, read back decisions, close, numbering, and a note edited between two writes
- **Replay:** a week of real `server-status` messages captured to a file, replayed through the engine, with the resulting issues compared to the alerts an existing system sent in the same week
- **UI:** Playwright smoke tests on the main screens

Replay as built (`internal/replay`, subcommands of the binary):

- `panopticon record -database panopticon.db -out week.jsonl` subscribes to the same topics as the live service, with its own client id (`<client_id>-record`; the live id is refused, since the broker would drop one of the two sessions), and appends each message as a JSON line `{"t", "topic", "payload", "retained"}` (payloads that are not UTF-8 in base64 with `"b64": true`). Each line is flushed; a recording cut short loses at most its last line. Only MQTT is recorded: probe results and webhook posts are not, so availability in a replay comes from `server-status` alone
- `panopticon replay -database panopticon.db -in week.jsonl [-rules-from copy.db] [-map outage-dependencies.json] [-json out.json] [-tail 10m] [-tz Europe/Berlin]` runs a fresh engine on a temporary database and a fake clock that follows the recording: an evaluation every 15 s and one second after each message, as the live loop does. Settle window, boot grace and stale time come from the settings in the database named by `-database`. Without `-rules-from` the default rules apply; with it, the rules, nodes and links of that database (pass a copy, never the live file: opening it applies migrations). It prints one line per issue with open and close times and folds; `-json -` prints JSON instead, `-json <file>` writes it as well
- `panopticon compare -replay out.json -alerts alerts.csv [-tolerance 10m] [-tz Europe/Berlin] [-json]` reads the existing system's alerts of the same week as CSV (`time,host,text`, header optional; times without a zone in `-tz`) and pairs each with a replay issue on the same host: an alert with the issue's opening or the time the host was folded into it, an alert containing "Recovered" with the close, nearest in time within the tolerance. It prints the matches, the alerts without an issue (misses) and the issues no alert matched (to be explained)

A week-long recording on nimbus, without touching the live service: a second container from the same image and a copy of the database, own data directory, its own client id, defined in your configuration repository next to `compose.yaml`:

```yaml
services:
  panopticon-record:
    image: ghcr.io/giovi321/panopticon@sha256:<same digest as the live service>
    command: ["record", "-database", "/data/panopticon.db", "-out", "/record/week.jsonl"]
    volumes:
      - ./record-data:/data            # a copy of the live database's folder; record reads the default MQTT broker from it
      - ./record:/record               # writable by uid 65532
    restart: unless-stopped
    profiles: ["record"]               # only with: docker compose --profile record up -d panopticon-record
```

Start it with `docker compose --profile record up -d panopticon-record`, stop it after seven days with `docker compose stop panopticon-record`, then copy `record/week.jsonl` and a copy of `data/panopticon.db` (taken with the live container stopped or with `sqlite3 .backup`) to the triage host and run `replay` and `compare` there. The alerts of the week come from a log stream (time, host, text; held alerts carry `suppressed: true` and are left out of the CSV).

## A17. Milestones, software

| # | Milestone | Done when |
|---|---|---|
| M0 | Scaffold | Repository, front-end shell, Go server with demo data, image builds on the triage host |
| M1 | Ingest and state | MQTT from `server-status` and the webhook fill items; Status screen shows live data |
| M2 | Rules | Rule engine with hysteresis, durations, staleness; Rules screen; tests green |
| M3 | Map and dependencies | Map screen; `outage-dependencies.json` imported; root-cause folding and settle window with tests |
| M4 | Channels and tracker | Outbox, Telegram, MQTT, webhook, vault issue notes with read-back |
| M5 | Triage | Context bundle, Claude API target, Claude Code target through the triage host, MCP server, thinking orbs live |
| M6 | Parity | Replay week matches the existing alerts; outage logic ported; maintenance windows. Backend built (maintenance, boot grace, mixed alerts, digest, record, replay, compare) |
| M7 | Hardening | Auth, backups, metrics about itself, docs |
