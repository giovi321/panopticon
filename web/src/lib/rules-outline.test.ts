import { describe, expect, it } from "vitest"
import type { FolderData } from "@/lib/folders"
import type { Issue } from "@/lib/issues"
import { untilText } from "@/lib/mute"
import { EMPTY_FILTER, buildOutline, matches, parseFilterHash } from "@/lib/outline"
import { sortRules, type Override, type Rule } from "@/lib/rules"
import { WATCHES_LABEL, openIssuesByRule, ruleModel, ruleState, ruleTime, watchesOf } from "@/lib/rules-outline"

const now = new Date(2026, 9, 1, 12, 0)
const later = new Date(2026, 9, 1, 18, 0).toISOString()
const earlier = new Date(2026, 9, 1, 6, 0).toISOString()
const hoursAgo = (h: number) => new Date(now.getTime() - h * 3600e3).toISOString()

const rule = (id: number, over: Partial<Rule> = {}): Rule => ({
  id,
  name: `rule ${id}`,
  type: "threshold",
  selector: { node: "*", key: "memory_used" },
  raiseFor: "5m",
  clearFor: "5m",
  severity: "warning",
  enabled: true,
  ...over,
})

const issue = (id: number, ruleId: number | string | undefined, over: Partial<Issue> = {}): Issue => ({
  id,
  title: `issue ${id}`,
  severity: "warning",
  root: "host1",
  children: null,
  opened: hoursAgo(1),
  state: "open",
  triage: "idle",
  ref: `L${id}`,
  events: [],
  ruleId,
  ...over,
})

const override: Override = { node: "host1", selected: true }

describe("watchesOf", () => {
  it("watchesOf maps the default rules", () => {
    const of = (key: string, type: Rule["type"] = "threshold") => watchesOf(rule(1, { type, selector: { node: "*", key } }))
    expect(of("fs_usage/*")).toBe("disks")
    expect(of("memory_used")).toBe("machines")
    expect(of("systemd_failed_units")).toBe("machines")
    expect(of("*/raid_failed_devices")).toBe("disks")
    expect(of("", "availability")).toBe("machines")
    expect(of("probe/*/up")).toBe("checks")
    expect(of("smart_*")).toBe("smart")
    expect(of("probe/*/smart_x")).toBe("smart")
    expect(of("*")).toBe("other")
    expect(of("")).toBe("other")
  })

  it("knows every family word of the spec", () => {
    const of = (key: string) => watchesOf(rule(1, { selector: { node: "*", key } }))
    expect(of("probe_data_age")).toBe("other")
    expect(of("host1/md_state")).toBe("disks")
    for (const k of ["zfs_pool", "md_state", "ata_errors", "disk_temp"]) expect(of(k)).toBe("disks")
    for (const k of ["cpu_used", "load1", "kernel_taint", "apt_upgrades", "ups_charge", "temp_c"]) expect(of(k)).toBe("machines")
    expect(Object.entries(WATCHES_LABEL)).toEqual([
      ["smart", "SMART"],
      ["checks", "Checks"],
      ["disks", "Disks and RAID"],
      ["machines", "Machines"],
      ["other", "Other"],
    ])
  })
})

describe("openIssuesByRule", () => {
  it("keeps open and snoozed issues under their rule number", () => {
    const by = openIssuesByRule([
      issue(1, 1),
      issue(2, "1", { state: "snoozed" }),
      issue(3, 1, { state: "resolved" }),
      issue(4, 2, { state: "ignored" }),
      issue(5, undefined),
      issue(6, 3, { state: undefined }),
    ])
    expect([...by].map(([id, list]) => [id, list.map((p) => p.id)])).toEqual([
      [1, [1, 2]],
      [3, [6]],
    ])
  })
})

describe("ruleState", () => {
  it("ruleState is worst first", () => {
    const open = [issue(1, 1)]
    expect(ruleState(rule(1, { mutedUntil: later }), open, now)).toBe("firing")
    expect(ruleState(rule(1, { mutedUntil: later, overrides: [override] }), [], now)).toBe("muted")
    expect(ruleState(rule(1, { enabled: false, overrides: [override] }), [], now)).toBe("overridden")
    expect(ruleState(rule(1, { enabled: false }), [], now)).toBe("off")
    expect(ruleState(rule(1, { mutedUntil: earlier }), [], now)).toBe("quiet")
  })
})

describe("ruleModel", () => {
  const rules = [
    rule(1, { name: "firing" }),
    rule(2, { name: "off", enabled: false }),
    rule(3, { name: "overridden", overrides: [override] }),
    rule(4, { name: "quiet", severity: "critical", selector: { node: "host*", key: "fs_usage/*", kinds: ["vm"], tags: ["prod"] } }),
    rule(5, { name: "muted", mutedUntil: later }),
  ]
  const model = ruleModel([issue(1, 1)], now)
  const ids = (list: Rule[]) => list.map((r) => r.id)

  const folders: FolderData = {
    folders: [
      { id: 1, parentId: null, name: "A", position: 0 },
      { id: 2, parentId: null, name: "B", position: 0 },
      { id: 3, parentId: null, name: "C", position: 0 },
    ],
    items: { "1": 1, "6": 1, "2": 2, "3": 2, "4": 3 },
  }

  it("rules rollup words", () => {
    // A second off rule beside the firing one; rule 2 is off beside the overridden one.
    const all = [...rules, rule(6, { name: "spare", enabled: false })]
    const rollups = buildOutline(model, all, folders, EMPTY_FILTER).groups.map((g) => g.rollup)
    expect(rollups.slice(0, 3)).toEqual([
      { word: "1 firing", tone: "blaze", total: 2 },
      { word: "1 overridden", tone: "ink2", total: 2 },
      { word: "all quiet", tone: "ink2", total: 1 },
    ])
    expect(model.rollup.map((r) => [r.state, r.tone, r.word(2)])).toEqual([
      ["firing", "blaze", "2 firing"],
      ["muted", "ochre", "2 muted"],
      ["overridden", "ink2", "2 overridden"],
      ["off", "ink2", "2 off"],
    ])
  })

  it("overridden and off rules do not open a folder", () => {
    expect(ids(rules.filter(model.opensFolder))).toEqual([1, 5])
    expect(ids(rules.filter(model.needsAttention))).toEqual([1, 3, 5])
    expect(model.needsAttention(rule(9, { enabled: false, overrides: [override] }))).toBe(true)
    expect(model.needsAttention(rule(9, { enabled: false }))).toBe(false)
  })

  it("has the chips of the hash query, each with its own predicate", () => {
    expect(model.chips.map((c) => [c.id, c.label, c.family])).toEqual([
      ["firing", "Firing", "status"],
      ["muted", "Muted", "status"],
      ["off", "Off", "status"],
      ["overrides", "Has overrides", "status"],
      ["critical", "Critical", "severity"],
      ["warning", "Warning", "severity"],
    ])
    const both = rule(1, { enabled: false, mutedUntil: later, overrides: [override] })
    expect(model.chips.filter((c) => c.test(both)).map((c) => c.id)).toEqual(["firing", "muted", "off", "overrides", "warning"])
    const of = (query: string) => ids(rules.filter((r) => matches(model, r, parseFilterHash(model, `#/rules?${query}`), null)))
    expect(of("state=off,muted")).toEqual([2, 5])
    expect(of("state=firing,critical")).toEqual([])
    expect(of("watches=disks")).toEqual([4])
  })

  it("searches name, node, key, kinds and tags", () => {
    expect(model.searchText(rules[3])).toEqual(["quiet", "host*", "fs_usage/*", "vm", "prod"])
    expect(model.ref(rules[3])).toBe("4")
    expect(model.screen).toBe("rules")
  })

  it("picks and groups by watches, groups by severity", () => {
    expect(model.pickers.map((p) => [p.key, p.label])).toEqual([["watches", "Watches"]])
    expect(model.pickers[0].options(rules)).toEqual([
      { value: "disks", label: "Disks and RAID" },
      { value: "machines", label: "Machines" },
    ])
    expect(model.groupings.map((g) => [g.id, g.label])).toEqual([
      ["folder", "Folder"],
      ["watches", "Watches"],
      ["severity", "Severity"],
    ])
    const labels = (tree: string) => buildOutline(model, rules, null, { ...EMPTY_FILTER, tree }).groups.map((g) => g.label)
    expect(labels("watches")).toEqual(["Disks and RAID", "Machines"])
    expect(labels("severity")).toEqual(["Critical", "Warning"])
  })
})

describe("ruleTime", () => {
  it("ruleTime joins its parts", () => {
    const open = [issue(1, 1, { opened: hoursAgo(1) }), issue(2, 1, { opened: hoursAgo(2), state: "snoozed" })]
    expect(ruleTime(rule(1, { mutedUntil: later }), open, now)).toBe(`for 2 h · muted until ${untilText(new Date(later), now)}`)
    expect(ruleTime(rule(1, { overrides: [override, { ...override, node: "host2" }] }), [], now)).toBe("2 overrides")
    expect(ruleTime(rule(1, { overrides: [override] }), [], now)).toBe("1 override")
    expect(ruleTime(rule(1, { mutedUntil: earlier }), [], now)).toBe("")
  })

  it("never reads for now and skips a time it cannot read", () => {
    expect(ruleTime(rule(1), [issue(1, 1, { opened: now.toISOString() })], now)).toBe("for 1 min")
    expect(ruleTime(rule(1), [issue(1, 1, { opened: "21:04" })], now)).toBe("")
  })
})

describe("sortRules", () => {
  it("sortRules keeps today's order", () => {
    const list = [
      rule(1, { name: "b" }),
      rule(2, { name: "off critical", enabled: false, severity: "critical" }),
      rule(3, { name: "z", severity: "critical" }),
      rule(4, { name: "a" }),
    ]
    expect(sortRules(list).map((r) => r.id)).toEqual([3, 4, 1, 2])
    expect(list.map((r) => r.id)).toEqual([1, 2, 3, 4])
    expect([...list].sort(ruleModel([], now).compare).map((r) => r.id)).toEqual([3, 4, 1, 2])
  })
})
