import { describe, expect, it } from "vitest"
import { BOARD_PX, gaugeBodyPx, gaugeGrid, gaugeLayout, gaugesFit, isWideWindow } from "@/lib/gauge-layout"

describe("gauge grid", () => {
  it("picks the column count with the largest dial", () => {
    expect(gaugeGrid(654, 354, 6)).toEqual({ cols: 3, rows: 2, shown: 6, dial: 152 })
    expect(gaugeGrid(654, 354, 1)).toEqual({ cols: 1, rows: 1, shown: 1, dial: 280 })
    expect(gaugeGrid(535, 138, 4)).toEqual({ cols: 4, rows: 1, shown: 4, dial: 114 })
  })
  it("shows only what fits", () => {
    expect(gaugeGrid(654, 354, 12)).toEqual({ cols: 5, rows: 2, shown: 10, dial: 124 })
    expect(gaugeGrid(654, 354, 0)).toEqual({ cols: 1, rows: 1, shown: 0, dial: 0 })
  })
})

describe("gauges that fit a card size", () => {
  it("counts cells in the card body", () => {
    expect(gaugesFit(5, 3)).toBe(4)
    expect(gaugesFit(6, 6)).toBe(10)
    expect(gaugesFit(12, 8)).toBe(30)
    expect(gaugesFit(2, 2)).toBe(1)
    expect(gaugesFit(5, 3, 1000)).toBe(2)
  })
  it("takes the wide board's width below the wide breakpoint", () => {
    expect(isWideWindow(1023)).toBe(false)
    expect(isWideWindow(1024)).toBe(true)
    // A phone board of 358 px would fit 1; the wide board fits 4.
    expect(gaugesFit(5, 3, 358)).toBe(1)
    expect(gaugesFit(5, 3, BOARD_PX)).toBe(4)
  })
})

describe("one layout for the card, the preview and the editor", () => {
  it("draws all 5 gauges of a 9 x 5 card, as the editor counts", () => {
    expect(gaugesFit(9, 5)).toBe(7)
    const l = gaugeLayout(9, 5, 5)
    expect(l.shown).toBe(5)
    expect(5 - l.shown).toBe(0)
  })
  it("reports the same number not shown as the editor's fit", () => {
    const fit = gaugesFit(5, 3)
    expect(gaugeLayout(5, 3, 6).shown).toBe(fit)
    expect(6 - gaugeLayout(5, 3, 6).shown).toBe(2)
  })
  it("is a function of the grid size and board width only", () => {
    const b = gaugeBodyPx(9, 5)
    expect(gaugeLayout(9, 5, 5)).toEqual(gaugeGrid(b.w, b.h, 5))
    expect(gaugeLayout(9, 5, 5, 358).shown).toBeLessThan(5)
  })
})
