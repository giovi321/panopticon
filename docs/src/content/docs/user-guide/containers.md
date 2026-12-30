---
title: Containers
description: Docker containers and compose stacks on the Status and Map screens, their rules and how they come and go.
---

Panopticon shows every Docker container of every host whose server-status agent has Docker, grouped by compose project. No setup is needed: the agents publish the container list. Agents from server-status v1.3.0 also send the container inventory (`panopticon/containers`), which adds the restart policy, restart count, exit code and start time, which make "Container down" possible.

## On the Status screen

The fleet table has a Containers column: the number of containers on the host, with an ochre mark such as "1 restarting" or "2 unhealthy", and the image updates that wait.

The Container table card, under the fleet in the default layout (add it with Add card on a dashboard you edited), has one head row per compose stack, "toolbox · on nimbus", with a summary at the right ("3 of 4 running, 1 restarting"), and one for each host's containers without a compose project. A head row opens and closes its containers. Rows start open only where something needs a look, so a healthy estate is a short list.

| Container row | Meaning |
|---|---|
| Grey marker, no word | Running |
| Ochre marker, "restarting" or "unhealthy" | Needs a look; the default rules raise after 5 and 2 minutes |
| Red row, "exited (137)" | Down: stopped while its restart policy says it should run (only from the container inventory) |
| Grey name, "exited (0)" | Stopped and not expected to run, such as a one-shot job. Not a fault |
| "gone" | Removed from the host, for example by `docker compose down` |

## On the Map

Each compose stack is one sign holding its containers, under its host. It shows the worst state of its containers and the sum of their open issues. Click it, or press Enter on it, to unfold it into a frame with its containers inside; the button at the right of the frame header folds it again. The browser remembers which stacks are unfolded. A container without a compose project is a sign of its own under its host.

The Highlight presets Containers and Compose stacks light them; a folded stack is lit when one of its containers is.

## Ids

A container is the node `<host>.<container name>`, a stack `<host>.stack.<project>`, lowercased. Compose names containers `<project>-<service>-<n>`, so a container that compose recreates keeps its node, its position and its history. A renamed container is a new node.

## Rules

Five rules are added once to every database, new or existing:

- Container unhealthy and Container restarting are on
- Container down is off. Turn it on once your agents send the container inventory; hosts without it are not affected
- Container image update available is on and sent as one digest a day at 08:00
- Stack down is on. It raises only for stacks whose agents send the restart policy, when no container that should run is running

Issues name host, project and container: "nimbus / toolbox / toolbox-gitea-1 restarting". A host that goes down folds its stacks' and containers' issues; a whole stack down folds its containers'.

Add `panopticon.watch: "false"` as a label to a container in its compose file to keep it off the container rules.

## Coming and going

A container that leaves its host's complete list is gone: its issues clear and nothing new opens. One that comes back is the same node again. Seven days after it left, a gone container or stack is removed from the map, unless you edited it there (moved it, set a doc or a tag, drew a link by hand): then it stays as a manual node. Nothing is marked gone while the host is down or stale, or while the agent's list is incomplete.

When a node you drew by hand has the same name as a container, service or project, Panopticon does not merge them: it keeps both and lists a suggestion to bind them.
