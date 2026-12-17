---
title: Syncthing
description: One Syncthing daemon as a service node, with its folders and peers as items, read with the API key of its GUI. The key, the items, the last received file age and how to reach daemons on other networks.
---

Panopticon reads the REST API of a Syncthing daemon and puts the daemon on the map as one `service` node. Its folders and its peers are items on that node, not nodes, so the map stays clean however many folders there are. It only reads: no request other than GET is sent, and nothing is paused, rescanned or changed.

## What it reads

- `GET /rest/noauth/health`: availability of the daemon
- `GET /rest/system/status`, `/rest/system/version`, `/rest/system/error`: device ID, uptime, version, the number of recent errors
- `GET /rest/config/folders` and `/rest/config/devices`: what exists
- `GET /rest/db/status` and `/rest/folder/errors` per folder: state, files and bytes needed, errors
- `GET /rest/stats/folder` and `/rest/stats/device`: last scan, last received file, last seen
- `GET /rest/system/connections` and `GET /rest/db/completion` per connected peer: connection and completion

## Find the API key

In the Syncthing GUI of the daemon, open Actions > Settings > General and copy the API Key. On the Panopticon host, put it in the environment under a name that starts with `PANOPTICON_INT_`, for example `PANOPTICON_INT_SYNCTHING_KEY`, or in a file in `secrets_dir/integrations/`. A new environment variable needs a restart of Panopticon. Or use "Paste key" next to the field in the integration form, which stores the key in `secrets_dir/integrations/` for you.

## Add the integration

Settings > Integrations > Add integration > Syncthing. One instance is one daemon: add one instance per daemon.

- Address: the GUI address, for example `http://host1:8384`
- API key: the secret reference, for example `env:PANOPTICON_INT_SYNCTHING_KEY`
- Host node: the map node the daemon runs on. The daemon is drawn as running on it, so an outage of the host folds the daemon into the same issue. Leave it empty to draw no link
- Request timeout (advanced): 15 s by default
- TLS (advanced): CA certificate, pinned certificate SHA-256, and "Do not verify TLS", see [HTTPS GUIs](#https-guis-and-guis-behind-a-reverse-proxy)

Test connection reports the Syncthing version, the number of folders and peers, or what is wrong: a refused key (HTTP 401 or 403, with where to find the key), an address that is not allowed, a daemon that does not answer.

## What shows up

The daemon node is named `Syncthing <host>`, has the kind `service`, the tag `syncthing`, and the ext id of its own device ID. It is up while the health endpoint answers `OK`; when the daemon stops answering, it is reported down.

| Item | Unit | Meaning |
|---|---|---|
| `syncthing/folder/<id>/state` | | Syncthing's folder state (`idle`, `scanning`, `syncing`, `error`, ...) |
| `syncthing/folder/<id>/error` | bool | `true` when the state is `error` or the folder has errors |
| `syncthing/folder/<id>/errors` | | The largest of the folder's `errors`, `pullErrors` and the length of its error list |
| `syncthing/folder/<id>/need_files` | | Files the folder still needs |
| `syncthing/folder/<id>/need_bytes` | B | Bytes the folder still needs |
| `syncthing/folder/<id>/paused` | bool | The folder is paused |
| `syncthing/folder/<id>/last_scan_age` | s | Seconds since the last scan |
| `syncthing/folder/<id>/last_file_age` | s | Seconds since the last file the folder received |
| `syncthing/peer/<name>/connected` | bool | The peer is connected now |
| `syncthing/peer/<name>/last_seen_age` | s | Seconds since the peer was last seen |
| `syncthing/peer/<name>/completion` | % | How much of the shared data the peer has |
| `syncthing/peer/<name>/paused` | bool | The peer is paused |
| `syncthing/system/errors` | | Number of errors in the daemon's error list |
| `syncthing/system/version` | text | Syncthing version |
| `syncthing/system/uptime` | s | Uptime of the daemon |

`<id>` is a slug of the folder ID, `<name>` a slug of the peer's name (the first characters of its device ID when it has none; two peers with the same name get a short hash added). The daemon's own device ID is never a peer. A second or later Syncthing instance writes `syncthing/<instance id>/...` instead of `syncthing/...`. Ages are computed at poll time from the timestamps Syncthing reports.

## Last received file

`last_file_age` is the item that matters most for a folder that receives. A folder can report `idle` and show no error while it receives nothing, because the peer that sends it is down, paused or no longer shares it. The age of the last received file grows in that case, so a rule on it catches it.

When Syncthing has no last file for a folder (it never received one), Panopticon does not write the value: the item goes stale instead of reading as a huge age. The same holds for `last_scan_age` and `last_seen_age`. The completion of a peer that is not connected is not asked for, since Syncthing would answer with an old value; the item goes stale too.

A folder or peer removed from the Syncthing configuration is not a node, so nothing is declared gone: its items go stale.

## Daemons on other networks

Every request goes through the same guarded client as the other integrations, so the address must be allowed: a host on the private ranges is allowed by default, anything else needs the host in `network.allow` or the address in the instance's "Also allow networks". For a daemon on another site reached through a VPN, add the address of its GUI as a CIDR (for example `198.51.100.20/32`) to "Also allow networks". Test connection says so when an address is not allowed.

Do not expose the Syncthing GUI to the internet for this: reach it over the VPN, or put it behind a reverse proxy that you restrict, and use `https` in the address.

## HTTPS GUIs and GUIs behind a reverse proxy

Test connection and the running instance use the same TLS settings, under the TLS group of the advanced fields:

| Key | Meaning |
|---|---|
| `tls_ca` | A PEM file in `secrets_dir/integrations/` with the CA that signed the certificate, added to the system roots |
| `tls_pin_sha256` | The SHA-256 of the server's leaf certificate in hex, colons allowed. Only the pin is checked, not the name or the chain |
| `tls_insecure` | Switches verification off. Shown as a warning; prefer a CA or a pin |

- Behind a reverse proxy, use the proxy URL as the address (for example `https://sync.example.net`). If the proxy certificate comes from a private CA, set `tls_ca` to that CA. The API key is still the key of the Syncthing GUI, since the proxy passes the header on
- Syncthing's own GUI certificate is self-signed and has no IP address in it. Reaching `https://192.0.2.10:8384` fails verification even with `tls_ca`, so pin the certificate: `openssl s_client -connect 192.0.2.10:8384 </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256` prints the fingerprint, and the hex of it goes in `tls_pin_sha256`
- When the certificate is replaced, Test connection says that it does not match the pinned SHA-256. Pin the new fingerprint

## Settings

The common settings apply: poll interval (60 s), "New objects" (add to the map), forget time, health node and extra networks.
