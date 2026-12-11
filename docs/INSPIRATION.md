# Inspiration

Projects the design borrows from. "Ideas" means the design is copied and the code written fresh. "Code" means a dependency or copied code, allowed by the licence. Licences marked "verify" were not checked against the repository; check before copying any code. Zabbix is ideas only: its licence would pass to Panopticon.

## Collection and status

| Project | What comes from it | Use | Licence |
|---|---|---|---|
| [louislam/uptime-kuma](https://github.com/louislam/uptime-kuma) | Status rows with a clear up or down state and last seen; the range of probe types; the notification settings screen with "send test" | Ideas | MIT, verify |
| [henrygd/beszel](https://github.com/henrygd/beszel) | Compact host table; plain-language per-host alert settings | Ideas | MIT, verify |
| [TwiN/gatus](https://github.com/TwiN/gatus) | Readable condition syntax for rules (`[VALUE] > 90`) | Ideas | Apache 2.0, verify |
| `server-status-go` (own) | MQTT topics and payloads read directly | Code | Own |

## Rules and dependencies

| Project | What comes from it | Use | Licence |
|---|---|---|---|
| [zabbix/zabbix](https://github.com/zabbix/zabbix) | Items, triggers with a separate clear condition, trigger dependencies, maintenance windows, problem history with comments | Ideas only | AGPL 3.0, verify |
| [prometheus/alertmanager](https://github.com/prometheus/alertmanager) | Grouping, inhibition of children by a parent, silences with an end time, `for` durations | Ideas | Apache 2.0 |
| [keephq/keep](https://github.com/keephq/keep) | Fingerprint deduplication, incidents, workflows started by events | Ideas | Verify |
| n8n outage gate (own) | Maintenance, boot grace, settle window, digest | Ported | Own |

## Map

| Project | What comes from it | Use | Licence |
|---|---|---|---|
| [Pouzor/homelable](https://github.com/Pouzor/homelable) | Map canvas with live colours, hosts containing VMs, rack view, MCP access to the map | Ideas and code | MIT |
| [Goblinmine/homelab-diagram](https://github.com/Goblinmine/homelab-diagram) | Typed links (runs on, network via, tunnel, power, feeds), inventory view, AI-written map | Ideas | MIT |
| [xyflow/xyflow](https://github.com/xyflow/xyflow) | Node graph drawing and editing | Code | MIT, verify |
| [kieler/elkjs](https://github.com/kieler/elkjs) | Automatic layout | Code | EPL 2.0, verify |
| [netbox-community/netbox](https://github.com/netbox-community/netbox) | Device, interface and cable modelling | Ideas | Apache 2.0 |

## Channels

| Project | What comes from it | Use | Licence |
|---|---|---|---|
| [containrrr/shoutrrr](https://github.com/containrrr/shoutrrr) | URL-per-service notification adapters in Go | Code | MIT, verify |
| [caronc/apprise](https://github.com/caronc/apprise) | Reference list of services and URL formats, MQTT included | Ideas | BSD 2-clause, verify |

## Threads and triage

| Project | What comes from it | Use | Licence |
|---|---|---|---|
| Forgejo | Issues, labels, comments and webhooks as the thread store | Integration | GPL 3.0 or later, verify |
| [anthropics/claude-code-action](https://github.com/anthropics/claude-code-action) | Mention the agent in an issue, answer in the thread, link fixes as pull requests, act only when asked | Ideas | Verify |
| Anthropic Go SDK | Claude API target | Code | Verify |

UI components are listed in [UI](UI.md).
