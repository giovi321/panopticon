---
title: Containers
description: Docker containers and compose stacks, with their nodes, ids, items, default rules and GET /api/containers.
---

Docker containers and compose stacks. They come from each host's container list: the `panopticon/containers` topic when the agent sends it, otherwise the attributes of the `docker/docker_containers` item that every server-status agent with Docker publishes (`{"containers": [{"name", "image", "state", "health", "project", "update"}], "omitted": n}`). While a host's topic has arrived within the last 30 min its attributes list is ignored, so an agent that is downgraded falls back on its own.

## Nodes and links

| Node | Kind | Id | Name | Links |
|---|---|---|---|---|
| A container | `container` | `<host>.<container name>` | the container name | `member_of` its stack, or `runs_on` the host without a compose project |
| A compose project on one host | `stack` | `<host>.stack.<project>` | the project | `runs_on` the host |

Ids are lowercased and every character outside `[a-z0-9._-]` becomes `-`. An id that does not fit in 64 characters is cut and gets `-` and 6 hex of a SHA-256 of `<host>/<name>` (`<host>/stack/<project>` for a stack). Two names that only differ in case keep the plain id for the lowercase one; the others get the hash suffix. Compose names a container `<project>-<service>-<n>`, so a recreated container keeps its node.

The nodes have `source: "docker"` and `parent` set to the host. The links have `origin: "docker"` and `failurePasses: true`, so a host down folds its stacks and containers, a whole stack down folds its containers, and one container down opens alone. A Docker link deleted on the map is not drawn again (the key `docker:<from>:<type>=<to>` is recorded like the import's keys); a container moved to another project gets its new `member_of` link and loses the old one.

## Items

On a container (keys under `container/`): `state` (text: running, exited, restarting...), `running` (bool), `image` (text), `project` (text), `update_available` (bool), `healthy` (bool, only with a healthcheck), `restarting` (bool). With the topic also `restart_count`, `exit_code`, `restart_policy`, `id`, `started`, `service`, `working_dir` and `down` (bool). `restarting` is true while Docker says restarting, or with the topic when `restart_count` grew by 3 or more within 10 min. `down` exists only when the restart policy is known: true for a stopped container whose policy is `always` or `unless-stopped`, or `on-failure` after a non-zero exit, that is not a one-off (`compose run`). A container labelled `panopticon.watch: "false"` gets no `healthy`, `restarting` or `down` item.

On a stack (keys under `stack/`): `state` (`up`, `degraded`, `down`, `stopped`), `containers`, `running`, `unhealthy`, and with the topic `expected` (members meant to run).

## State

A running, restarting or paused container is up. A stopped container is down only when it is meant to run (from the topic); otherwise it reads `unknown` (a stopped one-shot job is not a fault). A stack is down only when at least one member is known to be meant to run and none of those runs; a stack whose members all stopped without that knowledge reads `unknown`. Containers and stacks of a host whose agent stopped sending read `unknown`, never `stale`: the host carries the fault once.

## Gone and forgotten

A container or stack missing from a complete list is gone: `goneSince` is set on the node, it reads `unknown`, its issues clear and nothing new opens on it (gone is not down: `docker compose down` pages nothing). Nothing is marked gone from a list with `omitted` above 0, a topic with `complete: false`, a retained message replayed by the broker, or a host that is not up. A container that comes back clears `goneSince` and keeps its node, links, position and history. Seven days after it left, a gone node is forgotten like `DELETE /api/nodes/{id}` (issues closed, items and links removed), unless it has manual edits (a position, a doc, a tag or a hand-made link): then it is kept as a manual node. The sweep runs every 10 min.

## Default rules

Seeded once per database, also into a database seeded before they existed, without touching other rules (meta key `rules_seeded_docker`; a deleted one is not recreated):

| Rule | Selector | Raise, clear | Default |
|---|---|---|---|
| Container unhealthy | kind `container`, `container/healthy` | `== 0` for 2 min, `== 1` for 2 min, warning | on |
| Container restarting | kind `container`, `container/restarting` | `== 1` for 5 min, `== 0` for 5 min, warning | on |
| Container down | kind `container`, `container/down` | `== 1` for 2 min, `== 0` for 1 min, warning | off: turn it on once the agents send the topic; hosts without it have no `down` item |
| Container image update available | kind `container`, `container/update_available` | `== 1`, `== 0`, warning, digest `daily 08:00`, track never, triage off | on |
| Stack down | availability, kind `stack` | 2 min, 1 min, critical | on; raises only with the topic (see State) |

Issue titles name host, project and container: `nimbus / toolbox / toolbox-gitea-1 restarting` (the compose service replaces the container name when the topic gives it), `nimbus / toolbox down`.

## GET /api/containers

Per host with containers, its stacks with their containers, then the containers without a compose project. Hosts and stacks are sorted by name.

```json
{
  "hosts": [{
    "id": "nimbus", "name": "nimbus", "state": "up",
    "stacks": [{
      "id": "nimbus.stack.toolbox", "name": "toolbox", "state": "up", "stack": "degraded",
      "total": 4, "running": 3, "unhealthy": 0, "detail": "3 of 4 running", "issues": 0, "foldedInto": null,
      "containers": [{
        "id": "nimbus.toolbox-gitea-1", "name": "toolbox-gitea-1", "state": "up",
        "docker": "restarting", "health": "", "restarting": true, "image": "lscr.io/linuxserver/gitea:1",
        "update": false, "restartCount": null, "exitCode": null, "detail": "restarting",
        "issues": 0, "foldedInto": null
      }]
    }],
    "containers": []
  }],
  "suggestions": [{"node": "mqtt", "entity": "wren.stack.mqtt", "reason": "same name as mqtt", "at": "2026-12-08T18:50:09Z"}]
}
```

`state` is the node state; `docker` the engine's word; `health` is `healthy`, `unhealthy` or `""` without a healthcheck; `restartCount`, `exitCode`, `restartPolicy` and `started` are null or left out without the topic; `goneSince` is set on a gone container or stack. `detail` is the phrase the screens show (also on `GET /api/map` nodes): `restarting`, `unhealthy`, `exited (137)`, `gone`, or for a stack `3 of 4 running, 1 unhealthy`.

`suggestions` lists hand-made or imported map nodes whose id or name equals a container name, a compose service or a project, ignoring case: they look like the same thing. Nothing is merged and no duplicate is created silently: the container node exists on its own and the suggestion waits for the owner (see [Map node bindings](https://github.com/giovi321/panopticon/blob/main/docs/API.md#map-node-bindings)). Suggestions are held in memory and found again on the next list.

`GET /api/hosts` rows carry `containers` (`total`, `running`, `unhealthy`, `restarting`, `updates`) from the host's `docker/*` items; left out on a host without Docker.

