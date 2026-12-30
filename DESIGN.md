---
name: Panopticon
description: The monitoring console of one homelab, set as Swiss trail signage
colors:
  ground: "oklch(0.966 0.004 250)"
  surface: "oklch(0.996 0.002 250)"
  sunk: "oklch(0.945 0.005 250)"
  ink: "oklch(0.2 0.012 250)"
  ink-2: "oklch(0.41 0.014 250)"
  ink-3: "oklch(0.5 0.014 250)"
  rule: "oklch(0.2 0.012 250 / 0.12)"
  rule-strong: "oklch(0.2 0.012 250 / 0.3)"
  sign: "oklch(0.86 0.17 90)"
  sign-ink: "oklch(0.18 0.02 90)"
  sign-ink-2: "oklch(0.36 0.05 90)"
  blaze: "oklch(0.53 0.2 27)"
  blaze-wash: "oklch(0.53 0.2 27 / 0.07)"
  ochre: "oklch(0.52 0.115 65)"
  ochre-wash: "oklch(0.6 0.13 75 / 0.12)"
  alpine: "oklch(0.47 0.14 255)"
  alpine-wash: "oklch(0.47 0.14 255 / 0.07)"
  up: "oklch(0.2 0.012 250 / 0.34)"
  ground-dark: "oklch(0.175 0.008 250)"
  surface-dark: "oklch(0.212 0.009 250)"
  sunk-dark: "oklch(0.155 0.008 250)"
  ink-dark: "oklch(0.94 0.006 250)"
  ink-2-dark: "oklch(0.78 0.01 250)"
  ink-3-dark: "oklch(0.68 0.012 250)"
  rule-dark: "oklch(0.94 0.006 250 / 0.11)"
  rule-strong-dark: "oklch(0.94 0.006 250 / 0.28)"
  sign-dark: "oklch(0.8 0.15 88)"
  sign-ink-dark: "oklch(0.16 0.02 90)"
  sign-ink-2-dark: "oklch(0.33 0.05 90)"
  blaze-dark: "oklch(0.7 0.18 27)"
  ochre-dark: "oklch(0.76 0.14 58)"
  alpine-dark: "oklch(0.74 0.12 250)"
  up-dark: "oklch(0.94 0.006 250 / 0.38)"
typography:
  headline:
    fontFamily: "Atkinson Hyperlegible Next Variable, ui-sans-serif, system-ui, sans-serif"
    fontSize: "1.25rem"
    fontWeight: 700
    lineHeight: 1.4
    letterSpacing: "-0.01em"
  title:
    fontFamily: "Atkinson Hyperlegible Next Variable, ui-sans-serif, system-ui, sans-serif"
    fontSize: "0.9375rem"
    fontWeight: 700
    lineHeight: 1.375
  body:
    fontFamily: "Atkinson Hyperlegible Next Variable, ui-sans-serif, system-ui, sans-serif"
    fontSize: "0.9375rem"
    fontWeight: 400
    lineHeight: 1.45
  body-sm:
    fontFamily: "Atkinson Hyperlegible Next Variable, ui-sans-serif, system-ui, sans-serif"
    fontSize: "0.875rem"
    fontWeight: 400
    lineHeight: 1.43
  label:
    fontFamily: "Atkinson Hyperlegible Next Variable, ui-sans-serif, system-ui, sans-serif"
    fontSize: "0.75rem"
    fontWeight: 600
    lineHeight: 1.33
  figure:
    fontFamily: "Atkinson Hyperlegible Mono Variable, ui-monospace, monospace"
    fontSize: "0.8125rem"
    fontWeight: 500
    lineHeight: 1.45
    fontFeature: "tnum"
  figure-lead:
    fontFamily: "Atkinson Hyperlegible Mono Variable, ui-monospace, monospace"
    fontSize: "1rem"
    fontWeight: 700
    lineHeight: 1.5
    fontFeature: "tnum"
  stamp:
    fontFamily: "Atkinson Hyperlegible Mono Variable, ui-monospace, monospace"
    fontSize: "0.6875rem"
    fontWeight: 400
    lineHeight: 1.45
rounded:
  sm: "2px"
  md: "2px"
  lg: "4px"
  full: "9999px"
spacing:
  hairline: "1px"
  xs: "6px"
  sm: "8px"
  cell: "10px"
  md: "12px"
  lg: "16px"
  xl: "24px"
  section: "32px"
components:
  shell-bar:
    backgroundColor: "{colors.sign}"
    textColor: "{colors.sign-ink}"
    height: "48px"
  shell-plate:
    backgroundColor: "{colors.sign-ink}"
    textColor: "{colors.sign}"
    rounded: "{rounded.sm}"
    padding: "4px 10px"
  button-outline:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.ink}"
    rounded: "{rounded.sm}"
    padding: "0 12px"
    height: "32px"
  button-outline-hover:
    backgroundColor: "{colors.sunk}"
    textColor: "{colors.ink}"
  button-agent:
    backgroundColor: "{colors.alpine}"
    textColor: "{colors.surface}"
    rounded: "{rounded.sm}"
    padding: "0 12px"
    height: "32px"
  badge-critical:
    backgroundColor: "{colors.blaze}"
    textColor: "{colors.surface}"
    typography: "{typography.figure}"
    rounded: "{rounded.sm}"
    padding: "2px 6px"
  badge-warning:
    textColor: "{colors.ochre}"
    typography: "{typography.figure}"
    rounded: "{rounded.sm}"
    padding: "2px 6px"
  table-row:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.ink}"
    height: "40px"
    padding: "6px 10px"
  table-row-down:
    backgroundColor: "{colors.blaze-wash}"
    textColor: "{colors.blaze}"
  folder-row:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.ink}"
    typography: "{typography.title}"
    height: "40px"
  filter-chip:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.ink}"
    typography: "{typography.label}"
    rounded: "{rounded.sm}"
    padding: "0 9px"
    height: "28px"
  filter-chip-pressed:
    backgroundColor: "{colors.ink}"
    textColor: "{colors.ground}"
  finger-sign:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.ink}"
    padding: "10px 0 10px 12px"
  thread-panel:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.ink}"
    padding: "12px 16px"
  agent-message:
    backgroundColor: "{colors.alpine-wash}"
    textColor: "{colors.ink}"
    padding: "8px 12px"
---

# Design System: Panopticon

## Overview

**Creative North Star: "The Trail Signpost"**

The estate reads like a Swiss hiking signpost (Wanderweg). Every host is a waypoint with a lozenge trail marker in front of it, and every open issue is a finger sign that points right, says where the trouble is, and gives how long it has been there in trail-sign units ("2 h 15 min"). A sign-yellow band carries the wayfinding: where you are and where else you could go. Below it the work happens on granite near-white ground with white work surfaces, hairline ink rules and almost square corners.

The system is dense and calm. A healthy fleet is mostly grey: grey lozenges, grey meters, ink numbers. Colour appears only where something needs a decision, so a red row or a red finger tip is the first thing the eye lands on. Three signal colours each own one meaning and nothing else: blaze red for down and critical, ochre for warning and stale, alpine blue for the triage agent.

The console runs light by day and dark when the operating system asks for it. In dark mode the yellow band stays yellow, one step darker so it does not glare, with the same ink lettering. It refuses the dark wall of neon tiles common to monitoring dashboards and the cream, serif, editorial page this console used before.

**Key Characteristics:**
- Sign-yellow band for wayfinding only, never for a state
- One colour per meaning: blaze for down and critical, ochre for warning and stale, alpine for the agent
- Atkinson Hyperlegible Next for words, Atkinson Hyperlegible Mono for figures and host names
- Flat: hairline rules and tonal steps, no shadows
- Near-square corners (2px) on every rectangle; signs get their shape from clipping, not from radius
- Nothing disappears: snoozed and ignored issues stay on the signpost with a stamp

## Colors

A cool granite neutral scale (hue 250, chroma under 0.015) carrying one yellow band and three narrow signal colours.

### Primary
- **Wanderweg Sign Yellow** (`sign`): the shell bar behind the wordmark, tabs, freshness readout and account menu trigger; the wordmark plate's lettering; text selection highlight at 55 % opacity. In dark mode it becomes `sign-dark` and also draws the keyboard focus ring on the dark ground; inside the yellow band the focus ring is the band's ink in both themes
- **Sign Ink** (`sign-ink`, `sign-ink-2`): lettering on the yellow band. `sign-ink` for the wordmark plate, current tab and its 3px underline, the live dot; `sign-ink-2` for the user name and the "soon" tabs

### Secondary
- **Blaze Red** (`blaze`, `blaze-wash`): down hosts and critical issues. The down row gets the wash as its background and blaze for its host name and seen time; the critical finger sign gets a blaze tip; the critical thread badge is a solid blaze plate; load errors get a blaze border on a blaze wash
- **Ochre** (`ochre`, `ochre-wash`): warning and stale hosts, warning issues, and any meter value at or above its limit (90 %, or 80 °C)

### Tertiary
- **Alpine Blue** (`alpine`, `alpine-wash`): the triage agent and nothing else. The thinking orb, the triage status line in a thread, the agent's messages (alpine wash panel with an alpine "Agent" label), the "Ask the agent" button, and in the SMART panel the newest review column's wash and the review ticks under a trend chart. The one use outside the agent is the thinking orb marking other work in progress

### Neutral
- **Granite Ground** (`ground`): the page behind everything
- **Sheet White** (`surface`): work surfaces: the host table, finger sign faces, the thread panel, outline buttons
- **Sunk Granite** (`sunk`): hover fill on rows, finger faces and buttons
- **Ink** (`ink`): primary text, figures, the selected finger sign's border, the light-mode focus ring
- **Ink 2** (`ink-2`): secondary text, column headers, meta lines, seen times on healthy hosts
- **Ink 3** (`ink-3`): tertiary text, timestamps in a thread, the dash for a missing value, unknown lozenge ring, meter fill below the limit
- **Hairline** (`rule`): dividers between rows and inside panels
- **Strong Hairline** (`rule-strong`): outer borders of tables and panels, finger sign edges, outline button borders, stamps
- **Up Grey** (`up`): the lozenge of a healthy host; deliberately quiet

Every value has a dark-mode counterpart with the `-dark` suffix; the wash tokens in dark mode are their signal colour at 10 % opacity.

### Named Rules
**The Wayfinding Band Rule.** Sign yellow says where you are: the shell bar, the wordmark plate, text selection, and the dark-mode focus ring. It never marks a host state, a severity or an alert.

**The One Colour, One Meaning Rule.** Blaze is down and critical, ochre is warning, stale and over-limit, alpine is the agent. No signal colour is borrowed for emphasis, branding or decoration.

**The Quiet When Healthy Rule.** A host that is up gets a grey lozenge, no state word and ink figures. If the screen is calm, nothing is wrong.

## Typography

**Body Font:** Atkinson Hyperlegible Next Variable (with ui-sans-serif, system-ui)
**Label/Mono Font:** Atkinson Hyperlegible Mono Variable (with ui-monospace)

**Character:** One family in two cuts. Hyperlegible Next carries every word at a single size step; the Mono cut carries every figure, host name, issue reference, clock time and stamp, with tabular numerals so columns align.

### Hierarchy
- **Headline** (700, 1.25rem, letter-spacing -0.01em): section heads on the Status screen ("Fleet", "Issues")
- **Title** (700, inherits 0.9375rem, line-height 1.375): the thread title; the wordmark on its plate is the same weight at 1rem
- **Body** (400, 0.9375rem, line-height 1.45): base text, finger sign titles at 600, thread messages capped at 65ch
- **Body small** (400, 0.875rem): summary line, thread events, empty and error states; tabs on the band
- **Label** (600, 0.75rem): table column headers, state words after a host name, meta lines under a finger sign title
- **Figure** (500, 0.8125rem, mono, tabular): host names and every table value
- **Figure lead** (700, 1rem, mono, tabular): the elapsed time on a finger sign, the one figure that should read first
- **Stamp** (400, 0.6875rem, mono): the "soon" marker on unbuilt tabs and the snoozed, ignored or resolved stamp on a finger sign

### Named Rules
**The Figures In Mono Rule.** Anything you would compare or copy (host names, percentages, temperatures, times, issue references) is set in the Mono cut with tabular numerals. Words are never set in Mono except stamps.

**The Trail Time Rule.** Durations read like trail signs: "now", "12 min", "2 h 15 min", "3 d". Clock times are local "21:04" today and "6 Dec, 21:04" on other days.

## Layout

One centred column up to 90rem wide, padded 16px on phone and 24px from 640px up. Below 1024px the Status screen is a single column with Issues first and the Fleet table second, so the decision comes before the inventory. From 1024px it splits into two columns at 1.45fr and 1fr (about 59 % and 41 %) with a 32px gutter; the Fleet sits left and Issues right. Vertical padding is 24px, 32px from 1024px.

The shell bar is sticky at the top: a 48px row holding the wordmark plate and, at the right, the freshness readout and the account menu. On phone the tabs wrap to their own 40px row that scrolls sideways; from 640px they sit inline in the 48px row.

Density is high. Table rows are 40px with 10px horizontal cell padding (12px at the outer edges) and 6px vertical. Finger signs stack 8px apart. Panels pad 12px by 16px. On phone the Temp and Seen columns are hidden and their information moves under the host name.

## Elevation & Depth

There are no shadows. Depth comes from three tonal steps (sunk, ground, surface) and two hairline weights: `rule` inside a panel, `rule-strong` around it. Selection is shown by line weight: a selected finger sign doubles its border from 1px to 2px and turns it ink. The only `box-shadow` values in the build are inset 1.5px rings that draw the outline of the unknown lozenge and the idle orb; they are strokes, not elevation.

### Named Rules
**The Flat Sheet Rule.** Surfaces sit flat on the ground and are separated by hairlines. Hover darkens a surface to `sunk`; nothing lifts.

**The Selection Edge Rule.** A 3px ink left edge on a row's first cell means one thing: this row is the one open or selected (the open rule, the selected maintenance window, the marked disk and SMART rows in Storage). It is a selection marker, never decoration. Panels, strips and state rows do not take a coloured side stripe; their tone goes on the full border or the wash.

## Shapes

Every rectangle has a 2px radius (`--radius: 0.125rem`), close enough to square to read as a printed sign. The sign shapes come from clipping: the finger sign is a rectangle clipped to a pointed right end (a 1.1rem point), its border drawn by a 1px (2px when selected) edge layer under the clipped face. Its tip carries a horizontal trail blaze: white, band colour, white, in thirds. The host state marker is a square rotated 45 degrees into a lozenge (8px, 9.6px when down). The thinking orb and the live dot are the only circles.

### Named Rules
**The Clip, Don't Round Rule.** Signs get their silhouette from `clip-path` on an inner face; the focusable button around them stays rectangular so its focus ring is never clipped.

## Components

### Buttons
Squared, plain and quiet; a decision is a small labelled button with a line icon.
- **Shape:** near-square corners (2px)
- **Outline (Snooze, Unsnooze, Ignore):** sheet white with a strong hairline border, ink label at 600, 32px high, 12px side padding, 16px Lucide line icon before the label
- **Hover / Focus:** border turns ink and fill turns sunk over 150ms; keyboard focus is a 2px ring 2px outside the button, ink by day, sign yellow by night, band ink inside the shell
- **Agent:** solid alpine with a white label, reserved for asking the agent: "Ask the agent" on an issue, "Review now" on a drive. Disabled at 50 % opacity while agent triage is not built, with a note beside it saying so
- **Disabled:** 50 % opacity, no pointer events

### Badges
- **Critical:** solid blaze plate, white mono issue reference ("L42")
- **Warning:** ochre border and ochre mono text on the surface
- Badges carry the issue reference only; the severity is the colour

### Host table
- **Container:** sheet white, strong hairline border, no radius beyond 2px
- **Header:** 0.75rem labels in ink 2, bottom-aligned, strong hairline below
- **Rows:** 40px, hairline between, sunk at 70 % on hover. A down host's whole row takes the blaze wash and its name and seen time go blaze and bold
- **Order:** down first, then stale and warning, then unknown, then up
- **Values:** right-aligned Mono figures, each percentage with a meter under it: a 2px by 36px track at 16 % ink, filled ink 3 below the limit and ochre at or above it, with the figure turning bold ochre too. A missing value is an ink 3 dash

### Lozenge (state marker)
A rotated square in front of each host. Up: `up` grey. Down: blaze and one size larger. Stale and warning: ochre. Unknown: an empty ink 3 outline. The logo mark grows out of the lozenge (see Logo).

### Finger sign (signature component)
One open issue, pointing right. Inside the face, left to right: the thinking orb (18px), the title (600) over a meta line (Mono issue reference, severity word in its colour, opened time, "N folded in"), the elapsed time as the lead figure (left empty when the opened time is not RFC3339, as in demo data), and the 3.25rem tip carrying the severity blaze. Critical tips are blaze, warning tips are ochre. A snoozed or ignored sign stays in the list: its tip is hatched at 135 degrees and drops to 55 % opacity, and a Mono stamp under the title says "snoozed until 18:00", "ignored" or "resolved". Hover fills the face sunk over 150ms on `cubic-bezier(0.16, 1, 0.3, 1)`.

### Thread panel
Sheet white, strong hairline border. Header (12px by 16px, hairline below): a 24px orb, the title, the root host in Mono, folded-in children, opened time with its age, the triage status in alpine, and the severity badge at the right. Events are a two-column list: Mono clock time in ink 3, then the speaker ("Core", "Me") in 600 ink and the text; core lines are ink 2. Agent messages sit in an alpine wash panel with an alpine "Agent" label. The decision row sits below a hairline: outline buttons left, the agent button right.

### Thinking orb
The agent's triage state as a small round sign. Idle: an empty ink 3 ring with a small dot. Thinking: an alpine arc sweeping the ring every 1.4s while the alpine core breathes between 70 % and 105 % scale. Answered: a solid alpine disc with a white centre. Failed: a blaze disc with a white bar, the no-entry sign. Under reduced motion the sweep and breath stop.

**The Orb Marks The Agent Rule.** Every state where something is being worked on for the user gets the thinking orb beside it: agent reviews and triage, rule tests, SMART test runs, saves, and any later task of that kind. It is thinking while the work waits or runs. For agent work it is also answered once done, failed when it failed and idle when nothing was asked. A button that starts such work sits next to an orb that turns to thinking the moment it is pressed. Plain page loading is not work of this kind and keeps the grey skeleton bars. No spinner, progress bar or other loader stands in for the orb.

### SMART panel
A drive's story read across time: the latest verdict, its counters over 30 days, the agent's reasoning, then the signals down the side with the reviews across the top. In Storage it is the drive's block under its row, a "SMART tests" heading on sunk at 40 % strength, with 16px between parts

- **Header:** a 20px orb, "Agent review" in 700, the verdict (chip, "healthy" in ink 2, or the review's state), then "was <verdict> on <day>" in ink 2 when the finished review before said something else. Under it a meta line in label type: confidence, array risk in 600 ochre when there is any, what triggered the review, the time in Mono followed by its age in trail units in ink 3 ("6 d ago"), and the cost. At the right, the orb (18px) and "Review now" as the agent button, thinking while the request is in flight or a review waits to run
- **Newer review:** a review waiting, deferred or failed after the latest verdict gets its own line above the header with a 14px orb, so it never hides that verdict. With no review at all, an idle orb and "No review yet" stand beside "Review now"
- **Trend charts:** "Readings, last 30 days" with a review and test tick legend, then temperature, health score, pending sectors and reallocated sectors (see Trend chart under Dashboard figures), two across and four across from 48rem of panel width. A counter with no stored points has no chart
- **Agent panel:** alpine wash, "Agent" in 700 alpine, the summary (0.875rem, at most 80ch) and "Next steps" as a numbered list with Mono ink 3 numbers, in two columns from 48rem of its own width
- **Signal matrix:** a hairline table on sheet white: the signal (22 % of the width, SMART field names in Mono and breaking after "_" or "/", phrases in 600), up to four review columns oldest to newest, each headed by a 14px orb, date and verdict, then the newest finished review's full evidence in ink 2 under "Reading on <day>". The newest finished review's column is washed alpine. A cell holds the short value, its full evidence on hover, Mono when it starts with a figure, ink 3 when unchanged, and an en dash when there is nothing to show
- **Changed cells:** 600 ink with a 7px ink lozenge before the value, explained by a line under the table. Rows are split into "Decides the verdict" and "Other readings" when the weights differ, and changed rows come first in each group
- **Narrow matrix:** below 42rem of container width the header and review columns go, rows stack as signal over reading, and a changed signal keeps the lozenge before its name and says "was <value> on <day>" in 600 under the reading
- **Tests:** a table of Finished, Test (type and result, "judged by the latest review" on that row) and Took, newest 12. Under it, where the host can run tests, the test type select and "Test now" in outline with a 32px height, and a 16px thinking orb while the request is in flight
- **Earlier reviews:** a hairline list, each with a 14px orb, Mono time, verdict, trigger and summary. From 56rem of panel width Tests sits left (1fr) and Earlier reviews right (1.45fr)
- **Disk removed:** closes the Storage block, with its own flow
- **Issue page:** the panel under a "SMART" heading shows the header, the agent panel and a matrix of the latest review against the one before, then "Test the review judged" (or "Last test") as one line with the test controls, and a link to the drive in Storage. It has no trend charts, test table or earlier reviews
- **Viewers:** "Review now" and the test controls are absent for a user who cannot write

### Navigation
The yellow band holds the wordmark on an ink plate, then the tabs. The current tab is ink at 700 with a 3px ink underline flush with the band's bottom. Unbuilt tabs are in `sign-ink-2` with a Mono "soon" after the name, `aria-disabled`, and no link. The freshness readout is a small ink dot and "Updated 3 s ago" in `sign-ink-2` while the event stream is up (the dot ticks once per update; on phone only the figure, "3 s", in Mono), a hollow ring and "Reconnecting" in full ink while it is down, and after 30 s "Offline for 2 min" in bold with a strip under the band: surface, a hatched top edge like a snoozed sign, "Showing figures from 21:14", and "Retry now". No signal colour: the estate is not down, the browser's link to it is. The content below dims to 75 % while offline. The user name opens the account menu (shadcn DropdownMenu, flat sheet, no shadow): who is signed in and how, Settings, About this Panopticon, the version in Mono with its build time, Copy version, and Sign out.

### Sign-in page and accounts
- **Sign-in page:** served by Go, outside the React app, with the same tokens inlined (ground, sheet white, ink, hairlines, sign yellow band, blaze, ochre). A 48px yellow band with the wordmark plate, then one centred sheet 24rem wide (strong hairline, 2px radius, 20px by 16px padding) holding an h1 at 1.25rem 700, labels above 40px fields, and a full-width ink button of 40px. The provider button is the same size, outlined when a form sits above it, with an "or" line between. A failure is one blaze line on blaze wash; an unencrypted connection gets an ochre note. No new colour, no shadow, no script
- **Users list:** the host table pattern at 40px rows: Username in Mono, then Role, Source, Last sign-in and State. A disabled user is the word "Disabled" in ink 2, a locked one "Locked until 14:20" in ochre (an over-limit state), never blaze. An environment user has no menu and says "Change it in the environment". The row menu is a flat dropdown; destructive items confirm in place with the username in the button text. On a phone each user is a two-line row with a 44px menu button. A password shown once sits in a sunk panel with a Copy button and the line that it is not shown again
- **Test result line:** under "Test sign-in", one line in ink for a pass and ochre for a refusal (not allowed, would be a viewer, tested by another account), because a refused switch is a limit and not a failure of the estate

### Lists, folders and filters
Checks and Rules share one list system: a header, the filter bar, the saved views, the attention strip, then the outline table. Each screen keeps its own item rows; the folders, filters and strip are the same on both

- **Header:** the title (1.25rem 700) and the counts in ink 2 with each figure in 600 ("28 rules, 25 on, 3 firing, 1 muted"), the down or firing figure in blaze when it is not zero. A writer gets New folder and New check or New rule at the right as 32px outline buttons with a plus. A viewer gets neither
- **Outline table:** the host table frame (sheet white, strong hairline, 40px rows) as a `treegrid`. Folder rows and item rows indent 24px per level from the 12px cell edge (12, 36, 60px). Items not in any folder sit under "Not in a folder", always the last group. With no folders at all the list is flat. Rows of a folder just opened grow in over 150ms on `cubic-bezier(0.16, 1, 0.3, 1)`; nothing moves under reduced motion
- **Folder rows:** a 16px Lucide chevron in ink 2 (right when closed, down when open), the name in 700, the folder menu, and at the right in Mono the rollup word of the worst state and the total: "1 down · 3", "2 firing · 3", "all up · 1", "3 off · 23". The word takes the tone of that state, bold blaze for down and firing, bold ochre for unknown and muted, ink 2 for paused and overridden and for the quiet word. An empty folder reads "empty" in ink 3 instead of a total, and open it shows one "Empty folder" row in ink 3. "Not in a folder" is 600 in ink 2, never 700. On a phone a long name wraps to two lines and then clips; the rollup never wraps. Folders holding a down, unknown, firing or muted item open on their own
- **Tree by:** the segmented filter at the right of the bar, after a 600 ink 2 "Tree by" label: Folder, Node and Type on Checks; Folder, Watches and Severity on Rules. Node, Type, Watches and Severity group rows are folder rows without a menu, ordered by name
- **Attention strip:** a sheet white panel above the table listing every item that needs attention (down and unknown checks; firing, muted and overridden rules), wherever it is filed, so a closed folder hides nothing. A 700 "Needs attention" heading with its Mono count, then one row per item: the item as in the tree with its lozenge, the folder path in ink 3 ("Infrastructure › Remote access", or "Not in a folder"), and at the right the time in Mono 600 ink ("for 18 min", "muted until 18:00", "for 3 h 1 min · 1 override"). The whole panel has one 1px border in the tone of its worst item: blaze, ochre, or `rule-strong` when only overrides are left. Rows of blaze items take the blaze wash. On a phone a row is two lines, the item and the time above, the path (with the rule's item key in Mono, then the rest of the time) under it. With nothing to show the strip stays as one quiet line, "Nothing needs attention" in ink 2 inside a strong hairline
- **Search:** a 32px field, 300px wide from sm, placeholder naming what it searches ("Search name, target, node or folder"). Escape clears it
- **Filter chips:** 28px, 2px corners, `rule-strong` border on sheet white, label type (0.75rem 600) in ink. Hover turns the border ink and fills sunk; pressed is filled ink with a ground label (`aria-pressed`). Chips come in two families with 4px between chips: state and origin on Checks (Down, Unknown, Up, Paused; Map, Config), status and severity on Rules (Firing, Muted, Off, Has overrides; Critical, Warning). From sm a 1px `rule-strong` divider with 8px either side separates the families; on a phone there is only the gap. Chips carry no signal colour, because a filter is not an estate state
- **Pickers:** chip-styled triggers with a 14px chevron (Node and Type on Checks, Watches on Rules, then Folder on both) opening a flat dropdown of radio items with "Any" first. Folder options indent 1rem per level. A set picker is pressed and reads "Node: orion" or "Folder: Lab", truncated at 14rem with the full value in the menu
- **Saved views:** a 600 ink 2 "Views" label, then one chip per view with its name and its count in Mono 400 ("Needs attention 4", "All 28", "Muted 1"). The built-in views (Needs attention, All, Paused or Muted) come first. The current view is pressed, filled ink. A saved view has a joined 28px remove button with a 14px X. "Save this view" is the last chip, in ink 2; it opens a 32px name field with Save and Cancel, and a 16px thinking orb sits after the row while the view is saved. A failed save is one blaze 600 line under the row
- **Bulk bar:** while items are ticked, a 40px sheet white bar with a strong hairline sits between the strip and the table: "3 selected" in 600, "Move to folder" as the filled button and "Clear selection" as a ghost button
- **Checkbox:** a drawn 16px square, 2px corners, 1px `rule-strong` border and no fill; ticked it fills ink with a 3px-stroke Lucide check in the ground colour. Focus is the 2px ring 2px outside. The checkbox column is 40px and exists only for a writer in the Folder tree; a viewer sees no checkboxes
- **Folder menu:** a 28px ghost "..." after the folder name opens a flat dropdown with line icons: Rename, New folder inside (absent at the deepest level), Move, Delete. Rename and New folder inside open a 28px name field with Save and Cancel on the folder row; the top-level New folder button turns into the same field
- **Delete confirm:** a dialog titled "Delete folder" with one sentence that says where the contents go ("Its folders move to the top level and its items to Not in a folder.") and that a folder of the same name there merges with it. Delete is the filled button, Cancel the ghost button and focused first
- **Move dialog:** the folder tree as a list of 40px targets indented 24px per level, each name in 600 with its item count in Mono at the right, then "Not in a folder" (or "Top level" when a folder moves). The picked target fills ink with a ground label; a folder that cannot take the move goes ink 3 with the reason beside it. Under a hairline, a field and an outline Create button make a new folder inside the picked one ("New folder inside Lab"); at the deepest level the field is off and an ink 3 line says folders nest so far and no further. Move is the filled button in the footer
- **Drag and drop:** in the Folder tree a writer drags item rows and folder rows onto a folder row or onto Not in a folder. Dragging a ticked item moves every ticked item. The row under the pointer that can take the drop gets a 2px ink outline inset by 2px; no other row reacts
- **Writes in flight:** a 16px thinking orb sits on the folder row or the item's first cell while a move, rename, create or delete runs, beside Move or Create in the move dialog, beside Delete in the confirm, and after the views row while a view saves. Loading the lists keeps the grey skeleton bars
- **Filtered to nothing:** one row in the table, "No check matches these filters" in ink 2 with a "Clear filters" outline button, which keeps the Tree by choice
- **Phone:** the search comes first with a Filters outline button beside it; the chips and pickers sit behind Filters, which shows how many are set in Mono ("Filters 2"). Tree by takes the next line. The views are one line that scrolls sideways with no scrollbar, its right edge fading out over 2rem; it wraps only while a view name is typed. New folder and the New item button stay on the title line, compact, and the counts take the line below. Checks rows keep only the name; Rules rows keep the rule and On

### Rules list, editor and switch
- **Rules list:** item rows in the outline table (see Lists, folders and filters), with the columns Rule, Raises when, Clears when, Severity, Matches and On, and an actions cell for a writer. Within a group rows are ordered on first, critical before warning, then by name. The first cell holds the state lozenge (blaze firing, ochre muted, `up` grey otherwise, a faded ink 3 lozenge when off), the name in 600 over what the rule watches in words with the item key, node and kinds in Mono ("memory_used on every node"), then 0.75rem ink 2 lines for overrides ("1 node with its own limits") and an active mute ("Muted until 18:00"). Raise and clear read "> 90 for 10 min": the level in Mono 600, "for" in ink 3, the duration in Mono ink 2; availability rules say "down" and "up" in words. The severity is a coloured word in 600 (blaze critical, ochre warning). Matches is a Mono 600 count with "hosts" or "items", the count in ink 3 at 0 and an en dash while unknown. On holds the switch, with a 16px orb before it while the change saves; a viewer reads "on" or "off". The actions cell holds an icon-only Mute (a bell, 32px outline) and the "..." row menu with Move to folder. A firing rule's row takes the blaze wash and its name goes bold blaze. The open rule fills sunk and has a 3px ink edge on its first cell. A switched-off rule goes ink 3 and its name drops to 400
- **Rules list on a phone:** only Rule and On. The watch sentence is clamped to one line, raise and clear follow on one line ("down for 2 min, up for 1 min"), then the severity word and the match count. Mute moves into the row menu ("Mute until..." or "Change or end mute"), so the last cell holds only the switch and "..." on one line
- **Editor panel:** sheet white with a strong hairline, the thread panel's header and footer. Labels sit above square 36px fields; a server message for a field is blaze text under it and the field takes a blaze border. Delete asks inside the footer ("Delete X? This cannot be undone.") before it acts
- **Switch:** a square track with a square knob, ink when on and a hairline when off. It is neither yellow nor a signal colour, because on and off are not estate states
- **Hysteresis gauge:** an inline SVG on a vertical scale (0 to 100 when every level and value fits, otherwise a rounded range). The raise level is a 2.5px line in the severity colour, the clear level an ink line, an optional worse level a dashed ink 2 line, and the band between raise and clear is hatched at 135 degrees like a snoozed tip, bracketed and labelled "hysteresis" in a label column to the right. Each matched item is a short tick with its value; ticks past the raise level take the severity colour. Where levels cannot be drawn (availability, true/false, == conditions) a sentence in a hairline panel says why

### Map
- **Node sign:** a sheet white plate (200 by 56px, 2px radius, strong hairline). At its left a 30px post behind a hairline carries the kind as a 16px Lucide line glyph: site a mountain, host a server, vm stacked layers, container a box, service a cog, device a chip, network a branching network. Then the state lozenge and the name in Mono, over a label line with the kind word and the state word (blaze down, ochre stale, ink 2 unknown; none for up), and "folded into #12" when its failure is folded. The kind is never told by colour
- **States on the map:** as in the host table. A down node takes the blaze wash and a blaze edge and its name goes blaze and bold; the others stay on sheet white. Selection turns the edge ink and doubles it
- **Open issues:** a square Mono count plate at the right edge of the sign. Solid blaze when the node is down, ochre outline otherwise
- **Paused plate:** a held node, or one whose issues are all snoozed, keeps its state colour but its count plate drops to 55 % strength and takes two rows, the count with a pause glyph and then the end in trail form ("until Sun"), so the name is not cut; signs get no hatch
- **Links:** drawn from the dependant up to what it depends on, with an arrowhead at the parent. The line pattern names the type: runs on solid, powered by dash-dot, network via dotted, fed by dashed, watched by sparse dots. The weight says whether a failure passes: 2px ink 2 with a solid arrowhead when it does, 1px ink 3 with an open arrowhead when it does not. A selected link is 3px ink
- **Handles:** small square posts at the top and bottom of a sign, shown on hover, focus, selection and while connecting, always on touch screens
- **Legend:** a sheet white plate with a strong hairline, floating at the bottom left beside the zoom column. It starts folded to a "Legend" button and opens to the states with their lozenges, the kinds with their glyphs, the link types with their line samples, the two weights and a line on dragging and zooming
- **Canvas:** the whole area under the header, edge to edge, on ground, with no frame, grid or dots; the page itself never scrolls (as in a node editor such as n8n). Everything else floats over it as sheet white plates with a strong hairline: the title with the counts at the top left, the actions at the top right, the zoom column (32px outline buttons) and the legend at the bottom left. The view is fitted with room left for those plates. The editor panel floats at the right edge under the actions, 25rem wide and scrolling on its own; below 1024px it is a sheet over the bottom 60% of the canvas
- **Panels:** the rules editor panel pattern: header with the name, a state line and a Mono id line; labels above fields; server messages under the field they name; delete asks in the footer. A reported node's name field is read-only on sunk with "Set by <source>" under it

### Issues list, issue page and segmented filter
- **Issues list:** the host table pattern. Columns: severity as a coloured word (blaze critical, ochre warning), the issue title as an underlined link with its Mono issue reference, the node in Mono, how long it was open (opened to resolved, or to now) and a state stamp. A line under the title holds the root when it differs from the node and "N folded in". Ordered open critical, open warning, snoozed, then ignored and resolved by recency. Ignored and resolved rows go ink 2. On phone Node, Open for and State move under the title
- **Segmented filter:** two squared buttons sharing a border, the chosen one filled ink with a surface label (`aria-pressed`). It switches the list between open and snoozed (default) and all. Neither side takes a colour, because a filter is not an estate state
- **Issue page:** from 1024px the thread panel sits left (1.45fr) and the side panels right (1fr): Actions, Folded in, Deliveries, Vault note; on phone they stack under the thread. On an issue of a disk item the evidence panels sit in the left column under the thread panel, SMART first and Storage after it, so the verdict is above the fold; on phone they follow the thread, after Actions. The thread panel header is the Status screen's: orb, title as the page heading, then a label and value list (severity, state stamp, node, root cause, opened with age, resolved, snoozed until) and the severity badge. Node and folded names link to their map node when the map has one. Events show the Mono clock time, the speaker in 600 and the event kind as a hairline stamp; agent notes keep the alpine wash panel. The footer holds the decisions: Unsnooze or Stop ignoring, Ignore, the four snooze presets and a datetime field for a custom time, with "Ask the agent" disabled on the right
- **Side panels:** the thread panel's hairline frame with a 700 heading and a hairline below. Deliveries list one row per channel with the worst state as a word (blaze failed, ochre pending, ink 2 sent), the counts in Mono and the last error. Empty panels say in one sentence why they are empty
- **Status screen:** a finger sign is a link to its issue page; Status carries no thread panel. "All issues" sits at the right of the Issues heading

### Dashboard figures
- **Sparkline:** 60 by 18 beside a table figure, a 1.25px ink 3 line on a scale around the data (at least 12 units tall), the newest value as a 3px square; ochre when that value is at or over the limit. Decorative: the figure carries the value
- **Gauge:** a 240 degree dial open at the bottom, a 7px arc on the meter track; ink 3 below the warning level, ochre at or past it, blaze at or past the critical level, and the Mono figure in the middle takes the same colour. Each level is a short tick across the rim, ink for warning, blaze for critical. The caption sits under the dial in label type
- **Time series:** one value axis, never two. Lines are told apart by weight, grey step and dash, never by hue, because the hues carry states: the chosen line is 2.25px ink, the others 1.5px ink 2 or 1.25px ink 3 solid, dashed, dotted or dash-dot, each keeping its style by its place in the node list. Every line is named at its end in 10px Mono with its value (a legend above the plot when narrow). The grid is a hairline at three values, axes in 10px Mono ink 3. A limit is a dashed ochre line labelled "limit 90", with 4px ochre squares on the points at or over it. The crosshair is a 1px ink line with a sheet white tip listing every line's value, ochre and bold at or over the limit
- **Trend chart:** one counter over 30 days in a sheet white box with a strong hairline, the label in label type and the newest value in bold Mono (0.9375rem) at the right. A 40px plot with a 1.5px ink line on a scale at least 12 units tall; a flat run is one crisp segment. When the newest value is at its limit the figure and line turn ochre; when a point at its limit falls in range, a dashed ochre limit line and 4px ochre squares on those points appear. Under the plot a hairline axis carries 1px by 6px ticks, alpine for reviews, ink 3 for tests and blaze for failed tests, over a Mono ink 3 line with the first day, the range ("flat at", "not enough history", or the limit in ochre) and the last day. When the charts fail to load, one ink 2 sentence names the error and says they retry; with no stored history, one sentence says there is no trend to draw
- **Mini map:** compact map signs (sheet white, strong hairline, lozenge and Mono name, the count plate of the map) on the card's plate; links as on the map, 1.6px ink 2 when a failure passes, 1px ink 3 when it does not. Dimmed signs keep an opaque face and fade only their edge and contents

### Empty, loading and error states
Loading shows 0.6rem hairline-coloured skeleton bars in place of rows and finger signs; on Checks and Rules three bars sit in a sheet white panel with a strong hairline in place of the strip and table. Empty states are a sheet white panel with a 600 statement and one ink 2 sentence that says why it is empty ("No rules yet" with what a rule does). Load errors are a blaze bordered panel on blaze wash with a 600 blaze line naming what failed ("Could not load checks") and an ink 2 sentence with the error and how often the page retries: every 10 s on Checks, every 30 s elsewhere. When only the folders fail, the list still shows and one ink 2 line under the filter bar says the folders could not be loaded and when the page retries. A filter that leaves nothing shows one ink 2 line with "Clear filters" inside the table. A failed write is one 600 blaze line where it was asked: under the views row, in the dialog footer, in the mute popover, or above the list. An ended session shows a sheet white panel with a "Sign in again" link.

## Logo

**The Watching Lozenge.** The mark is the trail lozenge drawn wide as an eye: a rhombus with 30 degree edges, outlined, with a small square pupil set on its point, and three short square-ended rays leaving its upper edges (one straight up from the top vertex, one along the normal of each upper edge), set off from the outline by a gap a little under one stroke width. The eye watches the estate and reports out of it. Flat, one colour, square-ended rays, no gradients, shadows or glow; never placed in a triangle and never given rays below the eye.

- **Masters:** `assets/logo/` holds the symbol, a one-colour version, a reversed version thinned by one stroke unit for light-on-dark, a small-size cut (heavier strokes, wider gaps) for 32 px and below, the lockup with the wordmark outlined from Atkinson Hyperlegible Next 700, the app icon, the favicon and PNG exports. Usage rules are in `assets/logo/README.md`
- **Colour:** one ink at a time. Sign ink `#151107` on sign yellow `#fcca21` or light grounds; sign yellow on the ink plate. The mark is never blaze, ochre or alpine, because those colours carry states
- **Header:** the small cut sits on the ink plate before the name, in sign yellow, 18px high with an 8px gap, as `PanopticonMark` (`web/src/components/panopticon-mark.tsx`). It takes `currentColor`
- **Favicon and app icon:** sign ink on a sign-yellow tile, the same pairing as the shell band. The favicon uses the small cut on a 32 grid, with a pixel-grid redraw for the 16 px frame of `favicon.ico`; the app icon keeps the symbol inside the central 62.5 % for maskable crops
- **Clear space:** one ray length on every side. **Minimum size:** the regular symbol at 32 px wide, the small cut down to 16 px, the lockup at 120 px wide

## Do's and Don'ts

### Do:
- **Do** keep sign yellow to the shell band, the wordmark plate, text selection and the dark-mode focus ring
- **Do** give every signal colour exactly one meaning: blaze for down and critical, ochre for warning, stale and over-limit, alpine for the agent
- **Do** set host names, values, times and issue references in Atkinson Hyperlegible Mono with tabular numerals
- **Do** write durations in trail-sign units ("12 min", "2 h 15 min", "3 d")
- **Do** sort by attention: down, then stale and warning, then unknown, then up
- **Do** keep snoozed and ignored issues on the signpost with a stamp and a hatched tip
- **Do** shape signs with `clip-path` on an inner face and keep the focusable element rectangular
- **Do** show unbuilt sections as unbuilt ("soon", "not built yet") rather than filling them
- **Do** stop every looping animation under `prefers-reduced-motion`

### Don't:
- **Don't** use sign yellow for a state, a severity, a badge or a highlight inside the work area
- **Don't** use alpine blue for links, primary actions or anything that is not the triage agent; the thinking orb on other work in progress is the one exception
- **Don't** add shadows or lift surfaces on hover; darken to `sunk` instead
- **Don't** put a side stripe on a panel, strip or card to show its tone; the 3px ink left edge is kept for the selected row only
- **Don't** round corners beyond 2px (4px at most for `lg`); the orb and the live dot are the only circles
- **Don't** colour a healthy host or add a state word to it
- **Don't** set prose or labels in the Mono cut
