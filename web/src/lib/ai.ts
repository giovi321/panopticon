// AI targets and tasks: the types of the /api/ai routes, how a target becomes
// a form and back, the checks the browser runs before a save, and the rules
// the pages word (cap, allowlist, task lists).

import { durationText, parseGoDuration, type Raw } from "@/lib/config"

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

export const TASKS = [
  { id: "triage", label: "Triage", intro: "Runs on an issue when the agent is asked. The first target that answers wins; the next one is tried when a target fails, is busy, refuses or has reached its cap." },
  { id: "smart-review", label: "Smart review", intro: "Reviews a suggested change and needs the answer in the same call, so it takes targets that answer directly." },
] as const

export type TargetView = {
  id: string
  source: "file" | "db"
  hidden: boolean
  error?: string
  config: Record<string, unknown>
  apiKeySet: boolean
  sshKeySet: boolean
  pinnedFingerprint?: string
  updatedAt?: string
  updatedBy?: string
  // Not sent by every Panopticon version.
  spendTodayUsd?: number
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
  }
}

const t = (f: Form, name: string) => String(f[name] ?? "").trim()
const num = (f: Form, name: string): number => Number(t(f, name))

// rowOf is the target as the config file writes it: the stored row with the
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
export function checkTarget(type: TargetType, f: Form, ctx: { hasKey: boolean; typedKey: boolean; pinned: boolean; hasRef?: boolean }): Problem | null {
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
      if (!ctx.hasKey) return { field: "key", message: "Generate a key before enabling" }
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
  return null
}

// needsWriteConfirm is whether choosing a tools value asks for confirmation:
// read-write is an explicit, audited switch, so only a change to it asks.
export function needsWriteConfirm(was: string, now: string): boolean {
  return now === "read-write" && was !== "read-write"
}

// hostOf is the host the target talks to over HTTP, for the allowlist; empty
// for the types that do not use the outbound guard.
export function hostOf(type: string, f: Form): string {
  const url = isApiType(type) ? t(f, "api_endpoint") : type === "webhook" ? t(f, "webhook_url") : ""
  if (url === "") return isApiType(type) ? (PROVIDER_HOST[type] ?? "") : ""
  try {
    return new URL(url).hostname.toLowerCase()
  } catch {
    return ""
  }
}

// targetHost is hostOf for a stored target.
export function targetHost(cfg: Record<string, unknown>): string {
  const type = text(cfg.type)
  return hostOf(type, formOf(cfg))
}

// isAllowed is whether network.allow names the host (a range is not tried: a
// missing exact entry only makes the page propose it).
export function isAllowed(host: string, allow: string[]): boolean {
  const h = host.toLowerCase().replace(/^\[|\]$/g, "")
  return allow.some((e) => e.trim().toLowerCase().replace(/^\[|\]$/g, "") === h)
}

export function allowQuestion(host: string): string {
  return `Add ${host} to network.allow?`
}

// ---- task lists ----

export function move<T>(list: T[], i: number, dir: -1 | 1): T[] {
  const j = i + dir
  if (j < 0 || j >= list.length) return list
  const out = [...list]
  ;[out[i], out[j]] = [out[j], out[i]]
  return out
}

// candidates are the targets a task may add: in use (no error, not hidden by
// a file target), of an accepted type and not listed yet.
export function candidates(targets: TargetView[], accepts: string[], listed: string[]): TargetView[] {
  return targets.filter((x) => !x.error && !(x.source === "db" && x.hidden) && accepts.includes(text(x.config.type)) && !listed.includes(x.id))
}

export function typeOf(targets: TargetView[], id: string): string {
  return text(targets.find((x) => x.id === id && !(x.source === "db" && x.hidden))?.config.type)
}

// ---- requests ----

export type Answer<T> = { ok: true; data: T } | { ok: false; status: number; message: string }

// call sends one request to the AI routes. The browser adds Origin to a POST,
// which the pin, key and move routes require.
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

// ---- the old names of the triage limits ----

export const LIMIT_ALIASES: { old: string; now: string }[] = [
  { old: "triage.min_interval", now: "ai.tasks.triage.min_interval" },
  { old: "triage.max_bundle_bytes", now: "ai.tasks.triage.max_bundle_bytes" },
]

type Val = { value: unknown; source: string; envName?: string; filePath?: string }

// aliasNotes are the lines for a limit whose value comes from its old name:
// the page shows the task key, the config file or environment still sets the
// old one.
export function aliasNotes(values: Record<string, Val | undefined>): Record<string, string> {
  const out: Record<string, string> = {}
  for (const { old, now } of LIMIT_ALIASES) {
    const o = values[old]
    const n = values[now]
    if (!o || !n || o.source === "default" || o.source !== n.source || JSON.stringify(o.value) !== JSON.stringify(n.value)) continue
    const where = o.source === "env" ? `the environment (${o.envName || old})` : o.source === "file" ? `the config file (${o.filePath || old})` : "a stored setting"
    out[now] = `This value comes from its old name ${old}, set in ${where}`
  }
  return out
}
