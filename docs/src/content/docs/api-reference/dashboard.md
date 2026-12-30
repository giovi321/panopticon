---
title: Status dashboard
description: The dashboard layout, card CSS, the Content-Security-Policy and the dashboard endpoints.
---

The Status screen is a dashboard of cards on a 12-column grid, and it holds several pages, shown as tabs and ordered by `position`; the first page opens at `#/status`. Home (`home`) always exists and cannot be deleted; at most 20 pages exist. The layout is stored on the server, so every browser shows the same one. Home, when never saved or reset, answers with the default layout: the fleet table on the left (7 columns) with the container table under it, and the issues on the right (5). Any other page that was never saved or was reset answers with no cards.

## Layout

```json
{
  "version": 1,
  "cards": [
    {"id": "issues", "type": "issues", "x": 7, "y": 0, "w": 5, "h": 8, "settings": {}, "css": ""},
    {"id": "fleet", "type": "hosts", "x": 0, "y": 0, "w": 7, "h": 8, "settings": {"title": "Fleet"}, "css": ""}
  ],
  "css": ""
}
```

| Field | Meaning |
|---|---|
| `cards[].id` | 1 to 40 lowercase letters, digits or dashes, unique in the layout |
| `cards[].type` | A known card type (below) |
| `cards[].x`, `w` | Column (0 to 11) and width in columns; `x + w` at most 12 |
| `cards[].y`, `h` | Row from the top and height in rows; `y + h` at most 400. A row is 56 px in edit mode. In view mode `h` is a cap: a card that sizes to its content (`hosts`, `issues`, `containers`, `disks`, `storage`, `stat`, `figures`) is as high as its content up to `h` rows and folds behind "Show all N <things>" past that; the other cards are exactly `h` rows high. Cards are placed under the lowest card above them in their columns, so one card's height does not move its neighbours |
| `cards[].settings` | A JSON object owned by the card type, at most 4 KiB. Every type reads an optional `title` |
| `cards[].css` | CSS for this card, at most 4 KiB, checked as below |
| `css` | CSS for the whole dashboard, at most 16 KiB |

The order of `cards` is the phone order: below 1024 px the cards stack in that order (no separate phone order). The editor keeps it in reading order (top to bottom, then left to right) after a move on a wide screen; the default layout lists `issues` first so a phone shows Issues first, as before. Cards may not overlap; at most 48 cards.

| Type | Card | Width | Height |
|---|---|---|---|
| `hosts` | Host table. Settings: `title`, `note` (bool, default true), `sparks`: the percentages that carry a sparkline from the history, any of `cpu`, `mem`, `disk` (default `["cpu"]`), `sparkRange`: `1h` or `24h` (default) | 4 to 12 | 3 to 40 |
| `containers` | Container table by compose stack. Settings: `title`, `note` (bool, default true) | 4 to 12 | 3 to 40 |
| `disks` | Disks: one row per physical disk with health score, temperature, power-on time, wear, self-test and what lowered the score ([Disks](../disks/)). Settings: `title`, `host` (a fleet host's id; empty lists every host), `holds` (bool, default true: show what each disk holds, from the storage layout), `note` (bool, default true) | 4 to 12 | 3 to 40 |
| `storage` | Storage: one host's disk layout as compact stacks, or without a host one summary row per machine ([Storage](../storage/)). Settings: `title`, `host` (a host's id; empty is the estate summary) | 4 to 12 | 3 to 40 |
| `issues` | Issues list: finger signs with each issue's stack light and the thinking orb. Settings: `title`, `limit` (0 is all) | 3 to 12 | 3 to 40 |
| `stat` | Stat tile. Settings: `title`, `metric`: `issues.open`, `issues.critical`, `hosts.total`, `hosts.down`, `hosts.stale`, `hosts.oldest`, `rules.enabled`; `hideZero` (bool, default true: for the four metrics where 0 is the good answer, a 0 shows small and grey and the line under the figure leaves out zero parts) | 2 to 12 | 2 to 6 |
| `figures` | Figures strip: the figures among `issues.open`, `issues.critical`, `hosts.down` and `hosts.stale` (setting `metrics`, default all four) that are not zero, side by side, and one quiet line when all are zero. Settings: `title`, `metrics` | 3 to 12 | 1 to 3 |
| `estate-light` | Stack light: the estate tower, or one host's. Settings: `title`, `words` (bool, default true), `node` (a fleet host's id; empty is the estate) | 2 to 12 | 2 to 12 |
| `gauge` | Gauges: values of any nodes on dials against their levels, as many as the card's size fits (about 120 px per dial). Settings: `title`, `gauges`: objects `{node, key, label, unit, min, max, warn, crit}`, unique by node and key, no count limit; a gauge with no `node` takes the card-level `node` of an older layout (read only, a save writes `node` on every gauge and drops the card-level one). `title` defaults to the node's name when every gauge is on one node, else "Gauges". Empty or null fields follow the item (name, unit) and the enabled threshold rules that select it (the lowest warning and critical raise levels; a percentage no rule watches is marked at 90). The dial runs from `min` (0) to `max` (100 for a percentage, else a round number above the value and levels). The card draws as many dials as fit and says "N not shown" for the rest | 2 to 12 | 2 to 8 |
| `timeseries` | Time series: one item of up to six nodes over a range ([series](../rules-issues/#get-apihistoryseries)). Settings: `title`, `key`, `nodes` (up to 6), `ink` (the node drawn in ink, default the first), `range`: `1h`, `6h`, `24h` (default), `7d`; `source`: `auto` (default), `own`, the id of an integration that serves history, or a type name listed in `history.sources` (`home_assistant`, `openobserve`); `limit` (bool, default true: the warning level of the rules that select the item as a dashed line, drawn while it lies inside the value axis; a level outside it is written as "limit 90 above" and does not stretch the axis); `yMin`, `yMax` (numbers: fix the lowest and highest value of the axis; missing scales to the data; ignored as a pair when `yMin` is not below `yMax`) | 3 to 12 | 3 to 12 |
| `minimap` | Mini map: a read-only, cropped map with compose stacks folded; a sign opens the full map at that node. Settings: `title`, `root` (a map node: it and everything that runs on it, is powered by it or reaches the network through it; empty is the whole estate), `hl` (a highlight in the map hash form, such as `issues` or `down,chain`) | 4 to 12 | 3 to 16 |

## Card CSS

With advanced mode on (Settings > Dashboard), the browser applies each card's `css` inside `@scope ([data-card="<id>"])` and the dashboard's inside `@scope ([data-dashboard="<id>"])`, so a rule cannot reach the shell or another card; `:scope` is the card (or the dashboard). With advanced mode off the CSS is kept and not applied. The server refuses, with 400, CSS that:

- is over its size limit
- leaves a comment or a string open, or has a `}` that closes more than was opened or a `{` left open
- contains `</style`, `<!--` or `-->`, or any backslash escape
- uses `@import`, `@charset` or `@namespace`
- uses `expression(`, `javascript:`, `vbscript:`, `behavior:` or `-moz-binding`
- calls `url()` with anything but a path on this server (`/x`, `./x`, `x`; not `//host`, not `https:`) or a `data:image/` URI, or calls `image-set()` or `src()`

The checks ignore case and run on the text with comments removed. The editor runs the same checks as you type (`web/src/lib/dashboard.ts`).

## Content-Security-Policy

Every answer carries this header, which stops CSS (and anything else) from loading from another origin:

```
default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; media-src 'self'; object-src 'none'; base-uri 'self'
```

`style-src` allows inline styles because the card CSS is applied in `<style>` elements; `img-src` and `font-src` are what keep a `url()` in that CSS on this server. Answers also carry `X-Content-Type-Options: nosniff`.

## GET /api/dashboards

The pages in tab order: `[{"id": "home", "name": "Home", "position": 0, "isDefault": true}]`, with `updatedAt` once saved.

## POST /api/dashboards

Body `{"name": "Rack"}` (1 to 60 characters; unknown fields answer 400). Adds an empty page at the end and answers 201 like `GET /api/dashboards/{id}`. The id is the name as a slug: lower case ASCII letters and digits, runs of anything else become one dash, at most 40 characters, `page` when nothing usable is left; a taken id gets `-2`, `-3` and so on. 400 for a bad name or when 20 pages exist.

## GET /api/dashboards/{id}

```json
{"id": "home", "name": "Home", "layout": {"version": 1, "cards": [], "css": ""}, "isDefault": false, "updatedAt": "2026-12-08T18:40:00Z", "advanced": false}
```

`isDefault` is true while the page shows its default layout: Home's built-in one (fleet table, containers and issues), no cards for any other page. `advanced` repeats the Settings switch. An unknown id answers 404, as for every endpoint with an `{id}`.

## PUT /api/dashboards/{id}

Body `{"name": "Home", "layout": {...}}`; `name` (1 to 60 characters) may be left out. Replaces the layout and answers like GET. A 400 names the card and what is wrong: `card stat: css: url(https://example.com/x.png) points outside this server; only paths on this server and data:image/ are allowed`.

## PATCH /api/dashboards/{id}

Body `{"name"?: string, "position"?: int}`. `name` renames the page; `position` is the target index, 0 to the last page, and the other pages shift. Answers 200 with the page list as `GET /api/dashboards`. 400 when both are missing (`nothing to change`), for a bad name or a position out of range; 404 for an unknown id.

## DELETE /api/dashboards/{id}

Deletes the page with its versions, renumbers the rest and answers 200 with the page list. `home` answers 400; an unknown id 404.

## POST /api/dashboards/{id}/reset

Deletes the stored layout and answers like GET with the default layout. The page, its name and its position stay.

## Layout versions

Every apply of a layout (the web save, a reset, an MCP tool, a rollback) stores a numbered version in `dashboard_versions` (migration 0022): number, time, actor, source (`web` or `mcp`), a note, the name and the layout. The newest 100 per dashboard are kept. A rollback is a new version of its own.

| Endpoint | Answer |
|---|---|
| `GET /api/dashboards/{id}/versions` | `{"keep": 100, "versions": [{n, at, actor, source, note, name, cards}]}`, newest first, without layouts |
| `GET /api/dashboards/{id}/versions/{n}` | One version with its `layout`; `404` when it never existed or left the history |
| `POST /api/dashboards/{id}/versions/{n}/rollback` | Applies it again and answers like `GET /api/dashboards/{id}`; `400` when it no longer passes the checks |

Settings > Dashboard lists the versions with a Roll back button and a confirmation.

## GET /api/settings/dashboard and PUT /api/settings/dashboard

`{"advanced": false}`. Advanced mode adds the Advanced tab to card settings and applies the stored CSS. Off by default. Stored in the generic settings table under `dashboard`. Unknown fields answer 400.
