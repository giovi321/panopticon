import type { ConfigDoc, SchemaKey } from "@/lib/config"

// Alias pairs (internal/settings/alias.go): the old triage limit keys and the
// task keys that replaced them are one setting under two names. Both names
// report the source of the winner, but only a name with its own stored row
// reports "overridden", and a name whose stored row is a database row before
// the aliasing reports it false, so one name of a copied pair can look
// uncopied.
const ALIAS_PAIRS: [string, string][] = [
  ["triage.min_interval", "ai.tasks.triage.min_interval"],
  ["triage.max_bundle_bytes", "ai.tasks.triage.max_bundle_bytes"],
]

function aliasOf(path: string): string | undefined {
  for (const [a, b] of ALIAS_PAIRS) {
    if (path === a) return b
    if (path === b) return a
  }
  return undefined
}

// fileSettings counts the settings the config file sets that the database
// could hold instead: scalar keys (not bootstrap, not variable names, not
// sign-in off) and the items of list settings, AI targets left out (they move
// with their own "Move to database"). copied are those that already have a
// stored copy waiting behind the file.
export function fileSettings(doc: ConfigDoc, keys: SchemaKey[]): { total: number; copied: number } {
  let total = 0
  let copied = 0
  const seen = new Set<string>()
  for (const k of keys) {
    if (k.secret || k.class === "bootstrap" || k.type === "list" || k.type === "map") continue
    const v = doc.values[k.path]
    if (v?.source !== "file") continue
    if (k.path === "auth.mode" && v.value === "none") continue
    const pair = aliasOf(k.path)
    const pv = pair ? doc.values[pair] : undefined
    if (pair && pv?.source === "file") {
      // One setting under two names: count it once, copied when either name
      // holds the stored copy.
      if (seen.has(pair)) continue
      seen.add(k.path)
      total++
      if (v.overridden || pv.overridden) copied++
      continue
    }
    total++
    if (v.overridden) copied++
  }
  for (const [list, items] of Object.entries(doc.lists ?? {})) {
    if (list === "ai.targets" || list === "auth.basic.users" || list === "history.openobserve.map") continue
    const hidden = new Set(items.filter((i) => i.source === "db" && i.hidden).map((i) => i.id))
    for (const i of items) {
      if (i.source !== "file") continue
      total++
      if (hidden.has(i.id)) copied++
    }
  }
  return { total, copied }
}
