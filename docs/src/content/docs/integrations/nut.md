---
title: NUT UPS
description: UPS units of a Network UPS Tools server as nodes on the map. What is read from upsd, how to add it, the items, and example rules for on battery and low runtime.
---

Panopticon reads a Network UPS Tools server (upsd) over its own TCP protocol and puts each UPS on the map as a device with its status flags, battery, load and voltages as items. It talks to upsd directly, so the data does not pass through Home Assistant: during a power event the UPS state is still readable when other parts of the stack are down. It only reads: the integration sends `LIST UPS` and `LIST VAR`, never `SET` or `INSTCMD`, and no such code exists.

## Prepare upsd

1. upsd must listen on an address Panopticon reaches. In `upsd.conf` add a line such as `LISTEN 192.0.2.10 3493`; the default is loopback only. Open TCP port 3493 to Panopticon in the firewall of that host
2. A user in `upsd.users` is optional. Reading works without a login unless you restricted it. If you want one, create a read-only user (no `actions` and no `instcmds`):

```ini
[panopticon]
    password = change-me
    upsmon secondary
```

3. Put the password on the Panopticon host in the environment under a name that starts with `PANOPTICON_INT_`, for example `PANOPTICON_INT_NUT_PASSWORD`, or in a file in `secrets_dir/integrations/`

The protocol is used without TLS (STARTTLS is not supported in this version), so the user name and password cross the network in clear text. Use a read-only user and keep upsd on a trusted network. The user name and password are sent only when they are set.

## Add the integration

Settings > Integrations > Add integration > NUT UPS. Fill in the host (`host1.example.net` or `192.0.2.10`) and, if needed, the port (3493). Under the advanced fields:

- User name and password: optional login
- UPS names: the names to read (as `upsc -l` lists them). Empty reads every UPS upsd lists
- Host node: a node id on the map the UPS units hang under (a `runs_on` link), usually the machine the UPS is plugged into
- Timeout: for connecting and for each answer, 10 s by default

Test connection reports how many UPS units upsd lists, their names and the status of the first one, or what is wrong: a refused connection, an address outside `network.allow`, `ERR ACCESS-DENIED`, `ERR UNKNOWN-UPS`. The host must be allowed by `network.allow`, or its address listed in the instance's "Also allow networks".

## What shows up

Each UPS is a node of kind `device` with the tags `nut` and `ups`. Its ext id is `<host>:<port>/<ups>`, so a renamed description keeps the node. The name is the description from `ups.conf`, or the UPS name when upsd says only "Unavailable" or two UPS units share a description. No address is set on the node, so it is never merged with the machine that runs upsd.

| Item | Source variable | Unit |
|---|---|---|
| `nut/status` | `ups.status`, raw (for example `OL CHRG`) | text |
| `nut/on_battery` | status contains `OB` | bool |
| `nut/low_battery` | status contains `LB` | bool |
| `nut/replace_battery` | status contains `RB` | bool |
| `nut/overload` | status contains `OVER` | bool |
| `nut/battery_charge` | `battery.charge` | % |
| `nut/battery_runtime` | `battery.runtime` | s |
| `nut/ups_load` | `ups.load` | % |
| `nut/input_voltage` | `input.voltage` | V |
| `nut/output_voltage` | `output.voltage` | V |
| `nut/battery_voltage` | `battery.voltage` | V |
| `nut/ups_temperature` | `ups.temperature` | °C |
| `nut/model` | `device.model` | text |
| `nut/manufacturer` | `device.mfr` | text |

A variable the UPS does not report is not written, so a model without a temperature probe has no `nut/ups_temperature`. A second or later NUT instance writes `nut/<instance id>/...` instead of `nut/...`. The other variables of the UPS are not exported.

A UPS is up when upsd answered its variables. When upsd answers `ERR DATA-STALE` or `ERR DRIVER-NOT-CONNECTED`, the driver lost the UPS: the node goes offline and the instance shows as degraded with the reason. When upsd itself does not answer, the poll fails and the nodes go stale. The poll interval is 30 s.

## Example rules

Create these in Rules, selecting the items by key:

- On battery for a minute: item `nut/on_battery`, raise `[VALUE] == true`, raise for 1 minute, clear `[VALUE] == false`. A short flicker of the mains does not raise anything
- Runtime below 600 s: item `nut/battery_runtime`, raise when `[VALUE] < 600`, clear when `[VALUE] > 900`. The clear threshold above the raise threshold keeps it from flapping while the battery charges
- Replace the battery: item `nut/replace_battery`, raise `[VALUE] == true`

For a bool item true is 1 and false is 0, so `[VALUE] == 1` works too.

## Settings

The common settings apply: poll interval (30 s), "New objects" (add to the map), forget time, health node and extra networks.
