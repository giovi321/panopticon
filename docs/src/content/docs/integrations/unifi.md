---
title: UniFi Network
description: Gateways, switches and access points of a UniFi OS console as nodes on the map, read with an API key. The key, the certificate pin, the items, the uplink links and what is not read.
---

Panopticon reads a UniFi OS console (a UDM-Pro, for example) through the official local UniFi Network Integration API and puts each gateway, switch and access point on the map, with their state, load and firmware as items. It only reads: it never restarts a device, cycles PoE or changes any setting, and no such code exists in the integration.

## Create the API key

1. In UniFi Network, open Settings > Control Plane > Integrations and create an API key. Copy it; the console shows it once
2. On the Panopticon host, put the key in the environment under a name that starts with `PANOPTICON_INT_`, for example `PANOPTICON_INT_UNIFI_KEY`, or in a file in `secrets_dir/integrations/`, for example `unifi_key`. A new environment variable needs a restart of Panopticon. Or open the integration form and use "Paste key" next to the field, which stores the key in `secrets_dir/integrations/` for you

## Read the certificate pin

A UniFi console ships with a self-signed certificate. Either set a CA certificate (a PEM file in `secrets_dir/integrations`), or pin the SHA-256 fingerprint of the console's certificate, or, last, switch verification off, which the list shows as a warning. To read the pin:

```sh
openssl s_client -connect <host>:443 </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256
```

The output looks like `sha256 Fingerprint=AA:BB:CC:...`. Paste the 64 hex digits into "Pinned certificate SHA-256" (under TLS, in the advanced fields). Colons and upper case are accepted. When the console gets a new certificate, Test connection says the certificate does not match the pin; read the new one and save it.

## Add the integration

Settings > Integrations > Add integration > UniFi Network. Fill in the address of the console (`https://<console address>`) and the secret reference (`env:PANOPTICON_INT_UNIFI_KEY`). Test connection reports the Network version and how many sites, devices and clients it sees, or what is wrong: a refused key, an untrusted certificate, an address that is not a UniFi OS console.

## What shows up

| UniFi | Ext id | Kind | Tags |
|---|---|---|---|
| site | `site/<id>` | site | `unifi` |
| gateway, switch, access point | `device/<id>` | device | `unifi` and `gateway`, `switch`, `ap` |

A device gets one tag per feature it has, so a UDM-Pro is tagged `gateway` and `switch`. The id is the one UniFi gives the device, so a renamed device keeps its node and its history. A device named like a node already on the map (the agent's host, or a host you drew) is proposed as the same node, and waits in the inbox for you to accept it. Two devices with the same name get the node id `<name>-<short hash>`.

Items on a device: `unifi/state`, `unifi/online`, `unifi/firmware`, `unifi/firmware_update_available`, and for a device that is online `unifi/cpu_pct`, `unifi/mem_pct` and `unifi/uptime`. On a site: `unifi/clients`, the number of connected clients. A second or later UniFi instance writes `unifi/<instance id>/...` instead of `unifi/...`.

A device that is `ONLINE` is up. `OFFLINE`, `CONNECTION_INTERRUPTED` and `ISOLATED` are down. A device that is being adopted, updated or made ready reports no availability, so a firmware upgrade does not read as an outage. This is the lowest availability rank: the agent and the probes win when they report the node.

## Uplinks

The device details name the device a device is connected to. Panopticon draws a `network_via` link from the device to its uplink device, so a switch that goes down folds the access points behind it into one issue. When you move an access point to another switch, the link follows. A link you drew yourself is left alone. UniFi does not tell which port of the uplink device is used, so no port is shown.

## Firmware updates

`unifi/firmware_update_available` is `true` while UniFi offers a newer firmware. The seeded rule "Network device firmware update available" is informational, like the container image update rule: it shows under "Updates available", does not count in the stack light, and sends a daily 08:00 digest. The seeded rule "Network device offline" opens a warning when a UniFi device is down for 2 minutes. Both are created once per database; delete or change them in Rules.

## What is not read

WAN state is not shown. The Integration API lists the WAN interfaces with an id and a name only, with no state, no address and no throughput, and Panopticon does not fall back to the older controller API. Clients are counted, not listed. Nothing of the firewall, the networks, the Wi-Fi settings or the traffic is read.

## Settings

The common settings apply: poll interval (60 s), "New objects" (add to the map), "Name or address match" (bind, except to nodes you drew), forget time, health node and extra networks. A console on the private ranges is allowed by default.
