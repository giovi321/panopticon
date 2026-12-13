// The channel editor of Settings > Channels: the fields of each channel type,
// how a saved row becomes a form and back, the browser's checks, the field a
// refused save names, the event chips and who may change a channel.
//
// A saved channel is a row of the list setting "channels", the config.Channel
// shape: {"id","type","enabled","events":[...],"settings":{...}}. Secrets are
// references in settings.token_env (telegram) and settings.secret_env
// (webhook); the value itself never enters a row.

import type { ListItem } from "@/lib/config"
import { rowSecretName } from "@/lib/lists"

export const CHANNEL_LIST = "channels"
// The Settings section the list is saved through (PUT /api/config/channels).
export const CHANNEL_SECTION = "channels"

export const CHANNEL_TYPES = ["telegram", "webhook", "mqtt", "vault"] as const
export type ChannelType = (typeof CHANNEL_TYPES)[number]

export const TYPE_WORD: Record<string, string> = { telegram: "Telegram", webhook: "Webhook", mqtt: "MQTT", vault: "Vault issue notes" }

export type SettingKind = "text" | "int" | "url" | "ref" | "broker"

export type SettingSpec = {
  // name in settings; the field path is settings.<name>.
  name: string
  label: string
  kind: SettingKind
  // always: needed to save; on: needed while the channel is switched on.
  required?: "always" | "on"
  advanced?: boolean
  hint?: string
  placeholder?: string
}

export const SETTINGS: Record<string, SettingSpec[]> = {
  telegram: [
    { name: "chat_id", label: "Chat id", kind: "text", required: "on", hint: "The chat, group or channel the bot writes to, such as -1001234567890", placeholder: "-1001234567890" },
    { name: "token_env", label: "Bot token", kind: "ref", required: "on" },
    { name: "message_thread_id", label: "Topic id", kind: "int", hint: "The topic of a forum group. Leave empty for the main chat" },
    { name: "api_url", label: "Bot API address", kind: "url", advanced: true, hint: "Only for a self-hosted Bot API server. Empty uses api.telegram.org", placeholder: "https://api.telegram.org" },
  ],
  webhook: [
    { name: "url", label: "Address", kind: "url", required: "on", hint: "Panopticon sends each event as a JSON POST to this http or https address", placeholder: "https://example.net/hooks/panopticon" },
    { name: "secret_env", label: "Signing secret", kind: "ref", required: "on", hint: "Signs each request (HMAC-SHA256) so the receiver can check it came from Panopticon" },
  ],
  mqtt: [
    { name: "broker", label: "MQTT broker", kind: "broker" },
    { name: "prefix", label: "Topic prefix", kind: "text", hint: "Events go to topics under this prefix. Empty uses homelab", placeholder: "homelab" },
  ],
  vault: [],
}

export const settingPath = (name: string) => `settings.${name}`

// defaultEvents mirrors config.DefaultEvents: what a type gets when the row
// names no events.
export function defaultEvents(type: string): string[] {
  return type === "telegram" ? ["raised", "worse"] : ["all"]
}

export type ChannelForm = {
  id: string
  type: string
  enabled: boolean
  events: string[]
  // The text of each setting of the type, by name.
  settings: Record<string, string>
}

const ID_RE = /^[a-z0-9][a-z0-9_-]{0,63}$/

function text(v: unknown): string {
  if (v === undefined || v === null) return ""
  if (typeof v === "string") return v
  if (typeof v === "number" || typeof v === "boolean") return String(v)
  return JSON.stringify(v)
}

// newForm is the form of a channel not saved yet.
export function newForm(type: string = "telegram"): ChannelForm {
  return { id: "", type, enabled: true, events: defaultEvents(type), settings: Object.fromEntries((SETTINGS[type] ?? []).map((s) => [s.name, ""])) }
}

// formOf is the form of a saved row. A row without events shows the type's
// defaults, which is what the channel gets.
export function formOf(row: Record<string, unknown>): ChannelForm {
  const type = text(row.type)
  const s = (row.settings && typeof row.settings === "object" ? row.settings : {}) as Record<string, unknown>
  const events = Array.isArray(row.events) ? row.events.map(text).filter(Boolean) : []
  return {
    id: text(row.id),
    type,
    enabled: row.enabled !== false,
    events: events.length ? events : defaultEvents(type),
    settings: Object.fromEntries((SETTINGS[type] ?? []).map((f) => [f.name, text(s[f.name])])),
  }
}

// withType changes the type of a new channel: its settings become the new
// type's, and events still at the old type's defaults follow to the new ones.
export function withType(f: ChannelForm, type: string): ChannelForm {
  const same = (a: string[], b: string[]) => a.length === b.length && a.every((x, i) => x === b[i])
  const keep = Object.fromEntries((SETTINGS[type] ?? []).map((s) => [s.name, f.settings[s.name] ?? ""]))
  return { ...f, type, settings: keep, events: same(f.events, defaultEvents(f.type)) ? defaultEvents(type) : f.events }
}

// rowOf is the row to save: the saved row with the form applied, so fields
// the form does not know stay as they are. An emptied setting is left out.
export function rowOf(base: Record<string, unknown>, f: ChannelForm): Record<string, unknown> {
  const row: Record<string, unknown> = { ...base, id: f.id.trim(), type: f.type, enabled: f.enabled }
  // A row without events keeps none while the pick is still the defaults.
  const sameAsDefault = JSON.stringify(f.events) === JSON.stringify(defaultEvents(f.type))
  if (f.events.length && !(sameAsDefault && !Array.isArray(base.events))) row.events = [...f.events]
  else delete row.events
  const known = new Set(Object.values(SETTINGS).flatMap((l) => l.map((s) => s.name)))
  const settings: Record<string, unknown> = {}
  const old = (base.settings && typeof base.settings === "object" ? base.settings : {}) as Record<string, unknown>
  // Settings the editor does not know are kept; those of another type go.
  for (const [k, v] of Object.entries(old)) if (!known.has(k)) settings[k] = v
  for (const s of SETTINGS[f.type] ?? []) {
    const t = (f.settings[s.name] ?? "").trim()
    if (t === "") continue
    settings[s.name] = s.kind === "int" ? Number(t) : t
  }
  if (Object.keys(settings).length) row.settings = settings
  else delete row.settings
  return row
}

// ---- secret references ----

export const WITHHELD = "(withheld)"

export type RefState =
  | { kind: "none" }
  | { kind: "stored" }
  | { kind: "env"; name: string }
  | { kind: "file"; name: string }
  | { kind: "withheld" }
  | { kind: "stale" }
  | { kind: "invalid" }

// secretName is the stored-secret name of a channel's secret field: the
// name a secret: reference in that field must carry.
export function secretName(id: string, field: string): string {
  return rowSecretName(CHANNEL_LIST, id, settingPath(field))
}

// refState reads a reference field. It never holds a value: a stored secret
// is "stored", a variable or file shows its name.
export function refState(value: string, id: string, field: string): RefState {
  const t = value.trim()
  if (t === "") return { kind: "none" }
  if (t === WITHHELD) return { kind: "withheld" }
  let m = /^secret:(.+)$/.exec(t)
  if (m) return id.trim() && m[1] === secretName(id.trim(), field) ? { kind: "stored" } : { kind: "stale" }
  m = /^env:(PANOPTICON_INT_[A-Z0-9_]+)$/.exec(t)
  if (m && /^[A-Z][A-Z0-9_]*$/.test(m[1])) return { kind: "env", name: m[1] }
  m = /^file:([A-Za-z0-9][A-Za-z0-9._-]{0,127})$/.exec(t)
  if (m && !m[1].includes("..")) return { kind: "file", name: m[1] }
  return { kind: "invalid" }
}

const REF_ERR: Partial<Record<RefState["kind"], string>> = {
  withheld: "is hidden here; enter it again",
  stale: "names a secret stored for another channel id; store the value again",
  invalid: "must be a reference: env:PANOPTICON_INT_NAME or file:NAME, or store the value as a secret",
}

// ---- checks ----

export type FieldErrors = Record<string, string>

const isURL = (t: string) => {
  try {
    const u = new URL(t)
    return (u.protocol === "http:" || u.protocol === "https:") && u.host !== ""
  } catch {
    return false
  }
}

// checkForm is the browser's check of a channel's form, by field path.
// others are the other channels (file and saved), for the id and the one
// vault channel. catalog, when known, is every event name.
export function checkForm(f: ChannelForm, ctx: { isNew: boolean; others: { id: string; type: string }[]; catalog?: string[] | null }): FieldErrors {
  const e: FieldErrors = {}
  const id = f.id.trim()
  if (ctx.isNew) {
    if (id === "") e.id = "is required"
    else if (!ID_RE.test(id)) e.id = "lowercase letters, digits, - and _, starting with a letter or digit, at most 64"
    else if (ctx.others.some((o) => o.id === id)) e.id = `${id} is taken by another channel`
  }
  if (!(CHANNEL_TYPES as readonly string[]).includes(f.type)) e.type = `must be one of ${CHANNEL_TYPES.join(", ")}`
  else if (f.type === "vault" && ctx.others.some((o) => o.type === "vault" && o.id !== id)) e.type = "only one vault channel is allowed"
  if (ctx.catalog && ctx.catalog.length) {
    const i = f.events.findIndex((x) => !ctx.catalog!.includes(x))
    if (i >= 0) e[`events[${i}]`] = `${f.events[i]} is not an event Panopticon sends`
  }
  for (const s of SETTINGS[f.type] ?? []) {
    const path = settingPath(s.name)
    const t = (f.settings[s.name] ?? "").trim()
    if (t === "") {
      if (s.required === "always") e[path] = "is required"
      else if (s.required === "on" && f.enabled) e[path] = "is required while the channel is on"
      continue
    }
    if (t === WITHHELD && s.kind !== "ref") {
      e[path] = "is hidden here; enter it again"
      continue
    }
    switch (s.kind) {
      case "int":
        if (!/^-?\d+$/.test(t)) e[path] = "must be a whole number"
        break
      case "url":
        if (!isURL(t)) e[path] = "must be an http or https address"
        break
      case "ref": {
        const msg = REF_ERR[refState(t, id, s.name).kind]
        if (msg) e[path] = msg
        break
      }
      case "text":
        if (s.name === "prefix" && /[+#\0]/.test(t)) e[path] = "cannot hold the MQTT wildcards + or #, or a NUL character"
        break
    }
  }
  return e
}

// ---- a refused save ----

export type SaveBody = { error?: string; item?: string; field?: string }
export type SaveProblem = { item?: string; field?: string; message: string }

// problemOf reads a 400 of the list save: the row and field it names, from
// the body's item and field, else from the message ("channels[tg]: ...",
// "channel tg: ...", a settings.<name> or events[i] path in it). The message
// loses the parts that only locate the field.
export function problemOf(body: SaveBody): SaveProblem {
  const raw = (body.error ?? "").trim()
  let item = body.item || undefined
  let field = body.field || undefined
  if (!item) {
    const m = /channels\[([^\]]+)\]/.exec(raw) ?? /\bchannel ([a-z0-9][a-z0-9_-]*):/.exec(raw)
    if (m) item = m[1]
  }
  if (!field) {
    const m = /\b(settings\.[a-z_]+|events\[\d+\])/.exec(raw)
    if (m) field = m[1]
  }
  let message = raw.replace(/^(channels\[[^\]]+\]|channel [a-z0-9][a-z0-9_-]*):\s*/, "")
  if (field && message.startsWith(`${field}: `)) message = message.slice(field.length + 2)
  return { item, field, message: message || raw || "The server refused the channel" }
}

// fieldOfForm is where a field error shows in the form: events[i] belongs
// to the event chips, the rest to its own field when the form has it.
export function fieldOfForm(field: string | undefined, f: ChannelForm): string | null {
  if (!field) return null
  if (field === "events" || /^events\[\d+\]$/.test(field)) return "events"
  if (field === "id" || field === "type" || field === "enabled") return field
  const m = /^settings\.([a-z_]+)$/.exec(field)
  const names = (SETTINGS[f.type] ?? []).map((s) => s.name)
  if (m && names.includes(m[1])) return field
  // A secret typed into the row itself (settings.token) belongs to its
  // reference field (settings.token_env).
  if (m && names.includes(`${m[1]}_env`)) return `settings.${m[1]}_env`
  return null
}

// ---- event chips ----

export type EventName = { name: string; label: string }
export type EventChip = { name: string; label: string; on: boolean; implied: boolean }

// eventChips are the chips of the event picker. "all" comes first; while it
// is picked the other chips show as included. Events the row names that the
// catalog does not know stay, so they can be removed.
export function eventChips(catalog: EventName[], selected: string[]): EventChip[] {
  const all = selected.includes("all")
  const list = catalog.some((c) => c.name === "all") ? [...catalog] : [{ name: "all", label: "Every event" }, ...catalog]
  for (const s of selected) if (!list.some((c) => c.name === s)) list.push({ name: s, label: s })
  const sorted = [...list.filter((c) => c.name === "all"), ...list.filter((c) => c.name !== "all")]
  return sorted.map((c) => ({ name: c.name, label: c.label, on: selected.includes(c.name), implied: all && c.name !== "all" }))
}

// toggleEvent picks or drops one event. Picking "all" replaces the rest;
// dropping one event while "all" is picked keeps every other event.
export function toggleEvent(selected: string[], name: string, catalog: EventName[]): string[] {
  const names = catalog.map((c) => c.name).filter((n) => n !== "all")
  if (name === "all") return selected.includes("all") ? [] : ["all"]
  if (selected.includes("all")) return names.filter((n) => n !== name)
  return selected.includes(name) ? selected.filter((x) => x !== name) : [...selected, name]
}

// eventsLine says what an empty pick means.
export function eventsLine(type: string, selected: string[]): string | null {
  if (selected.length) return null
  const d = defaultEvents(type)
  return d.includes("all") ? "None picked: the channel takes every event, the default for this type" : `None picked: the channel takes ${d.join(" and ")}, the default for this type`
}

// ---- who may change a channel ----

export type Origin = "db" | "file" | "hidden" | "unknown"

// originOf says where a channel comes from. The config doc's list items are
// the record (a saved row hidden by a file row of the same id is "hidden");
// /api/channels' source is used when the doc does not have the id. Without
// either, the channel is unknown and not editable.
export function originOf(id: string, source: string | undefined, items: ListItem[] | null | undefined): Origin {
  const mine = (items ?? []).filter((i) => i.id === id)
  if (mine.some((i) => i.source === "file")) return mine.some((i) => i.source === "db") ? "hidden" : "file"
  if (mine.some((i) => i.source === "db")) return "db"
  if (source === "file") return "file"
  return "unknown"
}

// editable says whether the page shows edit controls for a channel.
export function editable(origin: Origin, canWrite: boolean): boolean {
  return canWrite && origin === "db"
}

export function originLine(origin: Origin): string | null {
  switch (origin) {
    case "file":
      return "Set in the config file (channels). Change it there"
    case "hidden":
      return "The config file has a channel with this id, which wins over the one saved here. Remove it from the file to use the saved one"
    default:
      return null
  }
}

// ---- the saved rows ----

// storedRows are every saved row of the list, in order, as the save sends
// them back.
export function storedRows(items: ListItem[] | null | undefined): { id: string; row: Record<string, unknown> }[] {
  return (items ?? []).filter((i) => i.source === "db").map((i) => ({ id: i.id, row: i.config ?? {} }))
}

// withRow is the list to save with row in place of the saved row of id (or
// added at the end when id is null or not saved).
export function withRow(items: ListItem[] | null | undefined, id: string | null, row: Record<string, unknown>): Record<string, unknown>[] {
  const rows = storedRows(items)
  const i = id === null ? -1 : rows.findIndex((r) => r.id === id)
  if (i < 0) return [...rows.map((r) => r.row), row]
  return rows.map((r, j) => (j === i ? row : r.row))
}

// withoutRow is the list to save without the saved row of id.
export function withoutRow(items: ListItem[] | null | undefined, id: string): Record<string, unknown>[] {
  return storedRows(items)
    .filter((r) => r.id !== id)
    .map((r) => r.row)
}

// othersOf are the ids and types of every channel the page knows, for the
// checks of a form, without the one being edited.
export function othersOf(items: ListItem[] | null | undefined, channels: { id: string; type: string }[], except: string | null): { id: string; type: string }[] {
  const out = new Map<string, string>()
  for (const c of channels) out.set(c.id, c.type)
  for (const i of items ?? []) if (!out.has(i.id)) out.set(i.id, text(i.config?.type))
  if (except !== null) out.delete(except)
  return [...out].map(([id, type]) => ({ id, type }))
}

// isDirty says whether the form differs from the saved row.
export function isDirty(base: Record<string, unknown>, f: ChannelForm): boolean {
  return JSON.stringify(formOf(base)) !== JSON.stringify(f)
}

// secretIdBlock says why a secret may not be stored under the channel id yet,
// or "". A new channel whose id belongs to another channel would replace that
// channel's secret at once, so it is refused until the id is changed.
export function secretIdBlock(isNew: boolean, id: string, others: { id: string }[], idError?: string): string {
  if (!isNew) return ""
  const t = id.trim()
  if (t && others.some((o) => o.id === t)) return `The id ${t} is taken by another channel`
  return idError ? `The id is not usable yet: ${idError}` : ""
}
