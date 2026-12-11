---
title: Push contract
description: How a program of your own declares nodes, links and values to Panopticon with an ingest sender token. The payload, the answers, examples with curl and Python, and how bindings apply.
---

When no built-in type fits and the REST and MQTT types cannot reach the source, a program of your own can push. It runs anywhere, in any language, and posts JSON. Panopticon treats the payload exactly like an in-tree integration: objects go through bindings and the inbox, map edits win, and a complete snapshot says what is gone.

`POST /api/ingest` stays as it is for senders that only post values.

## Set it up

1. Declare a sender in the config file under `ingest.senders`, with its token from the environment, and restart Panopticon:

   ```yaml
   ingest:
     senders:
       - name: nas-reporter
         token_env: PANOPTICON_TOKEN_NAS
   ```

2. Settings > Integrations > Add integration > Push. Set "Sender" to `nas-reporter`. "Expect a push every" is optional: after that long without a push the instance shows degraded
3. Post to `/api/integrations/<id>/push` with `Authorization: Bearer <token>`

Only the named sender's token works for this instance (`403` for another sender's). The token reaches this endpoint and the maintenance switch, nothing else.

## Payload

```json
{
  "v": 1,
  "complete": false,
  "nodes": [{"ext": "nas", "name": "NAS", "kind": "device", "parent": "orion", "tags": ["storage"], "up": true}],
  "links": [{"from": "nas", "to_node": "orion", "type": "network_via"}],
  "items": [{"node": "nas", "key": "pool/used_pct", "value": 71.5, "unit": "%", "at": "2026-12-07T10:00:00Z"}]
}
```

- `v` is 1. Unknown fields are refused. A refused payload changes nothing. At most 4 MiB, 2000 nodes, 4000 links, 20000 items
- Node: `ext` (required, your stable id), `name`, `kind`, `parent` (the ext of another object of this instance, drawn as `runs_on`), `address`, `tags`, `doc`, `node_id`, `up` (availability, lowest rank)
- Link: `from` (an ext) and exactly one of `to` (an ext) and `to_node` (a node id), and a link `type`
- Item: `node` (an ext), `key`, `value` (number, string or bool), `name`, `unit`, `at` (RFC 3339, not more than 5 minutes ahead; the time of receipt when left out). Keys are stored with the prefix `push/`, or `push/<instance id>/` for a second or later instance
- `complete: true`: the nodes listed are everything. Objects of the instance not in it are gone, and forgotten after 7 days unless you edited them on the map. `scope` limits that to objects declared with the same scope. A payload without `complete` never removes anything

## Answers

`202` with `{"nodes": 1, "links": 1, "items": 1, "waiting": ["ghost"]}`. `waiting` lists ext ids the payload used that are not bound to a node yet: they wait in the instance's inbox (or are ignored), and their items and links are dropped until you accept them or the instance's "New objects" setting adds them. `400` says which entry is wrong (`nodes[2].kind: "toaster" is not one of ...`), `401` a missing or unknown token, `403` a token of another sender, `409` a disabled instance, `413` a body over 4 MiB.

## Examples

```sh
curl -sS -X POST https://panopticon.<domain>/api/integrations/nas/push \
  -H "Authorization: Bearer $PANOPTICON_TOKEN_NAS" -H "Content-Type: application/json" \
  -d '{"v":1,"nodes":[{"ext":"nas","name":"NAS","kind":"device"}],"items":[{"node":"nas","key":"pool/used_pct","value":71.5,"unit":"%"}]}'
```

```python
import json, os, urllib.request

body = {"v": 1, "complete": True,
        "nodes": [{"ext": "nas", "name": "NAS", "kind": "device", "up": True}],
        "items": [{"node": "nas", "key": "pool/used_pct", "value": 71.5, "unit": "%"}]}
req = urllib.request.Request(
    "https://panopticon.<domain>/api/integrations/nas/push", json.dumps(body).encode(),
    {"Authorization": "Bearer " + os.environ["PANOPTICON_TOKEN_NAS"], "Content-Type": "application/json"})
print(urllib.request.urlopen(req).read().decode())
```

Send a full snapshot every few minutes with `complete: true`, or send only changes without it. Do not mix the two for one set of objects unless you want the full snapshots to remove what the changes added.

## Push inbox

Settings, Integrations, the instance: the section "Pushes received" lists the last 50 payloads the instance got, newest first, with the time, the size, accepted or rejected, and for a rejected one the error and for an accepted one what it applied (nodes, links, items, and the objects that wait in the inbox). Open "Payload" to read the first 2 KB of the body. The list is also `GET /api/integrations/<id>/receipts` (see the API reference).

It is kept in the database, so it survives a restart. The sender's token and the request headers are never stored. A body over 4 MiB is refused before it is read and is not listed.
