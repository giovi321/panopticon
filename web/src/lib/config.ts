// Settings from the registry: the types of GET /api/config/schema and
// GET /api/config, how a value and its source are worded, the checks run in
// the browser before a save, and the save of one page.

export type SchemaKey = {
  path: string
  section: string
  label: string
  type: string
  class: "bootstrap" | "restart" | "hot"
  secret: boolean
  envName?: string
  min?: number
  max?: number
  pattern?: string
  default?: unknown
  enum?: string[]
}

export type Schema = { sections: string[]; keys: SchemaKey[] }

export type ConfigValue = {
  value: unknown
  source: "env" | "file" | "db" | "default"
  envName?: string
  filePath?: string
  updatedAt?: string
  updatedBy?: string
  restartPending: boolean
  overridden: boolean
}

export type ConfigSecret = {
  set: boolean
  source: string
  envName?: string
  updatedAt?: string
  updatedBy?: string
  unreadable: boolean
  restartPending: boolean
}

export type ListItem = { id: string; source: "file" | "db"; hidden: boolean; error?: string; config?: Record<string, unknown>; updatedAt?: string; updatedBy?: string }

export type ConfigDoc = {
  values: Record<string, ConfigValue>
  secrets: Record<string, ConfigSecret>
  lists: Record<string, ListItem[]>
  secretsAvailable: boolean
  secretsReason: string
  secretsKey?: { set: boolean }
}

// Raw is what an input holds: text, or a switch's state.
export type Raw = string | boolean
export type Draft = Record<string, Raw>

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]

// stamp is a time as "11 Dec 14:02" in local time; the text as it is when it
// is not a time.
export function stamp(iso: string | undefined): string {
  if (!iso) return ""
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const p = (n: number) => String(n).padStart(2, "0")
  return `${d.getDate()} ${MONTHS[d.getMonth()]} ${p(d.getHours())}:${p(d.getMinutes())}`
}

// parseGoDuration reads "5m", "90s" or "2h15m30s" as seconds, or null.
export function parseGoDuration(s: string): number | null {
  const t = s.trim()
  if (!/^(\d+(\.\d+)?(ns|us|µs|ms|s|m|h))+$/.test(t)) return null
  const unit: Record<string, number> = { ns: 1e-9, us: 1e-6, µs: 1e-6, ms: 1e-3, s: 1, m: 60, h: 3600 }
  let total = 0
  for (const m of t.matchAll(/(\d+(?:\.\d+)?)(ns|us|µs|ms|s|m|h)/g)) total += parseFloat(m[1]) * unit[m[2]]
  return total
}

// formatDuration writes seconds in trail-sign units: "30 s", "5 min 30 s",
// "2 h 15 min", "3 d". At most the two largest units that are not zero.
export function formatDuration(secs: number): string {
  const s = Math.round(secs)
  if (s <= 0) return "0 s"
  const parts: [number, string][] = [
    [Math.floor(s / 86400), "d"],
    [Math.floor((s % 86400) / 3600), "h"],
    [Math.floor((s % 3600) / 60), "min"],
    [s % 60, "s"],
  ]
  return parts
    .filter(([n]) => n > 0)
    .slice(0, 2)
    .map(([n, u]) => `${n} ${u}`)
    .join(" ")
}

// formatValue is a value as shown read only.
export function formatValue(k: SchemaKey, v: unknown): string {
  if (v === null || v === undefined || v === "") return "not set"
  switch (k.type) {
    case "bool":
      return v ? "on" : "off"
    case "duration": {
      const secs = typeof v === "string" ? parseGoDuration(v) : null
      return secs === null ? String(v) : formatDuration(secs)
    }
    case "strings":
      return Array.isArray(v) && v.length ? v.join(", ") : "none"
    default:
      return String(v)
  }
}

// fromWire is the text (or state) an input starts with.
export function fromWire(k: SchemaKey, v: unknown): Raw {
  if (k.type === "bool") return v === true
  if (k.type === "strings") return Array.isArray(v) ? v.join(", ") : ""
  if (k.type === "duration" && typeof v === "string") return durationText(v)
  return v === null || v === undefined ? "" : String(v)
}

// toWire is the JSON value the API takes for an input's content.
export function toWire(k: SchemaKey, raw: Raw): unknown {
  switch (k.type) {
    case "bool":
      return raw === true
    case "int":
    case "float":
      return Number(String(raw).trim())
    case "strings":
      return String(raw)
        .split(/[,\n]/)
        .map((x) => x.trim())
        .filter(Boolean)
    default:
      return String(raw)
  }
}

// checkValue is the browser's check of an input against the registry: type,
// range, pattern and choices. It answers the message, or null.
export function checkValue(k: SchemaKey, raw: Raw): string | null {
  const text = String(raw).trim()
  switch (k.type) {
    case "int":
    case "float": {
      if (text === "" || !Number.isFinite(Number(text))) return "must be a number"
      const n = Number(text)
      if (k.type === "int" && !Number.isInteger(n)) return "must be a whole number"
      if (k.min !== undefined && n < k.min) return `must be at least ${k.min}`
      if (k.max !== undefined && n > k.max) return `must be at most ${k.max}`
      return null
    }
    case "duration": {
      const secs = parseGoDuration(text)
      if (secs === null) return "want a duration such as 5m or 90s"
      if (k.min !== undefined && secs < k.min) return `must be at least ${formatDuration(k.min)}`
      if (k.max !== undefined && secs > k.max) return `must be at most ${formatDuration(k.max)}`
      return null
    }
    case "enum":
      return k.enum && !k.enum.includes(text) ? `must be one of ${k.enum.join(", ")}` : null
    case "string":
      if (k.pattern && text !== "" && !new RegExp(k.pattern).test(text)) return `"${text}" does not have the expected form`
      return null
  }
  return null
}

// A key is changed here when neither the file nor the environment sets it
// and it is not a bootstrap key.
export function isEditable(k: SchemaKey, r: ConfigValue | undefined): boolean {
  if (!r || k.secret || k.type === "list" || k.type === "map") return false
  if (k.class === "bootstrap") return false
  return r.source === "db" || r.source === "default"
}

// sourceText is the source of a value in the forms the page shows.
export function sourceText(k: SchemaKey, r: ConfigValue): string {
  switch (r.source) {
    case "file":
      return `file: ${r.filePath || k.path}`
    case "env":
      return `env: ${r.envName || k.envName || ""}`
    case "db":
      return `stored, ${stamp(r.updatedAt)}${r.updatedBy ? ` by ${r.updatedBy}` : ""}`
    default:
      return "default"
  }
}

// readOnlyLine is the line under a value that cannot be changed here, or null.
export function readOnlyLine(k: SchemaKey, r: ConfigValue): string | null {
  if (r.source === "file") return `Set in the config file (${r.filePath || k.path}). Change it there`
  if (r.source === "env") return `Set in the environment (${r.envName || k.envName || ""}). Change it there`
  if (k.class === "bootstrap") return "Set this in the config file or the environment"
  return null
}

export const NO_SECRETS_KEY = "Secrets cannot be stored: PANOPTICON_SECRETS_KEY is not set. Set it in the environment, or name a variable here"
export const BAD_SECRETS_KEY = "Secrets cannot be stored: PANOPTICON_SECRETS_KEY is too short. Use 32 bytes or more"
export const OTHER_KEY = "Stored with a key this Panopticon no longer has. Enter it again"

// fieldErrors maps a loader message to the key it names: the longest key
// path that starts the message (then the message loses "path: ") or, failing
// that, appears in it. A message that names no key maps to nothing.
export function fieldErrors(message: string, keys: SchemaKey[]): Record<string, string> {
  const paths = keys.map((k) => k.path).sort((a, b) => b.length - a.length)
  for (const p of paths) {
    if (message.startsWith(p + ": ")) return { [p]: message.slice(p.length + 2) }
  }
  for (const p of paths) {
    if (message.includes(p)) return { [p]: message }
  }
  return {}
}

export type SaveResult =
  | { kind: "nothing" }
  | { kind: "saved"; changed: string[]; restartPending: string[] }
  | { kind: "conflict"; message: string; keys: string[] }
  | { kind: "invalid"; message: string; field?: string }
  | { kind: "failed"; message: string }

// changedKeys are the keys of a page whose input differs from what the page
// loaded and that can be changed here.
export function changedKeys(keys: SchemaKey[], draft: Draft, doc: ConfigDoc): SchemaKey[] {
  return keys.filter((k) => {
    const r = doc.values[k.path]
    if (!isEditable(k, r) || !(k.path in draft)) return false
    return draft[k.path] !== fromWire(k, r.value)
  })
}

// saveSection saves a page with one PUT of the changed keys, all or none.
// The browser's own checks come first, so most mistakes never reach the
// server.
export async function saveSection(f: typeof fetch, section: string, keys: SchemaKey[], draft: Draft, doc: ConfigDoc): Promise<SaveResult> {
  const changed = changedKeys(keys, draft, doc)
  if (changed.length === 0) return { kind: "nothing" }
  for (const k of changed) {
    const msg = checkValue(k, draft[k.path])
    if (msg) return { kind: "invalid", message: `${k.path}: ${msg}`, field: k.path }
  }
  const body: Record<string, unknown> = {}
  for (const k of changed) body[k.path] = toWire(k, draft[k.path])
  let res: Response
  try {
    res = await f(`/api/config/${encodeURIComponent(section)}`, { method: "PUT", headers: { "Content-Type": "application/json", Accept: "application/json" }, body: JSON.stringify(body) })
  } catch {
    return { kind: "failed", message: "Panopticon could not be reached" }
  }
  const data = (await res.json().catch(() => ({}))) as { error?: string; keys?: string[]; changed?: string[]; restartPending?: string[] }
  if (res.ok) return { kind: "saved", changed: data.changed ?? [], restartPending: data.restartPending ?? [] }
  const message = data.error || `the save answered ${res.status}`
  if (res.status === 409) return { kind: "conflict", message, keys: data.keys ?? [] }
  if (res.status === 400) return { kind: "invalid", message, field: Object.keys(fieldErrors(message, keys))[0] }
  return { kind: "failed", message }
}

// ---- import ----

export type ImportPlan = {
  dryRun: boolean
  added: string[]
  changed: string[]
  unchanged: string[]
  skipped: string[]
  skippedWhy?: Record<string, string>
  restartPending: string[]
}

// skipReason words why an import left a key out.
export function skipReason(why: string | undefined): string {
  switch (why) {
    case undefined:
    case "":
      return "Not imported"
    case "file":
      return "Set in the config file"
    case "env":
      return "Set in the environment"
    case "bootstrap":
      return "Bootstrap setting: set in the config file or the environment"
    default:
      return why
  }
}

// ---- settings activity ----

export type AuditRow = { id: number; at: string; actor: string; via: string; key: string; old?: string; new?: string; note?: string }

// changeText is what a row changed: "old → new". A secret row holds set,
// replaced or cleared, not a value.
export function changeText(r: { old?: string; new?: string }): string {
  if (r.old !== undefined && r.new !== undefined) return `${durationText(r.old)} → ${durationText(r.new)}`
  if (r.old !== undefined) return `${durationText(r.old)} → cleared`
  return r.new === undefined ? "" : durationText(r.new)
}

// ---- groups ----

const GROUP_LABEL: Record<string, string> = {
  "": "General",
  mqtt: "MQTT",
  "mqtt.server_status": "Agent topics",
  auth: "Sign-in",
  "auth.oidc": "OIDC",
  "auth.basic": "Basic auth",
  ingest: "Ingest",
  storage: "Storage",
  "storage.retention": "Retention",
  "storage.snapshot": "Snapshots",
  digest: "Digest",
  maintenance: "Maintenance",
  vault: "Vault",
  outbox: "Outbox",
  probes: "Probes",
  "probes.defaults": "Probe defaults",
  history: "History",
  "history.home_assistant": "Home Assistant",
  "history.openobserve": "OpenObserve",
  integrations: "Integrations",
  network: "Network",
}

// groupOf is the group of a key on its page: its first one or two path
// segments, or "" for a key at the top of the file.
export function groupOf(path: string): string {
  const p = path.split(".")
  return p.length >= 3 ? p.slice(0, 2).join(".") : p.length === 2 ? p[0] : ""
}

export function groupLabel(g: string): string {
  return GROUP_LABEL[g] ?? g.replace(/^\w/, (c) => c.toUpperCase()).replace(/[._]/g, " ")
}

// afterEdit is the page problem once the input at path changed: a refusal
// that named that field is over, any other stays.
export function afterEdit<P extends { kind: string; field?: string } | null>(problem: P, path: string): P | null {
  return problem && problem.kind === "invalid" && problem.field === path ? null : problem
}

// durationText writes a Go duration without zero units: "2h0m0s" is "2h".
export function durationText(s: string): string {
  const m = /^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+(?:\.\d+)?)s)?$/.exec(s.trim())
  if (!m || !s.trim()) return s
  const out = `${Number(m[1] ?? 0) ? `${m[1]}h` : ""}${Number(m[2] ?? 0) ? `${m[2]}m` : ""}${Number(m[3] ?? 0) ? `${m[3]}s` : ""}`
  return out || "0s"
}

const SECTION_TITLE: Record<string, string> = {
  general: "General",
  maintenance: "Maintenance and digest",
  data: "Data and retention",
  channels: "Channels",
  vault: "Vault and outbox",
  probes: "Probes",
  history: "History sources",
  integrations: "Integrations",
  "ai-targets": "AI targets",
  "ai-tasks": "AI tasks",
  network: "Integrations",
}

// sectionTitles maps each key path of the registry to the title of its page;
// an item such as channels[tg] belongs to the page of its list.
export function sectionTitles(keys: SchemaKey[]): Record<string, string> {
  return Object.fromEntries(keys.map((k) => [k.path, SECTION_TITLE[k.section] ?? k.section]))
}

// titleOf is the page of a key or list item path in map.
export function titleOf(map: Record<string, string> | undefined, path: string): string | undefined {
  return map?.[path.replace(/\[.*$/, "")]
}

// restartCount words how many keys wait for a restart.
export function restartCount(n: number): string {
  return `${n} ${n === 1 ? "key needs" : "keys need"} a restart`
}

// footerText is the line next to Save: the unsaved scalar changes of the page,
// and, when only a list has unsaved rows, a pointer to the list's own Save.
export function footerText(dirty: number, dirtyLists: number): string {
  if (dirty > 0) return `${dirty} unsaved ${dirty === 1 ? "change" : "changes"}`
  return dirtyLists > 0 ? "No changes on this page; lists save separately" : "No changes"
}
