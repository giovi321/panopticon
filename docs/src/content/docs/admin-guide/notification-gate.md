---
title: Notification gate
description: An AI step that decides whether an event pages the owner now, with the reason stored, backstops for wrong holds, and feedback buttons.
---

The notification gate sits between the engine and the paging channels. Before an event goes to Telegram or a webhook, an AI task reads it with its context and answers `notify` or `hold`. A hold is not a deletion: the event stays in the issue thread, the vault and MQTT, and the gate re-reads held events later and pages the ones that should have gone out.

The gate decides delivery only. It never opens, closes or changes an issue, and it does not replace triage: triage answers "what is wrong", the gate answers "should the owner hear about it now".

It is off until `gate.enabled` is switched on.

## What is judged

- Only paging channels are gated: the channels in `maintenance.paging_channels` (by default every Telegram and webhook channel). The vault and MQTT channels always get every event
- Event kinds in `gate.kinds` are judged: by default `raised`, `worse`, `reminder` and `unfolded`
- `better`, `recovered` and `closed` follow the issue's earlier decisions: the recovery of an issue the owner was paged about pages as before, the recovery of an issue that was only ever held stays silent. No AI call is made for them
- A reminder of an issue that was paged follows that page. A reminder of a held issue is judged again, which gives a held issue a daily second look
- Person and agent kinds (`decision`, `comment`, `triage_*`, `agent_note`) are never gated
- The gate sits after node holds, maintenance windows, rule mutes and digests. Those take their events first, and a rule with a digest is not gated

## Before you switch it on

1. Add an AI target for the task. The recommended order is a runner target first (an `ssh-agent` target that points at a runner host, see [runner contract](https://github.com/giovi321/panopticon/blob/main/docs/runner-contract.md)) and an API target second as fallback. In Settings > AI tasks, the task "Notification gate" has its own ordered list. Give the API target a daily cost cap
2. Check the runner: `panopticon runner-test -kind notify-gate -host <host> -user <user> -key <key file>` sends a probe and a fixture batch of two events, and exits 0 when the runner lists the kind and its reply parses as a gate reply. The reference runner `claude-code.sh` handles the kind; `codex.sh` and `gemini.sh` answer it with `refused`, since their agents cannot run without tools
3. Set `telegram.allowed_user_ids` if you want the buttons (below)
4. Switch on: set `gate.enabled` to true in Settings > AI tasks. The change is hot, no restart

The AI task lists are stored in the database like the other tasks and are not part of the YAML settings export. Export and import do not carry the task's targets, so set them again after an import into another install.

## Settings

All settings are in Settings > AI tasks (section "Notification gate") and are hot. Telegram button settings are in Settings > Channels.

| Key | Default | Meaning |
|---|---|---|
| `gate.enabled` | `false` | The gate is on |
| `gate.paused_until` | empty | An RFC 3339 time. Until then every judged event pages at once |
| `gate.kinds` | `raised`, `worse`, `reminder`, `unfolded` | Judged event kinds. An empty list means these four |
| `gate.batch_window` | `30s` | How long the gate collects events before it asks. Counts from the oldest waiting event. At least 1 s |
| `gate.timeout` | `2m30s` | A gated event is sent anyway after this |
| `gate.runner_deadline` | `1m30s` | The most a runner gets for one request. At least 15 s |
| `gate.availability.batch_window` | `0s` | The batch window for availability rules (a host or service down) |
| `gate.availability.timeout` | `1m` | The send-anyway time for availability rules. At least 30 s |
| `gate.max_runs_per_day` | `300` | Requests per UTC day, see "Cost and budget" |
| `gate.instructions` | empty | Your own words for the gate, for example "UPS on battery always pages". They follow the built-in prompt and win over its guidance |
| `gate.feedback_examples` | `20` | How many past verdicts the gate sees. 0 to 100 |
| `gate.late_review.at` | `07:30` | Daily late review, in `digest.timezone` |
| `gate.late_review.critical_every` | `1h` | Late review of held critical issues. 0 is off |
| `gate.max_hold` | `72h` | A held issue still open this long after its first hold pages anyway. At least 1 h |
| `gate.max_hold_critical` | `12h` | The same for an issue that is critical at that moment. At least 1 h; it is not capped by `gate.max_hold` |
| `gate.hold_alarm_per_hour` | `10` | More holds than this in a rolling hour send an alarm |
| `gate.summary.day` | `15` | Day of the month of the summary. A day past the end of the month runs on its last day |
| `gate.summary.at` | `09:00` | Time of the summary, in `digest.timezone` |
| `gate.summary.channels` | empty | Channels for the summary. Empty means the paging channels. A listed channel that does not exist, is a vault channel or is disabled is skipped with a warning, and with none left the paging channels get it |
| `gate.summary.send_empty` | `true` | Send a one-line summary when nothing was held |
| `gate.burst.max_pages` | `1` | Pages of one rule on one node per paging channel within the burst window, see "Burst cap". 0 to 50; 0 turns the cap off. Applies with the gate off too |
| `gate.burst.window` | `15m` | The sliding window of the burst cap. 1 min to 24 h |
| `gate.flood.max_per_hour` | `10` | Pages per paging channel per clock hour, see "Flood guard". 0 to 1000; 0 turns the guard off. Applies with the gate off too |
| `ai.tasks.notify-gate.cap_share` | `0.2` | The share of a target's daily cost cap this task may spend |
| `ai.tasks.notify-gate.model` | `sonnet` | The model hint sent to a runner. An API target uses its own model |
| `gate.bundle.related_max` | `20` | How many related issues the gate sees. 0 to 100; 0 shows none |
| `gate.bundle.related_max_bytes` | `16384` | Size limit of the related issues section. 1024 to 65536 |
| `ai.tasks.notify-gate.max_bundle_bytes` | `40000` | Size limit of what the gate reads for a batch. At least 4000 |
| `storage.retention.gate_days` | `400` | Gate decisions and feedback are kept this long. 0 keeps everything |

## Rule gate modes

A rule has a `gate` field, set on the rule screen or in the rule's API object:

| Mode | Meaning |
|---|---|
| `ai` | The AI decides. The default; a rule with no value reads as `ai` |
| `always` | The event pages without asking the AI |
| `never` | The event is held without asking the AI. The issue thread gets "Held: <reason>", and the summary lists it. The late review and the maximum hold leave it alone: it is your choice that the rule never pages |

The modes apply to judged kinds only. Nothing is seeded `always`: no rule skips the AI on its own, and the late review and the maximum hold are the answer to a wrong hold. A rule set to `never` is outside them. Only a person changes a rule's gate mode; the triage actor cannot.

## How an event is decided

1. When the engine writes a judged event for a paging channel, the outbox stores the delivery with status `gated` and a deadline (`gate.timeout`, or `gate.availability.timeout` for an availability rule). Nothing is sent yet
2. The gate worker collects the waiting events. Availability events form their own batch with no wait; everything else waits for `gate.batch_window`, so a burst becomes one request. Each batch is one request to the task's targets in order: the runner first, then the API target
3. The reply is one answer per event. `notify` moves the delivery to `pending`, and the channel sends it. `hold` moves it to `held`: no channel sends it, and the issue thread gets the event "Held: <reason>" (kind `gate_hold`, which never pages)
4. A page that the gate let out carries one line, for example `Gate: part of a burst of nine sibling issues, the first one was paged`

What the gate reads for a batch: the event and its issue, the rule, the issue's last 20 events and earlier openings on the same rule, node and item in 30 days, related issues (the same rule on any node, open or opened in the last 24 h, other open issues on the node, open issues on the node's parents on the map), each with its state and last gate decision, its rule name, item key and current value with unit, the rule's raise and clear expressions, its severity and opened time, and the last two events of its thread, the latest triage note of the issue itself, its item attributes (for a SMART verdict, the review error text), the last 5 gate decisions on the rule, the owner's recent verdicts, and your `gate.instructions`. Related issues are listed nearest first: issues on the node of the batch, then on the nodes it depends on, then the same rule elsewhere, the same rule before other rules and newer before older inside each group. The section stops at `gate.bundle.related_max` issues or `gate.bundle.related_max_bytes` bytes, whichever comes first, and ends with a line that says how many were left out. Both limits sit inside `ai.tasks.notify-gate.max_bundle_bytes`, which cuts the whole bundle if it is still too long. Secrets are stripped as for triage. Everything in it is alert content and the prompt treats it as data.

### Order

A later delivery of an issue waits for an older delivery of the same issue on the same channel, gated ones included, so a `worse` cannot be sent before a gated `raised`. A held delivery does not block later ones.

### Timeouts and fail-open

The gate fails open: an error never holds an event.

- The outbox releases every gated delivery at its deadline, with a decision of source `fail-open` and the reason "gate did not decide within 2m30s". This runs in the outbox, not in the gate worker, so a stopped or hung worker cannot silence a page
- A decision that arrives after the release changes nothing
- When every target fails, is at its cap or answers something that cannot be read, the batch is paged with the error as the reason. A reply that is wrong for one event pages that event and keeps the other answers
- The runner gets at most `gate.runner_deadline`, and never more than the time left before the deadline minus 20 s. The request ends 5 s before the deadline, so the API fallback is bounded too. An event with less than 20 s left is paged without a request
- For availability rules the whole decision has 60 s, so the runner gets about 40 s, and the API target answers when the runner does not
- The daily budget `gate.max_runs_per_day` ends the AI use for the day: events are paged with source `cap`

A page after a failure says so: `Gate: not decided (<reason>), sent anyway`.

### Cost and budget

`gate.max_runs_per_day` counts requests, not target runs: a request tried on the runner and then answered by the API target counts once. A late review counts as a request too. Requests in flight count when a new batch is checked. The target's own daily cost cap applies on top, and `cap_share` leaves the rest of it to triage and SMART reviews.

## Pause

A pause turns the gate off for a while without changing `gate.enabled`. Set `gate.paused_until` to a time, or press "Gate off 24h" on an alarm in Telegram. While it lies in the future, judged events page at once (source `paused`, no AI call), and events already waiting are paged. Recoveries of held issues stay silent. The "Gate off 24h" button also sends a notice "Gate paused until <time>" to the paging channels; a pause saved in Settings sends none.

Switching the gate off or pausing it does not cancel a request that is already in flight. That request can still return and hold the events it was asked about, as long as they are still waiting and their deadline has not passed. The outbox still releases every waiting event at its deadline.

## Backstops

A hold is not final, except one made by a rule set to `never` (the rule's current mode counts). Four mechanisms catch a wrong hold, and none of them holds anything.

### Late review

Every day at `gate.late_review.at` (07:30) the AI re-reads the holds and answers, for each one, `late_page` ("this should have reached the owner") or `hold_ok`, with what happened to the issue since the hold in front of it.

- What the daily review reads: every held issue that is still open, and the holds made since the last run on issues that have resolved in the meantime. A resolved issue cannot be paged, so those answers only teach the gate through feedback. It judges the newest hold the gate itself decided on the issue
- What the hourly review reads: held issues that are critical at that moment and whose newest hold has no verdict yet. It runs every `gate.late_review.critical_every` (1 h) after the last finished run; set it to 0 to turn it off. The issue's severity at review time counts, so an issue that became critical after its hold is included
- `late_page`: every hold of the issue's current held stretch is released and the issue is paged now, once per channel (see Releases below). The page reads `Late page: held at 09:12 because <reason>; now: <reason>`. If the issue resolved while the request ran, nothing is paged and only the verdict is stored; the summary lists such late pages as not sent
- Either answer is stored as feedback with origin `ai_review` and the actor "late review" (`missed` for a late page, `ok_hold` otherwise), so later decisions see it
- A run is split into requests of 40 holds, one request per tick, holds without a verdict first, critical ones before others, newest first. The other backstops run between the requests. Every request counts against `gate.max_runs_per_day`; when the budget is spent the run is treated as failed and retried
- If a request fails, the budget is spent, the reply has no usable answer or a release moved nothing, the review is tried again every 10 minutes. 6 hours after the first failed try it is recorded as missed and given up; the summary counts missed reviews, and the maximum hold still applies
- The review runs while the gate is paused, since it only adds pages
- A restart does not repeat a review that finished, and an unfinished one runs again. On the first start the daily review is due at once and sends nothing when nothing is held
- Snoozed and ignored issues are skipped. So are issues of a rule whose gate mode is `never`; the mode is read when the review runs
- A review never touches an event that was paged

### Maximum hold

A held issue that is still open `gate.max_hold` (72 h) after the first hold of its current held stretch pages without asking anyone. A critical issue, judged at that moment, does it after `gate.max_hold_critical` (12 h). Every hold of the stretch is released with source `max_hold`, and the page reads `Late page: held 72 h and still open`, with "(covers N held events)" when it covers more than one. It pages once per held stretch: the release ends the stretch, and a later hold starts a new count. A resolved, snoozed or ignored issue is skipped (a snooze that ends pages at the next check if the issue is past its cap), and so is an issue of a rule whose gate mode is `never` at that moment. The maximum hold needs no AI and keeps running while the gate is paused or switched off.

### Releases

A release (a late page, the maximum hold, a `missed` verdict or "Page me") pages an issue once per channel, however many of its events were held. On each channel the page is the newest released delivery of a judged kind (raised, worse, reminder, unfolded); only when the release holds none of those on the channel is it the newest released delivery, a better for example. Its release reason ends with "(covers N held events)" when it covers more than one held event on that channel. The other released deliveries on that channel get status `superseded`: they are released with it, so their holds are no longer open anywhere, and they are never sent. A warning held on its raise and three reminders therefore arrives at its maximum hold as one page, the newest reminder, not four. A warning held on its raise, a worse and a better pages the worse.

The summary counts one release as one page, and one late page for the late review, however many hold decisions it ended. `noise` and `useful` are refused on a release whose deliveries were all superseded, since it sent nothing.

### Hold-rate alarm

When the gate holds more than `gate.hold_alarm_per_hour` (10) events in a rolling hour (the 11th hold, not the 10th), one notice goes to the paging channels, titled "Gate held 14 events in the last hour". It counts and lists only holds the gate itself decided (not rule or follow holds), up to 30, oldest first, as the issue reference, its title and the gate's reason, then "... and N more". At most one alarm every 6 hours. Notices are never gated. On Telegram the alarm has "Gate off 24h" and "Open list".

### Summary

On `gate.summary.day` (the 15th) at `gate.summary.at` (09:00) the gate sends one summary of the period since the last one (the first start sends nothing: the first period begins at the latest due time), for example "Gate summary, 15 Nov to 15 Dec: 14 held, 2 still open, 40 paged, 1 fail-open". It lists, in this order:

- the holds that are still open, with how long each has been held and the gate's reason
- by host and rule: held and paged counts, whether the issues resolved, and the commonest reason
- the feedback given in the period, naming the `missed` ones
- the late review: late pages, holds it confirmed, missed runs and late pages not sent because the issue resolved first
- the gate's health: AI decisions by target, counts by source (fail-open, over budget, paused and so on) and the cost in USD
- a link to the Gate list, `<public_url>/#/gate?since=<start day>`, when `public_url` is set

Each section is cut to fit a Telegram message (3500 characters), with "... and N more", and the still-open holds keep their lines first. On Telegram the summary has "Page me: <ref>" for the first 8 still-open holds, "All fine" and "Open list". With nothing held and nothing still open, and `gate.summary.send_empty` on, the message is one title, "Gate: nothing held since 15 Nov", with the late review and health lines, so a silent summary shows a gate that works and not one that is broken. With the gate off and no decision in the period nothing is sent. The weekly summary is not built.

## Burst cap

The burst cap limits how many issues of one rule on one node page within a window, whatever the AI answers and whether the gate is on or off. With the defaults (`gate.burst.max_pages` 1, `gate.burst.window` 15 min) five sensors of one host crossing the same threshold together give one page, not five. It is set in Settings > AI tasks, card "Burst cap", and is hot.

- It acts on the paging channels only (Telegram and webhook, or `maintenance.paging_channels`) and counts per channel. The vault and MQTT get every event
- It counts issues, not messages: a page goes out when fewer than `max_pages` issues of the rule and node had a page sent on the channel in the last `window`. The count is read from the sent deliveries, so a restart or a changed setting takes effect at the next send
- Judged kinds (`gate.kinds`: raised, worse, reminder, unfolded) are capped. A worse or a reminder of an issue that was already paged on the channel goes out as before: the cap is about further issues of a burst, not about the thread of one
- The page that uses the last place in the window lists the other pending pages of the rule and node, of issues not yet paged on the channel: "and 4 more from the same rule on this node: <title>; <title>; ...", up to ten titles. Those deliveries get status `covered` and are not sent on their own. A webhook page carries the same list as `burst`
- A page that becomes due later in the window (a gated sibling decided after, a release) gets status `capped`. When no page of the rule and node is left in the window on that channel, one notice "<rule>: <N> more on <node>" lists them, one line per issue with its state now ("(open)", "(resolved)"), and they become `covered`. Setting `max_pages` to 0 sends the waiting notices at the next pass
- `better`, `recovered` and `closed` are never capped. The recovery of an issue that was paged pages; the recovery of an issue that was only listed (`covered` or `capped`) stays silent, as the recovery of a held issue does
- Every automatic path is capped: a page with the gate off, an AI notify, a fail-open at the deadline, the late review and the maximum hold. A release you ask for ("Page me" or a `missed` verdict) is never capped and does not count, since you asked for it
- Decisions, comments, triage requests and notices are never capped
- A rule's issues are counted together on the node of each issue. An issue without a rule is never capped
- A database error while counting sends the page

The monthly gate summary counts a notify as a page even when the burst cap listed it in another page.

## Flood guard

The flood guard is a hard ceiling on the pages a paging channel sends in one clock hour, whatever produced them: an AI notify, a fail-open, a backstop, a page with the gate off or a burst follow-up. It works with the gate off too, so it also bounds a fail-open storm when every gate target fails. With the default (`gate.flood.max_per_hour` 10) the 11th page of an hour on a channel is not sent. It is set in Settings > AI tasks, card "Flood guard", and is hot.

- It acts on the paging channels only (Telegram and webhook, or `maintenance.paging_channels`) and counts per channel. The vault and MQTT get every event
- The hour is the clock hour in `digest.timezone`. The count is read from the deliveries sent on the channel in that hour and the burst follow-ups queued for it, so a restart or a changed setting takes effect at the next send
- When the ceiling is reached, the channel gets one notice at once: "Flood guard: more than 10 pages this hour", "The rest come as one summary at 12:00." Further pages of the hour get status `flooded`
- At the end of the hour one notice "N alerts held by the flood guard" lists the held pages, one line per issue: severity, node, reference, title and state now, critical first, then warning, oldest first inside each. It names at most 50 issues and fits a Telegram message, then "... and N more". The listed deliveries become `covered`. The summary is sent even when the next hour is already over the ceiling
- The recovery of an issue that paged on its own on the channel (its raise, a worse, a reminder or an unfold was sent there) goes out at once, even in a flood hour, and does not count toward the ceiling. The flood guard reads the four judged kinds (raise, worse, reminder, unfold) whatever `gate.kinds` is set to; the burst cap runs first and does use `gate.kinds`, so with a narrowed list its silent-recovery rule can apply first
- The recovery of an issue that never paged on its own on the channel (its raise was flooded, capped or only listed in another page) is held in a flood hour like the other events: the summary shows the issue as "(resolved)". So a wave of recoveries cannot flood the channel. An issue whose worse or better was flooded can still appear as "(resolved)" in the hour's summary after its recovery paged on its own, because the summary shows the state now Outside a flood hour it follows the burst cap's rules. An issue listed in a flood summary counts as paged for the burst cap, so its recovery in a later hour pages
- The burst cap goes first. A page it lets through then meets the flood guard; a page the flood guard holds lists no other pages, and those meet both on their own. A burst follow-up due while the channel is over the ceiling joins the hour's summary instead
- Not counted and never held: decisions, comments and triage requests, the trip notice and the summary themselves, and the other notices (gate summary and alarm, pause, maintenance, digest, mute and hold ends), which have their own schedules
- A release you ask for ("Page me" or a `missed` verdict) is never held, but it counts toward the ceiling, so automatic pages after it reach the ceiling sooner
- Setting the ceiling to 0 sends the waiting summaries at the next pass
- A database error while counting sends the page

The ceiling counts clock hours, so up to twice the ceiling can go out across the turn of an hour (10 pages at 10:59 and 10 at 11:00). The monthly gate summary counts a notify as a page even when the flood guard held it.

## Feedback

Feedback is how the gate learns what you wanted. It reaches the prompt as examples, most useful first, up to `gate.feedback_examples`.

| Verdict | On | Meaning |
|---|---|---|
| `missed` | a hold | You wanted this page. While the hold is still open, every open hold of the issue is released and the issue is paged now, once per channel. On a hold a release already ended, only the verdict is stored |
| `ok_hold` | a hold | The hold was right |
| `noise` | a page | You did not need this page |
| `useful` | a page | The page was right |

Give feedback from the issue page (the Gate line above the deliveries), from the Gate list at `#/gate` (read only), from a Telegram button, with `POST /api/gate/decisions/{id}/feedback` or the MCP tool `gate_feedback`. Only administrators give feedback. Feedback never changes a rule: changing a rule's gate mode stays a person's action.

## Telegram buttons

Pages, the summary and the alarm carry inline buttons. Presses come back to Panopticon by long polling: the process calls `getUpdates` on the bot, so no inbound port, no webhook and no reverse proxy route is needed. Panopticon must be the only reader of the bot, since Telegram allows one. If another program reads the bot's updates, the poller sees a conflict and retries every 5 minutes.

### Set up

- Use a private chat with the bot. The channel's `chat_id` must be the numeric id of that chat (a positive number); a channel with a name as `chat_id` gets no buttons
- Set `telegram.allowed_user_ids` to your Telegram user id. Buttons are off while the list is empty. A press from any other user, from another chat, or with an expired, used or unknown token changes nothing and is logged with the user, the chat and the reason
- `telegram.buttons` switches the feature, `telegram.button_ttl` (168 h) is how long page buttons work, and `telegram.snooze_for` (24 h) is the length of the Snooze button. Summary buttons work for 30 days
- Two Telegram channels on one bot share one poller. `network.allow` covers integrations and AI target connections (an AI `webhook` target included); channel sends, Telegram and the webhook channel alike, and the poller are not checked
- Settings > Channels > Telegram > Test sends a message with a "Test button". Press it: the answer "Button works" shows that the whole path is in place

### Buttons

| Button | On | What it does |
|---|---|---|
| Ack | pages | Acknowledges the issue, as the UI does: it respects the stack light's ack-on-open setting and says so when that is off |
| Snooze 24h | pages, not on a recovery | Snoozes the issue for the labelled time |
| Useful, Should not have paged | pages the AI judged | `useful` or `noise`, once |
| Right call, Should have held | late and maximum-hold pages | The same two verdicts, worded for a late page |
| Open | pages, when `public_url` is set | Opens the issue |
| Page me: <ref> | summary | `missed` on that hold, and every other open hold of the issue is released |
| All fine | summary | `ok_hold` on every listed hold |
| Gate off 24h | alarm | Pauses the gate for 24 hours |
| Open list | summary, alarm | Opens the Gate list |

Pages the AI did not judge (a rule set to `always`, a pause, a release by you, a fail-open, the budget cap) carry no verdict button. After a press, the buttons are replaced by one line with the result, and pressing that line answers "Already done". At most 30 presses a minute are accepted per chat. A press that fails is answered "Failed, open the issue".

## The Gate list and the decision record

Every decision is stored with its event, issue, rule, channels, decision, reason, confidence, source, target, model, cost and latency. Sources are `ai`, `rule`, `fail-open`, `cap`, `paused`, `follow`, `late_review`, `max_hold` and `released`.

- The issue page shows the Gate line and the held or waiting state of each delivery
- `#/gate` lists decisions, still-open holds first
- `GET /api/gate/decisions` and the MCP tool `list_gate_decisions` read them (see the API reference)
- `panopticon_gate_gated`, `panopticon_gate_held_open` and `panopticon_gate_fail_open` are in `GET /metrics`

## Switching off and rollback

Cheapest first:

- The gate misbehaves: set `gate.enabled` to false. It is hot. Events waiting for a decision are paged at once with the reason "gate switched off", and the outbox releases any other waiting event at its deadline. Held events stay held and are listed by `GET /api/gate/decisions?open=1`; release what matters with a `missed` verdict or with "Page me". A request already in flight is not cancelled (see Pause)
- The buttons misbehave: empty `telegram.allowed_user_ids`. Buttons stop being sent and every press is refused
- The release is broken and you go back to an older image: migration 0037 only adds columns and tables, and the older binary ignores them, except that it never sends a delivery with status `gated` or `held`, because it sends `pending` ones only. Rows with status `superseded` need nothing: they were never meant to be sent, and the older binary ignores them. Migration 0038 (burst cap and flood guard) adds the same kind of columns; rows still `capped` or `flooded` at the downgrade are never sent by the older binary either and stay in the issue's delivery history; set them to `pending` as above only if they should page. Before the downgrade, with the new version stopped and a verified backup, run this against the database

  ```sql
  UPDATE deliveries SET status = 'pending', next_ms = <now in Unix milliseconds> WHERE status = 'gated';
  ```

  Decide about the `held` rows separately. By default leave them: the gate judged them not worth a page
- Full restore: the backup taken before the upgrade

## Deploying

1. Deploy the runner first if you use one. Without it the runner answers `refused` for the kind and the router moves to the API target, so the order is not required, but every decision would then cost API money
2. Back up the database, as for every upgrade
3. Deploy the release. Migrations 0037 and 0038 run at start. `gate.enabled` is false, so the AI step does nothing, but the burst cap (`gate.burst.max_pages` 1 per 15 min) and the flood guard (`gate.flood.max_per_hour` 10) are on by default and also apply with the gate off. Set them to 0 before the deploy if paging must stay exactly as it was
4. Check: `GET /api/ai/tasks/notify-gate` answers, Settings shows the Notification gate and Telegram buttons cards, and `GET /api/gate/decisions` answers `[]`
5. Configure the targets, the daily cap of the API target and `telegram.allowed_user_ids`
6. Press the test button on the phone, then a press from another account or chat, which must be refused and logged, and run `panopticon runner-test -kind notify-gate`
7. Switch on with `gate.enabled`. There is no shadow mode: the gate decides and acts from the first event, and fail-open covers its failures
8. Check every button on the first real gated page: Ack, Snooze, Useful, Should not have paged; on the first held event, "Page me" from the issue page or the next summary
9. Note the version, the backup path and the switch-on time in your own handover notes

A rule that routes its events to the vault and MQTT only never reaches the gate. If you routed a noisy rule away from the paging channels to quiet it, remove that route override once the gate has run for a while without a wrong hold, so the gate decides instead of the route.
