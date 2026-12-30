---
title: Issues
description: How an issue opens, what its thread holds, and how it closes.
---

An issue is one condition that needs attention: a disk over its limit, a host that stopped answering, a failed RAID device. It has a thread of events and ends when the condition clears.

## Identity

Each issue has a local id, written `L27`, and a fingerprint: the rule, the node and the item key. There is at most one open issue per fingerprint. If the same disk crosses its limit again after recovering, a new issue with a new local id opens.

An issue that gets a vault note ([Issue notes](../issue-notes/)) is referred to by the note's number, `#256`, everywhere: the Issues screen, the issue page, Telegram, MQTT, webhooks and triage. The issue page shows the local id beside it. An issue without a note stays `L27`. When the same problem reopens it can hold the number of an earlier row; `#/issues/256` opens the newest one, and the Vault panel lists the others.

## Life of an issue

| Event | When |
|---|---|
| `raised` | The rule's raise condition held for its `raiseFor` duration |
| `worse` | A warning issue's worse condition held for `worseFor`; severity becomes critical |
| `reminder` | Every 24 h while the issue is open, with its age |
| `decision` | Someone snoozed, ignored or unsnoozed it, or a snooze ended |
| `folded`, `unfolded` | A child node's issue was folded into this one, or its fold ended |
| `triage_requested` | Someone asked the agent: "Ask the agent" on the issue page, or an `@agent` line in the issue note |
| `triage_started` | A triage run started; the orb turns to thinking |
| `agent_note` | The agent's answer, by the target that answered (`claudecode`, `claudeapi`, ...) |
| `triage_failed` | Every triage target failed; the text gives each reason. The issue itself does not change |
| `recovered` | The clear condition held for `clearFor`, or a saved rule change ended the reason for the issue (the raise condition no longer holds, the rule was deleted or switched off, or its selector no longer takes the item) |
| `closed` | The issue ended for another reason, for example its node was forgotten |
| `gate_hold` | The notification gate held an event back: the text is "Held: <reason>", by `gate`. It never pages and goes to the vault and MQTT only when a channel lists it |
| `noted` | The issue's note got a number (on create or reopen) or a new one (a renumber). It is recorded by `vault`, never pages Telegram or the webhook, and goes to MQTT |

The event kinds `better` and `comment` exist for routing but nothing produces them yet.

The thread lists events in order, with the time, who acted (`core` for the engine, `me` for a decision from the UI or API, `vault` for a reply in the issue note), and the text.

## States

| State | Meaning |
|---|---|
| open | Active, delivered to its channels |
| snoozed | Active, paging held until the snooze ends |
| ignored | Active, paging held until it resolves or you unsnooze it |
| resolved | Ended |

Snoozing and ignoring change what reaches paging channels such as Telegram, not what is recorded. A snoozed issue still gets events, and its fingerprint still belongs to it: while it is ignored, no second issue opens for the same rule, node and item.

## Root and children

When a host goes down, the VMs and services that depend on it would each raise their own issue. Panopticon folds them into the host's issue instead: the host is the root, and the folded nodes are listed as children. The child issues never open. See [Map and dependencies](../map/) for how the map decides this, and [Root-cause folding](../../architecture/folding/) for the exact rules.

## The Issues screen

The Issues screen (`#/issues`) is a table of issues. A two-button filter switches between **Open and snoozed** (the default) and **All** (ignored and resolved as well). The heading counts open, snoozed and, under All, ignored or resolved issues.

| Column | Content |
|---|---|
| Severity | `critical` in red or `warning` in ochre |
| Issue | The title as a link to the issue page, with its reference (`#256` or `L27`). A line under it names the root when it differs from the node, and "N folded in" |
| Node | The node the issue is on |
| Open for | From opened to resolved, or to now |
| State | A stamp: snoozed, ignored or resolved |

Rows are ordered open critical first, then open warning, then snoozed, then ignored and resolved by recency. Ignored and resolved rows are greyed. On a phone the Node, Open for and State columns move under the title.

## The issue page

Each issue has a page at `#/issues/<ref>`, such as `#/issues/256` or `#/issues/L27`. An address with `L27` moves to `#/issues/256` when the issue is the newest row of its number. Links in Telegram messages, MQTT and webhook payloads and vault notes point there, and every issue sign on the Status screen links to it.

The page has an Actions section, a thread panel and side panels. On a wide screen the thread sits left and the side panels right; on a phone everything stacks, with the Actions section first.

- **Thread panel.** The header shows the triage orb, the title, the severity, the state, the node, the root cause, when it opened and how long ago, and, when set, when it resolved or until when it is snoozed. Node names link to their map node when the map has one. Below come the events, each with its clock time, who acted and the event kind. The thread has no footer; the decisions and the question to the agent are in the Actions section. The agent reads the issue, the map and the vault notes, can change Panopticon's own configuration when the evidence supports it (snooze an issue, lift a rule's mute, open or end a maintenance window, hold a node, edit a rule, bind a map node, design the dashboard; it cannot mute a rule, ignore an issue or change any host), recorded as `triage` in Settings > MCP activity), and answers in the thread, naming any change it made. The orb shows idle, thinking, answered or failed and follows the run live. An issue can be asked again 5 minutes after the last run started
- **Actions.** Four groups: above the thread below 1024 px, at the top of the side column beside it from 1024 px. Notifications: how the issue is announced (channels and the rule's digest), Mute until, Ignore or Stop ignoring (see [Decisions](../decisions/)), and a line when the rule itself is muted. Node: the node's open issues, "Put node on hold" or "Held until <time>" with End hold, a link to the map, and the other issues the hold touches. Rule: the limit that raised this issue, edited in place (below). Agent: the triage state and "Ask the agent" with an optional question; the agent reads the issue, the map and the vault notes, can change Panopticon's own configuration (snooze, hold a node, open a maintenance window, edit a rule, bind a map node, never a host) when the evidence supports it, and answers in the thread. An issue can be asked again 5 minutes after the last run started. On a phone the Rule group is folded behind "Change threshold"
- **Folded in.** The nodes whose failure is folded into this issue, linked to the map
- **Storage and SMART.** An issue on a disk, array, pool or filesystem item shows its stack in a Storage panel, with "Open in Storage". An issue on a disk's `smart_verdict` or `disk_health_score` item also gets a SMART panel with the latest review; see [Storage](../storage/#smart-tests)
- **Gate line.** Above the deliveries, once the notification gate decided on the issue: the decision (paged or held), the reason and its source. Administrators get the buttons that fit: on a hold "Should have paged me" (sends the held page now) and "Fine to hold"; on a page "Did not need this page" and "Useful". A link opens the list of decisions (`#/gate`). See [Notification gate](../../admin-guide/notification-gate/)
- **Deliveries.** One row per channel: the state of its newest delivery (failed, pending, sent, waiting for the gate or held by it), how many deliveries are in each state, and the last error of a pending or failed one. See [Channels](../../admin-guide/channels/)
- **Vault.** The note's name and, when `vault.note_link` is set, a link that opens it, and the note's `status`, `priority` and `next_action`, shown read only. Other occurrences lists the other rows that hold the same number, newest first, each opening its own issue page. When writing the note failed, the panel says a note is meant to track the issue and points at the vault delivery. An issue without a note shows "No vault note yet: issues get one when they last 10 minutes"

### Changing the limit from the issue

The Rule group shows the rule, the limits in force with a meter (the raise, clear and worse marks, the value now and the range: 0 to 100 for a `%` unit, else drawn from the limits and the value), and number fields for them. "Apply to" picks what a save changes: every node (the rule), only this node, or, when the rule matches more than one item on the node, only this item on this node. A limit that differs from the rule shows "(was 90)". **Test** asks the server what the draft would do now: which items would open or resolve, and this issue's own verdict; it stores nothing. **Test against the last 7 days** replays the draft over history (not for availability rules, and only once something changed). After an edit, shown verdicts are marked stale until tested again. **Save** stores the change; a refusal shows the server's text, for example when the change would break a node's own limit. Saving "Every node" while this node has its own limit opens a dialog that says it keeps it, with a box to remove it too. Setting a node's limit back to the rule's, with "Only <node>" chosen, removes a node-wide own limit; an own limit of one item is replaced, not removed. A deleted, informational, condition (`== true`) or availability rule says what it is and offers only what applies: availability rules edit durations only, deleted rules nothing.

## Seeing all issues from the API

`GET /api/issues` returns open and snoozed issues; `GET /api/issues?all=1` also returns ignored and resolved ones. Resolved issues and their events are kept in the database.
