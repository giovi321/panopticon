---
title: Status
description: The host table and the open issues, and how to read them.
---

The Status screen (`#/`) answers two questions: which hosts are up, down or stale, and which issues are open.

<img src="/panopticon/screenshots/status-phone.png" alt="The Status screen on a phone" width="280">

## Layout

The Status screen is a dashboard of cards. Out of the box it shows two: the Fleet table on the left and Issues on the right. Below 1024 px wide the cards stack in one column, Issues first, so the decision comes before the inventory; cards 3 columns wide or less sit two to a row. The screen refetches on every change the server announces, at most once a second, and every 30 s regardless. The shell bar says how fresh the figures are: "Updated 3 s ago" while the event stream is connected, "Reconnecting" when it drops, and after 30 s without it "Offline for 2 min" with a strip under the bar that says from when the figures on screen are and offers "Retry now". The user name at the right opens the account menu: Settings, About (version, commit, build time, uptime, database size and last snapshot) and Sign out.

## Pages

The Status screen can hold several dashboards. They show as tabs above the cards, with "Edit dashboard" at the right end of the strip; a single page still shows its one tab. Each page has its own name, layout, card CSS and layout history. Home is the first page, opens at `#/status` and cannot be deleted. In edit mode the page actions (rename, move left, move right, delete) sit next to the active tab, and "Add page" replaces "Edit dashboard" at the right end; page actions take effect at once and Cancel does not undo them. There are at most 20 pages. The address of a page is `#/status/<id>`. Settings > Dashboard has a page picker for the layout history and for Reset dashboard.

## Card heights

In view mode the height set in edit mode is a cap. A card that sizes to its content (Issues, Host table, Container table, Disks, Storage, Stat tile, Figures strip) is as high as its content up to the cap; past it the card folds behind "Show all N <things>", which expands it in place until you press "Show fewer". The expansion belongs to the browser tab and is not saved. The other cards (gauges, stack light, charts, map) are exactly as high as set. A card is placed under the lowest card above it in its columns, so the height of one card never moves its neighbours.

## Edit the dashboard

![The gauge card settings with the node and item picker open](/panopticon/screenshots/gauge-editor.png)

"Edit dashboard" at the top right opens edit mode. The bar under the shell says what is being edited; nothing is saved until Done, and Cancel drops every change. The layout is kept on the server, so every browser shows the same one.

On a wide screen the cards sit on a grid of 12 columns and rows of 56 px:

- Move: drag a card by the grip at the left of its header. The target is drawn hatched and the other cards make room. With the keyboard: focus the grip, Space lifts the card, the arrow keys move it, Space drops it and Escape puts it back
- Resize: drag the corner at the bottom right; the size shows as "6 × 8" (columns × rows). With the keyboard: focus the corner and use the arrow keys. Each card type has a minimum size
- Add card: opens the card picker. Choosing a card adds it at the first free place and opens its settings
- The sliders button opens the card settings: Card (title and the card's own settings), Size, and Advanced when advanced mode is on, with a live preview. Save card keeps the change for Done; Remove card takes the card off
- Duplicate: the copy icon on the card's bar, "Duplicate" in the more menu, or "Duplicate" in the settings dialog next to Remove card. The copy has the same size and settings, is named "<title> (copy)", sits right below the original and opens in its settings. Duplicate in the dialog keeps the edits you made there in both cards. The phone list has no Duplicate button; use the settings dialog
- Gauges: each dial has its own node and item, so one card can show the memory of three hosts side by side. The card draws as many dials as fit at its size (about 120 px each) and says "N not shown" in its header when more are set; the settings say how many fit and turn Add off when the card is full. Make the card taller or wider in Size to hold more
- Picking a node or an item: every node and item field uses one picker. Type to search node names, item names and keys; every word must match, in any order. Items are listed first, then nodes, each with its live value; a value is coloured only when an open issue marks it. The chips All, Numbers and This node narrow the list. With nothing typed, your recent picks come first. Arrow keys move, Enter picks, Escape closes. On a phone the list fills the screen. Fields that take a pattern, such as the rule selector and a maintenance scope, offer "Use pattern <text>" for what you typed

On a phone edit mode is a list: each card with move up, move down, settings and remove, and Add card below. The phone shows the cards in this order, and a wide screen follows it: moving a card on the phone places the grid again in the new order. A move on a wide screen puts the list in reading order (top to bottom, then left to right).

Card types:

| Card | Shows |
|---|---|
| Issues | The finger signs below, with an optional limit |
| Stack light | The estate tower, with each lit lamp in words |
| Host table | The Fleet table below |
| Container table | Containers by compose stack under their host, see [Containers](../containers/) |
| Disks | One row per physical disk with its health score, see [Disks](../disks/) |
| Storage | One host's disk layout as compact stacks, or one row per machine, see [Storage](../storage/) |
| Map | A cropped, read-only view of the map; a click opens the full map at that node |
| Gauges | Up to four values of one node on dials against their warning and critical levels |
| Time series | One item of up to six nodes over a time range, with the rule's warning level as a dashed line |
| Figures strip | The open issues, critical issues, hosts down and hosts stale that are not zero, side by side |
| Stat tile | One figure: open or critical issues, hosts up, down or stale, the oldest report, rules switched on |

## Advanced mode

Settings > Dashboard has the Advanced mode switch, off by default. On, each card's settings get an Advanced tab for CSS that applies to that card only (`:scope` is the card), and the same page takes CSS for the whole dashboard. "Reset card style" clears a card's CSS. CSS cannot load anything from another server: `url()` may point only at Panopticon itself or a `data:image`, `@import` is refused, and the server's Content-Security-Policy blocks the rest. Switching advanced mode off keeps the CSS but stops applying it. "Reset dashboard" on the same page puts back the default layout and removes every card and its CSS. The rules are in the [API reference](../../api-reference/dashboard/).

## Fleet

One row per host. A host is listed when a source reports it, or when it has at least one item from a source other than Panopticon's own probes. A host that only the probes reach stays on the Map but not here.

| Column | Content |
|---|---|
| Host | State marker (a small lozenge) and name |
| CPU, Memory, Disk | Latest percentage, with a short meter under it |
| Temp | Latest temperature |
| Containers | On hosts with Docker: the count, and the containers restarting or unhealthy and the image updates waiting |
| Seen | Time since the last report |

States:

| State | Meaning | Look |
|---|---|---|
| up | Reported online and fresh | Grey marker, no state word |
| down | The source or a probe said offline | Whole row tinted red, name in bold red |
| stale | Nothing received within `stale_after` (default 5 min) | Ochre marker |
| unknown | Never reported | Empty marker |

Rows are ordered by attention: down, then stale and warning, then unknown, then up. A value at or above its limit (90 %, or 80 °C) turns its meter and figure ochre. A missing value is a dash.

On a phone the Temp and Seen columns are hidden and their content moves under the host name.

The Container table card, under the fleet in the default layout, lists containers by compose stack under their host. See [Containers](../containers/).

## Issues

Each open issue is a sign pointing right. From left to right:

- the triage orb (see below)
- the title, then a line with the issue number, the severity in its colour, when it opened, and how many nodes are folded in
- the elapsed time, written "12 min", "2 h 15 min" or "3 d"
- the tip, coloured by severity: red for critical, ochre for warning

A snoozed issue stays in the list. Its tip is hatched and faded, and a stamp under the title reads "snoozed until 18:00". Ignored and resolved issues leave the list; the Issues screen still shows them under All.

Each sign is a link to the issue's page (`#/issues/<ref>`), which holds the thread and the decisions. "All issues" at the right of the Issues heading opens the Issues screen. See [Issues](../issues/) and [Decisions](../decisions/).

## The triage orb

A small round sign next to each issue shows the agent's triage state: idle, thinking, answered or failed. "Ask the agent" on the issue page starts a run through the configured triage targets; see [the triage configuration](../../admin-guide/configuration/#triage).
