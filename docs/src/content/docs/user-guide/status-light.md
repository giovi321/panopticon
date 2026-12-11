---
title: Status light
description: The signal tower on issues, hosts and the estate, what lights each lamp and when it blinks.
---

The status light is a signal tower like the ones on production machines. It appears before each issue in the Issues list, in the header of the issue page and, when switched on, in place of the lozenge on host rows on Status. The same towers are published on MQTT for a physical tower, see [Stack light](/api-reference/stack-light/).

## Lamps

Top to bottom: red, yellow, green, then blue and white. A tower has 3, 4 or 5 lamps.

| Lamp | Meaning | Lit by |
|---|---|---|
| Red | Fault, act now | A critical issue open or snoozed, a node down |
| Yellow | Abnormal, watch | A warning open or snoozed, a node stale |
| Green | Normal | Nothing above in scope; off on healthy hosts unless switched on |
| Blue | Operator action | By default: the agent answered and a decision waits |
| White | Other | By default: a maintenance window is on |

Red, yellow and green follow IEC 60204-1 and cannot be reassigned. Every lamp that applies is lit; Settings can switch to only the most severe one.

## Blinking

A lamp blinks while what lit it has not been seen: a new or worsened issue, or an agent answer you have not read. Opening the issue page or taking any decision on it (snooze, unsnooze, ignore, ask the agent) counts as seen and the lamp turns steady. Snoozed issues and issues in a maintenance window do not blink. Under reduced motion a blinking lamp stops and gets a ring of its own colour.

## Settings

Settings > Status light (`#/settings/status-light`) sets the number of lamps, what blue and white show, which lamps blink, the blink rate (1 or 2 Hz), what counts as seen, and whether host rows show the tower and light green when healthy. Changes are saved at once; the preview on the right shows the estate with the new settings, and Run a test walks the tower through every lamp.
