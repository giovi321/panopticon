# Product

<!-- impeccable:product-schema 1 -->

Written from the brief for the UI redesign (2026-12-07), without a live interview. Facts marked "inferred" come from the repository.

## Platform

web

## Users

One technical user: the lab owner. They read the console at a desk, and sometimes on a phone over a VPN. A few other people may read it as viewers, who see everything and change nothing. The owner's jobs:

- see at a glance which hosts are up, down or stale
- see the open issues and their threads
- decide per issue: snooze, ignore, or ask the agent
- read and edit the map of hardware and software with its dependencies, the checks, the rules with their limits and hysteresis, and the notification channels
- read each host's disk layout and each drive's SMART reviews and tests

## Product Purpose

Panopticon is the monitoring core of one homelab. It ingests host status over MQTT, raises issues from rules with hysteresis and durations, folds child failures into their root cause, pages the owner, and sends issues to an agent for triage. Success: the owner learns what is wrong, and why, from one screen, and acts on it without opening another tool.

## Positioning

A monitoring core built for one estate and one operator. Issues are threads with a triage agent in them, and dependencies fold children into one root issue, so the screen shows causes rather than a wall of alerts.

## Operating Context

- Reached through a reverse proxy, from a VPN or the local network only
- Sign-in by local accounts, OIDC or both, with administrator and viewer roles; break-glass users (`PANOPTICON_BASIC_USER_<NAME>`, basic auth) work for scripts and as the way in when everything else fails. `GET /api/me` says who and which role
- Live: the browser holds an EventSource on `/api/events` and refetches on "change" events, at most once a second, plus every 30 s
- Issues are written as Markdown issue notes in the owner's vault; alerts go to Telegram, MQTT or a webhook, through the notification gate
- Host names come from the agents; casing is not meaningful

## Capabilities and Constraints

- Built: Status screen (a dashboard of cards on several pages), Map screen (node graph with dependencies, editable), Checks screen (own probes with folders, filters and saved views), Storage screen (disk layout and SMART reviews per drive), Rules screen (with the same folders, filters and saved views), Issues screen and issue page (thread, decisions, folded nodes, deliveries), Maintenance screen, and Settings (channels, integrations, accounts, AI targets and tasks, MCP and the rest)
- A feature that is not built is not faked in the UI
- On a quiet estate the issue list is often empty
- Front end: React, Vite, TypeScript, Tailwind CSS 4, shadcn/ui components copied into the repo, embedded in the Go binary. No network access at runtime: fonts and assets are bundled
- Terminology: host, node, item, rule, issue, root, children ("folded in"), thread, triage, snooze, ignore, channel

## Brand Commitments

- Name: Panopticon
- The thinking orb: a small animated element per issue showing the agent's triage state (idle, thinking, answered, failed). It stays as a concept
- shadcn/ui stays the component base

## Evidence on Hand

- Demo data in `internal/demo/demo.go` (an invented sample estate), served with `-demo`
- No screenshots, testimonials or metrics; none are needed for a self-hosted console

## Product Principles

1. Causes before symptoms: show the root issue and fold its children in
2. Honest state: unknown, stale and not-built-yet are shown as such, never filled in
3. Decide in place: every issue carries its decisions next to it
4. Quiet when healthy: the screen is calm when nothing is wrong, so an issue stands out

## Accessibility & Inclusion

WCAG AA contrast, visible keyboard focus, usable at 390 px wide, motion that respects reduced-motion preferences.
