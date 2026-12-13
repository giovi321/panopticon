---
title: Channels
description: Telegram, MQTT, webhook and vault outputs, routing per event kind, and test sends.
---

A channel is an output. Every issue event becomes one delivery per channel it is routed to, and a worker per channel sends it and retries on failure. Channels are set in the config file; the API lists and tests them but does not create them.

Until a channel is configured, issues stay in Panopticon.

## Routing

Each channel has an `events` list: the event kinds it gets by default. `all` means every kind. Defaults: `[raised, worse]` for Telegram, `[all]` for the others.

A rule can override this per kind with `routes`:

```json
"routes": {"raised": ["telegram", "mqtt"], "recovered": ["mqtt"]}
```

A kind listed in `routes` goes to exactly the channels named there. A kind left out uses each channel's `events`. A disabled channel gets nothing.

Event kinds: `raised`, `worse`, `better`, `reminder`, `decision`, `recovered`, `closed`, `comment`, `folded`, `unfolded`, `triage_requested`.

Two more rules apply:

- **Paging channels respect decisions.** Telegram is a paging channel: while an issue is snoozed or ignored it gets only decisions, recovery and close
- **The vault channel gets tracked issues only, and never the event kind `noted`.** MQTT gets `noted`, so the retained state carries the number; Telegram and the webhook never do. See [Issue notes in the vault](../../user-guide/issue-notes/)

## Telegram

Pages through a Telegram bot.

```yaml
channels:
  - id: telegram
    type: telegram
    enabled: true
    events: [raised, worse]
    settings:
      chat_id: "-1001234567890"
      # message_thread_id: 12      # forum topic, optional
      token_env: PANOPTICON_TELEGRAM_TOKEN
```

1. Create a bot with BotFather and put its token in `.env` as `PANOPTICON_TELEGRAM_TOKEN`
2. Add the bot to the group or channel and find the chat id (negative for groups)
3. For a forum group, set `message_thread_id` to the topic id

Messages are HTML: severity, title, event kind, age, and a link to `<public_url>/#/issues/<ref>`. Set `public_url` so the link works. A `400` from Telegram (for example a wrong chat id) fails the delivery at once; other errors are retried.

## MQTT

Publishes issues through an [MQTT broker integration](../../integrations/mqtt-broker/). The `broker` setting names the integration instance; empty means the default broker. A `broker` that names no MQTT broker instance is refused when the channel is saved in Settings. A channel in this file with such a `broker` is built with a warning at start, and its publishes fail with the broker error until the broker exists.

```yaml
channels:
  - id: mqtt
    type: mqtt
    events: [all]
    settings:
      prefix: homelab
      broker: ""       # MQTT broker integration id; empty is the default broker
```

| Topic | Retained | Content |
|---|---|---|
| `<prefix>/issues/<id>` | yes | The issue's current state as JSON. Cleared (empty retained message) when it resolves |
| `<prefix>/issues/events` | no | Every event, with the issue |

QoS 1. The broker user needs write access to `<prefix>/issues/#`. A home automation system can listen on these topics to show issues on a dashboard.

Issue state payload:

```json
{"id": 42, "title": "host1 unreachable", "severity": "critical", "state": "open",
 "node": "host1", "root": "host1", "rule": "Host unreachable", "children": ["vm1"],
 "opened": "2026-12-07T10:02:00Z", "link": "https://panopticon.example.com/#/issues/L42"}
```

The event payload wraps it: `{"delivery", "kind", "event": {"id", "at", "kind", "who", "text"}, "issue": {...}}`.

## Webhook

POSTs each event as JSON, signed with HMAC-SHA256.

```yaml
channels:
  - id: automation
    type: webhook
    events: [raised, worse, recovered]
    settings:
      url: https://automation.example.com/webhook/panopticon
      secret_env: PANOPTICON_WEBHOOK_SECRET
```

The body is the same as the MQTT event payload. Headers:

| Header | Value |
|---|---|
| `X-Panopticon-Signature` | `sha256=<hex HMAC-SHA256 of the body with the secret>` |
| `X-Panopticon-Event` | Event kind |
| `X-Panopticon-Delivery` | Delivery id, for de-duplication on your side |

Verify the signature over the raw body before parsing it. Any non-2xx answer is retried.

## Vault

Writes a Markdown issue note per tracked issue and reads replies back. There is at most one vault channel; it has no settings of its own.

```yaml
channels:
  - id: vault
    type: vault
    events: [all]

vault:
  issues_dir: /vault/Issues
  poll_every: 60s
  timezone: Europe/Zurich
  grace: 10m
  note_link: "obsidian://open?vault=<vault name>&file=Issues%2F{file}"
```

`issues_dir` is the folder as mounted in the container, and must be writable by uid 65532. See [Vault sync](../vault-sync/) for keeping it in step with your notes, and [Issue notes in the vault](../../user-guide/issue-notes/) for the note format and replies. `grace` is how long an issue is active before it gets a note; `note_link` is the template for the link to the note (`{file}` is the file name without `.md`). Both are described in [Configuration](../configuration/#vault). The channel needs the issues folder to read the numbers already used, so a note always takes a free number.

## Testing a channel

```sh
curl -u admin:password -X POST https://panopticon.example.com/api/channels/telegram/test
```

Sends a test message at once, whether the channel is enabled or not, and stores nothing. `200 {"ok": true}` on success, `502` with the error otherwise. For the vault it only checks that the issues directory is writable.

## Delivery history

`GET /api/issues/{ref}/deliveries` lists every delivery of an issue with its attempts and errors. See [Delivery outbox](../../architecture/outbox/) for retries and ordering.

## Not built yet

Email (SMTP) and `POST /api/channels` are not built. Triage targets are set under `triage` in the config, see [Configuration](../configuration/#triage).
