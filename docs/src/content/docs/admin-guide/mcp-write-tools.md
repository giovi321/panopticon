---
title: MCP write tools
description: Let an MCP client design the Status dashboard and manage rules, mutes, maintenance windows, the map and the integration inbox, and how to undo and audit what it did.
---

The MCP server at `/mcp` can change Panopticon as well as read it. Claude Code sessions (through a token) and the triage runs both get the write tools. Every change is recorded with the name of the caller, and dashboard layouts can be rolled back.

## What an MCP client can change

- The Status dashboard pages: add, rename, move and delete a page, and for each page the whole layout, or one card at a time (add, move, update, remove), with each card's settings and CSS
- Rules: `list_rules`, `get_rule`, `create_rule`, `update_rule`, `set_rule_enabled`, `delete_rule`, and `test_rule` against history
- Per-node limits: give a node its own limit on a rule, remove it, and check a draft change against the values now
- Mutes: `mute_rule` and `snooze_issue` until a time, `unmute_rule` and `unsnooze_issue` to lift them
- Map bindings: `list_node_bindings` (a node's bindings and suggestions), `list_binding_entities` (the picker, `q` and `limit`), `bind_node` and `unbind_node` (`node`, `ref`). `unbind_node` is marked destructive; an integration object returns to its inbox
- Node holds: `list_holds`, `set_node_hold` (`node`, `until` or `for`, optional `note`) and `end_node_hold`, the same as the hold control on the map. A hold pauses paging for one node until a time; see [Node holds](../../api-reference/holds/)
- Issues: `ack_issue` marks an issue seen, `ignore_issue` ignores it (marked destructive, since it stops paging for that issue; `unsnooze_issue` ends it) and `add_issue_note` adds a note to its thread under the caller's name
- Maintenance windows: `create_maintenance_window`, `update_maintenance_window` and `end_maintenance_window`, the same as the Maintenance screen. The API has no delete beyond ending a window, so there is no delete tool
- The map: `create_map_node`, `update_map_node`, `delete_map_node`, `create_map_link`, `update_map_link` and `delete_map_link`, the same as the map editor. The two deletes are marked destructive; deleting a node also drops its bindings
- The integration inbox and operations: `decide_integration_objects` (accept, map, ignore or reset objects, 1 to 1000 at a time), `reload_integration` and `test_integration`, which keeps the limit of one test every 5 seconds
- SMART: `run_smart_test` sends a self-test command to a host's agent, and `queue_smart_review` queues a manual review of a disk, or queues the failed review of the disk's newest passed or failed long test again. Both are listed only when SMART diagnostics are on
- Disks: `retire_disk` (`component`, optional `replacedBy`, `note` and `host`) marks a disk removed, as Disk removed on the Storage screen: its items leave at once, its issues resolve with a note and the retirement is kept. Marked destructive and refused for the actor `triage`
- Probe checks: `test_check` (`ref` as `node/id`) runs an existing check once and stores nothing; it takes no target, so a client cannot use it to reach other addresses. The actor `triage` gets the outcome without the body excerpt of the page. One test at a time and 10 a minute for each caller. `pause_check` (`ref`, optional `note`, `until` or `for`; with neither, until resumed) stops a check, resolves its open issues and forgets its items, and `resume_check` (`ref`) starts it again. The actor `triage` must give an end, at most 30 days ahead
- Notification gate: `gate_feedback` (`decision`, `verdict` of `missed`, `ok_hold`, `noise` or `useful`, optional `note`) records your verdict on a decision from `list_gate_decisions`; `missed` releases a held event, which then pages. Refused for the actor `triage`. See [Notification gate](../notification-gate/)
- Vault numbers: `reserve_issue_number` hands out the next issue number so a hand-written note does not clash. It needs the vault channel and is refused for the actor `triage`

What it cannot change: users, sessions and passwords, MCP tokens, AI targets and tasks, settings and secrets (the advanced-mode switch too, so card CSS only applies when you have turned it on), channel edits, the folders of the Checks and Rules screens (`list_folders` reads them), creating, editing or deleting integrations and their secrets, data compaction, snapshots and retention, restart, and the secrets key export.

Some tools are refused for the triage runs (the actor `triage`): `mute_rule`, `ignore_issue`, `delete_rule`, `delete_map_node`, `delete_map_link`, `retire_disk`, `gate_feedback` and `reserve_issue_number`. A rule patch from triage that mutes or disables a rule, or changes its routes, digest or gate mode, is refused too, and so are `set_rule_enabled` to switch a rule off and `create_rule` with a gate mode other than `ai`. Triage runs on alert text from outside, so it must not be able to silence a rule or an issue without an end, or remove map entries. It may snooze an issue and pause a check for at most 30 days, and open, change and end maintenance windows; check its windows in the activity list. The refused call is listed in Settings > MCP activity as an error.

## Design a dashboard

Ask the client for what you want to see and let it work through these tools:

1. `list_card_types` gives the grid, the CSS limits and every card type with its sizes, settings and an example.
2. `list_dashboard_sources` shows what exists to put on a card: hosts, containers, and item keys with their units.
3. `get_dashboard` shows the layout now.
4. `validate_dashboard_layout` checks a draft without storing it. It returns the same errors a save would, plus warnings for settings the card would ignore, such as a misspelt key or a value outside the allowed ones.
5. `apply_dashboard_layout` stores it. For small changes `add_dashboard_card`, `move_dashboard_card`, `update_dashboard_card` and `remove_dashboard_card` change one card.

A new card without a place takes the first free one. A move onto another card is refused; nothing is pushed aside. The order of the cards is the phone order.

Card CSS follows the rules of the Advanced tab: the same size limits and refusals, scoped to the card, and applied only while advanced mode is on in Settings > Dashboard. With it off the CSS is stored and the tool's answer says it is not applied.

## Dashboard pages

The Status screen can hold several dashboards as tabs. `get_dashboard`, `apply_dashboard_layout`, `add_dashboard_card`, `move_dashboard_card`, `update_dashboard_card`, `remove_dashboard_card`, `list_dashboard_versions`, `get_dashboard_version` and `rollback_dashboard` take an optional `dashboard` (the page id); leaving it out means the first page (the one at position 0). `validate_dashboard_layout`, `list_card_types`, `list_dashboard_sources` and `create_dashboard_page` do not take it. Four tools manage the pages:

- `list_dashboards` lists the pages in tab order with id, name, position and `isDefault`, which is true while the page still has its default layout (nothing saved).
- `create_dashboard_page` adds an empty page at the end (at most 20 pages) and takes a `name`.
- `update_dashboard_page` renames a page, moves it, or both. It needs `dashboard` and takes `name` and `position`.
- `delete_dashboard_page` removes a page with its version history. It needs `dashboard`, is marked destructive, and cannot remove Home.

## Undo

Every save from the Status screen and every change by a client is a numbered version, the newest 100 kept. Settings > Dashboard lists them with who made them and a Roll back button. `list_dashboard_versions`, `get_dashboard_version` and `rollback_dashboard` do the same for a client. A rollback is a new version, so it can be undone too.

## Rules and mutes

Rules made through MCP go through the same checks as the Rules screen. Run `test_rule` first to see when the rule would have opened and closed issues over the last days. `delete_rule` is marked destructive; most clients ask you before calling a tool marked that way. To stop a rule without deleting it, use `set_rule_enabled` or `mute_rule`. `mute_rule` and `snooze_issue` take either `until` (an RFC 3339 time) or `for` (such as `90m`, `6h`, `3d`). A rule can be muted for at most 366 days; the mute shows who set it, which is the token's name.

### Per-node limits

`set_rule_override` gives one node (or one item on it, with `key`) its own raise, clear or worse limit or durations on a rule; fields left out stay as the rule. `remove_rule_override` takes it away again. Both are marked destructive, because they change paging on that host. Run `check_rule_change` first: it takes the draft (`rule` for every node, `override` for one node, `removeOverrides`, and `issue`) and lists, per matched item, the value, the issue and a verdict (`would_open`, `would_resolve`, `would_worsen`, `stays_open`, `stays_clear` or `no_value`). It changes nothing and is not audited. The verdict ignores how long a condition has already held. An override made by an MCP token shows `source` `mcp`, and one made by triage `triage`. `update_rule` says in its answer which per-node limits stay in force over the fields it changed. Each change adds a `rule_changed` event to the issues it touches; it is not paged.

## See what a client did

Settings > MCP activity lists every call of a write tool, newest first: who, which tool, when, whether it worked, and the arguments on expanding the row. Failed calls are listed with the reason. The newest 5000 calls are kept and the arguments are cut at 8 KiB. Reads are not listed.

Give each client its own token (Settings > MCP) so the list tells them apart. The triage runs appear under the name of their token, or `triage` when triage runs inside Panopticon.
