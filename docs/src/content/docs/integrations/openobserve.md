---
title: OpenObserve
description: Use an OpenObserve server as a history source for "Test against last 7 days" and the dashboard time series, with a key map from item keys to PromQL queries.
---

The `openobserve` type connects Panopticon to an OpenObserve server that answers PromQL. It serves history only: the values behind "Test against last 7 days" on the Rules screen and the dashboard's time series. It reports no objects, so it has no nodes to add, merge or forget.

OpenObserve holds the host metrics Fluent Bit ships under node_exporter names, not server-status keys. The key map says which query answers for which item key.

## Add one

Settings > Integrations > Add integration > OpenObserve. Then open Settings > History sources and add the instance to the list of sources.

| Field | Meaning |
|---|---|
| Address | `http://host1:5080`, as Panopticon reaches OpenObserve. Required |
| Organization | `default` unless you use another. Queries go to `/api/<org>/prometheus/api/v1/query_range` |
| Stream | Fills `{stream}` in the queries. Optional |
| User name and Password | Basic login. A password needs a user name and the other way round |
| Token | Instead of user name and password: the value after `Basic ` that OpenObserve shows for an API client. Set the token, or the user name and password, not both and not neither |
| Step | Resolution of a range query, default `1m`, at least `1s`. It grows for long spans so a range stays under 10 000 points |
| Timeout | Per query, default `15s`, at least `1s` |
| Also allow networks | `allow_networks` of the instance (advanced), as on every integration |

Password and token are secret fields: "Enter password" stores the value sealed in the database when `PANOPTICON_SECRETS_KEY` is set. You can also point at an `env:PANOPTICON_INT_<NAME>` variable or a `file:<name>` secret. The secret never appears in an answer, a log line or an error.

Use a dedicated OpenObserve user that may only read the organization's streams.

## The key map

A list of rows, each with a key and a query. The editor shows them as two columns with add, remove and move buttons.

| Part | Meaning |
|---|---|
| Key | A glob over the item key, for example `memory_used` or `fs_usage/*` |
| Query | PromQL. `{node}` is the node id, `{key}` the item key, `{match}` what the first `*` of the glob matched, `{stream}` the stream |

The first matching row wins. An item no row matches is not covered by this instance, and the next source in the order is asked. At least one row is required; each row needs both parts. A save error names the row, for example `config.map[2].query: is required`.

```yaml
integrations:
  instances:
    - id: o2
      type: openobserve
      name: OpenObserve
      config:
        url: http://host1:5080
        org: default
        user: panopticon@example.net
        password: env:PANOPTICON_INT_O2_PASSWORD
        map:
          - key: memory_used
            query: '100 * (1 - node_memory_MemAvailable_bytes{host="{node}"} / node_memory_MemTotal_bytes{host="{node}"})'
          - key: fs_usage/root
            query: '100 * (1 - node_filesystem_avail_bytes{host="{node}",mountpoint="/"} / node_filesystem_size_bytes{host="{node}",mountpoint="/"})'
```

Check the label that carries the host name in your streams (`host`, `instance` or another) before copying the queries.

## Test connection

Test connection works on the values in the editor, before you save. It runs one small query over the last minute and says what happened: reachable, the login was refused (HTTP 401 or 403, with a hint to check the user, password or token and the user's access to the organization), or the host is not in `network.allow`.

## network.allow

The connection goes through the outbound allowlist like every integration. The private ranges are allowed by default; a host outside them must be in `network.allow`, and loopback, link-local and this host's own addresses need an entry in "Also allow networks". When the host is refused, the error says so.

## Health

The instance checks the server with a cheap query every 5 minutes. The Integrations list shows whether the last check passed and the last error.

## As a history source

Settings > History sources lists the sources in the order they are asked. Per item, the first source that is reachable and covers the item wins. The source is named by the instance id, so two OpenObserve servers can both be sources. An instance that is switched off, or deleted, is skipped and shown as missing on that page. Changes to an instance count at once, without a restart.

A rule test or a series reply that came from this instance names it in `source`, and the UI shows the label "OpenObserve (<id>)". The `ref` of an item is the query that was run.

## Moving from the old `history.openobserve` keys

At the first start of this version, if `history.openobserve.url` is set, Panopticon creates an OpenObserve instance with the id `openobserve-1` (`-2`, ... when taken) from the keys, or binds an existing instance with the same address and organization, copies the organization, stream, user, step, timeout and map, and seals the password or token from the variable the old key named. Storing the password or token needs `PANOPTICON_SECRETS_KEY`; without it, and with a password or token to store, the old keys keep working as before and Settings shows a notice (and does not list the old keys as ones to delete). When the variable is empty there is nothing to seal and the instance is created without the key. An enabled instance with the same address is preferred when binding. If `history.sources` comes from the default or the database, the type name `openobserve` is replaced by every enabled OpenObserve instance by id, then this one, so other instances keep serving history. After the move, delete the `history.openobserve` block from the config file. See [Configuration](../../admin-guide/configuration/#history).
