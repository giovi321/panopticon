import { describe, expect, it } from "vitest"
import { addOptions, historyLegacyLines, historyNotices, joinSources, missingReason, moveItem, sourceChoices, sourceEntries, sourceLabel, sourceOption, splitSources, type HistorySources } from "./history-sources"
import { sourceSentence, type TestResult } from "./ruletest"

const h: HistorySources = {
  enabled: true,
  order: ["ha-main", "own"],
  labels: { "ha-main": "Home Assistant (ha-main)", own: "own history" },
  configured: ["ha-main", "o2", "own"],
  missing: [{ id: "o2", why: "is switched off" }],
  candidates: [
    { id: "ha-main", name: "Main house", type: "home_assistant", typeName: "Home Assistant", enabled: true },
    { id: "o2", name: "Logs", type: "openobserve", typeName: "OpenObserve", enabled: false },
    { id: "ha-2", name: "Cabin", type: "home_assistant", typeName: "Home Assistant", enabled: true },
  ],
}

describe("source entries", () => {
  it("shows an instance by name, type and id and marks a switched off one", () => {
    const [a, b] = sourceEntries(["ha-main", "o2"], h)
    expect(a).toMatchObject({ title: "Main house", meta: "Home Assistant, ha-main", kind: "instance" })
    expect(b).toMatchObject({ title: "Logs", off: true, kind: "instance" })
    expect(b.note).toMatch(/Switched off/)
  })
  it("keeps the old type names, worded as every instance", () => {
    const [a, b] = sourceEntries(["home_assistant", "openobserve"], h)
    expect(a.title).toBe("Every Home Assistant instance")
    expect(b.title).toBe("Every OpenObserve instance")
    expect(a.kind).toBe("legacy")
  })
  it("shows own history and an unknown id as missing, with the server's reason", () => {
    const [own, gone] = sourceEntries(["own", "gone"], h)
    expect(own).toMatchObject({ title: "Own history", kind: "own" })
    expect(gone).toMatchObject({ kind: "missing", note: "No integration instance has this id" })
    expect(missingReason("o2", h)).toBe("Is switched off")
    const withReason = sourceEntries(["gone"], { ...h, missing: [{ id: "gone", why: "is not a Home Assistant or OpenObserve instance" }] })
    expect(withReason[0].note).toBe("Is not a Home Assistant or OpenObserve instance")
  })
  it("does not call an id missing before the answer has loaded", () => {
    expect(sourceEntries(["ha-main"], null)[0]).toMatchObject({ title: "ha-main", kind: "instance" })
  })
})

describe("add options", () => {
  it("offers candidates not yet listed and own history, marking switched off instances", () => {
    const o = addOptions(["ha-main"], h)
    expect(o.map((x) => x.value)).toEqual(["o2", "ha-2", "own"])
    expect(o[0].note).toBe("Switched off")
    expect(o[0].meta).toBe("OpenObserve, o2")
  })
  it("drops own history once listed", () => {
    expect(addOptions(["own"], h).some((x) => x.value === "own")).toBe(false)
    expect(addOptions([], null).map((x) => x.value)).toEqual(["own"])
  })
})

describe("list text", () => {
  it("splits and joins without duplicates", () => {
    expect(splitSources("a, b,,a , own")).toEqual(["a", "b", "own"])
    expect(joinSources(["a", "own"])).toBe("a, own")
  })
  it("moves an entry and ignores moves off the ends", () => {
    expect(moveItem(["a", "b", "c"], 1, -1)).toEqual(["b", "a", "c"])
    expect(moveItem(["a", "b"], 0, -1)).toEqual(["a", "b"])
    expect(moveItem(["a", "b"], 1, 1)).toEqual(["a", "b"])
  })
})

describe("legacy notices", () => {
  it("says what to delete per place", () => {
    const l = historyLegacyLines([
      { key: "history.home_assistant.url", source: "file" },
      { key: "history.home_assistant.token_env", source: "file" },
      { key: "history.sources", source: "file" },
      { key: "history.openobserve.url", source: "db" },
      { key: "history.openobserve.user", source: "env" },
    ])
    expect(l).toEqual([
      "Delete these keys from the config file: history.home_assistant.url, history.home_assistant.token_env.",
      "In the config file, replace the type names in history.sources with the instance ids listed here.",
      "Remove the environment variables for history.openobserve.user.",
      "Clear the stored values of history.openobserve.url.",
    ])
  })
  it("is empty without notice or keys", () => {
    expect(historyNotices({ enabled: true, order: [] })).toEqual({ notice: "", legacy: [] })
    expect(historyNotices({ enabled: true, order: [], notice: " hello " }).notice).toBe("hello")
  })
})

describe("labels", () => {
  it("falls back from the server label to the fixed words to the raw name", () => {
    expect(sourceLabel("ha-main", h.labels)).toBe("Home Assistant (ha-main)")
    expect(sourceLabel("home_assistant")).toBe("Home Assistant")
    expect(sourceLabel("none", {})).toBe("no history")
    expect(sourceLabel("o2")).toBe("o2")
  })
  it("offers automatic then the configured order", () => {
    expect(sourceChoices(h)).toEqual(["auto", "ha-main", "own"])
    expect(sourceChoices(null)).toEqual(["auto"])
    expect(sourceOption("auto", h.order, h.labels)).toBe("Automatic: Home Assistant (ha-main), then own history")
    expect(sourceOption("ha-main", h.order, h.labels)).toBe("Home Assistant (ha-main)")
    expect(sourceOption("own", h.order)).toBe("Own history")
  })
  it("words a test answer with labels, in the asked order, none last", () => {
    const r = { order: ["ha-main", "own"], sources: { none: 1, own: 1, "ha-main": 2 } } as unknown as TestResult
    expect(sourceSentence(r, h.labels)).toBe("Values from Home Assistant (ha-main) for 2 items, own history for 1 item and no history for 1 item.")
  })
})
