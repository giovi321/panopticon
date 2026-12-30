---
title: API overview
description: Authentication, errors, live updates and the list of endpoints.
---

The web UI is built on the same HTTP API you can call from scripts. All bodies are JSON. Times are RFC 3339 in UTC.

## Authentication

Every endpoint under `/api/` except `/api/health`, `/api/ingest` and the integration [push](../integrations/#post-apiintegrationsidpush) and [webhook](../integrations/#post-apiintegrationsidwebhook) routes needs a signed-in user: a session cookie from a local account or OIDC, or HTTP basic credentials of an environment user. Without credentials the answer is `401 {"error": "sign in required"}`.

```sh
curl -u admin:password https://panopticon.example.com/api/hosts
```

`/api/ingest` takes a bearer token per sender. See [Ingest and health](../ingest-health/). A signed-in user is an `admin` or a `viewer`: a viewer reads, apart from the administrator-only routes, and manages their own password, sessions and preferences. See [API.md, Roles](https://github.com/giovi321/panopticon/blob/main/docs/API.md#roles-cross-site-check-and-content-type).

## Errors

Errors are JSON with an `error` field. The message names the field at fault:

```json
{"error": "invalid: kind \"router\": must be one of site, host, vm, container, service, device, network"}
```

| Status | When |
|---|---|
| `400` | Validation failed, an unknown field was sent, the body is not JSON, or an id in the path is not valid |
| `401` | No session and no valid credentials |
| `403` | A viewer sent a write or asked for an administrator-only route, or a browser marked the request as cross-site |
| `404` | No such resource, or an unknown path under `/api/` |
| `409` | The resource exists already, or the request conflicts with its state (for example a decision on a resolved issue) |
| `415` | A `POST`, `PUT` or `PATCH` with a body and no `Content-Type: application/json` |
| `429` | A rate or concurrency limit |
| `502` | A channel test failed |
| `503` | `GET /api/health` when the service is degraded, or a feature that is switched off |

## Live updates

`GET /api/events` is a server-sent events stream. It sends `event: change` after any change to the state, the issues, the rules or the map. Refetch what you show when it arrives. The UI refetches at most once a second, and every 30 s regardless.

## Endpoints

| Method and path | Purpose | Page |
|---|---|---|
| `GET /api/health` | Liveness, version, ingest age, database, MQTT and vault status | [Ingest and health](../ingest-health/) |
| `GET /api/about` | Build (version, commit, build date), uptime, database size, snapshots | [Ingest and health](../ingest-health/#get-apiabout) |
| `GET /metrics` | Prometheus metrics | [Ingest and health](../ingest-health/#get-metrics) |
| `POST /api/ingest` | Send values | [Ingest and health](../ingest-health/) |
| `GET /api/me` | Signed-in user, method, role and sign-in mode | [API.md, Session and sign-in](https://github.com/giovi321/panopticon/blob/main/docs/API.md#get-apime) |
| `POST /api/me/password`, `GET /api/me/sessions`, `DELETE /api/me/sessions/{id}`, `POST /api/me/sessions/revoke-all` | Your own password and sessions | [API.md, Your account](https://github.com/giovi321/panopticon/blob/main/docs/API.md#your-account) |
| `GET`, `PUT /api/prefs/{key}` | Your own saved preferences | [API.md, Preferences](https://github.com/giovi321/panopticon/blob/main/docs/API.md#get-apiprefskey-and-put-apiprefskey) |
| `GET`, `POST /api/users`, `PATCH`, `DELETE /api/users/{id}`, `POST /api/users/{id}/reset-password`, `POST /api/users/{id}/revoke-sessions`, `GET /api/auth/events` | Users and sign-in events (administrators) | [API.md, Users](https://github.com/giovi321/panopticon/blob/main/docs/API.md#users-administrators) |
| `POST /api/auth/oidc/test`, `GET /api/auth/oidc/test/{id}` | Test draft OIDC settings (administrators) | [API.md, OIDC test](https://github.com/giovi321/panopticon/blob/main/docs/API.md#oidc-test-administrators) |
| `GET /api/hosts` | Hosts for the Status screen | [Ingest and health](../ingest-health/#state) |
| `GET /api/nodes` | All nodes with their state | [Ingest and health](../ingest-health/#state) |
| `GET /api/nodes/{id}` | One node with its state, links and items | [Ingest and health](../ingest-health/#get-apinodesid) |
| `GET /api/items` | All items with their last value; `?node=` limits to one node | [Ingest and health](../ingest-health/#state) |
| `DELETE /api/nodes/{id}` | Forget a node, close its issues, remove its links | [Ingest and health](../ingest-health/#state) |
| `GET /api/nodes/{id}/agent`, `POST /api/nodes/{id}/refresh` | The agent contract record of a node, and a refresh request | [API.md, Agents](https://github.com/giovi321/panopticon/blob/main/docs/API.md#agents) |
| `GET`, `POST /api/rules` | List and create rules | [Rules and issues](../rules-issues/) |
| `GET /api/rules/{id}` | One rule | [Rules and issues](../rules-issues/#get-apirulesid) |
| `PATCH`, `DELETE /api/rules/{id}` | Change and delete a rule | [Rules and issues](../rules-issues/) |
| `PUT`, `DELETE /api/rules/{id}/overrides/{node}` | Per-node limits of a rule | [Rules and issues](../rules-issues/#per-node-limits) |
| `POST /api/rules/{id}/check` | Say what a draft means for the matched items now | [Rules and issues](../rules-issues/#post-apirulesidcheck) |
| `POST /api/rules/test`, `POST /api/rules/{id}/test` | Replay a rule against past data | [Rules and issues](../rules-issues/#post-apirulesidtest-and-post-apirulestest) |
| `GET /api/history/sources`, `GET /api/history/series` | History sources and item series | [Rules and issues](../rules-issues/) |
| `GET /api/issues` | Open and snoozed issues; `?all=1` for all, `?number=` for a vault number | [Rules and issues](../rules-issues/) |
| `GET /api/issues/{ref}` | One issue with its events. `{ref}` is `L27` or a vault number | [Rules and issues](../rules-issues/) |
| `POST /api/issues/{ref}/decisions` | Snooze, unsnooze or ignore | [Rules and issues](../rules-issues/) |
| `POST /api/issues/{ref}/ack` | Mark the issue as seen, which stops its lamp blinking | [Stack light](../stack-light/) |
| `POST /api/issues/{ref}/triage`, `POST /api/issues/{ref}/notes`, `GET /api/triage` | Ask the agent, add an agent note, triage state | [API.md, Triage](https://github.com/giovi321/panopticon/blob/main/docs/API.md#triage) |
| `POST /api/issue-numbers` | Reserve the next vault number | [Rules and issues](../rules-issues/) |
| `GET /api/issues/{ref}/deliveries` | Deliveries of an issue | [Channels and deliveries](../channels/) |
| `GET /api/gate/decisions`, `GET /api/gate/decisions/{id}`, `POST /api/gate/decisions/{id}/feedback` | Notification gate decisions and your verdict on them | [API.md, Notification gate](https://github.com/giovi321/panopticon/blob/main/docs/API.md#notification-gate) |
| `GET /api/events` | Server-sent events | |
| `GET /api/map` | Nodes and links | [Map](../map/) |
| `POST /api/map/nodes`, `PATCH`, `DELETE /api/map/nodes/{id}` | Edit map nodes | [Map](../map/) |
| `POST /api/map/links`, `PATCH`, `DELETE /api/map/links/{id}` | Edit links | [Map](../map/) |
| `POST /api/map/import` | Import an `outage-dependencies.json` | [Map](../map/) |
| `GET`, `PUT /api/map/nodes/{id}/bindings`, `POST .../bindings/accept`, `POST .../bindings/dismiss`, `GET /api/bindings/entities`, `GET /api/bindings/suggestions` | Map node bindings | [API.md, Map node bindings](https://github.com/giovi321/panopticon/blob/main/docs/API.md#map-node-bindings) |
| `GET /api/holds`, `PUT`, `DELETE /api/holds/{node}` | Node holds | [Node holds](../holds/) |
| `GET /api/checks`, `GET /api/checks/{node}/{id}`, `.../changes`, `.../beats`, `POST /api/checks/test`, `POST`, `DELETE /api/checks/{node}/{id}/pause` | Probe checks | [Checks](../checks/) |
| `GET`, `POST /api/folders`, `PATCH`, `DELETE /api/folders/{id}`, `PUT /api/folders/items` | Folders of the Checks and Rules screens | [Folders](../folders/) |
| `GET /api/containers` | Docker containers and stacks | [Containers](../containers/) |
| `GET /api/disks` | Physical disks with health scores | [Disks](../disks/) |
| `POST /api/disks/{component}/retire`, `GET /api/disks/retired` | Mark a disk removed, and list the removed disks | [Disks](../disks/#post-apidiskscomponentretire) |
| `GET /api/storage`, `GET /api/storage/{node}` | Disk layout of each host | [Storage](../storage/) |
| `GET /api/smart/hosts`, `GET /api/smart/tests`, `GET`, `POST /api/smart/reviews`, `POST /api/smart/hosts/{node}/run` | SMART self-tests and reviews | [API.md, SMART diagnostics](https://github.com/giovi321/panopticon/blob/main/docs/API.md#smart-diagnostics) |
| `GET /api/channels` | Configured channels, without secrets | [Channels and deliveries](../channels/) |
| `GET /api/channels/events` | The event names a channel's `events` list accepts | [API.md, Channel events](https://github.com/giovi321/panopticon/blob/main/docs/API.md#get-apichannelsevents) |
| `POST /api/channels/{id}/test` | Send a test message | [Channels and deliveries](../channels/) |
| `GET /api/channels/{id}/deliveries` | A channel's outbox counts and newest messages | [Channels and deliveries](../channels/) |
| `GET`, `POST /api/maintenance`, `GET`, `PATCH`, `DELETE /api/maintenance/{id}`, `POST /api/maintenance/switch` | Maintenance windows | [Maintenance windows](../../admin-guide/maintenance/) |
| `GET /api/stacklight`, `POST /api/stacklight/preview`, `GET`, `PUT /api/settings/stacklight` | Stack light | [Stack light](../stack-light/) |
| `GET`, `POST /api/dashboards` and `GET`, `PUT`, `PATCH`, `DELETE /api/dashboards/{id}`, `POST /api/dashboards/{id}/reset`, `GET /api/dashboards/{id}/versions` and `.../versions/{n}`, `POST .../versions/{n}/rollback`, `GET`, `PUT /api/settings/dashboard` | Status dashboard pages and settings | [Status dashboard](../dashboard/) |
| `GET /api/mcp/audit`, `GET`, `POST /api/mcp/tokens`, `DELETE /api/mcp/tokens/{id}` | MCP activity log and tokens | [MCP access](../../admin-guide/mcp-access/) |
| `/mcp` | The MCP server | [MCP access](../../admin-guide/mcp-access/) |
| `/api/integrations/...`, `/api/integration-secrets/{name}` | Integrations | [Integrations](../integrations/) |
| `GET /api/brokers`, `PUT /api/brokers/default` | MQTT brokers and the default one | [Integrations](../integrations/#get-apibrokers) |
| `GET /api/agents/configs`, `GET /api/agents/{node}/config` | Agent configuration per node | [API.md, Agents](https://github.com/giovi321/panopticon/blob/main/docs/API.md#get-apiagentsconfigs-and-get-apiagentsnodeconfig) |
| `GET /api/ai/targets`, `PUT`, `DELETE /api/ai/targets/{id}`, `POST /api/ai/targets/{id}/test`, `.../pin`, `.../generate-key`, `GET`, `PUT /api/ai/tasks/{task}` | AI targets and AI tasks (administrators) | [API.md, AI targets and AI tasks](https://github.com/giovi321/panopticon/blob/main/docs/API.md#ai-targets-and-ai-tasks) |
| `GET /api/config`, `GET /api/config/schema`, `PUT /api/config/{section}`, `DELETE /api/config/{key}`, `PUT`, `DELETE /api/config/secrets/{name}`, `GET /api/config/audit`, `POST /api/config/restart`, `POST /api/config/secrets-key/export` | Settings (administrators) | [API.md, Settings](https://github.com/giovi321/panopticon/blob/main/docs/API.md#settings) |
| `GET /api/data/stores`, `POST /api/data/stores/{id}/apply-retention`, `POST /api/data/compact`, `POST /api/data/snapshot` | Data and retention (administrators) | [API.md, Data and retention](https://github.com/giovi321/panopticon/blob/main/docs/API.md#data-and-retention) |

The sign-in form and first-run setup use `/auth/sign-in`, `/auth/setup` and `/auth/change-password`, and the OIDC flow uses `/auth/login` and `/auth/callback`, with `/auth/logout` for both, all outside `/api/`. See [Authentication](../../admin-guide/authentication/).

`POST /api/channels` is not built: channels are saved through `PUT /api/config/channels` (Settings > Channels).
