import { readFileSync } from "node:fs"
import path from "node:path"
import { describe, expect, it } from "vitest"
import {
  emptyFilters,
  emptySelection,
  glob,
  isSelected,
  matchText,
  ruleFromFilters,
  ruleLabel,
  selectionFromConfig,
  selectionFromValues,
  selectionLine,
  selectionToValues,
  summarize,
  toggle,
  type Entry,
  type HACatalog,
  type Selection,
  type Suggestion,
} from "./ha"

type Fixture = { entries: Entry[]; cases: { name: string; config: Record<string, unknown>; selected: string[] }[] }

const fx = JSON.parse(
  readFileSync(path.resolve(import.meta.dirname, "../../../internal/integrations/homeassistant/testdata/selection_cases.json"), "utf8"),
) as Fixture

describe("selection, shared with selection.go", () => {
  for (const c of fx.cases) {
    it(c.name, () => {
      const sel = selectionFromConfig(c.config)
      const got = fx.entries.filter((e) => isSelected(e, sel)).map((e) => e.id).sort()
      expect(got).toEqual(c.selected)
    })
  }
})

describe("picker helpers", () => {
  it("globs like path.Match", () => {
    expect(glob("sensor.*_temp?", "sensor.rack_temp1")).toBe(true)
    expect(glob("sensor.ups*", "binary_sensor.ups")).toBe(false)
  })

  it("toggles with picks and skips, keeping rules", () => {
    const e = fx.entries[0] // sensor.ups_load
    let sel: Selection = { ...emptySelection(), include: [{ platform: ["nut"] }] }
    expect(isSelected(e, sel)).toBe(true)
    sel = toggle(sel, e)
    expect(sel.skip).toEqual(["sensor.ups_load"])
    expect(isSelected(e, sel)).toBe(false)
    sel = toggle(sel, e)
    expect(sel.skip).toEqual([])
    expect(sel.entities).toEqual([])
    const sun = fx.entries.find((x) => x.id === "sun.sun")!
    sel = toggle(sel, sun)
    expect(sel.entities).toEqual(["sun.sun"])
    const agent = fx.entries.find((x) => x.agent)!
    expect(isSelected(agent, toggle(sel, agent))).toBe(false)
  })

  it("round-trips through form values", () => {
    const sel = { ...emptySelection(), include: [{ domain: ["update"] }], entities: ["sun.sun"], hidden: true, map: { "sun.sun": { node: "sky", kind: "" } } }
    const v = selectionToValues(sel)
    expect(v.exclude).toBe("")
    const back = selectionFromValues(v)
    expect(back.include).toEqual([{ domain: ["update"] }])
    expect(back.map).toEqual({ "sun.sun": { node: "sky" } })
    expect(back.hidden).toBe(true)
  })

  it("turns filters into a rule and words", () => {
    expect(ruleFromFilters(emptyFilters())).toBeNull()
    const r = ruleFromFilters({ ...emptyFilters(), q: "UPS", domains: ["sensor"], area: "rack" })!
    expect(r).toEqual({ domain: ["sensor"], area: ["rack"], entity_id: ["*ups*"] })
    const cat = { areas: [{ id: "rack", name: "Rack" }], devices: [] } as unknown as HACatalog
    expect(ruleLabel(r, cat)).toBe("domain sensor, area Rack, id *ups*")
    expect(ruleFromFilters({ ...emptyFilters(), q: "living room" })).toBeNull()
    expect(selectionLine(emptySelection())).toBe("No entity chosen yet")
    expect(selectionLine({ ...emptySelection(), include: [{ domain: ["x"] }], entities: ["a.b", "c.d"] })).toBe("1 include rule, 2 picked entities")
  })

  it("summarizes nodes and the inbox", () => {
    const cat: HACatalog = {
      version: "x",
      limit: 2,
      areas: [],
      devices: [
        { id: "ups", ext: "device:ups", name: "UPS", kind: "device" },
        { id: "pve", ext: "device:pve", name: "pve1", kind: "host" },
      ],
      entities: [
        { id: "sensor.a", domain: "sensor", device: "ups", ext: "entity:sensor.a", name: "A", kind: "number" },
        { id: "sensor.b", domain: "sensor", device: "pve", ext: "entity:sensor.b", name: "B", kind: "number" },
        { id: "sun.sun", domain: "sun", ext: "entity:sun.sun", name: "Sun", kind: "text" },
      ],
    }
    const sugg = new Map<string, Suggestion>([
      ["device:ups", { ext: "device:ups", name: "UPS", node: "ups", match: "new", auto: true }],
      ["device:pve", { ext: "device:pve", name: "pve1", node: "pve1", match: "name", auto: false }],
      ["hass", { ext: "hass", name: "Home Assistant", node: "home-assistant", match: "nodeid", auto: true }],
    ])
    const s = summarize(cat, { ...emptySelection(), include: [{ domain: ["sensor", "sun"] }] }, sugg, "")
    expect(s).toEqual({ entities: 3, nodes: 3, inbox: 1, fresh: 1, existing: 1, over: true })
    expect(matchText({ node: "pve1", why: "device", match: "name", auto: false })).toMatch(/waits in the inbox/)
  })
})
