import { useCallback, useState } from "react"

// Channel model for the Channels screen. Mirrors GET /api/channels and
// GET /api/channels/{id}/deliveries (internal/channels/outbox.go).

export type Channel = {
  id: string
  type: "telegram" | "webhook" | "mqtt" | "vault" | string
  enabled: boolean
  events: string[]
  trackedOnly: boolean
  settings: Record<string, unknown>
  status?: string
  // Where the channel comes from: the environment (read only here) or the
  // channels saved in Settings.
  source?: "env" | "db"
  // Why a channel saved in Settings is not in use (set by the page).
  error?: string
}

export type ChannelDelivery = {
  id: number
  source: "issue" | "notice"
  issueId?: number
  title: string
  kind: string
  status: "pending" | "sent" | "failed" | "gated" | "held" | "superseded" | "capped" | "covered" | "flooded"
  attempts: number
  created: string
  nextAt?: string
  done?: string
  lastError?: string
}

export type ChannelOutbox = {
  channel: string
  counts: { pending: number; sent: number; failed: number; gated?: number; held?: number; superseded?: number; capped?: number; covered?: number; flooded?: number }
  oldestPending?: string
  deliveries: ChannelDelivery[]
}

// The routes part of a rule: event kind to the channel ids that get it.
export type RoutedRule = { id: number; name: string; enabled: boolean; routes?: Record<string, string[]> | null }

export type TriageState = { targets: string[]; minInterval?: string; running: number[] }

// takes says which event kinds the channel gets by default.
export function takes(c: Channel): { every: boolean; kinds: string[] } {
  const every = c.events.length === 0 || c.events.includes("all")
  return { every, kinds: every ? [] : c.events }
}

function defaultTakes(c: Channel, kind: string) {
  const t = takes(c)
  return t.every || t.kinds.includes(kind)
}

export type RouteChange = { id: number; name: string; enabled: boolean; adds: string[]; removes: string[] }

// routeChanges lists the rules whose routes change what this channel gets:
// a kind a rule routes here that the defaults leave out (adds), and a kind
// the defaults send here that the rule routes elsewhere (removes).
export function routeChanges(c: Channel, rules: RoutedRule[]): RouteChange[] {
  const out: RouteChange[] = []
  for (const r of rules) {
    const adds: string[] = []
    const removes: string[] = []
    for (const [kind, ids] of Object.entries(r.routes ?? {})) {
      const here = (ids ?? []).includes(c.id)
      const byDefault = defaultTakes(c, kind)
      if (here && !byDefault) adds.push(kind)
      if (!here && byDefault) removes.push(kind)
    }
    if (adds.length || removes.length) out.push({ id: r.id, name: r.name, enabled: r.enabled, adds: adds.sort(), removes: removes.sort() })
  }
  return out.sort((a, b) => a.name.localeCompare(b.name))
}

export type Tone = "quiet" | "ochre" | "blaze" | "off"

// health is the channel's outbox state in a few words. A healthy channel
// has no word (quiet when healthy); the screen shows when it last sent.
export function health(c: Channel, ob: ChannelOutbox | null): { word: string; tone: Tone } {
  if (!c.enabled) return { word: "off", tone: "off" }
  if (c.status === "unavailable") return { word: "unavailable", tone: "ochre" }
  if (!ob) return { word: "", tone: "quiet" }
  const retrying = ob.deliveries.some((d) => d.status === "pending" && d.attempts > 0 && d.lastError)
  if (retrying) return { word: "retrying", tone: "ochre" }
  const newestDone = ob.deliveries.find((d) => d.status !== "pending")
  if (newestDone?.status === "failed") return { word: "last send failed", tone: "blaze" }
  if (ob.counts.pending > 0) return { word: `${ob.counts.pending} queued`, tone: "quiet" }
  return { word: "", tone: "quiet" }
}

// lastSent is when the channel last delivered a message, among the newest
// ones the screen has.
export function lastSent(ob: ChannelOutbox | null): string | undefined {
  const d = ob?.deliveries.find((x) => x.status === "sent")
  return d ? d.done || d.created : undefined
}

// settingRows are the channel settings to show, in key order. Objects are
// shown as JSON.
export function settingRows(settings: Record<string, unknown>): [string, string][] {
  return Object.keys(settings)
    .sort()
    .map((k) => {
      const v = settings[k]
      return [k, typeof v === "string" ? v : JSON.stringify(v)]
    })
}

export type TestResult =
  | { phase: "sending" }
  | { phase: "delivered"; at: string }
  | { phase: "failed"; at: string; error: string }

// readTest turns the answer of POST /api/channels/{id}/test into a result.
export function readTest(status: number, body: { ok?: boolean; error?: string } | null, at: string): TestResult {
  if (status === 200 && body?.ok !== false) return { phase: "delivered", at }
  const why =
    status === 401
      ? "Your session has ended. Sign in again, then send the test again"
      : status === 404
        ? "This channel no longer exists. Reload the page"
        : body?.error
          ? body.error
          : `The server answered ${status}`
  return { phase: "failed", at, error: why }
}

// useTestSend sends test messages and keeps the newest result per channel,
// so switching channels keeps each one's answer on screen.
export function useTestSend() {
  const [results, setResults] = useState<Record<string, TestResult>>({})
  const send = useCallback(async (id: string) => {
    setResults((r) => ({ ...r, [id]: { phase: "sending" } }))
    let res: TestResult
    try {
      const r = await fetch(`/api/channels/${encodeURIComponent(id)}/test`, { method: "POST", headers: { Accept: "application/json" } })
      const body = await r.json().catch(() => null)
      res = readTest(r.status, body, new Date().toISOString())
    } catch {
      res = { phase: "failed", at: new Date().toISOString(), error: "Panopticon did not answer. Check the connection and try again" }
    }
    setResults((r) => ({ ...r, [id]: res }))
  }, [])
  return { results, send }
}

// selectedFromHash is the channel id in #/settings/channels/<id>, or null.
export function selectedFromHash(hash: string): string | null {
  const m = /^#\/settings\/channels\/([^/]+)\/?$/.exec(hash)
  return m ? decodeURIComponent(m[1]) : null
}

export const channelHref = (id: string) => `#/settings/channels/${encodeURIComponent(id)}`

// The settings of the Telegram buttons, in the channels section next to the
// channel list.
export const TELEGRAM_KEYS = ["telegram.buttons", "telegram.inbound", "telegram.allowed_user_ids", "telegram.button_ttl", "telegram.snooze_for"]

export const TELEGRAM_INTRO =
  "Buttons under a page to page you again, snooze or judge it. Nobody can press one until their numeric Telegram user id is listed."

// outboxSummary words the counts of an outbox that need a look: pending,
// waiting for the gate, held by it, over the burst cap, held by the flood
// guard, and failed.
export function outboxSummary(c: ChannelOutbox["counts"]): string {
  return [
    c.pending > 0 && `${c.pending} pending`,
    (c.gated ?? 0) > 0 && `${c.gated} waiting for the gate`,
    (c.held ?? 0) > 0 && `${c.held} held`,
    (c.capped ?? 0) > 0 && `${c.capped} over the burst cap`,
    (c.flooded ?? 0) > 0 && `${c.flooded} held by the flood guard`,
    c.failed > 0 && `${c.failed} failed`,
  ]
    .filter(Boolean)
    .join(", ")
}
