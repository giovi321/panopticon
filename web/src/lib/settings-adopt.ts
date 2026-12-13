import type { ConfigDoc, SchemaKey } from "@/lib/config"

// fileSettings counts the settings the config file sets that the database
// could hold instead: scalar keys (not bootstrap, not variable names, not
// sign-in off) and the items of list settings, AI targets left out (they move
// with their own "Move to database"). copied are those that already have a
// stored copy waiting behind the file.
export function fileSettings(doc: ConfigDoc, keys: SchemaKey[]): { total: number; copied: number } {
  let total = 0
  let copied = 0
  for (const k of keys) {
    if (k.secret || k.class === "bootstrap" || k.type === "list" || k.type === "map") continue
    const v = doc.values[k.path]
    if (v?.source !== "file") continue
    if (k.path === "auth.mode" && v.value === "none") continue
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
