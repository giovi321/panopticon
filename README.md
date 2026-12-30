<p align="center">
  <img src="assets/logo/panopticon-lockup-plate.svg" alt="Panopticon" width="360">
</p>

<p align="center"><b>A self-hosted monitoring console for one homelab and one operator</b></p>

<p align="center">
  <a href="https://giovi321.github.io/panopticon/">Documentation</a> ·
  <a href="LICENSE.md">Licence</a>
</p>

<div align="center">
<table>
  <tr>
    <td align="center"><a href="https://giovi321.github.io/server-status/"><img src="https://img.shields.io/badge/server--status-1f2937?style=for-the-badge&amp;logo=data%3Aimage%2Fsvg%2Bxml%3Bbase64%2CPHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciIHZpZXdCb3g9IjAgMCA2NCA2NCIgcm9sZT0iaW1nIiBhcmlhLWxhYmVsPSJzZXJ2ZXItc3RhdHVzIj4KICA8cmVjdCB4PSI4IiB5PSIxMCIgd2lkdGg9IjQ4IiBoZWlnaHQ9IjE2IiByeD0iNCIgZmlsbD0ibm9uZSIgc3Ryb2tlPSIjZTVlN2ViIiBzdHJva2Utd2lkdGg9IjMiLz4KICA8cmVjdCB4PSI4IiB5PSIzNCIgd2lkdGg9IjQ4IiBoZWlnaHQ9IjE2IiByeD0iNCIgZmlsbD0ibm9uZSIgc3Ryb2tlPSIjZTVlN2ViIiBzdHJva2Utd2lkdGg9IjMiLz4KICA8Y2lyY2xlIGN4PSIxNyIgY3k9IjE4IiByPSIyLjUiIGZpbGw9IiNlNWU3ZWIiLz4KICA8Y2lyY2xlIGN4PSIxNyIgY3k9IjQyIiByPSIyLjUiIGZpbGw9IiNlNWU3ZWIiLz4KICA8cG9seWxpbmUgcG9pbnRzPSIyNiw0MiAzMiw0MiAzNSwzNiAzOSw0OCA0Miw0MiA1MCw0MiIgZmlsbD0ibm9uZSIgc3Ryb2tlPSIjZTVlN2ViIiBzdHJva2Utd2lkdGg9IjMiIHN0cm9rZS1saW5lY2FwPSJyb3VuZCIgc3Ryb2tlLWxpbmVqb2luPSJyb3VuZCIvPgogIDxwYXRoIGQ9Ik0yNiAxOCBMNTAgMTgiIHN0cm9rZT0iI2U1ZTdlYiIgc3Ryb2tlLXdpZHRoPSIzIiBzdHJva2UtbGluZWNhcD0icm91bmQiLz4KPC9zdmc%2B" alt="server-status"></a><br><sub>The agent that feeds Panopticon</sub></td>
  </tr>
</table>
</div>

<p align="center">
  <img src="docs/public/screenshots/status.png" alt="The Status screen: hosts, gauges and open issues on one dashboard" width="900">
</p>

Panopticon is one Go service with an embedded web UI and a SQLite database. It reads host status that [server-status](https://github.com/giovi321/server-status) agents publish over MQTT, takes other values through a webhook, and runs its own probes. Rules with separate raise and clear levels decide what is an issue. A map of the estate decides which issues are causes: when a hypervisor goes down, its VMs fold into one root issue instead of paging separately. Each issue is a thread with a decision (snooze, ignore), an optional note in your Obsidian-style vault, and an optional triage run by an agent that reads the issue and the map. Panopticon also draws the disk layout of each host, builds dashboards, pauses paging for a node on hold or in a maintenance window, reads Home Assistant, Proxmox and UniFi, and serves an MCP server for agents.

## Features

### Issues are threads

Each issue has its events, your decisions, the folded child nodes, the deliveries to channels, and its vault note. Ask the triage agent a question from the page: it reads the issue, the map and the notes the map points to, and changes nothing. Triage targets are a coding agent reached over SSH (such as Claude Code), the Anthropic, OpenAI, OpenRouter or Ollama APIs, an OpenAI-compatible endpoint, a webhook or an MQTT consumer.

<img src="docs/public/screenshots/issue.png" alt="An issue page: the thread with a triage answer, mute and ignore buttons, and the vault note" width="900">

### A map that finds the cause

Nodes (sites, hosts, VMs, containers, services, devices, networks) and typed links form the dependency map. When a parent is down, the issues of its children fold into the parent's after a settle window. Put a node on hold from the map when you know why it is down: paging pauses until the time you set, and a notice follows when the hold ends with issues still open.

<img src="docs/public/screenshots/map-hold.png" alt="The map with a node on hold until a set time and its open issue in the side panel" width="900">

### Disk layout of every host

Agents from server-status v1.5.0 report block devices, md arrays, ZFS pools and vdevs, LVM, LUKS and mounts. The Storage screen joins them with a health score per disk and shows one sheet per machine. A ZFS device error or an array member that fails or leaves raises an issue.

<img src="docs/public/screenshots/storage.png" alt="The Storage screen: one sheet per machine with pools, arrays, disks and mounts" width="900">

### Dashboards you edit in the browser

The Status screen holds several dashboard pages as tabs. Cards cover hosts, issues, containers, disks, storage, gauges, stat tiles, time series, a status light and the map. A search picker finds nodes and items by name.

<img src="docs/public/screenshots/gauge-editor.png" alt="The gauge card editor with the node and item picker open" width="900">

### Rules with hysteresis

A rule selects nodes and items and has separate raise and clear conditions, hold durations and a worse level, so a value that hovers near a limit opens one issue. Test a rule against the last seven days before you save it.

<img src="docs/public/screenshots/rules.png" alt="The Rules screen with a rule test against history" width="900">

### On a phone

The console works at 390 px wide.

<p align="center">
  <img src="docs/public/screenshots/status-phone.png" alt="The Status screen on a phone" width="280">
</p>

## More

- Channels: Telegram, MQTT, a signed webhook, and Markdown issue notes in a vault, through an outbox that retries and keeps each thread in order
- Integrations: Home Assistant, Proxmox VE, UniFi Network, Syncthing and NUT UPS (read-only), OpenObserve, REST JSON and MQTT JSON sources, a webhook that takes the JSON of your own scripts, MQTT brokers, a push contract
- AI notification gate (off until switched on): an AI step decides whether a page goes out or is held, fail-open, with Telegram buttons for your own account only; a burst cap per rule and node and an hourly flood guard per channel apply with the gate off too
- SMART reviews: an AI target reads each drive's self-test result and SMART counters and gives a verdict, shown on the Storage screen as a signal matrix with 30-day trend charts
- Own probes: TCP, HTTP, TLS certificate and DNS checks
- Checks and Rules lists with nested folders, search and filters, saved views and a "Needs attention" strip
- MCP server with named bearer tokens, read and write tools, and an activity log
- Maintenance windows, boot grace, daily digests, nightly database snapshots, `/metrics`, rule replay and compare against another alerting system

## server-status

[server-status](https://giovi321.github.io/server-status/) is the agent. It runs on each host and publishes status, a manifest, containers, disks and the storage layout over MQTT. Panopticon reads them from the broker directly. Minimum versions:

- v1.3.0 for the container inventory
- v1.4.0 for SMART self-test results
- v1.5.0 for the storage layout view (v1.5.1 also drops pseudo mounts)
- v1.6.0 for the agent config on Settings > Agents
- v1.7.0 for the SMART self-test schedule and Run now
- v1.8.0 for the kernel log disk rules

Any other sender can use `POST /api/ingest`.

## Quick start

You need Docker with the Compose plugin and, for host metrics, an MQTT broker with server-status agents. Run these on the host that will run Panopticon.

Install with a coding agent: give it this repository's URL, and it follows [AGENTS.md](AGENTS.md).

```bash
sudo mkdir -p /opt/panopticon/data /opt/panopticon/vault
cd /opt/panopticon
sudo chown 65532:65532 data vault
```

Write `.env` (mode 600). There is no config file: startup values come from the environment and everything else is set in Settings. `PANOPTICON_SECRETS_KEY` seals secrets saved in Settings; generate it with `openssl rand -base64 48` and keep a copy:

```bash
PANOPTICON_BIND=127.0.0.1:8080
PANOPTICON_SECRETS_KEY=replace-with-32-or-more-random-characters
```

Write `compose.yaml`:

```yaml
services:
  panopticon:
    image: ghcr.io/giovi321/panopticon:main
    container_name: panopticon
    restart: unless-stopped
    env_file: .env
    ports:
      - "${PANOPTICON_BIND:-127.0.0.1:8080}:8080"
    volumes:
      - ./data:/data
      - ./vault:/vault
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
```

```bash
docker compose up -d
```

The MQTT broker is set in the web UI. After signing in, add it in Settings > Integrations > Add integration > MQTT broker.

Open <http://127.0.0.1:8080>. With the default sign-in (local accounts) the log holds a setup token: `docker compose logs panopticon | grep "setup token"`. Paste it on the first-run page and create the administrator. A break-glass user (`PANOPTICON_BASIC_USER_<NAME>` in `.env`, with a hash from `docker run --rm -i ghcr.io/giovi321/panopticon:main hash-password`) is optional and works for scripts and as a way in when everything else fails. For a pinned deployment, use the image digest or a `sha-<short>` tag instead of `main`. The step-by-step version is in [Quick start](https://giovi321.github.io/panopticon/getting-started/quick-start/).

### Try the demo

Demo mode serves an invented sample estate with no MQTT broker and no sign-in, on a loopback address only. It runs from source and needs Go and Node:

```bash
git clone https://github.com/giovi321/panopticon.git
cd panopticon
make build
./bin/panopticon -demo -addr 127.0.0.1:8080
```

The image runs the demo too: `docker run --rm -p 127.0.0.1:8080:8080 ghcr.io/giovi321/panopticon:main -demo`. Inside the container the demo binds `127.0.0.1:8080`, so it is not reachable through the published port; see the [command line reference](https://giovi321.github.io/panopticon/admin-guide/configuration/#command-line) for how to expose it.

## Configuration

Panopticon has no config file. A few startup variables (`PANOPTICON_LISTEN`, `PANOPTICON_DATABASE`, `PANOPTICON_SECRETS_KEY`, `PANOPTICON_BASIC_USER_<NAME>`, `PANOPTICON_AUTH_MODE` and the OIDC variables) come from the environment; `deploy/.env.example` lists them with comments. Everything else is edited in Settings and stored in the database. An install that still has a `panopticon.yaml` imports it once: see the upgrade guide. The [configuration reference](https://giovi321.github.io/panopticon/admin-guide/configuration/) lists the variables and every setting.

## Before you self-host

Panopticon is built for one operator on a trusted network.

- Keep it off the public internet. Publish the port on a loopback or private address and reach it through a TLS reverse proxy that only your LAN or VPN can reach
- Sign-in is by local accounts, OIDC or both, with administrator and viewer roles. Five wrong passwords lock an account for 15 minutes and twenty from one address block it. Behind a reverse proxy set `auth.trusted_proxies` in Settings to the proxy's address. Keep a break-glass user (`PANOPTICON_BASIC_USER_<NAME>`) as a way in when the identity provider is down
- `/api/health` and `/api/ingest` are open by design: the first for an external watchdog, the second behind per-sender tokens
- Panopticon cannot report its own outage. Point a watcher on another machine at `/api/health`

## Documentation

The site at <https://giovi321.github.io/panopticon/> covers the user guide, the admin guide, the integrations, the API reference and the architecture. Design documents live in `docs/`: [API](docs/API.md), [UI](docs/UI.md), plus [DESIGN.md](DESIGN.md) and [PRODUCT.md](PRODUCT.md).

## Development

```bash
make web     # builds the front end into internal/webui/dist
make build   # builds bin/panopticon with the front end embedded
make test    # go vet and go test
make dev     # Vite dev server against a backend on :8080
```

Stack: Go (single static binary, no cgo), SQLite in WAL mode, React, Vite, TypeScript, Tailwind CSS 4, shadcn/ui, xyflow and elkjs for the map, Astro Starlight for the docs. Changes go through pull requests against `main`, one change per pull request, squash merged once CI passes. Tests for anything time-based advance a fake clock through the wait. See [Development](https://giovi321.github.io/panopticon/development/build/).

## Licence

[PolyForm Noncommercial 1.0.0](LICENSE.md).
