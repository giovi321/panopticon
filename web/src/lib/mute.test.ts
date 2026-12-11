import { describe, expect, it } from "vitest"
import { QUICK, activeUntil, checkCustom, pickerMin, untilText } from "@/lib/mute"

const quick = (id: string) => QUICK.find((q) => q.id === id)!
const NOW = new Date(2026, 11, 8, 14, 30, 0, 0) // 8 Dec 2026 14:30 local

describe("quick buttons", () => {
  it("offers the seven choices in order", () => {
    expect(QUICK.map((q) => q.label)).toEqual(["10 min", "30 min", "1 h", "5 h", "1 day", "1 week", "Until tomorrow 08:00"])
  })
  it("adds minutes", () => {
    expect(quick("10m").until(NOW).getTime() - NOW.getTime()).toBe(10 * 60e3)
    expect(quick("30m").until(NOW).getTime() - NOW.getTime()).toBe(30 * 60e3)
    expect(quick("1h").until(NOW).getTime() - NOW.getTime()).toBe(60 * 60e3)
    expect(quick("5h").until(NOW).getTime() - NOW.getTime()).toBe(300 * 60e3)
  })
  it("keeps the wall clock for a day and a week", () => {
    expect(quick("1d").until(NOW)).toEqual(new Date(2026, 11, 9, 14, 30))
    expect(quick("1w").until(NOW)).toEqual(new Date(2026, 11, 15, 14, 30))
  })
  it("reaches the day after the clocks change at the same wall time", () => {
    const eve = new Date(2026, 9, 24, 14, 30) // the day before the autumn change in Europe
    expect(quick("1d").until(eve)).toEqual(new Date(2026, 9, 25, 14, 30))
    expect(quick("1w").until(new Date(2026, 2, 22, 9, 0))).toEqual(new Date(2026, 2, 29, 9, 0))
  })
})

describe("until tomorrow 08:00", () => {
  const t = quick("tomorrow").until
  it("is 08:00 on the next calendar day in the evening", () => {
    expect(t(new Date(2026, 11, 8, 23, 59))).toEqual(new Date(2026, 11, 9, 8, 0))
  })
  it("is 08:00 on the next calendar day just after midnight", () => {
    expect(t(new Date(2026, 11, 9, 0, 1))).toEqual(new Date(2026, 11, 10, 8, 0))
  })
  it("crosses a month and a year end", () => {
    expect(t(new Date(2026, 11, 31, 22, 0))).toEqual(new Date(2027, 0, 1, 8, 0))
  })
  it("stays 08:00 local across a clock change", () => {
    const d = t(new Date(2026, 2, 28, 20, 0)) // night of the spring change
    expect([d.getDate(), d.getHours(), d.getMinutes()]).toEqual([29, 8, 0])
    const e = t(new Date(2026, 9, 24, 20, 0)) // night of the autumn change
    expect([e.getDate(), e.getHours(), e.getMinutes()]).toEqual([25, 8, 0])
  })
})

describe("custom time", () => {
  it("asks for a value when empty or malformed", () => {
    expect(checkCustom("", NOW)).toEqual({ error: "Pick a date and time" })
    expect(checkCustom("garbage", NOW)).toEqual({ error: "Pick a date and time" })
  })
  it("refuses now and the past", () => {
    expect(checkCustom("2026-12-08T14:30", NOW)).toEqual({ error: "The time must be in the future" })
    expect(checkCustom("2026-12-08T14:29", NOW)).toEqual({ error: "The time must be in the future" })
    expect(checkCustom("2025-01-01T00:00", NOW)).toEqual({ error: "The time must be in the future" })
  })
  it("accepts the next minute and later as local time", () => {
    expect(checkCustom("2026-12-08T14:31", NOW)).toEqual({ at: new Date(2026, 11, 8, 14, 31) })
    expect(checkCustom("2026-12-20T07:15", NOW)).toEqual({ at: new Date(2026, 11, 20, 7, 15) })
  })
  it("sets the picker minimum to the next minute", () => {
    expect(pickerMin(NOW)).toBe("2026-12-08T14:31")
  })
})

describe("muted state", () => {
  it("is active only when the end is in the future", () => {
    expect(activeUntil(null, NOW)).toBeNull()
    expect(activeUntil(undefined, NOW)).toBeNull()
    expect(activeUntil(new Date(NOW.getTime() - 1000).toISOString(), NOW)).toBeNull()
    expect(activeUntil(new Date(NOW.getTime() + 1000).toISOString(), NOW)?.getTime()).toBe(NOW.getTime() + 1000)
  })
  it("writes a time on the same day short and others with the day", () => {
    expect(untilText(new Date(2026, 11, 8, 16, 0), NOW)).toMatch(/16[:.]00/)
    expect(untilText(new Date(2026, 11, 9, 8, 0), NOW)).toMatch(/9/)
  })
})
