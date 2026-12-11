import { describe, expect, it } from "vitest"
import { bars, dayTicks, drawnItems, fmtValue, lasted, outcome, sourceOption, sourceSentence, testURL, tickText, valueRange, type TestResult } from "./ruletest"

const base: TestResult = {
  from: "2026-12-01T00:00:00Z",
  to: "2026-12-08T00:00:00Z",
  tick: "15s",
  requested: "auto",
  order: ["home_assistant", "own"],
  matched: 3,
  sources: { home_assistant: 2, own: 1 },
  items: [
    { item: "a/fs_usage/root", node: "a", key: "fs_usage/root", name: "Root", unit: "%", source: "home_assistant", samples: 3, buckets: [{ t: "2026-12-01T00:00:00Z", min: 80, max: 93 }] },
    { item: "b/fs_usage/root", node: "b", key: "fs_usage/root", name: "Root", unit: "%", source: "home_assistant", samples: 3, buckets: [{ t: "2026-12-01T00:00:00Z", min: 40, max: 41 }] },
    { item: "c/fs_usage/root", node: "c", key: "fs_usage/root", name: "Root", unit: "%", source: "own", samples: 0, buckets: [] },
  ],
  issues: [
    { item: "b/fs_usage/root", node: "b", key: "fs_usage/root", title: "b at 93", severity: "warning", opened: "2026-12-04T12:00:00Z", openedValue: 93, closed: "2026-12-04T14:30:00Z", closedValue: 80 },
    { item: "a/fs_usage/root", node: "a", key: "fs_usage/root", title: "a at 91", severity: "critical", opened: "2026-12-07T00:00:00Z", openedValue: 91, worse: "2026-12-07T12:00:00Z", worseValue: 97 },
  ],
  notes: [],
}

describe("rule test", () => {
  it("names the endpoint", () => {
    expect(testURL(null)).toBe("/api/rules/test")
    expect(testURL(4)).toBe("/api/rules/4/test")
  })

  it("says where the values came from", () => {
    expect(sourceSentence(base)).toBe("Values from Home Assistant for 2 items and own history for 1 item.")
    expect(sourceSentence({ ...base, sources: { own: 1, none: 2, openobserve: 1 } })).toBe(
      "Values from OpenObserve for 1 item, own history for 1 item and no history for 2 items.",
    )
    expect(sourceSentence({ ...base, sources: {} })).toBe("No item had history to replay.")
    expect(sourceOption("auto", base.order)).toBe("Automatic: Home Assistant, then own history")
    expect(sourceOption("own", base.order)).toBe("Own history")
  })

  it("gives the outcome and durations", () => {
    expect(outcome(base)).toBe("Would have opened 2 issues in the last 7 days, 1 still open at the end.")
    expect(outcome({ ...base, issues: [] })).toBe("Would have opened no issue in the last 7 days.")
    expect(outcome({ ...base, items: [], issues: [] })).toBe("Nothing to replay: the rule matches no items now.")
    expect(lasted(base.issues[0], base.to)).toBe("2 h 30 min")
    expect(lasted(base.issues[1], base.to)).toBe("24 h")
  })

  it("places issue bars on the span", () => {
    const b = bars(base, 0, 700)
    expect(b[0].x0).toBe(350)
    expect(b[0].x1).toBeCloseTo(360.4, 1)
    expect(b[0].open).toBe(false)
    expect(b[1]).toMatchObject({ x0: 600, x1: 700, open: true, worseX: 650, severity: "critical" })
  })

  it("draws items with issues first and skips empty ones", () => {
    expect(drawnItems(base).map((i) => i.node)).toEqual(["a", "b"])
    expect(drawnItems(base, 1).map((i) => i.node)).toEqual(["a"])
  })

  it("scales values and levels", () => {
    // 40 to 93, padded by 8 % of the span
    const [a, b] = valueRange(base.items, [90, 85])
    expect(a).toBeCloseTo(35.76)
    expect(b).toBeCloseTo(97.24)
    // percentages stay inside 0 to 100
    expect(valueRange([{ ...base.items[0], buckets: [{ t: "", min: 0, max: 99 }] }], [95])).toEqual([0, 100])
    const [lo, hi] = valueRange([{ ...base.items[0], buckets: [{ t: "", min: 200, max: 300 }] }], [250])
    expect(lo).toBe(192)
    expect(hi).toBe(308)
  })

  it("writes the replay step in trail units", () => {
    expect(tickText("15s")).toBe("15 s")
    expect(tickText("1m0s")).toBe("1 min")
    expect(tickText("1m30s")).toBe("1 min 30 s")
    expect(tickText("2h0m0s")).toBe("2 h")
    expect(tickText("odd")).toBe("odd")
  })

  it("lists the midnights inside the span", () => {
    const t = dayTicks("2026-12-01T10:00:00", "2026-12-04T10:00:00")
    expect(t.map((d) => d.getDate())).toEqual([2, 3, 4])
  })

  it("formats values", () => {
    expect(fmtValue(91.23, "%")).toBe("91.2 %")
    expect(fmtValue(3, "°C")).toBe("3 °C")
    expect(fmtValue(null)).toBe("–")
  })
})
