---
title: MCP access
description: Bearer tokens for the MCP server at /mcp, and how Claude Code and the triage runs use them.
---

The MCP server at `/mcp` accepts three credentials: a break-glass user's basic auth, a session of an administrator (local or OIDC), and an MCP token. Viewers are refused, because MCP has write tools. A token is the way to give a client its own name and to delete it alone.

## Create a token

1. Open Settings > MCP and choose New token.
2. Name it after the client, for example `claude-code` or `triage`: 1 to 64 characters of letters (either case), digits, space, dot, dash and underscore. A name is unique without regard to case; after a token is deleted its name can be used again.
3. Copy the token. It is shown once. Panopticon stores only a hash of it; if you lose it, delete it and create another.

A token can read and change everything the MCP tools can. There are no scopes. It works on `/mcp` only: on the API, `/metrics` and the web UI it is refused, so a token cannot create or delete tokens.

## Read tools

The tools that only read are `list_issues` (`all`), `get_issue` (`issue`, such as `L27` or `256`), `get_map`, `get_node`, `get_items`, `read_doc`, `search_docs`, `list_integrations`, `get_integration`, `get_storage_layout` (the disk layout of every host, or of one `node`), and, when SMART diagnostics are on, `list_smart_tests` (`node` or `component`, `limit`) and `get_smart_review` (`component`, the newest finished review of a disk).

These read tools show what the matching API endpoints show, with the same limits:

- `get_history` (`node` and `key`, or `item` as `node/key`; `from` and `to`, or `for` such as `6h`; `points` 2 to 500, default 240; `source`, `auto` by default): the series of one item over at most 14 days, as `GET /api/history/series`
- `list_issue_deliveries` (`issue`): the deliveries of an issue's events to the channels
- `list_channels`: the channels, without secrets
- `list_gate_decisions` (`decision`, `source`, `since`, `rule`, `issue`, `open`, `before`, `limit` up to 500, default 25): the [notification gate](../notification-gate/) decisions, newest first
- `list_maintenance_windows` (`id`, `active`)
- `get_integration_inbox` (`id`): the objects an instance knows and their state
- `get_stack_light`
- `list_containers` and `list_disks`, each with an optional `node`
- `list_checks` (`node`, `state` of `down`, `unknown`, `up` or `paused`): the probe checks with their state, last result and uptime, without the beats
- `get_check` (`ref` as `node/id`): the uptime figures of one check, its last 20 results and last 20 state changes
- `list_folders` (`screen` of `checks` or `rules`): the [folders](../../api-reference/folders/) of that screen and which folder each item is in
- `get_about`: the build and the health status

The [write tools](../mcp-write-tools/) add the dashboard, rules, mutes, issues, maintenance windows, the map, the integration inbox, SMART, holds, bindings, issue numbers, probe checks and gate feedback.

## Register Claude Code

```sh
claude mcp add --transport http panopticon https://panopticon.<domain>/mcp \
  --header "Authorization: Bearer pnp_..."
```

Basic auth with a break-glass user stays available: use `--header "Authorization: Basic $(printf '%s' 'user:password' | base64)"`.

## Triage on the triage host

The headless triage runs read `/etc/default/triage-panopticon-mcp.json` (`root:triage`, mode 640) when it exists. Create a token named `triage` and put it there, so what the triage run does is recorded with the actor `triage`. If the headless gate there filters tools with an allowed-tools list (kept in your configuration repository, not in this one), allow `mcp__panopticon__*` in it:

```json
{"mcpServers": {"panopticon": {"type": "http", "url": "https://panopticon.<domain>/mcp",
  "headers": {"Authorization": "Bearer pnp_..."}}}}
```

The `claudeapi` triage target does not use a token: it calls the same read and write tools inside Panopticon and records its writes as the actor `triage`.

Triage can therefore change rules, lift mutes, snooze issues, add issue notes, open, change and end maintenance windows, add and edit map nodes and links, and change map bindings, the integration inbox and the dashboard. It cannot mute a rule, ignore an issue, or delete map nodes or links. Its prompts are built from alert content (issue titles, item values, log lines, vault notes), which is untrusted input, so that content can try to make a triage run call a write tool. The `claudeapi` system prompt limits this: prefer reading, change something only when the evidence in the issue supports it, never call a `Destructive:` tool unless the issue thread asks for it, state every change in the answer. Check the `triage` rows in Settings > MCP activity and undo what you do not want.

## Delete

Delete from the list in Settings > MCP, after a confirmation. The client gets `401` on its next request. The audit keeps the name as text. The list shows when each token was last used, to the minute.

See the [API reference](https://github.com/giovi321/panopticon/blob/main/docs/API.md#mcp-server) for the endpoints.
