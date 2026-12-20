---
title: Webhook (JSON)
description: Take the failure reports of your own scripts at a Panopticon URL without changing their payloads. Authentication, the mapping, issues with the script's message, receipts and a silence check.
---

The `webhook` type gives a script a Panopticon URL to post its own JSON to. A mapping turns the body into a node, an item and a message; a seeded rule raises one issue per script and node, so snooze, maintenance windows, the stack light and the vault note apply as for any other issue. Moving a script is a change of URL and of the secret in its env file, nothing in the script.

It maps with the same block as the [REST](../rest/) and [MQTT JSON](../mqtt-json/) types; read the REST page for the fields. The one addition is a `message` template on items.

## Add one

Settings > Integrations > Add integration > Webhook (JSON). Several instances are allowed, for example one per script family. The script posts to `POST /api/integrations/<id>/webhook`. The endpoint needs no sign-in, only the instance's secret. Put a location on your public hooks host that proxies to it if scripts post from outside.

| Field | Meaning |
|---|---|
| Authentication (`auth`) | `bearer`: `Authorization: Bearer <secret>`. `header`: a header you name carries the secret as it is, which is how scripts that send an `N8N_AUTH_HEADER` and `N8N_AUTH_VALUE` pair keep working. `hmac`: `X-Signature: sha256=<hex>`, the HMAC-SHA256 of the body. There is no timestamp, so a replayed post only reports the same state again |
| Header name (`auth_header`) | The header for `header`, for example `X-Auth-Token`. Required with `header`, refused with the others |
| Secret (`secret`) | The shared secret, a `secret:`, `file:` or `env:PANOPTICON_INT_*` reference. Never put it in the mapping |
| Mode (`mode`) | `issue`, the default: map to items and let rules raise. `forward`: pass each post to channels as a notice, with no item and no issue (see [Forward mode](#forward-mode)) |
| Mapping (`nodes`) | The list of node blocks, required in issue mode and ignored in forward mode |
| Notice text (`forward_text`) | Forward mode: a template over the body. Empty: the body's `detail`, `message` or `text`, else the whole body |
| Node (`forward_node`) | Forward mode: a template that names the node the post is about. Empty: no node |
| Channels (`forward_channels`) | Forward mode: channel ids. Empty: the paging channels |
| Silent after (`stale_after`) | Optional. An item with no post for this long is flagged silent. Empty never |

A new instance does not add unknown nodes by itself (`auto_add` is `none`). A post whose node is not bound yet is not lost: its items land on the instance's own node and the object waits in the inbox until you bind it. An issue already open on the instance's node stays open after you bind the object, because later posts go to the bound node; close it by hand.

## Example: the Recorder sync

The scripts post `{source, host, status, mode, uploaded, failed, detail}`. This mapping gives each script its own issue on the host's node:

```yaml
id: recorder
type: webhook
config:
  auth: header
  auth_header: X-Auth-Token
  secret: secret:int.recorder.secret
  mode: issue
  nodes:
    - ext: '{{ .host | lower }}'
      node_id: '{{ .host | lower }}'
      items:
        - key: '{{ .source }}{{ if .mode }}-{{ .mode }}{{ end }}/failing'
          name: '{{ .source }}{{ if .mode }} ({{ .mode }}){{ end }} failing'
          value: status
          map: {failure: true, partial: true, ok: false}
          message: '{{ .detail }} (new {{ .uploaded }}, failed {{ .failed }})'
```

`sync-job.sh` and `export-job.py` post to the same instance. The item keys differ (`sync-job/failing`, `export-job/failing`), so each gets its own issue on the node `app1`. Node ids are lower case, hence `lower`.

On the script side, change two values in the host's env file and leave the script as it is: the webhook URL (`N8N_WEBHOOK_URL`) becomes the Panopticon URL, and the auth value (`N8N_AUTH_VALUE`) becomes the instance's secret. Keep the old workflow active until the new instance has handled a real failure and a real recovery, then switch it off.

## What a post does

- A failure (`true`) is raised by the seeded rule "Script reports failure" (`webhook/*/failing`, raise and clear at once, since scripts already count consecutive failures before they post). The issue title is `<node name> <item name>: <message>`, so the script's text reaches the page and the vault note
- While the issue is active, a later post whose message differs adds a `reported` event to the thread, at most one per 10 minutes. It goes to the vault and MQTT, never to Telegram, so a script that fails every run does not page again
- An ok (`false`) clears the rule and the issue recovers and closes
- A post whose only item has a value the `map` does not know answers `202` with `{"items": 0, "unmapped": ["sync-job/failing=weird"]}`. The item keeps its last value and the instance shows degraded until a mapped post arrives. It is not a `400` because the script cannot fix it and would retry
- The two seeded rules set their own stale time (`staleAfter` 87600h), because a script posts only when its state changes and its last post stays current until the next one. A rule you make yourself on webhook items needs the same `staleAfter`; otherwise the value goes stale after the global stale time and the rule sees no current value. With this stale time, a failure from a script retired without ever posting ok stays open until you close it by hand
- With "Silent after" set, an item with no post for that long gets `webhook/<id>/silent` true on its node. The rule "Script silent" for it is off by default; turn it on in Settings > Rules

Answers: `202` accepted, `400` not a webhook or not JSON, `401` wrong secret, `403` marked cross-site (`Sec-Fetch-Site: cross-site` or a foreign `Origin`; scripts send neither), `404` unknown instance, `409` disabled, `413` over 1 MiB, `429` too many posts (below), `500` forward mode with an unknown channel (see below).

## Forward mode

Use it for a script that only reports and has no ok or failure signal to map. Set `mode` to `forward`. Each accepted post becomes one notice per channel, with the instance name as the title and the text below as the body. Nothing is written to the map and no issue opens, so there is no snooze, no vault note and no `reported` event. The endpoint answers `202` with `{"items": 0}`.

```yaml
id: backups
type: webhook
name: Backup report
config:
  auth: bearer
  secret: secret:int.backups.secret
  mode: forward
  forward_text: '{{ .job }}: {{ .detail }}'
  forward_node: '{{ .host }}'
  forward_channels: [telegram]
```

- The text is `forward_text` rendered over the body's top-level fields. Without it, or when it renders nothing, the notice carries the body's `detail`, `message` or `text` field (the first one that is not empty), else the whole body in compact form. Text is cut at 1000 characters
- Channels default to the paging channels (Telegram and webhook channels). Only telegram, webhook and mqtt channels are allowed in `forward_channels`; a vault channel is refused like an unknown one. A channel id that does not exist fails the post with `500`, queues nothing for any channel, and the receipt shows the error. A channel that exists but is disabled is skipped
- Maintenance applies only when you name a node. With `forward_node` set, a post about a node that is in a maintenance window or under a node hold is not sent to the paging channels, and the receipt note says it was held. A listed channel that does not page (MQTT, for example) still gets it. With no node, the notice always goes out
- Notices are not merged: ten posts in a minute are ten notices, so a chatty script should post less or be mapped in issue mode
- A script that retries a post the core already accepted sends a duplicate notice, since posts are not merged
- A `forward_text` or `forward_node` that names a field the post lacks fails to render. The notice still goes out (default text, no node), but the instance shows degraded until a post renders cleanly
- Notices are stored and retried like the maintenance notices, once per channel and post

## Receipts

Each instance takes a burst of 20 posts, refilled at one post per second, and at most 4 at once; all posts to the route together take a burst of 100, refilled at 10 per second, and at most 16 at once. A post over a limit answers `429` with `Retry-After: 1`, reads no body and leaves no receipt. A script that retries after a few seconds never reaches these limits.

The instance page lists the last 50 posts, accepted or refused, as the push inbox does. A body over 1 MiB and one that cannot be read leave no receipt, and neither does a post to an unknown id or to an instance that is not a webhook. The preview is the first 2048 bytes with the value of any key whose name contains `secret`, `token`, `password`, `auth` or `key` replaced by `<redacted>`; no header is stored. On an accepted receipt, `error` can hold an `unmapped: ...` note; it is a note, not a failure.

## Message template tip

A `message` is optional. A template that names a field the post does not have (an ok post with no `detail`) renders nothing, and the value is still recorded, so a typo in a message never blocks the state. Check a new template with a forced failure and read the issue title. A message is cut at 1000 characters.
