import { span } from "@/lib/issues"

// Integration model for Settings > Integrations. Mirrors /api/integrations
// (internal/integrations/ops.go, schema.go, runner.go).

export type FieldType = "string" | "node" | "url" | "int" | "duration" | "bool" | "enum" | "list" | "object" | "secret_ref"

export type Field = {
  key: string
  label: string
  type: FieldType
  required?: boolean
  default?: unknown
  help?: string
  placeholder?: string
  group?: string
  advanced?: boolean
  options?: { value: string; label: string }[]
  min?: number
  max?: number
  schemes?: string[]
  widget?: string
}

export type Schema = { fields: Field[]; urlField?: string }

export type IntegrationType = {
  id: string
  name: string
  description: string
  version: string
  docs?: string
  mode: "poll" | "push"
  capabilities?: string[]
  keyPrefix: string
  schemaVersion: number
  icon?: string
  schema: Schema
  intervalSeconds?: number
}

export type Status = "ok" | "degraded" | "error" | "disabled" | "starting"

export type Health = {
  status: Status
  detail?: string
  lastOkAt?: string
  lastError?: string
  lastErrorAt?: string
  lastMessageAt?: string
  lastRunMs: number
  nodes: number
  proposed: number
  items: number
  errors?: { at: string; error: string }[]
}

export type Instance = {
  id: string
  type: string
  typeName: string
  name: string
  enabled: boolean
  managedBy: "ui" | "file"
  config: Record<string, unknown>
  secretHosts: Record<string, string>
  reselect?: string[]
  schemaVersion: number
  built: boolean
  createdAt: string
  updatedAt: string
  health: Health
}

export type SecretRefs = { secretsDir: boolean; sealed?: boolean; envPrefix: string; refs: { ref: string; set: boolean }[] }

export type TestAnswer = { ok: boolean; summary: string; version?: string; counts?: Record<string, number>; durationMs: number }

export type Tone = "quiet" | "ochre" | "blaze" | "off"

// healthLine is the instance's health in words, quiet when fine (DESIGN:
// quiet when healthy, ochre when late, blaze when broken).
export function healthLine(h: Health, now = Date.now()): { tone: Tone; text: string } {
  const since = (iso?: string) => (iso ? span(Math.max(0, Math.round((now - new Date(iso).getTime()) / 1000))) : "")
  switch (h.status) {
    case "disabled":
      return { tone: "off", text: "switched off" }
    case "starting":
      return { tone: "quiet", text: "starting" }
    case "error":
      return { tone: "blaze", text: h.detail || h.lastError || "failing" }
    case "degraded":
      return { tone: "ochre", text: h.detail || "degraded" }
  }
  const ago = since(h.lastOkAt)
  if (!ago) return { tone: "quiet", text: "reporting" }
  return { tone: "quiet", text: ago === "now" ? "reporting, last success now" : `reporting, last success ${ago} ago` }
}

// counts says what an instance brings in.
export function countsLine(h: Health): string {
  const parts = [`${h.nodes} ${h.nodes === 1 ? "node" : "nodes"}`, `${h.items} ${h.items === 1 ? "item" : "items"}`]
  if (h.proposed > 0) parts.push(`${h.proposed} waiting to be added`)
  return parts.join(", ")
}

// Form values are kept as text, booleans and line lists while editing.
export type FormValue = string | boolean
export type FormValues = Record<string, FormValue>

export function initialValues(schema: Schema, config: Record<string, unknown> = {}): FormValues {
  const out: FormValues = {}
  for (const f of schema.fields) {
    const v = f.key in config ? config[f.key] : f.default
    out[f.key] = toForm(f, v)
  }
  return out
}

function toForm(f: Field, v: unknown): FormValue {
  if (f.type === "bool") return v === true
  if (v === undefined || v === null) return ""
  if (f.type === "list") return Array.isArray(v) ? v.join("\n") : String(v)
  if (f.type === "object") return JSON.stringify(v, null, 2)
  return String(v)
}

// fromForm turns a form value into the config value the API takes; an
// empty optional field is left out (undefined).
export function fromForm(f: Field, v: FormValue): { value?: unknown; error?: string } {
  if (f.type === "bool") return { value: v === true }
  const s = typeof v === "string" ? v.trim() : ""
  if (s === "") return {}
  switch (f.type) {
    case "int": {
      const n = Number(s)
      if (!Number.isInteger(n)) return { error: "a whole number" }
      return { value: n }
    }
    case "list":
      return {
        value: s
          .split(/[\n,]/)
          .map((x) => x.trim())
          .filter(Boolean),
      }
    case "object":
      try {
        return { value: JSON.parse(s) }
      } catch {
        return { error: "not valid JSON" }
      }
  }
  return { value: s }
}

// hostOf is the host:port of a URL, lower case, as the server binds secrets.
export function hostOf(url: string): string {
  try {
    return new URL(url).host.toLowerCase()
  } catch {
    return ""
  }
}

// buildConfig turns the form into a config. With saved (an edit), only the
// fields that changed are sent, and a secret field is sent only when it was
// selected again, so the server can tell a re-selected secret from an old
// one.
export function buildConfig(
  schema: Schema,
  values: FormValues,
  opts: { saved?: Record<string, unknown>; touched?: Set<string> } = {},
): { config: Record<string, unknown>; errors: Record<string, string> } {
  const config: Record<string, unknown> = {}
  const errors: Record<string, string> = {}
  for (const f of schema.fields) {
    const { value, error } = fromForm(f, values[f.key])
    if (error) {
      errors[f.key] = error
      continue
    }
    if (value === undefined && f.required) {
      errors[f.key] = `${f.label.toLowerCase()} is required`
      continue
    }
    if (!opts.saved) {
      if (value !== undefined) config[f.key] = value
      continue
    }
    if (f.type === "secret_ref") {
      if (opts.touched?.has(f.key)) config[f.key] = value ?? null
      continue
    }
    const before = opts.saved[f.key]
    if (JSON.stringify(before ?? null) !== JSON.stringify(value ?? null)) config[f.key] = value ?? null
  }
  return { config, errors }
}

// secretsToReselect lists the secret fields that must be selected again:
// the URL's host differs from the one the secret was saved with.
export function secretsToReselect(schema: Schema, values: FormValues, hosts: Record<string, string>, touched: Set<string>): string[] {
  if (!schema.urlField) return []
  const host = hostOf(String(values[schema.urlField] ?? ""))
  return schema.fields
    .filter((f) => f.type === "secret_ref" && values[f.key] && !touched.has(f.key) && f.key in hosts && hosts[f.key] !== host)
    .map((f) => f.key)
}

// fieldErrors splits the server's error text ("config.url: ...", one per
// line) into messages per field and the rest.
export function fieldErrors(text: string): { byField: Record<string, string>; rest: string[] } {
  const byField: Record<string, string> = {}
  const rest: string[] = []
  for (const raw of text.split("\n")) {
    const line = raw.replace(/^invalid: /, "").trim()
    if (!line) continue
    const m = /^config\.([a-z0-9_]+(?:\[\d+\](?:\.[a-z0-9_]+)?)?): (.*)$/.exec(line)
    if (m && !byField[m[1]]) byField[m[1]] = m[2]
    else rest.push(line)
  }
  return { byField, rest }
}

// Panel in the hash: #/settings/integrations/new, .../<id>.
export type Panel = { kind: "none" } | { kind: "new"; type?: string } | { kind: "edit"; id: string }

export function panelFromHash(hash: string): Panel {
  const m = /^#\/settings\/integrations\/([^/?]+)(?:\/([^/?]+))?\/?$/.exec(hash)
  if (!m) return { kind: "none" }
  const a = decodeURIComponent(m[1])
  if (a === "new") return m[2] ? { kind: "new", type: decodeURIComponent(m[2]) } : { kind: "new" }
  return { kind: "edit", id: a }
}

export function panelHref(p: Panel): string {
  switch (p.kind) {
    case "none":
      return "#/settings/integrations"
    case "new":
      return p.type ? `#/settings/integrations/new/${encodeURIComponent(p.type)}` : "#/settings/integrations/new"
    case "edit":
      return `#/settings/integrations/${encodeURIComponent(p.id)}`
  }
}

// matchType filters the catalogue by name, description or id.
export function matchType(t: IntegrationType, q: string): boolean {
  const s = q.trim().toLowerCase()
  if (!s) return true
  return [t.name, t.description, t.id].some((x) => x.toLowerCase().includes(s))
}

// pasteKeyName is the default file name for a pasted key: the instance id
// and the field key, reduced to the characters a secret file name allows.
export function pasteKeyName(instance: string, field: string): string {
  const clean = (x: string) => x.replace(/[^A-Za-z0-9._-]+/g, "_").replace(/\.{2,}/g, ".")
  const name = `${clean(instance)}_${clean(field)}`.replace(/^[^A-Za-z0-9]+/, "")
  return name.slice(0, 128)
}

export type SecretStore = "sealed" | "file"

// secretStore is where a typed secret goes: sealed in the database when the
// host has a secrets key, a file under secrets_dir otherwise, nowhere when it
// has neither (the field then takes a reference only).
export function secretStore(refs: Pick<SecretRefs, "secretsDir" | "sealed"> | null | undefined): SecretStore | null {
  if (!refs) return null
  if (refs.sealed === true) return "sealed"
  return refs.secretsDir ? "file" : null
}

// secretNoun is what the control calls the value: a field named password
// holds a password, the others a secret (a pasted key for the file store).
export function secretNoun(field: string, store: SecretStore): string {
  if (/pass(word|wd)?$/i.test(field)) return "password"
  return store === "sealed" ? "secret" : "key"
}

// newToken is the random part of the name a not yet saved instance uses for
// its sealed secrets: six hex digits.
export function newToken(random: () => number = Math.random): string {
  let out = ""
  for (let i = 0; i < 6; i++) out += Math.floor(random() * 16).toString(16)
  return out
}

// sealedSecretName is the name a sealed secret of an instance is stored under:
// int.<instance id>.<field>, or int.new-<token>.<field> before the instance
// has an id. The name keeps to what the server accepts.
export function sealedSecretName(instance: string | undefined, field: string, token: string): string {
  const clean = (x: string) => x.toLowerCase().replace(/[^a-z0-9._-]+/g, "-")
  const who = instance ? clean(instance) : `new-${clean(token)}`
  return `int.${who}.${clean(field)}`.slice(0, 128)
}

// storeSecret sends a typed secret to the host: a file under secrets_dir by
// default, sealed in the database when store is "sealed". The answer is the
// reference only; the value is never read back.
export async function storeSecret(name: string, value: string, store: SecretStore = "file"): Promise<{ ok: true; ref: string } | { ok: false; error: string }> {
  try {
    const r = await fetch(`/api/integration-secrets/${encodeURIComponent(name)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json", Accept: "application/json" },
      body: JSON.stringify(store === "sealed" ? { value, store } : { value }),
    })
    if (!r.ok) return { ok: false, error: await apiError(r) }
    const a = (await r.json()) as { ref: string }
    return { ok: true, ref: a.ref }
  } catch {
    return { ok: false, error: "Panopticon did not answer. Check the connection and try again" }
  }
}

// secretUrl is the address that says whether a stored secret exists.
export function secretUrl(name: string, store: SecretStore): string {
  return `/api/integration-secrets/${encodeURIComponent(name)}${store === "sealed" ? "?store=sealed" : ""}`
}

// refName is the stored name a reference holds: secret:NAME and file:NAME.
export function refName(ref: string): { store: SecretStore; name: string } | null {
  if (ref.startsWith("secret:")) return { store: "sealed", name: ref.slice(7) }
  if (ref.startsWith("file:")) return { store: "file", name: ref.slice(5) }
  return null
}

// ---- field groups ----

// GROUP_GATE names the switch that turns a group of fields on or off.
const GROUP_GATE: Record<string, string> = { "Server-status agents": "agents" }

export type FieldGroup = { name: string; gate?: Field; fields: Field[]; off: boolean }

// fieldGroups splits the fields to show into the ungrouped ones and the named
// groups. A group with a gate switch is off when the switch is; its other
// fields are then disabled, not hidden, so the values stay in view.
export function fieldGroups(fields: Field[], values: FormValues): { plain: Field[]; groups: FieldGroup[] } {
  const plain: Field[] = []
  const groups: FieldGroup[] = []
  for (const f of fields) {
    if (!f.group) {
      plain.push(f)
      continue
    }
    let g = groups.find((x) => x.name === f.group)
    if (!g) {
      g = { name: f.group, fields: [], off: false }
      groups.push(g)
    }
    if (GROUP_GATE[f.group] === f.key && f.type === "bool") g.gate = f
    else g.fields.push(f)
  }
  for (const g of groups) g.off = !!g.gate && values[g.gate.key] !== true
  return { plain, groups }
}

// formField is whether a field is drawn by the generic form: a field with a
// widget is drawn by that widget's own control, and only the broker picker
// is part of the form.
export function formField(f: Field): boolean {
  return !f.widget || f.widget === "mqtt-broker" || f.widget === MAP_WIDGET
}

// The OpenObserve key map: a JSON array of {key, query} entries, each a glob
// over item keys and the PromQL that serves it. In the form it is kept as the
// JSON text of the array, like every object field.
export const MAP_WIDGET = "openobserve-map"

export type MapRow = { key: string; query: string }

// mapRows reads the form text of a map field. Empty text is no rows; text
// that is not an array of objects is null, and the field falls back to the
// JSON box so nothing is lost.
export function mapRows(text: string): MapRow[] | null {
  const t = text.trim()
  if (t === "") return []
  let v: unknown
  try {
    v = JSON.parse(t)
  } catch {
    return null
  }
  if (!Array.isArray(v)) return null
  const out: MapRow[] = []
  for (const e of v) {
    if (e === null || typeof e !== "object" || Array.isArray(e)) return null
    const r = e as Record<string, unknown>
    if ((r.key !== undefined && typeof r.key !== "string") || (r.query !== undefined && typeof r.query !== "string")) return null
    out.push({ key: (r.key as string | undefined) ?? "", query: (r.query as string | undefined) ?? "" })
  }
  return out
}

// mapText is the form text of rows; no rows is empty text.
export function mapText(rows: MapRow[]): string {
  return rows.length === 0 ? "" : JSON.stringify(rows.map((r) => ({ key: r.key, query: r.query })), null, 2)
}

export type EntryErrors = Record<number, { entry?: string; key?: string; query?: string }>

// entryErrors picks the per-entry messages of one list field out of the
// field errors: config.map[2].query arrives as "map[2].query", config.map[2]
// as "map[2]".
export function entryErrors(errors: Record<string, string>, field: string): EntryErrors {
  const out: EntryErrors = {}
  const re = new RegExp(`^${field.replace(/[^a-z0-9_]/gi, "")}\\[(\\d+)\\](?:\\.(key|query))?$`)
  for (const [k, msg] of Object.entries(errors)) {
    const m = re.exec(k)
    if (!m) continue
    const i = Number(m[1])
    const e = (out[i] ??= {})
    if (m[2] === "key") e.key = msg
    else if (m[2] === "query") e.query = msg
    else e.entry = msg
  }
  return out
}

// entryProblems counts the entries that carry a message.
export function entryProblems(e: EntryErrors): number {
  return Object.values(e).filter((m) => !!(m.entry || m.key || m.query)).length
}

// apiError reads the error text of an API answer.
export async function apiError(r: Response): Promise<string> {
  const body = (await r.json().catch(() => null)) as { error?: string } | null
  return body?.error ?? `Panopticon answered ${r.status}`
}

// A push the instance received (GET /api/integrations/{id}/receipts).
export type Receipt = {
  id: number
  instance: string
  at: string
  sender: string
  size: number
  preview: string
  truncated?: boolean
  accepted: boolean
  error?: string
  nodes: number
  links: number
  items: number
  complete?: boolean
  waiting?: string[]
  waitingCount: number
}

// sizeText is a body size: "212 B", "3.4 KB", "1.2 MB".
export function sizeText(n: number): string {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(n < 10 * 1024 ? 1 : 0)} KB`
  return `${(n / 1024 / 1024).toFixed(1)} MB`
}

const plural = (n: number, one: string, many = one + "s") => `${n} ${n === 1 ? one : many}`

// receiptEffect says what an accepted push did.
export function receiptEffect(r: Receipt): string {
  const parts = [plural(r.nodes, "node"), plural(r.links, "link"), plural(r.items, "item")]
  let s = `Applied ${parts.join(", ")}`
  if (r.complete) s += ", full snapshot"
  if (r.waitingCount > 0) s += `; ${r.waitingCount} in the inbox`
  return s
}

// pushUrl is the address a sender posts to.
export function pushUrl(origin: string, id: string): string {
  return `${origin.replace(/\/$/, "")}/api/integrations/${encodeURIComponent(id)}/push`
}

// previewText indents a preview that is whole JSON; a cut or invalid one is
// shown as stored.
export function previewText(r: Pick<Receipt, "preview" | "truncated">): string {
  if (r.truncated) return r.preview
  try {
    return JSON.stringify(JSON.parse(r.preview), null, 2)
  } catch {
    return r.preview
  }
}
