// The Rules screen's description for the shared outline.

import { isoTime, span, stateOf, type Issue } from "@/lib/issues"
import { activeUntil, untilText } from "@/lib/mute"
import type { Chip, ScreenModel } from "@/lib/outline"
import { compareRules, type Rule, type Severity } from "@/lib/rules"

export type RuleState = "firing" | "muted" | "overridden" | "off" | "quiet"
export type Watches = "smart" | "checks" | "disks" | "machines" | "other"

export const WATCHES_LABEL: Record<Watches, string> = {
  smart: "SMART",
  checks: "Checks",
  disks: "Disks and RAID",
  machines: "Machines",
  other: "Other",
}

const SEVERITY_LABEL: Record<Severity, string> = { critical: "Critical", warning: "Warning" }

const DISK_KEYS = ["fs_", "zfs_", "raid", "disk_"]
// md_ and ata_ must start a word: "systemd_" and "data_" are no disks.
const DISK_WORDS = /(^|[^a-z])(md|ata)_/
const MACHINE_KEYS = ["memory", "cpu", "load", "systemd", "kernel", "apt_", "ups_", "temp"]

// watchesOf is the family of the rule's item key; the first match wins.
export function watchesOf(r: Rule): Watches {
  const key = r.selector.key ?? ""
  const has = (words: string[]) => words.some((w) => key.includes(w))
  if (key.includes("smart_")) return "smart"
  if (key.startsWith("probe/")) return "checks"
  if (has(DISK_KEYS) || DISK_WORDS.test(key)) return "disks"
  if (r.type === "availability" || has(MACHINE_KEYS)) return "machines"
  return "other"
}

// openIssuesByRule keeps the open and snoozed issues under their rule's number.
export function openIssuesByRule(issues: Issue[]): Map<number, Issue[]> {
  const byRule = new Map<number, Issue[]>()
  for (const p of issues) {
    const state = stateOf(p)
    if (p.ruleId === undefined || (state !== "open" && state !== "snoozed")) continue
    const id = Number(p.ruleId)
    byRule.set(id, [...(byRule.get(id) ?? []), p])
  }
  return byRule
}

const muted = (r: Rule, now: Date) => activeUntil(r.mutedUntil, now) !== null
const overridden = (r: Rule) => (r.overrides?.length ?? 0) > 0

// ruleState is the worst thing to say about a rule; open holds its own issues.
export function ruleState(r: Rule, open: Issue[], now: Date): RuleState {
  if (open.length > 0) return "firing"
  if (muted(r, now)) return "muted"
  if (overridden(r)) return "overridden"
  return r.enabled ? "quiet" : "off"
}

const watchesGroup = (r: Rule) => ({ key: watchesOf(r), label: WATCHES_LABEL[watchesOf(r)] })

export function ruleModel(issues: Issue[], now: Date): ScreenModel<Rule> {
  const byRule = openIssuesByRule(issues)
  const firing = (r: Rule) => byRule.has(r.id)
  const state = (r: Rule) => ruleState(r, byRule.get(r.id) ?? [], now)
  const statusChip = (id: string, label: string, test: (r: Rule) => boolean): Chip<Rule> => ({ id, label, family: "status", test })
  const severityChip = (id: Severity): Chip<Rule> => ({ id, label: SEVERITY_LABEL[id], family: "severity", test: (r) => r.severity === id })

  return {
    screen: "rules",
    ref: (r) => String(r.id),
    state,
    rollup: [
      { state: "firing", tone: "blaze", word: (n) => `${n} firing` },
      { state: "muted", tone: "ochre", word: (n) => `${n} muted` },
      { state: "overridden", tone: "ink2", word: (n) => `${n} overridden` },
      { state: "off", tone: "ink2", word: (n) => `${n} off` },
    ],
    quiet: "all quiet",
    opensFolder: (r) => firing(r) || muted(r, now),
    needsAttention: (r) => firing(r) || muted(r, now) || overridden(r),
    searchText: (r) => [r.name, r.selector.node, r.selector.key, ...(r.selector.kinds ?? []), ...(r.selector.tags ?? [])],
    chips: [
      statusChip("firing", "Firing", firing),
      statusChip("muted", "Muted", (r) => muted(r, now)),
      statusChip("off", "Off", (r) => !r.enabled),
      statusChip("overrides", "Has overrides", overridden),
      severityChip("critical"),
      severityChip("warning"),
    ],
    pickers: [
      {
        key: "watches",
        label: "Watches",
        options: (rules) =>
          [...new Set(rules.map(watchesOf))]
            .map((value) => ({ value, label: WATCHES_LABEL[value] }))
            .sort((a, b) => a.label.localeCompare(b.label)),
        test: (r, v) => watchesOf(r) === v,
      },
    ],
    groupings: [
      { id: "folder", label: "Folder" },
      { id: "watches", label: "Watches", groupOf: watchesGroup },
      { id: "severity", label: "Severity", groupOf: (r) => ({ key: r.severity, label: SEVERITY_LABEL[r.severity] }) },
    ],
    compare: compareRules,
  }
}

// ruleTime says since when the rule fires (its oldest open issue), until when
// it is muted and how many overrides it has. It counts at least one minute.
export function ruleTime(r: Rule, open: Issue[], now: Date): string {
  const parts: string[] = []
  const opened = open.flatMap((p) => isoTime(p.opened)?.getTime() ?? [])
  if (opened.length) parts.push(`for ${span(Math.max(60, (now.getTime() - Math.min(...opened)) / 1000))}`)
  const until = activeUntil(r.mutedUntil, now)
  if (until) parts.push(`muted until ${untilText(until, now)}`)
  const n = r.overrides?.length ?? 0
  if (n > 0) parts.push(n === 1 ? "1 override" : `${n} overrides`)
  return parts.join(" · ")
}
