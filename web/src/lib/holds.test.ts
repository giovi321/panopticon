process.env.TZ = "Europe/Zurich"
import { describe, expect, it } from "vitest"
import { HOLD_QUICK, latestPerChannel, nodeIssues, pausedUntil, trailUntil } from "./holds"
import type { Delivery, Issue } from "./issues"
import type { MapNode } from "./map"

const NOW = new Date(2026, 11, 10, 9, 0, 0, 0) // 10 Dec 2026 09:00 local

const node = (o: Partial<MapNode>): MapNode => ({ id: "n", issues: 0, ...o }) as MapNode

const prob = (id: number, o: Partial<Issue>): Issue => ({
  id,
  title: `p${id}`,
  severity: "warning",
  root: "h",
  children: null,
  opened: "2026-12-08T08:00:00Z",
  triage: "idle",
  ref: `L${id}`,
  events: [],
  node: "n",
  state: "open",
  ...o,
})

describe("trailUntil", () => {
  it("shows the time on the same day", () => {
    expect(trailUntil(new Date(2026, 11, 10, 14, 30), NOW)).toBe("until 14:30")
  })
  it("shows the weekday within the next 6 days", () => {
    expect(trailUntil(new Date(2026, 11, 13, 8, 0), NOW)).toMatch(/^until [A-Z][a-z]{2}$/)
  })
  it("shows day and month later", () => {
    expect(trailUntil(new Date(2026, 11, 20, 8, 0), NOW)).toMatch(/^until 20 Dec$/)
  })
})

describe("HOLD_QUICK", () => {
  const q = (id: string) => HOLD_QUICK.find((x) => x.id === id)!
  it("lists 1d, 3d, 1w", () => {
    expect(HOLD_QUICK.map((x) => [x.id, x.label])).toEqual([
      ["1d", "1 day"],
      ["3d", "3 days"],
      ["1w", "1 week"],
    ])
  })
  it("keeps the wall clock across the spring change", () => {
    expect(q("1d").until(new Date(2026, 2, 28, 21, 30))).toEqual(new Date(2026, 2, 29, 21, 30))
    expect(q("3d").until(new Date(2026, 2, 27, 21, 30))).toEqual(new Date(2026, 2, 30, 21, 30))
  })
  it("keeps the wall clock across the autumn change", () => {
    expect(q("1w").until(new Date(2026, 9, 20, 9, 0))).toEqual(new Date(2026, 9, 27, 9, 0))
  })
})

describe("pausedUntil", () => {
  it("is null for an unheld node with open issues", () => {
    expect(pausedUntil(node({ issues: 2 }), NOW)).toBeNull()
  })
  it("is the hold end for a held node", () => {
    expect(pausedUntil(node({ heldUntil: "2026-12-12T09:00:00Z" }), NOW)).toEqual(new Date("2026-12-12T09:00:00Z"))
  })
  it("is the snooze end for a node with snoozed issues", () => {
    expect(pausedUntil(node({ issues: 2, snoozedUntil: "2026-12-11T09:00:00Z" }), NOW)).toEqual(new Date("2026-12-11T09:00:00Z"))
  })
  it("ignores a snooze when the node has no issues", () => {
    expect(pausedUntil(node({ issues: 0, snoozedUntil: "2026-12-11T09:00:00Z" }), NOW)).toBeNull()
  })
  it("takes the later of hold and snooze", () => {
    const n = node({ issues: 1, heldUntil: "2026-12-12T09:00:00Z", snoozedUntil: "2026-12-11T09:00:00Z" })
    expect(pausedUntil(n, NOW)).toEqual(new Date("2026-12-12T09:00:00Z"))
  })
  it("is null when the hold is in the past", () => {
    expect(pausedUntil(node({ heldUntil: "2026-12-09T09:00:00Z" }), NOW)).toBeNull()
  })
})

describe("latestPerChannel", () => {
  const d = (id: number, channel: string, created: string): Delivery => ({ id, eventId: 1, channel, kind: "k", status: "sent", attempts: null, created })
  it("keeps the newest per channel, newest first", () => {
    const out = latestPerChannel([d(1, "a", "2026-12-08T08:00:00Z"), d(2, "a", "2026-12-08T09:00:00Z"), d(3, "b", "2026-12-08T10:00:00Z"), d(4, "b", "2026-12-08T07:00:00Z")])
    expect(out.map((x) => x.id)).toEqual([3, 2])
  })
})

describe("nodeIssues", () => {
  it("filters by node, drops resolved and ignored, orders by attention", () => {
    const all = [
      prob(1, { state: "snoozed", snoozedUntil: "2026-12-12T00:00:00Z" }),
      prob(2, { state: "resolved" }),
      prob(3, { severity: "warning" }),
      prob(4, { severity: "critical", opened: "2026-12-08T07:00:00Z" }),
      prob(5, { state: "ignored" }),
      prob(6, { node: "other", severity: "critical" }),
      prob(7, { severity: "critical", opened: "2026-12-09T07:00:00Z" }),
    ]
    expect(nodeIssues(all, "n").map((p) => p.id)).toEqual([7, 4, 3, 1])
  })
})
