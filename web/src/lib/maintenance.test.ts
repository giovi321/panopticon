import { describe, expect, it } from "vitest"
import {
  ENDED_MAX,
  PRESETS,
  between,
  classify,
  durationMs,
  end,
  endedEarly,
  fieldOfError,
  fromLocalInput,
  group,
  parseScope,
  presetEnd,
  rfc3339,
  scopeNodes,
  scopeString,
  toLocalInput,
  tomorrowAt,
  type MaintWindow,
} from "@/lib/maintenance"

const NOW = new Date("2026-12-07T12:00:00Z")
const at = (mins: number) => new Date(NOW.getTime() + mins * 60e3).toISOString()

function win(id: number, fromMin: number, untilMin: number, endedMin?: number): MaintWindow {
  return {
    id,
    scope: "all",
    from: at(fromMin),
    until: at(untilMin),
    endedAt: endedMin === undefined ? undefined : at(endedMin),
    reason: "",
    createdBy: "alex",
    source: "api",
    created: at(fromMin - 1),
  }
}

describe("classify", () => {
  it("is scheduled before from, active inside, ended after until", () => {
    expect(classify(win(1, 10, 70), NOW)).toBe("scheduled")
    expect(classify(win(1, -10, 70), NOW)).toBe("active")
    expect(classify(win(1, -70, -10), NOW)).toBe("ended")
  })

  it("starts at from and ends at until exactly", () => {
    expect(classify(win(1, 0, 60), NOW)).toBe("active")
    expect(classify(win(1, -60, 0), NOW)).toBe("ended")
  })

  it("follows the clock as it moves through the window", () => {
    const w = win(1, 30, 90)
    const later = (m: number) => new Date(NOW.getTime() + m * 60e3)
    expect(classify(w, later(29))).toBe("scheduled")
    expect(classify(w, later(30))).toBe("active")
    expect(classify(w, later(89))).toBe("active")
    expect(classify(w, later(90))).toBe("ended")
  })

  it("ends a window ended early, and a scheduled one dropped before it started", () => {
    expect(classify(win(1, -30, 60, -5), NOW)).toBe("ended")
    expect(classify(win(1, 30, 90, -5), NOW)).toBe("ended")
  })

  it("ignores an endedAt after until", () => {
    const w = win(1, -30, 60, 120)
    expect(end(w).toISOString()).toBe(at(60))
    expect(endedEarly(w)).toBe(false)
    expect(endedEarly(win(1, -30, 60, -5))).toBe(true)
  })
})

describe("group", () => {
  it("splits and orders by what comes next", () => {
    const ws = [win(1, -30, 120), win(2, -10, 20), win(3, 300, 400), win(4, 60, 120), win(5, -200, -100), win(6, -90, -20)]
    const g = group(ws, NOW)
    expect(g.active.map((w) => w.id)).toEqual([2, 1])
    expect(g.scheduled.map((w) => w.id)).toEqual([4, 3])
    expect(g.ended.map((w) => w.id)).toEqual([6, 5])
  })

  it("keeps only recently ended windows, at most ENDED_MAX", () => {
    const old = win(1, -8 * 24 * 60 - 60, -8 * 24 * 60)
    const many = Array.from({ length: ENDED_MAX + 3 }, (_, i) => win(10 + i, -100 - i, -50 - i))
    const g = group([old, ...many], NOW)
    expect(g.ended).toHaveLength(ENDED_MAX)
    expect(g.ended.some((w) => w.id === 1)).toBe(false)
    expect(g.ended[0].id).toBe(10)
  })
})

describe("presets", () => {
  it("counts relative presets from the window's from", () => {
    const from = new Date(NOW.getTime() + 60 * 60e3)
    const p30 = PRESETS.find((p) => p.id === "30m")!
    const p2h = PRESETS.find((p) => p.id === "2h")!
    expect(presetEnd(p30, NOW, NOW).getTime() - NOW.getTime()).toBe(30 * 60e3)
    expect(presetEnd(p2h, from, NOW).getTime() - from.getTime()).toBe(2 * 3600e3)
    expect(p30.duration).toBe("30m")
  })

  it("ends tomorrow at 08:00 local time, also late in the evening and across a month", () => {
    const evening = new Date(2026, 11, 7, 23, 30)
    expect(tomorrowAt(evening, 8)).toEqual(new Date(2026, 11, 8, 8, 0))
    const monthEnd = new Date(2026, 11, 31, 9, 15)
    expect(tomorrowAt(monthEnd, 8)).toEqual(new Date(2027, 0, 1, 8, 0))
    const p = PRESETS.find((x) => x.id === "tomorrow")!
    expect(p.duration).toBeUndefined()
    expect(presetEnd(p, evening, evening)).toEqual(new Date(2026, 11, 8, 8, 0))
  })
})

describe("durations and times", () => {
  it("reads Go durations", () => {
    expect(durationMs("90m")).toBe(90 * 60e3)
    expect(durationMs("1h30m")).toBe(90 * 60e3)
    expect(durationMs("2h")).toBe(2 * 3600e3)
    expect(durationMs("2 h")).toBeNaN()
    expect(durationMs("soon")).toBeNaN()
  })

  it("says how long in trail-sign style, never negative", () => {
    expect(between(NOW, new Date(NOW.getTime() + 100 * 60e3))).toBe("1 h 40 min")
    expect(between(NOW, new Date(NOW.getTime() - 5 * 60e3))).toBe("now")
  })

  it("round-trips datetime-local values in local time", () => {
    const d = new Date(2026, 11, 8, 8, 5)
    expect(toLocalInput(d)).toBe("2026-12-08T08:05")
    expect(fromLocalInput("2026-12-08T08:05")).toEqual(d)
    expect(fromLocalInput("")).toBeNull()
    expect(fromLocalInput("tomorrow")).toBeNull()
  })

  it("writes RFC 3339 without milliseconds", () => {
    expect(rfc3339(new Date("2026-12-07T12:00:00.123Z"))).toBe("2026-12-07T12:00:00Z")
  })
})

describe("scope", () => {
  const nodes = [
    { id: "orion", kind: "host", tags: ["path:lan"] },
    { id: "orca", kind: "vm", tags: ["path:libvirt"] },
    { id: "kestrel", kind: "host", tags: ["path:hop"] },
    { id: "mosquitto", kind: "service", tags: null },
  ]

  it("parses and writes selectors", () => {
    expect(parseScope("all")).toEqual({ type: "all", value: "" })
    expect(parseScope("")).toEqual({ type: "all", value: "" })
    expect(parseScope("node:or*")).toEqual({ type: "node", value: "or*" })
    expect(parseScope("tag:path:hop")).toEqual({ type: "tag", value: "path:hop" })
    expect(scopeString({ type: "kind", value: " vm " })).toBe("kind:vm")
    expect(scopeString({ type: "all", value: "x" })).toBe("all")
  })

  it("matches nodes as the server does", () => {
    expect(scopeNodes({ type: "all", value: "" }, nodes)).toHaveLength(4)
    expect(scopeNodes({ type: "node", value: "or*" }, nodes).map((n) => n.id)).toEqual(["orion", "orca"])
    expect(scopeNodes({ type: "node", value: "" }, nodes)).toEqual([])
    expect(scopeNodes({ type: "kind", value: "host" }, nodes).map((n) => n.id)).toEqual(["orion", "kestrel"])
    expect(scopeNodes({ type: "tag", value: "path:hop" }, nodes).map((n) => n.id)).toEqual(["kestrel"])
  })
})

describe("fieldOfError", () => {
  it("maps server messages to form fields", () => {
    expect(fieldOfError(`scope "x": must be all, node:<glob>, kind:<kind> or tag:<tag>`)).toBe("scope")
    expect(fieldOfError("from must not be more than 5 minutes in the past")).toBe("from")
    expect(fieldOfError("until must be in the future; to end a window now, DELETE it")).toBe("until")
    expect(fieldOfError(`duration "x": a positive duration such as 90m or 2h`)).toBe("until")
    expect(fieldOfError("a window lasts at most 30 days")).toBe("until")
    expect(fieldOfError("reason: at most 500 characters")).toBe("reason")
    expect(fieldOfError("conflict: maintenance window 3 has ended")).toBe("")
  })
})
