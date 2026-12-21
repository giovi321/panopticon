// AI targets and tasks: the types of the /api/ai routes, how a target becomes
// a form and back, the checks the browser runs before a save, and the rules
// the pages word (cap, allowlist, task lists).

import { durationText, parseGoDuration, type Raw } from "@/lib/config"
import { rowSecretName } from "@/lib/lists"

export const TARGET_TYPES = ["ssh-agent", "anthropic", "openai", "openrouter", "ollama", "openai-compatible", "webhook", "mqtt"] as const
export type TargetType = (typeof TARGET_TYPES)[number]

export const TYPE_LABEL: Record<TargetType, string> = {
  "ssh-agent": "Coding agent over SSH",
  anthropic: "Anthropic API",
  openai: "OpenAI API",
  openrouter: "OpenRouter API",
  ollama: "Ollama",
  "openai-compatible": "OpenAI-compatible endpoint",
  webhook: "Webhook",
  mqtt: "MQTT topic",
}

// The two settings of the SMART review task. They sit in the ai-tasks section
// next to the triage limits, so the Triage panel hides them.
export const SMART_REVIEW_KEYS = ["ai.tasks.smart-review.cap_share", "ai.tasks.smart-review.model"]

// The settings of the notification gate. They sit in the ai-tasks section
// too, so the Triage panel hides them.
export const GATE_KEYS = [
  "gate.enabled",
  "gate.paused_until",
  "gate.kinds",
  "gate.timeout",
  "gate.runner_deadline",
  "gate.batch_window",
  "gate.availability.batch_window",
  "gate.availability.timeout",
  "gate.max_runs_per_day",
  "gate.max_hold",
  "gate.max_hold_critical",
  "gate.hold_alarm_per_hour",
  "gate.instructions",
  "gate.feedback_examples",
  "gate.late_review.at",
  "gate.late_review.critical_every",
  "gate.summary.day",
  "gate.summary.at",
  "gate.summary.channels",
  "gate.summary.send_empty",
  "gate.bundle.related_max",
  "gate.bundle.related_max_bytes",
  "ai.tasks.notify-gate.cap_share",
  "ai.tasks.notify-gate.model",
  "ai.tasks.notify-gate.max_bundle_bytes",
]

// The settings of the burst cap. They sit in the ai-tasks section under
// gate.*, so the Triage panel hides them too.
export const BURST_KEYS = ["gate.burst.max_pages", "gate.burst.window"]

export const BURST_INTRO =
  "At most this many pages of one rule on one node go out on a paging channel within the window, whatever the AI answers. The page that goes out lists the others; those that come later are listed in one follow-up at the end of the window. Works with the gate off too. The recovery of a paged issue always pages; the owner's Page me and Missed are never capped."

// The setting of the flood guard, in the ai-tasks section under gate.* too.
export const FLOOD_KEYS = ["gate.flood.max_per_hour"]

export const FLOOD_INTRO =
  "At most this many pages go out on each paging channel in a clock hour, whatever produced them: the AI, a fail-open, a backstop or a burst follow-up. Over the ceiling the channel gets one notice at once, and the held pages come as one summary at the end of the hour, critical first. Works with the gate off too. A recovery goes at once when its issue paged on its own, and is held when it did not. The owner's Page me and Missed are never held, but they count."

export const GATE_INTRO =
  "Decides whether a page goes out now or is held for the late review. Rules can bypass it: set the Gate field of a rule to Always page or Never page. Decisions are listed on the Gate page."

export const SMART_LIMITS_INTRO =
  "How much of a target's daily cap reviews may use, and the model a coding agent is asked for. The share applies only to targets with a daily cap: on an unmetered target, such as the seeded claudecode, Panopticon counts runs only and cannot enforce it. API targets use their own model."

export const TASKS = [
  { id: "triage", label: "Triage", intro: "Runs on an issue when the agent is asked. The first target that answers wins; the next one is tried when a target fails, is busy, refuses or has reached its cap." },
  { id: "smart-review", label: "SMART review", intro: "Reviews the result of a disk's SMART self-test and needs the answer in the same call, so it takes targets that answer directly." },
  { id: "notify-gate", label: "Notification gate", intro: "Judges each page before it goes out and needs the answer in the same call, so it takes targets that answer directly." },
] as const

export type TargetView = {
  id: string
  source: "db"
  hidden?: boolean
  error?: string
  config: Record<string, unknown>
  apiKeySet: boolean
  sshKeySet: boolean
  pinnedFingerprint?: string
  updatedAt?: string
  updatedBy?: string
  // Not sent by every Panopticon version.
  spendTodayUsd?: number | null
}

export type TaskView = { task: string; targets: string[]; saved: boolean; accepts: string[] }

export const isType = (t: unknown): t is TargetType => (TARGET_TYPES as readonly string[]).includes(String(t))
export const isApiType = (t: string) => ["anthropic", "openai", "openrouter", "ollama", "openai-compatible"].includes(t)
export const keyedApiType = (t: string) => ["anthropic", "openai", "openrouter"].includes(t)

export const PROVIDER_HOST: Record<string, string> = { anthropic: "api.anthropic.com", openai: "api.openai.com", openrouter: "openrouter.ai" }

export type Form = Record<string, Raw>

const obj = (v: unknown): Record<string, unknown> => (v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : {})
const text = (v: unknown): string => (v === undefined || v === null ? "" : String(v))

// formOf is the form of a stored target.
export function formOf(cfg: Record<string, unknown>): Form {
  const ssh = obj(cfg.ssh)
  const api = obj(cfg.api)
  return {
    name: text(cfg.name),
    enabled: cfg.enabled === true,
    timeout: typeof cfg.timeout === "string" ? durationText(cfg.timeout) : "",
    daily_cap_usd: text(cfg.daily_cap_usd),
    notes: text(cfg.notes),
    ssh_host: text(ssh.host),
    ssh_port: text(ssh.port),
    ssh_user: text(ssh.user),
    ssh_command: text(ssh.command),
    ssh_agent_label: text(ssh.agent_label),
    ssh_model_hint: text(ssh.model_hint),
    api_endpoint: text(api.endpoint),
    api_model: text(api.model),
    api_effort: text(api.effort),
    api_tokens_per_run: text(api.tokens_per_run),
    api_in_usd_per_mtok: text(api.in_usd_per_mtok),
    api_out_usd_per_mtok: text(api.out_usd_per_mtok),
    api_tools: text(api.tools) || "read",
    webhook_url: text(obj(cfg.webhook).url),
    mqtt_prefix: text(obj(cfg.mqtt).prefix),
    mqtt_broker: text(obj(cfg.mqtt).broker),
  }
}

const t = (f: Form, name: string) => String(f[name] ?? "").trim()
const num = (f: Form, name: string): number => Number(t(f, name))

// rowOf is the target as it is stored: the stored row with the
// form applied, so fields the form does not know (the key reference, a pinned
// host key) stay, an emptied field is left out and the sections of other
// types are dropped.
export function rowOf(type: TargetType, base: Record<string, unknown>, f: Form): Record<string, unknown> {
  const row: Record<string, unknown> = { ...base, type }
  const setText = (o: Record<string, unknown>, key: string, name: string) => {
    delete o[key]
    if (t(f, name) !== "") o[key] = t(f, name)
  }
  const setNum = (o: Record<string, unknown>, key: string, name: string) => {
    delete o[key]
    if (t(f, name) !== "") o[key] = num(f, name)
  }
  setText(row, "name", "name")
  delete row.enabled
  if (f.enabled === true) row.enabled = true
  setText(row, "timeout", "timeout")
  setNum(row, "daily_cap_usd", "daily_cap_usd")
  setText(row, "notes", "notes")
  for (const s of ["ssh", "api", "webhook", "mqtt"]) delete row[s]
  if (type === "ssh-agent") {
    const s = { ...obj(base.ssh) }
    setText(s, "host", "ssh_host")
    setNum(s, "port", "ssh_port")
    setText(s, "user", "ssh_user")
    setText(s, "command", "ssh_command")
    setText(s, "agent_label", "ssh_agent_label")
    setText(s, "model_hint", "ssh_model_hint")
    row.ssh = s
  } else if (isApiType(type)) {
    const a = { ...obj(base.api) }
    setText(a, "endpoint", "api_endpoint")
    setText(a, "model", "api_model")
    setText(a, "effort", "api_effort")
    setNum(a, "tokens_per_run", "api_tokens_per_run")
    setNum(a, "in_usd_per_mtok", "api_in_usd_per_mtok")
    setNum(a, "out_usd_per_mtok", "api_out_usd_per_mtok")
    delete a.tools
    if (t(f, "api_tools") !== "" && t(f, "api_tools") !== "read") a.tools = t(f, "api_tools")
    row.api = a
  } else if (type === "webhook") {
    const w = { ...obj(base.webhook) }
    setText(w, "url", "webhook_url")
    row.webhook = w
  } else if (type === "mqtt") {
    const m = { ...obj(base.mqtt) }
    setText(m, "prefix", "mqtt_prefix")
    setText(m, "broker", "mqtt_broker")
    row.mqtt = m
  }
  return row
}

// A target type that spends money. A custom endpoint costs money only when
// prices are set for it; Ollama never does.
export function isPaid(type: string, f: Form): boolean {
  if (keyedApiType(type)) return true
  return type === "openai-compatible" && (num(f, "api_in_usd_per_mtok") > 0 || num(f, "api_out_usd_per_mtok") > 0)
}

// capEnforceable is whether the cost of a run is known, so the daily cap can
// stop it. The other types count runs only.
export function capEnforceable(type: string, f: Form): boolean {
  return isPaid(type, f)
}

// capNote is the line under the cap of a target whose cap cannot be enforced.
export function capNote(type: string, f: Form): string | null {
  if (capEnforceable(type, f)) return null
  switch (type) {
    case "ssh-agent":
      return "The cap cannot be enforced: Panopticon counts runs only, unless the runner reports total_cost_usd"
    case "ollama":
      return "The cap cannot be enforced: a local model has no cost, so Panopticon counts runs only"
    case "openai-compatible":
      return "The cap cannot be enforced without prices: Panopticon counts runs only. Set both prices to meter this endpoint"
    default:
      return "The cap cannot be enforced: Panopticon counts runs only"
  }
}

export const TOKENS_MESSAGE = "A paid target needs tokens per run above 0, so every run has a bound"

export const PAID_CAP_MESSAGE = "A paid target needs a daily cap above 0 USD before it can be enabled"

export type Problem = { field: string; message: string }

const NUMBER_FIELDS: [string, string, boolean][] = [
  ["daily_cap_usd", "Daily cap", false],
  ["ssh_port", "SSH port", true],
  ["api_tokens_per_run", "Tokens per run", true],
  ["api_in_usd_per_mtok", "Input price", false],
  ["api_out_usd_per_mtok", "Output price", false],
]

// checkTarget is the browser's check of a form; the server checks again.
// Shape errors always count, the requirements of a running target only when
// it is enabled. hasKey and pinned say whether the saved target holds its key
// and a pinned host key.
export function checkTarget(type: TargetType, f: Form, ctx: { hasKey: boolean; typedKey: boolean; pinned: boolean; hasRef?: boolean; saved?: boolean }): Problem | null {
  for (const [name, label, whole] of NUMBER_FIELDS) {
    const v = t(f, name)
    if (v === "") continue
    const n = Number(v)
    if (!Number.isFinite(n) || n < 0 || (whole && !Number.isInteger(n))) return { field: name, message: `${label} must be ${whole ? "a whole number" : "a number"} of 0 or more` }
  }
  if (t(f, "ssh_port") !== "" && num(f, "ssh_port") > 65535) return { field: "ssh_port", message: "SSH port must be 1 to 65535" }
  if (t(f, "timeout") !== "" && parseGoDuration(t(f, "timeout")) === null) return { field: "timeout", message: "A duration such as 90s or 5m" }
  const ep = t(f, "api_endpoint")
  if (ep !== "" && !/^https?:\/\/[^/\s]+/i.test(ep)) return { field: "api_endpoint", message: "The endpoint must be an http or https URL with a host" }
  if (f.enabled !== true) return null
  switch (type) {
    case "ssh-agent":
      if (t(f, "ssh_host") === "") return { field: "ssh_host", message: "A host is required" }
      if (t(f, "ssh_command") === "") return { field: "ssh_command", message: "A command is required" }
      if (!ctx.hasKey) return { field: "key", message: ctx.saved ? "No key: this target cannot connect. Generate a key" : "Generate a key before enabling" }
      if (!ctx.pinned) return { field: "pin", message: "Test the connection and pin the host key before enabling" }
      return null
    case "webhook":
      if (!/^https?:\/\/[^/\s]+/i.test(t(f, "webhook_url"))) return { field: "webhook_url", message: "A webhook needs an http or https URL" }
      if (!ctx.hasRef && !ctx.typedKey) return { field: "secret", message: "A signing secret is required" }
      return null
    case "mqtt":
      return null
  }
  if (t(f, "api_model") === "") return { field: "api_model", message: "A model is required" }
  if ((type === "ollama" || type === "openai-compatible") && t(f, "api_endpoint") === "") return { field: "api_endpoint", message: `An endpoint is required for ${type}` }
  if (keyedApiType(type) && !ctx.hasKey && !ctx.typedKey) return { field: "api_key", message: "An API key is required" }
  if (isPaid(type, f) && !(num(f, "daily_cap_usd") > 0)) return { field: "daily_cap_usd", message: PAID_CAP_MESSAGE }
  if (isPaid(type, f) && !(num(f, "api_tokens_per_run") > 0)) return { field: "api_tokens_per_run", message: TOKENS_MESSAGE }
  return null
}

// needsWriteConfirm is whether choosing a tools value asks for confirmation:
// read-write is an explicit, audited switch, so only a change to it asks.
export function needsWriteConfirm(was: string, now: string): boolean {
  return now === "read-write" && was !== "read-write"
}

// applyToolsChoice routes a change of the tools select: choosing read-write
// asks first and leaves the value as it was, any other choice is set at once.
export function applyToolsChoice(was: string, now: string, set: (v: string) => void, ask: () => void) {
  if (needsWriteConfirm(was, now)) ask()
  else set(now)
}

// urlParts reads a URL as the server's parser does for what it compares: the
// scheme and the authority (host and port as typed), without a user part and
// without converting the host. Null when the URL has no authority.
function urlParts(raw: string): { scheme: string; authority: string } | null {
  const m = /^(?:([a-z][a-z0-9+.-]*):)?\/\/([^/?#]*)/i.exec(raw.trim())
  if (!m) return null
  const authority = m[2].slice(m[2].lastIndexOf("@") + 1).toLowerCase()
  return authority === "" ? null : { scheme: (m[1] ?? "").toLowerCase(), authority }
}

// withoutPort is the host of an authority; an IPv6 address keeps its brackets.
function withoutPort(authority: string): string {
  if (authority.startsWith("[")) {
    const end = authority.indexOf("]")
    return end < 0 ? authority : authority.slice(0, end + 1)
  }
  const colon = authority.lastIndexOf(":")
  return colon < 0 ? authority : authority.slice(0, colon)
}

// hostOf is the host the target talks to over HTTP, for the allowlist; empty
// for the types that do not use the outbound guard.
export function hostOf(type: string, f: Form): string {
  const url = isApiType(type) ? t(f, "api_endpoint") : type === "webhook" ? t(f, "webhook_url") : ""
  if (url === "") return isApiType(type) ? (PROVIDER_HOST[type] ?? "") : ""
  const u = urlParts(url)
  return u ? withoutPort(u.authority) : ""
}

// endpointKey is what the server compares to see whether the endpoint changed:
// the scheme and the host with the port as typed, or the provider's address
// when the endpoint is empty. So http for https, or an explicit :443, is a
// change.
export function endpointKey(type: string, f: Form): string {
  const ep = t(f, "api_endpoint")
  if (ep === "") return PROVIDER_HOST[type] ? `https://${PROVIDER_HOST[type]}` : ""
  const u = urlParts(ep)
  return u ? `${u.scheme}://${u.authority}` : ep.toLowerCase()
}

// keyWillClear is whether saving the form drops the stored key: a key does not
// survive a change of the endpoint.
export function keyWillClear(type: string, base: Record<string, unknown>, f: Form, keyStored: boolean): boolean {
  return keyStored && isApiType(type) && endpointKey(type, formOf(base)) !== endpointKey(type, f)
}

// keyHint is the line under the API key field.
export function keyHint(clears: boolean, typed: boolean, stored: boolean): string | undefined {
  if (clears) return typed ? "The endpoint changed: saving clears the stored key and stores the one you typed" : "The endpoint changed: saving clears the stored key. Enter the key again"
  return stored ? "A key is stored. Leave empty to keep it; a new value replaces it" : undefined
}

// targetHost is hostOf for a stored target.
export function targetHost(cfg: Record<string, unknown>): string {
  const type = text(cfg.type)
  return hostOf(type, formOf(cfg))
}

// ---- network.allow ----

export type Allow = { list: string[]; editable: boolean; source: string }

// allowOf is network.allow as /api/config answers it: the list, and whether
// this page may change it (it may when the value is stored or the default).
export function allowOf(values: Record<string, { value?: unknown; source?: string } | undefined>): Allow {
  const a = values["network.allow"]
  return {
    list: Array.isArray(a?.value) ? (a.value as unknown[]).map(String) : [],
    editable: !a || a.source === "db" || a.source === "default",
    source: a?.source ?? "default",
  }
}
//
// The outbound guard matches a host name exactly and an address by range. An
// address that is loopback, link-local or unspecified is reached only through
// an entry that is that single address; a range or a name never does. The
// page follows the same rules when it decides what to propose.

type Ip = { v: 4 | 6; n: bigint }

function parseV4(s: string): bigint | null {
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(s)
  if (!m) return null
  let n = 0n
  for (let i = 1; i <= 4; i++) {
    const o = Number(m[i])
    if (o > 255) return null
    n = (n << 8n) | BigInt(o)
  }
  return n
}

function parseV6(s: string): bigint | null {
  if (s.includes("%")) return null
  let tail: bigint[] = []
  const last = s.lastIndexOf(":")
  let body = s
  if (s.includes(".")) {
    const v4 = parseV4(s.slice(last + 1))
    if (v4 === null) return null
    tail = [v4 >> 16n, v4 & 0xffffn]
    body = s.slice(0, last + 1) + "0:0"
  }
  const halves = body.split("::")
  if (halves.length > 2) return null
  const groups = (x: string) => (x === "" ? [] : x.split(":"))
  const head = groups(halves[0])
  const rest = halves.length === 2 ? groups(halves[1]) : []
  const total = head.length + rest.length
  if (halves.length === 1 ? total !== 8 : total > 7) return null
  const all = [...head, ...Array(8 - total).fill("0"), ...rest]
  let n = 0n
  for (const g of all) {
    if (!/^[0-9a-f]{1,4}$/i.test(g)) return null
    n = (n << 16n) | BigInt(parseInt(g, 16))
  }
  if (tail.length) n = (n & ~0xffffffffn) | (tail[0] << 16n) | tail[1]
  return n
}

// parseIp reads an address as the guard does: an IPv4-mapped IPv6 address is
// the IPv4 address.
export function parseIp(raw: string): Ip | null {
  const s = raw.trim().toLowerCase().replace(/^\[|\]$/g, "")
  const v4 = parseV4(s)
  if (v4 !== null) return { v: 4, n: v4 }
  if (!s.includes(":")) return null
  const v6 = parseV6(s)
  if (v6 === null) return null
  if (v6 >> 32n === 0xffffn) return { v: 4, n: v6 & 0xffffffffn }
  return { v: 6, n: v6 }
}

type Net = { ip: Ip; bits: number }

// parseEntry reads an entry of network.allow that is a CIDR or an address.
function parseEntry(raw: string): Net | null {
  const e = raw.trim()
  const slash = e.indexOf("/")
  if (slash < 0) {
    const ip = parseIp(e)
    return ip && { ip, bits: ip.v === 4 ? 32 : 128 }
  }
  const ip = parseIp(e.slice(0, slash))
  const len = e.slice(slash + 1)
  if (!ip || !/^\d{1,3}$/.test(len)) return null
  const bits = Number(len)
  // A prefix written as a mapped IPv6 address never holds an IPv4 address.
  if (e.includes(":") && ip.v === 4) return null
  const eff = bits
  if (eff > (ip.v === 4 ? 32 : 128)) return null
  return { ip, bits: eff }
}

const within = (net: Net, ip: Ip): boolean => {
  if (net.ip.v !== ip.v) return false
  const size = BigInt(ip.v === 4 ? 32 : 128)
  const shift = size - BigInt(net.bits)
  return net.ip.n >> shift === ip.n >> shift
}

function isSpecialIp(ip: Ip): "loopback" | "link-local" | "unspecified" | "multicast" | null {
  if (ip.v === 4) {
    if (ip.n === 0n) return "unspecified"
    if (ip.n >> 24n === 127n) return "loopback"
    if (ip.n >> 16n === 0xa9fen) return "link-local"
    if (ip.n >> 28n === 0xen) return "multicast"
    return null
  }
  if (ip.n === 0n) return "unspecified"
  if (ip.n === 1n) return "loopback"
  if (ip.n >> 118n === 0x3fan) return "link-local"
  if (ip.n >> 120n === 0xffn) return "multicast"
  return null
}

function ipText(ip: Ip): string {
  if (ip.v === 4) return [24n, 16n, 8n, 0n].map((s) => String((ip.n >> s) & 255n)).join(".")
  const g = Array.from({ length: 8 }, (_, i) => Number((ip.n >> BigInt(112 - 16 * i)) & 0xffffn))
  // Compress the longest run of zero groups, as the address is usually written.
  let best = { at: -1, len: 0 }
  for (let i = 0; i < 8; ) {
    if (g[i] !== 0) {
      i++
      continue
    }
    let j = i
    while (j < 8 && g[j] === 0) j++
    if (j - i > best.len) best = { at: i, len: j - i }
    i = j
  }
  const h = g.map((x) => x.toString(16))
  if (best.len < 2) return h.join(":")
  return `${h.slice(0, best.at).join(":")}::${h.slice(best.at + best.len).join(":")}`
}

// HOST_NAME is the rule network.allow applies to a host name.
const HOST_NAME = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$/

export type Proposal = {
  host: string
  // The entry to add; null when no entry can make the address reachable.
  entry: string | null
  reason: string
}

// allowProposal is what the page offers for a host that network.allow may not
// reach, or null when the list already lets it through. A host name is
// proposed by name; an address is proposed unless a listed range holds it; a
// loopback or link-local address, and the name localhost, are proposed as one
// address entry, because a range or a name never reaches them.
export function allowProposal(rawHost: string, allow: string[]): Proposal | null {
  const host = rawHost.trim().toLowerCase().replace(/^\[|\]$/g, "").replace(/\.$/, "")
  if (host === "") return null
  const nets = allow.map(parseEntry).filter((x): x is Net => x !== null)
  const names = allow.filter((e) => parseEntry(e) === null).map((e) => e.trim().toLowerCase().replace(/\.$/, ""))
  const ip = host === "localhost" ? ({ v: 4, n: 0x7f000001n } as Ip) : parseIp(host)
  if (!ip) {
    if (host.length > 253 || !HOST_NAME.test(host)) return { host, entry: null, reason: `${host} is not a host name network.allow accepts (letters, digits and hyphens, separated by dots)` }
    return names.includes(host) ? null : { host, entry: host, reason: `${host} is not named in network.allow` }
  }
  const special = isSpecialIp(ip)
  const text = ipText(ip)
  if (special === "unspecified" || special === "multicast") return { host, entry: null, reason: `${text} is a ${special} address, which Panopticon never calls` }
  if (special) {
    if (nets.some((n) => n.bits === (n.ip.v === 4 ? 32 : 128) && n.ip.v === ip.v && n.ip.n === ip.n)) return null
    const why = host === "localhost" ? "localhost is this host's loopback address" : `${text} is a ${special} address`
    return { host, entry: text, reason: `${why}: only an entry that is that single address reaches it, a range or a name does not` }
  }
  if (nets.some((n) => within(n, ip))) return null
  return { host, entry: text, reason: `${text} is not in a range or entry of network.allow` }
}

export function allowQuestion(entry: string): string {
  return `Add ${entry} to network.allow?`
}

// ---- task lists ----

export function move<T>(list: T[], i: number, dir: -1 | 1): T[] {
  const j = i + dir
  if (j < 0 || j >= list.length) return list
  const out = [...list]
  ;[out[i], out[j]] = [out[j], out[i]]
  return out
}

// candidates are the targets a task may add: in use (no error), of an accepted type and not listed yet.
export function candidates(targets: TargetView[], accepts: string[], listed: string[]): TargetView[] {
  return targets.filter((x) => !x.error && accepts.includes(text(x.config.type)) && !listed.includes(x.id))
}

export function typeOf(targets: TargetView[], id: string): string {
  return text(targets.find((x) => x.id === id)?.config.type)
}

// ---- requests ----

export type Answer<T> = { ok: true; data: T } | { ok: false; status: number; message: string }

// call sends one request to the AI routes. The browser adds Origin to a POST,
// which the pin and key routes require.
export async function call<T>(f: typeof fetch, method: string, url: string, body?: unknown): Promise<Answer<T>> {
  let res: Response
  try {
    res = await f(url, { method, headers: { "Content-Type": "application/json", Accept: "application/json" }, body: body === undefined ? undefined : JSON.stringify(body) })
  } catch {
    return { ok: false, status: 0, message: "Panopticon could not be reached" }
  }
  if (res.ok) return { ok: true, data: (res.status === 204 ? {} : await res.json().catch(() => ({}))) as T }
  const d = (await res.json().catch(() => ({}))) as { error?: string }
  return { ok: false, status: res.status, message: d.error || `the request answered ${res.status}` }
}

export const targetUrl = (id: string, tail = "") => `/api/ai/targets/${encodeURIComponent(id)}${tail}`

export type SaveAnswer = { ok: true; keyCleared: boolean; secretError?: string } | { ok: false; message: string }

// saveTarget writes a target row with the key the user typed. A webhook's
// signing secret is stored under the row's secret name: a secret already
// stored there is replaced only after the row is saved, so a refused row
// leaves it as it was; a new one is stored first, because the row names it,
// and deleted again when the row is refused.
export async function saveTarget(f: typeof fetch, s: { type: string; id: string; row: Record<string, unknown>; typed: string; oldRef: string }): Promise<SaveAnswer> {
  const put = (body: unknown) => call<{ keyCleared?: boolean }>(f, "PUT", targetUrl(s.id), body)
  if (s.type !== "webhook" || s.typed === "") {
    const r = await put(s.typed !== "" ? { ...s.row, apiKey: s.typed } : s.row)
    return r.ok ? { ok: true, keyCleared: r.data.keyCleared === true } : { ok: false, message: r.message }
  }
  const name = rowSecretName("ai.targets", s.id, "webhook.secret_env")
  const ref = `secret:${name}`
  const secretUrl = `/api/config/secrets/${encodeURIComponent(name)}`
  const replacing = s.oldRef.trim() === ref
  if (!replacing) {
    const w = await call(f, "PUT", secretUrl, { value: s.typed })
    if (!w.ok) return { ok: false, message: w.message }
  }
  const r = await put({ ...s.row, webhook: { ...(s.row.webhook as Record<string, unknown>), secret_env: ref } })
  if (!r.ok) {
    if (!replacing) await call(f, "DELETE", secretUrl)
    return { ok: false, message: r.message }
  }
  const keyCleared = r.data.keyCleared === true
  if (replacing) {
    const w = await call(f, "PUT", secretUrl, { value: s.typed })
    if (!w.ok) return { ok: true, keyCleared, secretError: w.message }
  }
  return { ok: true, keyCleared }
}

// ---- the old names of the triage limits ----

export const LIMIT_ALIASES: { old: string; now: string }[] = [
  { old: "triage.min_interval", now: "ai.tasks.triage.min_interval" },
  { old: "triage.max_bundle_bytes", now: "ai.tasks.triage.max_bundle_bytes" },
]

type Val = { value: unknown; source: string; envName?: string }

// aliasNotes are the lines for a limit whose value comes from its old name:
// the page shows the task key, the environment still sets the
// old one. A stored value has no old name: saving writes both keys alike.
export function aliasNotes(values: Record<string, Val | undefined>): Record<string, string> {
  const out: Record<string, string> = {}
  for (const { old, now } of LIMIT_ALIASES) {
    const o = values[old]
    const n = values[now]
    if (!o || !n || o.source === "default" || o.source !== n.source || o.source === "db" || JSON.stringify(o.value) !== JSON.stringify(n.value)) continue
    if (o.source !== "env") continue
    const where = `the environment (${o.envName || old})`
    out[now] = `This value comes from its old name ${old}, set in ${where}`
  }
  return out
}

// ---- host key pin ----

// pinHostKey pins the key the user was shown. The server pins only when it is
// still the key its last test saw, and answers 409 when it changed since.
export function pinHostKey(f: typeof fetch, id: string, fingerprint: string) {
  return call<{ fingerprint: string; repinned: boolean }>(f, "POST", targetUrl(id, "/pin"), { fingerprint })
}

// hostKeyChanged is whether a message reports a changed host key: that is the
// security case and is shown as critical.
export const hostKeyChanged = (message: string | undefined): boolean => /^host key changed/i.test((message ?? "").trim())

// ---- reordering ----

// reorderFocus is which arrow takes the focus after an item moved: the arrow
// that was used is disabled when the item reached the end of the list.
export function reorderFocus(dir: -1 | 1, index: number, length: number): "up" | "down" | null {
  if (length < 2) return null
  if (dir === -1 && index === 0) return "down"
  if (dir === 1 && index === length - 1) return "up"
  return null
}

export const movedText = (id: string, index: number, length: number) => `${id} moved to position ${index + 1} of ${length}`
