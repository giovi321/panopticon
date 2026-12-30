// The Checks screen's description for the shared outline.

import { compareChecks, type CheckRow } from "@/lib/checks"
import { span } from "@/lib/issues"
import type { Chip, ScreenModel } from "@/lib/outline"

const needsAttention = (r: CheckRow) => r.state === "down" || r.state === "unknown"

const stateChip = (id: CheckRow["state"], label: string): Chip<CheckRow> => ({ id, label, family: "state", test: (r) => r.state === id })
const originChip = (id: CheckRow["origin"], label: string): Chip<CheckRow> => ({ id, label, family: "origin", test: (r) => r.origin === id })

// options gives each value once, sorted by its label.
function options(rows: CheckRow[], of: (r: CheckRow) => { value: string; label: string }) {
  const byValue = new Map(rows.map((r) => [of(r).value, of(r)]))
  return [...byValue.values()].sort((a, b) => a.label.localeCompare(b.label))
}

const nodeOf = (r: CheckRow) => ({ value: r.node, label: r.nodeName })
const typeOf = (r: CheckRow) => ({ value: r.type, label: r.type })

export const checkModel: ScreenModel<CheckRow> = {
  screen: "checks",
  ref: (r) => r.ref,
  state: (r) => r.state,
  rollup: [
    { state: "down", tone: "blaze", word: (n) => `${n} down` },
    { state: "unknown", tone: "ochre", word: (n) => `${n} unknown` },
    { state: "paused", tone: "ink2", word: (n) => `${n} paused` },
  ],
  quiet: "all up",
  opensFolder: needsAttention,
  needsAttention,
  searchText: (r) => [r.id, r.node, r.nodeName, r.target, r.type, `probe/${r.id}`],
  chips: [
    stateChip("down", "Down"),
    stateChip("unknown", "Unknown"),
    stateChip("up", "Up"),
    stateChip("paused", "Paused"),
    originChip("map", "Map"),
    originChip("config", "Config"),
  ],
  pickers: [
    { key: "node", label: "Node", options: (rows) => options(rows, nodeOf), test: (r, v) => r.node === v },
    { key: "type", label: "Type", options: (rows) => options(rows, typeOf), test: (r, v) => r.type === v },
  ],
  groupings: [
    { id: "folder", label: "Folder" },
    { id: "node", label: "Node", groupOf: (r) => ({ key: r.node, label: r.nodeName }) },
    { id: "type", label: "Type", groupOf: (r) => ({ key: r.type, label: r.type }) },
  ],
  compare: compareChecks,
}

// checkTime is how long the check has been in its state, "" when that is not
// known. It counts at least one minute, so it never reads "for now".
export function checkTime(r: CheckRow, now: Date): string {
  if (!r.since) return ""
  return `for ${span(Math.max(60, (now.getTime() - new Date(r.since).getTime()) / 1000))}`
}
