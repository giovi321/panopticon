---
title: Node holds
description: Pause paging for one map node until a time, and the endpoints that set and end a hold.
---

A node hold pauses paging for one map node until a time. The node's issues keep their state (open stays open) and stay listed; the paging channels (Telegram and webhook) get none of the events a maintenance window would hold (raised, worse, better, reminder, recovered, closed, folded, unfolded), including events of issues that open on the node during the hold, until the hold ends. What a person did (decisions, comments, triage requests) still goes out. Vault and MQTT get every event. Folded children follow their root issue, so a hold on a folded child does not stop the root's events. Holds and maintenance windows are independent and can apply at once.

Table `node_holds` (migration 0025):

| Column | Meaning |
|---|---|
| `node` | map node id, primary key: one hold per node |
| `until` | end of the hold, UTC, whole seconds |
| `note` | free text, at most 500 characters after trimming |
| `set_by` | who set it (a signed-in user, an MCP token name or `triage`) |
| `set_at` | when the hold started, UTC, whole seconds; kept when a hold is replaced |
| `source` | `web`, `mcp` or `triage` |

## GET /api/holds

The active holds, the one that ends soonest first, as `[{"node": "sw-attic", "until": "2026-12-12T09:00:00Z", "note": "moving the cable", "setBy": "alex", "setAt": "2026-12-10T08:00:00Z", "source": "web"}]`. An empty list is `[]`. `503` when there is no engine.

## PUT /api/holds/{node}

Body `{"until": "2026-12-12T09:00:00Z", "note": "optional"}`. `until` is required, an RFC 3339 time in the future and at most 366 days ahead (the limit of rule mutes). `note` is trimmed and at most 500 characters. Answers the hold. A hold on a held node replaces its end and note and keeps `setAt`; it writes a new "Held with ..." event. A node with no issues can be held. Errors: `400` (missing or invalid `until`, past or too far, note too long), `404` (no such node), `409` (holds are off: the server has no hold storage), `503` (no engine). The hold's `setBy` is the signed-in user and `source` is `web`.

## DELETE /api/holds/{node}

Ends the hold now. `204` on success, `404` when the node has no hold, `409` when holds are off (the server has no hold storage), `503` when there is no engine. No notice is sent when the owner ends a hold by hand.

## Where a hold shows

- `GET /api/map`: a held node carries `heldUntil` (omitted when not held). A node whose counted issues are all snoozed carries `snoozedUntil`, the latest snooze end (omitted otherwise)
- Issue JSON (`GET /api/issues`, `GET /api/issues/{ref}`): `heldUntil` while the issue's node is held (omitted otherwise; never on a resolved issue)
- Thread events of the new kind `hold`, speaker `core`, not paged: "Held with <node> until Sat 12 Dec 09:00 UTC" when a hold starts or is replaced, "Opened while <node> is held until ..." for an issue that opens during the hold, and "Hold on <node> ended" when it ends
- The stack light counts a held issue like a snoozed one (lit, not blinking) and names it with the word "held"

## The end notice

A hold ends at its end time in the engine's tick. When it ends that way and the node still has open or snoozed issues that are not informational, one notice of kind `hold_ended` goes to the paging channels. Title `<node name>: hold ended, still open`; body one line per issue, `#21 SW-ATTIC unreachable` (at most 50 lines, then `... and N more`); ref `hold:<node>:<setAt ms>:<until ms>`. A notice is stored once per channel and ref, so a restart or a retry cannot send it twice. When nothing is open, or the owner ended the hold by hand, no notice is sent. A hold that ended while the server was down ends at the first evaluation after start and sends its notice then. If the notifier fails, the hold stays and the next tick tries again.

On the webhook channel it arrives as `{"kind": "hold_ended", "event": {"text": <body>}, ...}`, like the other notices.

An event stamped up to and including the end instant of a hold stays held, so the last event of a hold does not page just after it ends. Ended holds are remembered in memory for one hour for that check.

## MCP tools

`list_holds` (no arguments), `set_node_hold` (`node`, `until` or `for`, optional `note`; write, idempotent) and `end_node_hold` (`node`; write, idempotent). `for` is a span from now such as `90m`, `6h` or `3d`. All three run the same engine calls as the HTTP endpoints, are recorded in the MCP activity log, and the triage toolset offers them too: triage acts as `triage` with source `triage`, and the only limit is the 366 days.
