---
title: MQTT JSON
description: Listen to JSON messages on the MQTT broker and map them to nodes and items without code, for Zigbee2MQTT, Tasmota and similar. Topic filters, templates and what leaves the map.
---

The `mqtt_json` type subscribes to a topic filter on an [MQTT broker integration](../mqtt-broker/) and maps each JSON message to nodes and items. It uses the same mapping block as the [REST type](../rest/); read that page for the fields.

## Add one

Settings > Integrations > Add integration > MQTT JSON. Pick the broker (empty is the default broker), give a topic filter such as `zigbee2mqtt/+` and a mapping:

```json
[
  {
    "ext": "z2m-{{ index .topic 1 }}",
    "name": "{{ index .topic 1 }}",
    "kind": "device",
    "tags": ["zigbee"],
    "items": [
      {"key": "temperature", "value": "temperature", "unit": "C"},
      {"key": "battery", "value": "battery", "unit": "%"},
      {"key": "contact", "value": "contact"}
    ]
  }
]
```

Besides the message's fields, templates see `.topic`, the levels of the topic the message came on (`index .topic 1` is the second level), and `.topic_str`, the whole topic. Item keys are prefixed `mqtt/`, or `mqtt/<instance id>/` for a second or later instance.

Test connection listens for 5 seconds and maps the first JSON message it sees. A quiet topic passes with a note and the mapping is checked on the first message. "Show what it extracts" does the same and shows the message next to the result. A `broker` that names no MQTT broker instance is refused when you create, edit or import the instance, and by Test. When the chosen broker is deleted or disabled later, or is not connected yet, the instance waits for it, its health detail says which broker is missing, and the test says so; its watch attaches by itself when the broker appears, and moves to the new connection when the broker reconnects. A subscription the broker refuses or does not acknowledge in time is tried again on the broker's next connect and every 30 seconds, with the error as the broker's last error.

## What it ignores

Messages that are not a JSON object or array are skipped (`zigbee2mqtt/bridge/state` carries `online` on some versions). A `for_each` that matches nothing in a message is not reported, since a filter such as `zigbee2mqtt/+` also receives messages of other shapes. Template and map issues degrade the instance until the next message maps cleanly.

## When an object leaves

A message declares or updates its objects. Nothing is removed by a message, since there is no complete snapshot. Set "Gone after silence of" (for example `24h`) and an object with no message for that long is gone, and forgotten after the forget time. A new message brings it back with its node, links and history. The silence clock lives in memory: after a restart it starts again.

## Availability

`up` works as in the REST type, on each message. It has the lowest rank.
