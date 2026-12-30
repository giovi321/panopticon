---
title: Map and dependencies
description: Nodes, typed links, which links pass failure, and editing the map.
---

The map is the estate as a graph: what runs on what, what is powered by what, and what reaches the network through what. Panopticon uses it to fold a child's issue into its parent's, so one outage opens one issue.

## Nodes

| Kind | Typical use |
|---|---|
| `site` | A location |
| `host` | A physical server, or a VM you want treated like one |
| `vm` | A virtual machine |
| `container` | A container. Docker containers are reported on their own, see [Containers](../containers/) |
| `stack` | A compose project on one host |
| `service` | An application, such as a home automation server or a database |
| `device` | A UPS, a switch, a sensor |
| `network` | A tunnel or network segment |

A node is **reported** when a source (MQTT or the webhook) created it, and **manual** when you created it on the map or an import did. A manual node that a source later reports becomes reported. The source sets a reported node's name; you can still set its kind, tags, address, doc note and position.

Each node can carry:

- `address`: used by probes when `probes.from_map` is on
- `tags`: free text. `probe:none` excludes a node from map probes; `group:<node>` makes it a member of a probe group
- `doc`: a vault note relative to the vault, such as `docs/host1.md`, for context

## Links

A link from A to B means **A depends on B**. Draw it from the dependant to what it depends on.

| Type | Meaning | Passes failure by default |
|---|---|---|
| `runs_on` | A is a VM, container or service running on B | yes |
| `powered_by` | A takes power from B | yes |
| `network_via` | A reaches the rest of the estate through B | yes |
| `feeds` | B sends data to A; A is not down when B is | no |
| `watches` | B watches A | no |
| `member_of` | A is a container of the compose stack B, drawn as the frame around it | yes |

A link's `failurePasses` flag decides whether B's failure folds A's issues. You can change it per link. Failure-passing links must not form a loop; Panopticon refuses a link that would close one and names the path.

## How folding works

When a host is down, its VMs stop reporting and their own rules would each raise. With `vm1 runs_on host1`, the issue on `vm1` waits for the settle window (`settle_window`, default 180 s) to see whether `host1` goes down too. If it does, the VM's issue never opens; it is folded into the host's issue as a "folded in" event, and the VM is listed among the children.

- Only an issue from an **availability** rule on an ancestor folds its dependants. A full disk on the host does not fold a VM's issues
- With several down ancestors, the farthest one wins: a VM on a host behind a down tunnel folds into the tunnel's issue
- When the root issue resolves and the child is still down, the child opens its own issue at once, because it now has its own cause
- A missing link costs a duplicate issue, never a missed one

Details are in [Root-cause folding](../../architecture/folding/).

## The Map screen

The Map screen (`#/map`) draws every node as a sign with its kind, state and open issue count, and every link as a line whose pattern names its type: solid for runs on, dash-dot for powered by, dotted for network via, dashed for feeds, sparse dots for watches. A failure-passing link is heavier with a solid arrowhead; one that does not pass failure is thin with an open arrowhead. A down node is tinted red and shows "folded into #12" when its failure is folded.

To edit:

- **Select a node or link** to open it in the side panel. The selection is kept in the address (`#/map/node/<id>`, `#/map/link/<id>`), so you can share it
- **Create a link** by dragging from the handle of one node to another. The dragged-from node is the dependant
- **Create a node** from the panel; `id` and `kind` are required, the id is lowercase
- **Move a node** by dragging it; its position is stored. **Reset layout** clears all positions and lets the automatic layout (parents above dependants) take over
- **Delete** asks for confirmation in the panel footer. A reported node cannot be deleted from the map; forget it with `DELETE /api/nodes/{id}`, which also closes its issues

## Acting from the map

The side panel of a node is where you decide. At the top it lists the node's open and snoozed issues, worst first, each with its reference, title, severity, age, the newest delivery per channel ("sent: telegram 3 min ago", or "not sent yet") and the actions "On hold until..." (snooze), "Ignore" and "Open thread". A node folded into another shows "Folded into #N" with that issue's actions. A Storage line under it, such as "Storage: 6 disks, 4 stacks, worst disk 35", links to the node's sheet on the [Storage screen](../storage/) when the node reports a layout. A node with probe checks has a Checks section: each check with its state, a beat strip of the last 30 results and its uptime over 24 h, linked to the check on the [Checks screen](../../admin-guide/probes/#checks-screen), and a Checks link that opens that screen filtered to the node. The node editor sits below, in a fold.

### Node holds

"Hold this node until..." pauses paging for the node until a time you choose (quick choices of 1 day, 3 days and 1 week, or a date and time, with an optional note). The node's issues stay open and listed. The paging channels get none of the events a maintenance window would hold, including those of issues that open during the hold; decisions and comments still go out, and the vault and MQTT get everything. When the hold ends and the node still has issues, the paging channels get one "hold ended, still open" notice. A held node, or one whose issues are all snoozed, keeps its state colour at reduced strength with a pause glyph and its end time, so it never looks healthy. Holds are independent of [maintenance windows](../../admin-guide/maintenance/). The endpoints are in the [API reference](../../api-reference/holds/).

## Binding a node to what it stands for

Every node on the map should stand for something a source reports. A node you drew or imported (a service such as `nextcloud`, the Fibre uplink) has no source of its own and reads unknown until you bind it. Open the node; "Bound to" is at the top of the panel:

- **Bind to an entity** opens a search over everything Panopticon knows, grouped by source with its live state: agent hosts, systemd units, host items, Docker containers and stacks, probes, and every object an integration reported (Home Assistant devices, Proxmox nodes and guests, UniFi devices). Arrow keys move, Enter binds, Escape closes
- A systemd unit is listed while it is failed, since the agent reports only failed units. To bind one that is running, type its full name, such as `nextcloud.service`
- **Suggested** lists exact name matches (an entity whose name is the node's id or name) and what an integration's discovery inbox proposed for the node. Bind confirms one; Not this hides it for that node. Nothing is bound without your confirmation
- The node then reads its bindings: the agent first, then the probes, then the integrations. Within one of those a down wins over an up. The items of each bound entity show under it
- When a bound entity disappears (a forgotten host, a removed container), the panel warns and the binding reads unknown until you unbind it or bind the node to what replaced it
- Binding an integration object moves it onto this node; unbinding it puts it back in the integration's discovery inbox

To find what is left, use Highlight > Unbound: it lights every node with no binding and no source of its own.

Compose stacks are folded into one sign each; click one to unfold it into a frame with its containers. See [Containers](../containers/).

The screen and its graph libraries load only when you open the Map tab.

## Importing dependencies

If you already keep host dependencies in a JSON file in the `outage-dependencies.json` format (version 1, with `hosts` and `groups`), import it once:

```sh
panopticon -import-map outage-dependencies.json
```

or `POST /api/map/import` with the file as the body. Each entry is recorded by key and never applied twice, so a re-run neither duplicates nor overwrites edits made on the map since. See [Map API](../../api-reference/map/#post-apimapimport).
