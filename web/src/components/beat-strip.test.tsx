import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { BeatStrip } from "@/components/beat-strip"
import type { Beat, BeatState } from "@/lib/checks"

const beats = (...states: BeatState[]): Beat[] => states.map((s, i) => ({ t: new Date(2026, 11, 24, 10, i).toISOString(), s }))
const states = (html: string) => [...html.matchAll(/data-state="(\w+)"/g)].map((m) => m[1])

describe("BeatStrip", () => {
  it("draws one bar per beat with the newest last", () => {
    const html = renderToStaticMarkup(<BeatStrip beats={beats("up", "unknown", "paused", "maint", "down")} max={60} />)
    expect(states(html)).toEqual(["up", "unknown", "paused", "maint", "down"])
    expect(html).toContain("Thu 24 Dec 10:04, down")
  })
  it("drops the oldest beats over max", () => {
    const html = renderToStaticMarkup(<BeatStrip beats={beats("down", "up", "up", "down")} max={2} />)
    expect(states(html)).toEqual(["up", "down"])
    expect(html).toContain('aria-label="Last 2 results: 1 up, 1 down"')
  })
  it("does not draw maintenance as success", () => {
    const html = renderToStaticMarkup(<BeatStrip beats={beats("maint")} max={60} />)
    expect(html).toContain("bg-ink-3")
    expect(html).not.toContain("bg-up")
  })
  it("counts up and down in its label", () => {
    const html = renderToStaticMarkup(<BeatStrip beats={beats("up", "up", "down", "maint")} max={60} />)
    expect(html).toContain('aria-label="Last 4 results: 2 up, 1 down"')
  })
})
