import { span } from "@/lib/issues"
import type { PickOption } from "@/lib/option-picker"

// MQTT brokers: the model of GET /api/brokers and the words the pages use for
// a broker choice. A consumer (channel, status light, mqtt_json instance, AI
// target) holds a broker id; empty means the default broker.

export const BROKER_WIDGET = "mqtt-broker"
export const BROKER_TYPE = "mqtt"

export type BrokerView = {
  id: string
  name: string
  enabled: boolean
  default: boolean
  broker: string
  agents: boolean
  baseTopic: string
  connected: boolean
  lastMessageAt?: string
  lastError?: string
}

export type LegacyKey = { key: string; source: string }

export type BrokersAnswer = {
  default: string
  brokers: BrokerView[]
  legacyKeys?: LegacyKey[]
  notice?: string
}

// defaultBroker is the broker an empty choice resolves to.
export function defaultBroker(a: BrokersAnswer | null | undefined): BrokerView | undefined {
  if (!a) return undefined
  return a.brokers.find((b) => b.id === a.default) ?? a.brokers.find((b) => b.default)
}

// defaultLabel is the first option of every picker.
export function defaultLabel(a: BrokersAnswer | null | undefined): string {
  const d = defaultBroker(a)
  return d ? `Default broker (${d.name})` : "Default broker (none set up)"
}

// isMissing is whether a chosen id names no broker. An empty choice is the
// default and is never missing; before the list has loaded nothing is.
export function isMissing(value: string, a: BrokersAnswer | null | undefined): boolean {
  if (!a || value === "") return false
  return !a.brokers.some((b) => b.id === value)
}

// brokerOptions is the list of a broker picker: the default first, then each
// broker by name with its id. A chosen id that is no longer in the list stays
// as an option marked missing, so it is never shown as the default.
export function brokerOptions(a: BrokersAnswer | null | undefined, current: string): PickOption[] {
  const out: PickOption[] = [{ value: "", label: defaultLabel(a), note: defaultBroker(a) ? undefined : "Add an MQTT broker under Integrations" }]
  for (const b of a?.brokers ?? []) {
    out.push({ value: b.id, label: b.name, meta: b.id, note: !b.enabled ? "Switched off" : b.default ? "Default broker" : undefined })
  }
  if (isMissing(current, a)) out.push({ value: current, label: `${current} (missing)`, note: "No MQTT broker has this id" })
  return out
}

// choiceText says in words what a stored choice means: for read-only views.
export function choiceText(value: string, a: BrokersAnswer | null | undefined): { text: string; missing: boolean } {
  if (value === "") return { text: defaultLabel(a), missing: false }
  const b = a?.brokers.find((x) => x.id === value)
  if (b) return { text: b.name === b.id ? b.name : `${b.name} (${b.id})`, missing: false }
  return { text: a ? `${value} (missing)` : value, missing: isMissing(value, a) }
}

export type BrokerTone = "quiet" | "ochre" | "blaze" | "off"

// lastMessageText is the age of the last message, or that none came.
export function lastMessageText(iso: string | undefined, now = Date.now()): string {
  if (!iso) return "no message yet"
  const secs = Math.max(0, Math.round((now - new Date(iso).getTime()) / 1000))
  const s = span(secs)
  return s === "now" ? "last message now" : `last message ${s} ago`
}

// brokerStatus is a broker's state in one line: quiet when connected, blaze
// when it is not, with the last error when there is one.
export function brokerStatus(b: Pick<BrokerView, "enabled" | "connected" | "lastMessageAt" | "lastError">, now = Date.now()): { tone: BrokerTone; text: string } {
  if (!b.enabled) return { tone: "off", text: "switched off" }
  if (b.connected) return { tone: "quiet", text: `connected, ${lastMessageText(b.lastMessageAt, now)}` }
  return { tone: "blaze", text: b.lastError ? `not connected: ${b.lastError}` : "not connected" }
}

// legacyLines tell what to remove now that the broker lives under
// Integrations: one line per place the old keys are still set.
export function legacyLines(keys: LegacyKey[] | undefined): string[] {
  const by = (src: string) => (keys ?? []).filter((k) => k.source === src).map((k) => k.key)
  const out: string[] = []
  const file = by("file")
  const env = by("env")
  const db = by("db")
  const other = (keys ?? []).filter((k) => !["file", "env", "db"].includes(k.source)).map((k) => k.key)
  if (file.length) out.push(`Delete the mqtt: block from the config file (${file.join(", ")}).`)
  if (env.length) out.push(`Remove the environment variables for ${env.join(", ")}.`)
  if (db.length) out.push(`Clear the stored values of ${db.join(", ")}.`)
  if (other.length) out.push(`Remove ${other.join(", ")}.`)
  return out
}

// brokerNotices are the messages the Integrations page shows about the move
// of the broker: the server's notice, then what to delete.
export function brokerNotices(a: BrokersAnswer | null | undefined): { notice: string; legacy: string[] } {
  return { notice: a?.notice?.trim() ?? "", legacy: legacyLines(a?.legacyKeys) }
}

// hostnameOf is the host of a broker address, without scheme, user and port:
// tcp://host1:1883 gives host1, ssl://[2001:db8::1]:8883 gives [2001:db8::1].
export function hostnameOf(address: string): string {
  const m = /^[a-z][a-z0-9+.-]*:\/\/(?:[^@/]*@)?(\[[^\]]+\]|[^:/?#]+)/i.exec(address.trim())
  return m ? m[1] : ""
}

// refusedByAllowlist is whether a test answer says the host is not in
// network.allow.
export function refusedByAllowlist(summary: string): boolean {
  return /network\.allow/i.test(summary)
}
