---
title: REST JSON
description: Poll a JSON API and map the answer to nodes, items and availability without code. The mapping block, paths, templates, the preview in the form and what makes a snapshot complete.
---

The `rest` type calls a URL on an interval and maps the JSON answer to nodes, items and availability. It needs no code. Everything goes through the guarded client: the allowed networks, same-host redirects, a 4 MiB answer cap and the timeout apply.

## Add one

Settings > Integrations > Add integration > REST JSON. Fill in the address, an optional token, and the mapping. "Show what it extracts" calls the address and shows the answer next to what the mapping makes of it: the nodes, where each would go, the values, and anything that did not map. Writing a mapping is trial and error in the form, not in a deploy.

The token is a secret reference and goes in one header: `Authorization: Bearer <token>` by default; set the header and the prefix for `X-Api-Key` style keys. Other headers go in "Other headers" as a JSON object and must not be secrets. A secret is tied to the host of the address it was saved with.

The method is `GET` (default) or `POST`, with an optional request body. The timeout is `10s` by default, from 1 s to 30 s, and the poll interval 60 s. For an internal or self-signed certificate, the advanced TLS fields take a CA certificate, a pinned certificate SHA-256 or "Do not verify TLS".

## The mapping

The mapping is a list of node blocks:

```json
[
  {
    "for_each": "pools",
    "ext": "pool-{{ .name }}",
    "name": "NAS pool {{ .name }}",
    "kind": "device",
    "parent": "orion",
    "tags": ["storage"],
    "up": "status",
    "up_map": {"ONLINE": true, "DEGRADED": false},
    "items": [
      {"key": "pool/used_pct", "value": "used_percent", "unit": "%"},
      {"key": "pool/healthy", "value": "status", "map": {"ONLINE": true, "DEGRADED": false}}
    ]
  }
]
```

- `for_each`: a [gjson](https://github.com/tidwall/gjson/blob/master/SYNTAX.md) path to an array, or to an object whose members each make a node. Empty applies the block once to the whole answer. A path that matches nothing is reported
- `ext`: the object's id at the source, a template. It must be unique in the answer and stable. Required
- `name`, `address`, `doc`, `tags`, `node_id`: templates. `node_id` asks for a node id; an existing node with it is bound
- `kind`: a node kind
- `parent`: the ext id of another object of this instance (drawn as `runs_on`), or a node id on the map. The first match wins
- `links`: `[{"to": "orion", "type": "network_via"}]`, the same ext or node id rule
- `up`: a path or template whose value says the node is up. A bool, a number (non-zero is up) or one of `up`, `online`, `running`, `ok`, `true`, `yes`, `on`, `1`, `healthy`, `available`, `active`; `up_map` decides otherwise. It reaches the node at the integration rank only
- `items`: `key` (a template, prefixed `rest/`, or `rest/<instance id>/` for a second or later instance), `value` (a path, or a template when it contains `{{`), `name`, `unit`, `kind` (`number`, `bool`, `text`; the JSON type when empty), `map` (turns a value, compared as text, into a bool, number or text; a value with no entry is reported and skipped) and `scale` (multiplies a number: 100 turns 0.42 into 42)

A value that is missing or null is not written: the item goes stale. Templates are Go `text/template`. The data is the element's fields, plus `.key` (the member name of an object), `.index` and, for a scalar element, `.value`. Functions: `slug`, `lower`, `upper`, `trim`, `replace old new s`, `default`, and the builtins such as `index` and `printf`. A template that names a field the element does not have is reported, not blanked.

## Complete answers

With "The answer lists everything" on, an object missing from an answer counts as gone and its node is forgotten after the forget time (7 days), unless you edited it on the map. A run that had any problem (a missing field, an unknown mapped value) or failed does not declare anything gone, and the instance shows degraded with the first problems. Leave it off for an API that returns a partial list.

## Limits

Keys and ids follow the core's rules: item keys up to 200 characters, ext ids up to 256. The answer is capped at 4 MiB and the timeout at 30 s.
