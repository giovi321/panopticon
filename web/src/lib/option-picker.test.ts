import { describe, expect, it } from "vitest"
import { filterOptions, pagingChannelOptions, timeZoneOptions, utcOffset } from "@/lib/option-picker"

describe("option picker helpers", () => {
  it("filters on every word, underscores read as spaces", () => {
    const o = [
      { value: "America/New_York", label: "America/New_York", meta: "UTC-5" },
      { value: "Europe/Zurich", label: "Europe/Zurich", meta: "UTC+1" },
    ]
    expect(filterOptions(o, "new york").map((x) => x.value)).toEqual(["America/New_York"])
    expect(filterOptions(o, "ZURICH").map((x) => x.value)).toEqual(["Europe/Zurich"])
    expect(filterOptions(o, "utc+1").map((x) => x.value)).toEqual(["Europe/Zurich"])
    expect(filterOptions(o, "")).toHaveLength(2)
  })
  it("gives a zone's offset at a time", () => {
    expect(utcOffset("Europe/Zurich", new Date("2026-01-15T12:00:00Z"))).toBe("UTC+1")
    expect(utcOffset("Europe/Zurich", new Date("2026-07-15T12:00:00Z"))).toBe("UTC+2")
    expect(utcOffset("UTC")).toBe("UTC")
    expect(utcOffset("Not/AZone")).toBe("")
  })
  it("lists UTC and keeps a current zone the browser does not know", () => {
    const z = timeZoneOptions("Mars/Olympus")
    expect(z[0].value).toBe("Mars/Olympus")
    expect(z.some((x) => x.value === "UTC")).toBe(true)
  })
  it("offers only telegram and webhook channels for paging, and keeps unknown ids", () => {
    const o = pagingChannelOptions(
      [
        { id: "tg", type: "telegram", enabled: true },
        { id: "hook", type: "webhook", enabled: false },
        { id: "notes", type: "vault", enabled: true },
      ],
      ["gone"],
    )
    expect(o.map((x) => [x.value, !!x.disabled, x.note ?? ""])).toEqual([
      ["tg", false, ""],
      ["hook", false, "Off"],
      ["notes", true, "A vault channel does not page"],
      ["gone", false, "No channel has this id"],
    ])
  })
})
