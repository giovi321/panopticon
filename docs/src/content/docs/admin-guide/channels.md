---
title: Channels
description: Telegram, MQTT, webhook and vault outputs, routing per event kind, and test sends.
---

A channel is an output. Every issue event becomes one delivery per channel it is routed to, and a worker per channel sends it and retries on failure. Channels are added and edited in Settings > Channels, which stores them in the database, or declared in the config file. Both kinds are listed together.

Until a channel is configured, issues stay in Panopticon.

## The channel editor

Settings > Channels lists every channel with its type, the event kinds it takes and its state. "Add channel" opens the editor; selecting a channel opens it for editing. An administrator can add, edit, switch on and off, delete and test a channel of every type: Telegram, MQTT, webhook and vault. A viewer sees the list and the test results but no editor.

| Field | Meaning |
|---|---|
| Type | `telegram`, `webhook`, `mqtt` or `vault`. Changing it on an unsaved channel resets the settings |
| Channel id | Lowercase letters, digits, `-` and `_`, up to 64, starting with a letter or digit. Rules route events by this id, so it is fixed once saved |
| On | A switched-off channel takes nothing but can still send a test |
| Events | The event kinds the channel takes. The choices come from `GET /api/channels/events`; `all` means every kind |
| Settings | The fields of the type, described below |

Channels saved here take effect at once, without a restart. Deleting a channel stops it at once; its stored secrets are kept. A save that fails shows the server's message under the field it names (`settings.chat_id`, `events[1]` and so on), and any other message above the buttons. A channel that is on needs its required settings; a switched-off channel may be saved incomplete.

Channels declared in the config file are read only in the editor and carry a "config file" stamp. To change one, edit the file, or add it again in Settings with another id and remove it from the file. A file channel and a saved channel with the same id cannot both be used: the file wins and the saved one shows "file wins".

### Secrets

The Telegram token and the webhook secret are references, never values in the row. In the editor each has "Enter ..." for a new value, which stores it sealed in the database when `PANOPTICON_SECRETS_KEY` is set and fills in the reference `secret:list:channels/<id>/settings.token_env` (or `settings.secret_env`). The channel id must be filled in first. Alternatively type a reference to a variable, `env:PANOPTICON_INT_<NAME>`, or to a file, `file:<NAME>` in the secrets folder. A channel declared in the file may still name a plain environment variable, as in the examples below. The API and the editor never show a stored value; they say that a secret is stored, or which variable or file is read.

### MQTT broker

The MQTT channel picks its broker from the list of [MQTT broker](../../integrations/mqtt-broker/) integrations. Empty means the default broker.

## Routing

Each channel has an `events` list: the event kinds it gets by default. `all` means every kind. Defaults: `[raised, worse]` for Telegram, `[all]` for the others.

A rule can override this per kind with `routes`:

```json
"routes": {"raised": ["telegram", "mqtt"], "recovered": ["mqtt"]}
```

A kind listed in `routes` goes to exactly the channels named there. A kind left out uses each channel's `events`. A disabled channel gets nothing.

Event kinds: `raised`, `worse`, `better`, `reminder`, `decision`, `recovered`, `closed`, `comment`, `folded`, `unfolded`, `triage_requested`. A channel's `events` may also name `noted` and `rule_changed`; `GET /api/channels/events` returns the full list with a label for each. An unknown name is refused on save.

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

Email (SMTP) is not built. Channels are saved through Settings > Channels or `PUT /api/config/channels`, see [Configuration](../configuration/#settings-in-the-ui). Triage targets are set under `triage` in the config, see [Configuration](../configuration/#triage).
