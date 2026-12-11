import { describe, expect, it } from "vitest"
import { disksCard } from "@/dashboard/cards/disks"
import { levelOf, ofHost, powerOn, reasonText, tempLevel, testAge, testWord, type Disk } from "@/lib/disks"

const disk = (over: Partial<Disk> = {}): Disk => ({
  id: "disk-a", host: "h", hostName: "H", hostState: "up", name: "Disk sda", model: "", serial: "", rotation: "SSD", ssd: true,
  score: 100, reasons: [], failed: null, temperature: null, powerOnHours: null, wearPercent: null, spare: null,
  capacityBytes: null, selfTest: null, scoreItem: "disk-a/disk_health_score", ...over,
})

describe("disks", () => {
  it("levels follow the rule thresholds", () => {
    expect([100, 60, 59, 30, 29, 0].map(levelOf)).toEqual(["ok", "ok", "warning", "warning", "critical", "critical"])
  })

  it("writes power-on time as a trail sign", () => {
    expect(powerOn(null)).toBe("")
    expect(powerOn(36)).toBe("36 h")
    expect(powerOn(48)).toBe("2 d")
    expect(powerOn(24 * 364)).toBe("364 d")
    expect(powerOn(24 * 365)).toBe("1 y")
    expect(powerOn(24 * (3 * 365 + 40))).toBe("3 y 40 d")
  })

  it("writes a test age", () => {
    expect(testAge(0.4)).toBe("now")
    expect(testAge(5)).toBe("5 h")
    expect(testAge(undefined)).toBe("")
  })

  it("capitalises the self-test status", () => {
    expect(testWord(null)).toBe("")
    expect(testWord({ status: "in progress", ageHours: null, powerOnHours: null })).toBe("In progress")
  })

  it("temperature levels differ for SSD and HDD", () => {
    expect(tempLevel(disk({ temperature: 60 }))).toBe("ok")
    expect(tempLevel(disk({ temperature: 60, ssd: false }))).toBe("critical")
    expect(tempLevel(disk({ temperature: 47, ssd: false }))).toBe("warning")
    expect(tempLevel(disk({ temperature: null }))).toBe("ok")
  })

  it("filters by host and joins the reasons", () => {
    const a = disk(), b = disk({ host: "g", reasons: [{ label: "3 pending sectors", points: -24 }, { label: "SMART overall status failed", points: 0 }] })
    expect(ofHost([a, b], "g")).toEqual([b])
    expect(ofHost([a, b], "")).toHaveLength(2)
    expect(reasonText(b)).toBe("3 pending sectors (-24), SMART overall status failed")
  })
})

describe("disks card settings", () => {
  it("shows what each disk holds unless switched off", () => {
    expect(disksCard.read({}).holds).toBe(true)
    expect(disksCard.read({ holds: false }).holds).toBe(false)
  })
})
