import type { SchemaKey } from "@/lib/config"

// The settings search: a section matches when every word of the query is in
// its label, its keywords, or in the label or path of one of its settings.

export type SearchSection = { slug: string; label: string; keywords?: string }
export type SearchHit = { slug: string; label: string; keys: SchemaKey[] }

// Settings of the schema section "network" show on the Integrations page.
const PAGE_OF: Record<string, string> = { network: "integrations" }

export function pageOf(schemaSection: string): string {
  return PAGE_OF[schemaSection] ?? schemaSection
}

function words(q: string): string[] {
  return q.toLowerCase().split(/\s+/).filter(Boolean)
}

function all(ws: string[], text: string): boolean {
  const t = text.toLowerCase()
  return ws.every((w) => t.includes(w))
}

export function searchSettings(query: string, sections: SearchSection[], keys: SchemaKey[]): SearchHit[] {
  const ws = words(query)
  if (ws.length === 0) return sections.map((s) => ({ slug: s.slug, label: s.label, keys: [] }))
  const hits: SearchHit[] = []
  for (const s of sections) {
    const own = all(ws, `${s.label} ${s.keywords ?? ""}`)
    const found = keys.filter((k) => pageOf(k.section) === s.slug && all(ws, `${k.label} ${k.path}`))
    if (own || found.length > 0) hits.push({ slug: s.slug, label: s.label, keys: found })
  }
  return hits
}
