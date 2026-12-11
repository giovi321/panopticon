import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { TEST_STEP_MS, lampTotal, emptyTower, fieldOf, fromSpec, nowLine, startWalk, testFrames, toSpec, towerLabel, type Tower } from "./stacklight"

describe("towerLabel", () => {
  it("reads the lit lamps with what lit them", () => {
    const t: Tower = {
      rateHz: 1,
      lamps: [
        { color: "red", state: "blink", why: "1 critical" },
        { color: "yellow", state: "on", why: "2 warnings" },
        { color: "green", state: "off" },
      ],
    }
    expect(towerLabel(t)).toBe("Stack light: red blinking, 1 critical; yellow on, 2 warnings")
  })
  it("says when every lamp is off or there is no tower", () => {
    expect(towerLabel(emptyTower(3))).toBe("Stack light: all lamps off")
    expect(towerLabel(null)).toBe("Stack light: no data")
  })
})

describe("spec notation", () => {
  it("round-trips", () => {
    expect(toSpec(fromSpec("r:blink y:on g:off b:off w:on"))).toBe("r:blink y:on g:off b:off w:on")
    expect(fromSpec("r y:on").lamps[0].state).toBe("off")
  })
})

describe("testFrames", () => {
  it("lights each lamp alone, then blinks all, then clears", () => {
    expect(testFrames(3)).toEqual(["r:on y:off g:off", "r:off y:on g:off", "r:off y:off g:on", "r:blink y:blink g:blink", "r:off y:off g:off"])
    expect(testFrames(5)).toHaveLength(7)
  })
})

describe("startWalk on a fake clock", () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it("shows one frame per step and ends with null", () => {
    const seen: (string | null)[] = []
    startWalk(4, (f) => seen.push(f))
    expect(seen).toEqual(["r:on y:off g:off b:off"])
    vi.advanceTimersByTime(TEST_STEP_MS - 1)
    expect(seen).toHaveLength(1)
    vi.advanceTimersByTime(1)
    expect(seen[1]).toBe("r:off y:on g:off b:off")
    vi.advanceTimersByTime(TEST_STEP_MS * 10)
    expect(seen).toEqual([...testFrames(4), null])
  })

  it("stops when told", () => {
    const seen: (string | null)[] = []
    const stop = startWalk(3, (f) => seen.push(f))
    vi.advanceTimersByTime(TEST_STEP_MS)
    stop()
    vi.advanceTimersByTime(TEST_STEP_MS * 10)
    expect(seen).toHaveLength(2)
  })
})

describe("nowLine", () => {
  it("names unseen red and yellow and the answer to decide", () => {
    const t: Tower = {
      rateHz: 1,
      lamps: [
        { color: "red", state: "blink", why: "1 critical" },
        { color: "yellow", state: "on", why: "2 warnings" },
        { color: "green", state: "off" },
        { color: "blue", state: "blink", why: "1 to decide" },
        { color: "white", state: "off" },
      ],
    }
    expect(nowLine(t)).toEqual([
      { color: "red", text: "1 critical", unseen: true },
      { color: "yellow", text: "2 warnings", unseen: false },
      { color: "blue", text: "1 to decide", unseen: false },
    ])
  })
})

describe("fieldOf", () => {
  it("reads the field at the start of a server message", () => {
    expect(fieldOf("white: \"decision_waiting\" is already on blue")).toBe("white")
    expect(fieldOf("blink.red: bad")).toBe("blink.red")
    expect(fieldOf("something else")).toBeNull()
  })
})

describe("lamp totals", () => {
  it("counts the listed items and the ones the detail leaves out", () => {
    expect(lampTotal({ color: "red", state: "on", items: [{ title: "a" }, { title: "b" }] })).toBe(2)
    expect(lampTotal({ color: "yellow", state: "on", detail: "a, b, c and 2 more", items: [{ title: "a" }, { title: "b" }, { title: "c" }, { title: "d" }, { title: "e" }] })).toBe(5)
    expect(lampTotal({ color: "yellow", state: "on", detail: "a, b, c and 7 more", items: [{ title: "a" }] })).toBe(10)
    expect(lampTotal({ color: "green", state: "off" })).toBe(0)
  })
})
