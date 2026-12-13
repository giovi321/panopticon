import type { PickOption } from "@/lib/option-picker"

// History sources: the model of GET /api/history/sources and the words the
// Settings page and the series and rule-test pickers use for a source. A source
// is an integration instance id, "own", or (old files) a type name that stands
// for every instance of that type.

export type HistoryCandidate = { id: string; name: string; type: string; typeName: string; enabled: boolean }
export type HistoryMissing = { id: string; why: string }
export type HistoryLegacyKey = { key: string; source: string }

export type HistorySources = {
  enabled: boolean
  order: string[]
  labels?: Record<string, string>
  configured?: string[]
  missing?: HistoryMissing[]
  candidates?: HistoryCandidate[]
  legacyKeys?: HistoryLegacyKey[]
  notice?: string
}

export const OWN_SOURCE = "own"

// LEGACY_TYPES are the type names old files still use: each means every
// enabled instance of that type that serves history.
export const LEGACY_TYPES: Record<string, string> = {
  home_assistant: "every Home Assistant instance",
  openobserve: "every OpenObserve instance",
}

// FIXED_LABELS are the words used when the server sends no label.
const FIXED_LABELS: Record<string, string> = {
  home_assistant: "Home Assistant",
  openobserve: "OpenObserve",
  own: "own history",
  none: "no history",
}

// sourceLabel is the server's label, then the fixed words, then the raw name.
export function sourceLabel(name: string, labels?: Record<string, string>): string {
  return labels?.[name] || FIXED_LABELS[name] || name
}

export type SourceKind = "instance" | "own" | "legacy" | "missing"

export type SourceEntry = {
  id: string
  title: string
  meta?: string
  kind: SourceKind
  note?: string
  // off marks an instance that is switched off: kept in the list, skipped when asking.
  off?: boolean
}

const MISSING_DEFAULT = "No integration instance has this id"

// missingReason is why the server skips an id, or a default sentence.
export function missingReason(id: string, h: HistorySources | null | undefined): string {
  const m = h?.missing?.find((x) => x.id === id)
  const why = m?.why?.trim()
  if (!why) return MISSING_DEFAULT
  return why.charAt(0).toUpperCase() + why.slice(1)
}

// sourceEntry says what one stored value of history.sources is. Before the
// answer has loaded an instance id is shown as it is.
export function sourceEntry(id: string, h: HistorySources | null | undefined): SourceEntry {
  if (id === OWN_SOURCE) return { id, title: "Own history", meta: OWN_SOURCE, kind: "own" }
  const legacy = LEGACY_TYPES[id]
  if (legacy) {
    const t = legacy.charAt(0).toUpperCase() + legacy.slice(1)
    const fromFile = !!h?.legacyKeys?.some((k) => k.key === "history.sources" && k.source === "file")
    return { id, title: t, meta: id, kind: "legacy", note: fromFile ? "Old name from the config file. Pick the instances by hand to replace it" : undefined }
  }
  const c = h?.candidates?.find((x) => x.id === id)
  if (c) {
    return { id, title: c.name || c.id, meta: [c.typeName || c.type, c.id].filter(Boolean).join(", "), kind: "instance", off: !c.enabled, note: c.enabled ? undefined : "Switched off, skipped while asking" }
  }
  if (!h) return { id, title: id, kind: "instance" }
  return { id, title: id, kind: "missing", note: missingReason(id, h) }
}

// sourceEntries is the whole stored list, in order.
export function sourceEntries(value: string[], h: HistorySources | null | undefined): SourceEntry[] {
  return value.map((id) => sourceEntry(id, h))
}

// addOptions are the sources not yet in the list: every instance whose type
// serves history (a switched off one is marked) and own history.
export function addOptions(value: string[], h: HistorySources | null | undefined): PickOption[] {
  const out: PickOption[] = []
  for (const c of h?.candidates ?? []) {
    if (value.includes(c.id)) continue
    out.push({ value: c.id, label: c.name || c.id, meta: [c.typeName || c.type, c.id].filter(Boolean).join(", "), note: c.enabled ? undefined : "Switched off" })
  }
  if (!value.includes(OWN_SOURCE)) out.push({ value: OWN_SOURCE, label: "Own history", meta: OWN_SOURCE })
  return out
}

// moveItem swaps an entry with its neighbour; out of range is no move.
export function moveItem<T>(list: T[], i: number, d: number): T[] {
  const j = i + d
  if (i < 0 || i >= list.length || j < 0 || j >= list.length) return list
  const out = [...list]
  ;[out[i], out[j]] = [out[j], out[i]]
  return out
}

// splitSources reads the comma text a strings setting travels as.
export function splitSources(raw: string): string[] {
  const out: string[] = []
  for (const x of raw.split(",")) {
    const t = x.trim()
    if (t && !out.includes(t)) out.push(t)
  }
  return out
}

// joinSources is the text form of a list.
export function joinSources(list: string[]): string {
  return list.join(", ")
}

// historyLegacyLines tell which old keys to remove now that the sources are
// integrations: one line per place they are still set.
export function historyLegacyLines(keys: HistoryLegacyKey[] | undefined): string[] {
  const list = keys ?? []
  const out: string[] = []
  const file = list.filter((k) => k.source === "file")
  const fileOld = file.filter((k) => k.key !== "history.sources").map((k) => k.key)
  const env = list.filter((k) => k.source === "env").map((k) => k.key)
  const db = list.filter((k) => k.source === "db").map((k) => k.key)
  const other = list.filter((k) => !["file", "env", "db"].includes(k.source)).map((k) => k.key)
  if (fileOld.length) out.push(`Delete these keys from the config file: ${fileOld.join(", ")}.`)
  if (file.some((k) => k.key === "history.sources")) out.push("In the config file, replace the type names in history.sources with the instance ids listed here.")
  if (env.length) out.push(`Remove the environment variables for ${env.join(", ")}.`)
  if (db.length) out.push(`Clear the stored values of ${db.join(", ")}.`)
  if (other.length) out.push(`Remove ${other.join(", ")}.`)
  return out
}

// historyNotices are the messages the History sources page shows about the
// move to integrations: the server's notice, then what to delete.
export function historyNotices(h: HistorySources | null | undefined): { notice: string; legacy: string[] } {
  return { notice: h?.notice?.trim() ?? "", legacy: historyLegacyLines(h?.legacyKeys) }
}

// sourceChoices are the values of a source picker: automatic, then every
// configured source in ask order.
export function sourceChoices(h: HistorySources | null | undefined): string[] {
  return ["auto", ...(h?.order ?? [])]
}

// readableSource is the picker's text for one choice: "auto" names the order.
export function sourceOption(name: string, order: string[], labels?: Record<string, string>): string {
  if (name === "auto") return order.length ? `Automatic: ${order.map((s) => sourceLabel(s, labels)).join(", then ")}` : "Automatic"
  const l = sourceLabel(name, labels)
  return l.charAt(0).toUpperCase() + l.slice(1)
}
