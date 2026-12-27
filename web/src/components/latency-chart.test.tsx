import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { LatencyChart, UptimeBars } from "@/components/latency-chart"
import type { Bucket } from "@/lib/checks"

const bucket = (hour: number, ms: number | null, ratio: number | null = 1): Bucket => ({
  at: `2026-12-24T${String(hour).padStart(2, "0")}:00:00Z`,
  minMs: ms === null ? null : ms - 5,
  avgMs: ms,
  maxMs: ms === null ? null : ms + 5,
  uptime: { ratio, counted: ratio === null ? 0 : 10 },
})
const from = "2026-12-24T00:00:00Z"
const to = "2026-12-24T03:00:00Z"
const chart = (buckets: Bucket[]) => renderToStaticMarkup(<LatencyChart buckets={buckets} from={from} to={to} />)
const count = (s: string, re: RegExp) => s.match(re)?.length ?? 0

describe("LatencyChart", () => {
  it("draws one band and one average line", () => {
    const out = chart([bucket(0, 20), bucket(1, 30), bucket(2, 40)])
    expect(count(out, /<path [^>]*data-part="band"/g)).toBe(1)
    expect(count(out, /<path [^>]*data-part="avg"/g)).toBe(1)
    expect(count(out, /<path /g)).toBe(2)
  })
  it("breaks both at a bucket without results", () => {
    const out = chart([bucket(0, 20), bucket(1, null), bucket(2, 40)])
    const d = (part: string) => new RegExp(`d="([^"]*)" data-part="${part}"`).exec(out)![1]
    expect(count(d("avg"), /M/g)).toBe(2)
    expect(count(d("band"), /Z/g)).toBe(2)
  })
  it("draws nothing for an empty list", () => {
    expect(chart([])).toBe("")
  })
  it("says when no bucket has a response time", () => {
    const out = chart([bucket(0, null)])
    expect(out).toContain("No response times in this range")
    expect(out).not.toContain("<path")
  })
})

describe("UptimeBars", () => {
  it("draws one bar per bucket, told apart by state", () => {
    const out = renderToStaticMarkup(<UptimeBars buckets={[bucket(0, 20), bucket(1, 30, 0.5), bucket(2, null, null)]} />)
    expect([...out.matchAll(/data-state="(\w+)"/g)].map((m) => m[1])).toEqual(["up", "down", "none"])
    expect(out).toContain("50%")
  })
  it("draws nothing for an empty list", () => {
    expect(renderToStaticMarkup(<UptimeBars buckets={[]} />)).toBe("")
  })
})
