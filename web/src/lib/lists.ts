// List settings that keep rows in the database: the fields of each list, how a
// row becomes a form and back, and the save of a whole list.

import { checkValue, durationText, type ListItem, type Raw, type SchemaKey } from "@/lib/config"

export type FieldKind = "text" | "int" | "duration" | "bool" | "tri" | "enum" | "strings" | "ref"

export type ListField = {
  name: string
  label: string
  kind: FieldKind
  options?: string[]
  hint?: string
  required?: boolean
  // idPart fields make up the id of the row, which is fixed once it exists.
  idPart?: boolean
  // onlyFor names the values of the row's type field this field applies to.
  // For another type it is hidden and left out of the row.
  onlyFor?: string[]
}

// applies says whether the field belongs to a row with the form values v.
export function applies(f: ListField, v: Record<string, Raw>): boolean {
  return !f.onlyFor || f.onlyFor.includes(String(v.type ?? ""))
}

export type ListSpec = {
  path: string
  noun: string
  fields: ListField[]
  // idOf is the id of a row from its form values.
  idOf: (v: Record<string, Raw>) => string
}

const REF_HINT = "A reference: secret:NAME, env:PANOPTICON_INT_NAME or file:NAME. Never the secret itself"

export const LIST_SPECS: Record<string, ListSpec> = {
  "probes.checks": {
    path: "probes.checks",
    noun: "check",
    idOf: (v) => (String(v.node ?? "").trim() && String(v.id ?? "").trim() ? `${String(v.node).trim()}/${String(v.id).trim()}` : ""),
    fields: [
      { name: "node", label: "Node", kind: "text", required: true, idPart: true },
      { name: "id", label: "Check id", kind: "text", required: true, idPart: true },
      { name: "type", label: "Type", kind: "enum", options: ["tcp", "http", "tls", "dns"], required: true },
      { name: "target", label: "Target", kind: "text", required: true },
      { name: "record", label: "Record type", kind: "enum", options: ["A", "AAAA", "CNAME", "MX", "TXT", "NS", "SRV", "PTR"], onlyFor: ["dns"] },
      { name: "resolver", label: "Resolver", kind: "text", onlyFor: ["dns"] },
      { name: "expect", label: "Expected answers", kind: "strings", onlyFor: ["dns"] },
      { name: "interval", label: "Interval", kind: "duration" },
      { name: "timeout", label: "Timeout", kind: "duration" },
      { name: "down_after", label: "Down after failures", kind: "int" },
      { name: "back_after", label: "Up after successes", kind: "int" },
      { name: "expect_status", label: "Expected status", kind: "int", onlyFor: ["http"] },
      { name: "keyword", label: "Keyword in the body", kind: "text", onlyFor: ["http"] },
      { name: "json_path", label: "JSON path", kind: "text", onlyFor: ["http"] },
      { name: "json_expect", label: "Expected JSON value", kind: "text", onlyFor: ["http"] },
      { name: "insecure", label: "Skip certificate check", kind: "bool" },
      { name: "affects_node", label: "Decides the node's availability", kind: "tri" },
      { name: "expect_failure", label: "Healthy only while it does not answer", kind: "bool" },
    ],
  },
  "probes.groups": {
    path: "probes.groups",
    noun: "group",
    idOf: (v) => String(v.node ?? "").trim(),
    fields: [
      { name: "node", label: "Node", kind: "text", required: true, idPart: true },
      { name: "min_down", label: "Down when this many members are down", kind: "int" },
      { name: "members", label: "Members", kind: "strings" },
    ],
  },
  "ingest.senders": {
    path: "ingest.senders",
    noun: "sender",
    idOf: (v) => String(v.name ?? "").trim(),
    fields: [
      { name: "name", label: "Name", kind: "text", required: true, idPart: true },
      { name: "token_env", label: "Token", kind: "ref", hint: REF_HINT },
    ],
  },
}

export { REF_HINT }

// valuesOf is the form of a stored row.
export function valuesOf(spec: ListSpec, cfg: Record<string, unknown>): Record<string, Raw> {
  const out: Record<string, Raw> = {}
  for (const f of spec.fields) {
    const v = cfg[f.name]
    switch (f.kind) {
      case "bool":
        out[f.name] = v === true
        break
      case "tri":
        out[f.name] = v === true ? "yes" : v === false ? "no" : ""
        break
      case "strings":
        out[f.name] = Array.isArray(v) ? v.join(", ") : ""
        break
      case "duration":
        out[f.name] = typeof v === "string" ? durationText(v) : ""
        break
      default:
        out[f.name] = v === undefined || v === null ? "" : String(v)
    }
  }
  return out
}

// rowOf is the row to send: the stored row with the form's fields applied, so
// fields the form does not know stay as they are and an emptied field is left
// out.
export function rowOf(spec: ListSpec, base: Record<string, unknown>, v: Record<string, Raw>): Record<string, unknown> {
  const row: Record<string, unknown> = { ...base }
  for (const f of spec.fields) {
    delete row[f.name]
    if (!applies(f, v)) continue
    const raw = v[f.name]
    const text = String(raw ?? "").trim()
    switch (f.kind) {
      case "bool":
        if (raw === true) row[f.name] = true
        break
      case "tri":
        if (text === "yes") row[f.name] = true
        if (text === "no") row[f.name] = false
        break
      case "int":
        if (text !== "") row[f.name] = Number(text)
        break
      case "strings": {
        // An unedited list goes back as stored: a value may hold a comma.
        const stored = base[f.name]
        if (Array.isArray(stored) && stored.length && stored.join(", ").trim() === text) {
          row[f.name] = stored
          break
        }
        const l = text.split(/[,\n]/).map((x) => x.trim()).filter(Boolean)
        if (l.length) row[f.name] = l
        break
      }
      default:
        if (text !== "") row[f.name] = text
    }
  }
  return row
}

// checkRow is the browser's check of a row's form; it answers the message of
// the first field that fails, with the field's name.
export function checkRow(spec: ListSpec, v: Record<string, Raw>): { field: string; message: string } | null {
  for (const f of spec.fields) {
    if (!applies(f, v)) continue
    const text = String(v[f.name] ?? "").trim()
    if (f.required && text === "") return { field: f.name, message: "is required" }
    if (text === "") continue
    if (text === "(withheld)") return { field: f.name, message: "is hidden here; enter this value again" }
    const key = { path: f.name, section: "", label: f.label, type: f.kind === "text" ? "string" : f.kind, class: "hot", secret: false, enum: f.options } as SchemaKey
    if (f.kind === "int" || f.kind === "duration" || f.kind === "enum") {
      const m = checkValue(key, text)
      if (m) return { field: f.name, message: m }
    }
    if (f.kind === "ref" && !/^(secret|env|file):\S+$/.test(text)) return { field: f.name, message: "must be a reference: secret:NAME, env:PANOPTICON_INT_NAME or file:NAME" }
  }
  return null
}

// The stored-secret name of a field of a row (the name a secret: reference
// of that row must carry).
export function rowSecretName(list: string, id: string, field: string): string {
  return `list:${list}/${id}/${field}`
}

export type ListSave =
  | { kind: "saved"; changed: string[] }
  | { kind: "conflict"; message: string; keys: string[] }
  | { kind: "invalid"; message: string; item?: string; field?: string }
  | { kind: "failed"; message: string }

// saveList replaces the stored rows of one list with rows: every row that is
// to stay, the unchanged ones too.
export async function saveList(f: typeof fetch, section: string, list: string, rows: Record<string, unknown>[]): Promise<ListSave> {
  let res: Response
  try {
    res = await f(`/api/config/${encodeURIComponent(section)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json", Accept: "application/json" },
      body: JSON.stringify({ list, rows }),
    })
  } catch {
    return { kind: "failed", message: "Panopticon could not be reached" }
  }
  const data = (await res.json().catch(() => ({}))) as { error?: string; keys?: string[]; changed?: string[]; item?: string; field?: string }
  if (res.ok) return { kind: "saved", changed: data.changed ?? [] }
  const message = data.error || `the save answered ${res.status}`
  if (res.status === 409) return { kind: "conflict", message, keys: data.keys ?? [] }
  // A refusal may name the row and the field (a dotted path in the row).
  if (res.status === 400) return { kind: "invalid", message, ...(data.item ? { item: data.item } : {}), ...(data.field ? { field: data.field } : {}) }
  return { kind: "failed", message }
}

// hiddenLine says a stored row is hidden by an environment row.
export function hiddenLine(id: string): string {
  return `${id} is hidden by the row of the same id set in the environment`
}

// storedItems are the rows of a list that the database holds, in order.
export function storedItems(items: ListItem[]): ListItem[] {
  return items.filter((i) => i.source === "db")
}

// withSaved marks a list as saved (the "Saved." notice shows) or clears the
// mark. The page keeps these marks, because the editor of a list is mounted
// again with the reloaded rows after a save.
export function withSaved(saved: string[], list: string, shown: boolean): string[] {
  const rest = saved.filter((x) => x !== list)
  return shown ? [...rest, list] : rest
}
