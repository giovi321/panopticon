import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { LiveMonitor, OFFLINE_AFTER_MS, ageText, freshLabel, type Freshness } from "@/lib/freshness"

const T0 = new Date("2026-12-08T10:00:00Z").getTime()

describe("LiveMonitor", () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(T0)
  })
  afterEach(() => vi.useRealTimers())

  it("counts the age of the figures while the stream is up", () => {
    const m = new LiveMonitor()
    const seen: Freshness[] = []
    const stop = m.watch((f) => seen.push(f))
    m.opened()
    vi.advanceTimersByTime(3000)
    expect(seen.at(-1)).toMatchObject({ state: "live", ageSecs: 3 })
    expect(freshLabel(seen.at(-1)!)).toEqual({ long: "Updated 3 s ago", short: "3 s" })
    m.message()
    vi.advanceTimersByTime(1000)
    expect(seen.at(-1)?.ageSecs).toBe(1)
    stop()
  })

  it("says Reconnecting under 30 s and Offline from 30 s, on the clock", () => {
    const m = new LiveMonitor()
    let last: Freshness | null = null
    const stop = m.watch((f) => (last = f))
    m.opened()
    vi.advanceTimersByTime(5000)
    m.dropped()
    vi.advanceTimersByTime(OFFLINE_AFTER_MS - 1000)
    expect(last).toMatchObject({ state: "reconnecting", downSecs: 29 })
    expect(freshLabel(last!).long).toBe("Reconnecting")
    vi.advanceTimersByTime(1000)
    expect(last).toMatchObject({ state: "offline", downSecs: 30 })
    expect(freshLabel(last!)).toEqual({ long: "Offline for 30 s", short: "Offline" })
    vi.advanceTimersByTime(90_000)
    expect(freshLabel(last!).long).toBe("Offline for 2 min")
    // The figures on screen are from before the drop.
    expect(last!.lastUpdate).toBe(T0)

    // Back: live again, the down time resets.
    m.opened()
    vi.advanceTimersByTime(1000)
    expect(last).toMatchObject({ state: "live", downSecs: 0, ageSecs: 1 })
    stop()
  })

  it("keeps the first drop time while retries keep failing", () => {
    const m = new LiveMonitor()
    let last: Freshness | null = null
    const stop = m.watch((f) => (last = f))
    m.opened()
    m.dropped()
    vi.advanceTimersByTime(20_000)
    m.dropped()
    vi.advanceTimersByTime(10_000)
    expect(last!.state).toBe("offline")
    stop()
  })

  it("says Connecting before the first open, Offline when it never comes", () => {
    const m = new LiveMonitor()
    let last: Freshness | null = null
    const stop = m.watch((f) => (last = f))
    expect(last).toMatchObject({ state: "connecting", ageSecs: null })
    vi.advanceTimersByTime(OFFLINE_AFTER_MS)
    expect(last!.state).toBe("offline")
    stop()
  })

  it("counts a successful fetch as an update", () => {
    const m = new LiveMonitor()
    let last: Freshness | null = null
    const stop = m.watch((f) => (last = f))
    m.opened()
    vi.advanceTimersByTime(25_000)
    m.fetched()
    vi.advanceTimersByTime(2000)
    expect(last!.ageSecs).toBe(2)
    stop()
  })

  it("stops ticking once unwatched", () => {
    const m = new LiveMonitor()
    const fn = vi.fn()
    const stop = m.watch(fn)
    stop()
    vi.advanceTimersByTime(5000)
    expect(fn).toHaveBeenCalledTimes(1)
  })

  it("passes Retry now to the reconnect function", () => {
    const m = new LiveMonitor()
    const fn = vi.fn()
    m.retry()
    m.onRetry(fn)
    m.retry()
    expect(fn).toHaveBeenCalledTimes(1)
  })
})

describe("ageText", () => {
  it("uses seconds under a minute, trail time after", () => {
    expect(ageText(0)).toBe("0 s")
    expect(ageText(59)).toBe("59 s")
    expect(ageText(120)).toBe("2 min")
    expect(ageText(3900)).toBe("1 h 5 min")
  })
})
