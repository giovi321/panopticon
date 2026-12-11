import { describe, expect, it } from "vitest"
import { fmt, linePath, niceCeil, refreshEvery, seriesURL, slowDelay, sparkRange, stats, timeTicks, yScale, type Series } from "@/lib/series"

const ser = (vs: (number | null)[]): Series => ({
  item: "n/k",
  node: "n",
  key: "k",
  source: "own",
  points: vs.map((v, i) => ({ t: new Date(Date.UTC(2026, 11, 8, 10, i)).toISOString(), v, min: v ?? undefined, max: v ?? undefined })),
})

describe("chart scaling", () => {
  it("scales a percentage to its data, not to 0 to 100", () => {
    expect(yScale([5, 12, 25], "%")).toEqual({ lo: 0, hi: 30, ticks: [0, 10, 20, 30] })
  })
  it("keeps a percentage that spans the range on 0 to 100 and never past it", () => {
    expect(yScale([3, 50, 96], "%")).toEqual({ lo: 0, hi: 100, ticks: [0, 25, 50, 75, 100] })
    expect(yScale([60, 99.5], "%").hi).toBe(100)
  })
  it("starts at 0 for a flat line, and above 0 when 0 would squash the data", () => {
    expect(yScale([20, 20], "%").lo).toBe(0)
    const s = yScale([40, 42, 45])
    expect(s.lo).toBe(38)
    expect(s.hi).toBe(46)
    expect(yScale([38, 45, 52], "°C")).toEqual({ lo: 35, hi: 55, ticks: [35, 40, 45, 50, 55] })
  })
  it("leaves headroom above the highest value and ignores nothing else", () => {
    expect(yScale([12, 47], "°C")).toEqual({ lo: 0, hi: 60, ticks: [0, 20, 40, 60] })
    expect(yScale([150], "%").hi).toBeGreaterThan(150)
  })
  it("goes below zero only for negative values", () => {
    const s = yScale([-3, 8])
    expect(s.lo).toBe(-5)
    expect(s.hi).toBeGreaterThan(8)
  })
  it("draws an empty chart on 0 to 1", () => {
    expect(yScale([])).toEqual({ lo: 0, hi: 1, ticks: [0, 0.25, 0.5, 0.75, 1] })
  })
  it("scales small fractions without float noise", () => {
    expect(yScale([0.01, 0.04])).toEqual({ lo: 0, hi: 0.05, ticks: [0, 0.01, 0.02, 0.03, 0.04, 0.05] })
  })
  it("takes the card's fixed bounds as they are", () => {
    expect(yScale([5, 25], "%", { min: 0, max: 100 })).toEqual({ lo: 0, hi: 100, ticks: [0, 25, 50, 75, 100] })
    expect(yScale([5, 25], "%", { min: null, max: 50 })).toMatchObject({ lo: 0, hi: 50 })
    expect(yScale([5, 25], undefined, { min: 2, max: null })).toMatchObject({ lo: 2 })
    // A fixed range of 5 to 105 on a percentage is the card's choice.
    expect(yScale([5, 25], "%", { min: 5, max: 105 })).toMatchObject({ lo: 5, hi: 105 })
  })
  it("ignores a fixed range whose minimum is not below its maximum", () => {
    expect(yScale([5, 25], "%", { min: 50, max: 10 })).toEqual(yScale([5, 25], "%"))
  })
  it("rounds to 1, 2, 2.5, 5 steps", () => {
    expect([0.7, 1, 1.3, 2.2, 4, 7, 12, 260].map(niceCeil)).toEqual([1, 1, 2, 2.5, 5, 10, 20, 500])
  })
  it("gives a sparkline at least 12 units of height", () => {
    expect(sparkRange([40, 41])).toEqual([34.5, 46.5])
    expect(sparkRange([10, 60])).toEqual([10, 60])
  })
})

describe("lines", () => {
  it("breaks the line at a gap", () => {
    const d = linePath([1, 2, null, 4], (i) => i * 10, (v) => v)
    expect(d).toBe("M0.0 1.0L10.0 2.0M30.0 4.0")
  })
  it("summarises a series, low and high from the bucket ends", () => {
    const s = ser([10, null, 30])
    s.points[2].max = 35
    expect(stats(s)).toEqual({ last: 30, min: 10, max: 35, mean: 20 })
    expect(stats(ser([null, null]))).toEqual({ last: null, min: null, max: null, mean: null })
  })
  it("writes values as the tables do", () => {
    expect([null, 3.14, 61.4, 1234.6].map(fmt)).toEqual(["–", "3.1", "61", "1235"])
  })
})

describe("time axis", () => {
  it("picks round steps for the span", () => {
    const from = Date.UTC(2026, 11, 8, 10, 7)
    const ticks = timeTicks(from, from + 3600e3, 6)
    expect(ticks.length).toBeGreaterThanOrEqual(2)
    expect(ticks.length).toBeLessThanOrEqual(6)
    for (const t of ticks) expect(new Date(t).getMinutes() % 10).toBe(0)
    const week = timeTicks(from, from + 7 * 86400e3, 7)
    expect(week.length).toBeLessThanOrEqual(7)
  })
})

describe("requests", () => {
  it("crosses nodes and keys and leaves auto out", () => {
    expect(seriesURL({ nodes: ["a", "b"], keys: ["fs_usage/root"], range: "24h", points: 48, source: "auto" })).toBe(
      "/api/history/series?node=a&node=b&key=fs_usage%2Froot&range=24h&points=48",
    )
    expect(seriesURL({ nodes: ["a"], keys: ["k"], range: "1h", points: 60, source: "own" })).toContain("&source=own")
  })
  it("refreshes once a bucket, between 15 s and 5 min", () => {
    expect(refreshEvery("1h")).toBe(15e3)
    expect(refreshEvery("24h")).toBe(300e3)
    expect(refreshEvery("6h")).toBe(90e3)
  })
  // The page ticks on every change event; history refetches at most once
  // per interval. The clock is advanced through the wait.
  it("folds ticks into one refetch per interval", () => {
    const min = 60e3
    let clock = 1_000_000
    let last = Number.NEGATIVE_INFINITY
    expect(slowDelay(clock, last, min)).toBe(0)
    last = clock
    clock += 1e3
    expect(slowDelay(clock, last, min)).toBe(59e3)
    clock += 30e3
    expect(slowDelay(clock, last, min)).toBe(29e3)
    clock += 29e3
    expect(slowDelay(clock, last, min)).toBe(0)
  })
})
