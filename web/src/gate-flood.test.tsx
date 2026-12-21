import { beforeAll, describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { MeContext, type Me } from "@/lib/role"
import { Deliveries } from "@/issues"
import { ConfigForm } from "@/settings-config"
import { BURST_KEYS, FLOOD_INTRO, FLOOD_KEYS, GATE_KEYS, LIMIT_ALIASES, SMART_REVIEW_KEYS } from "@/lib/ai"
import { outboxSummary } from "@/lib/channels"
import type { Delivery } from "@/lib/issues"
import type { ConfigDoc, Schema } from "@/lib/config"

beforeAll(() => {
  vi.stubGlobal("location", { hash: "", pathname: "/" })
})

const as = (node: React.ReactNode) => {
  const me: Me = { name: "alex", method: "local", role: "admin" }
  return renderToStaticMarkup(<MeContext.Provider value={me}>{node}</MeContext.Provider>)
}

const key = (path: string, type: string, def: unknown, label: string) => ({ path, label, type, default: def, section: "ai-tasks", class: "hot", secret: false })
const keys = [
  key("ai.tasks.triage.min_interval", "duration", "5m", "Shortest time between runs of one issue"),
  key("gate.enabled", "bool", false, "Notification gate on"),
  key("gate.burst.window", "duration", "15m", "Burst window"),
  key("gate.flood.max_per_hour", "int", 10, "Pages per channel per hour (0: off)"),
]
const schema = { sections: ["ai-tasks"], keys } as unknown as Schema
const doc = {
  values: Object.fromEntries(keys.map((k) => [k.path, { value: k.default, source: "default", restartPending: false, overridden: false }])),
  secrets: {},
  lists: {},
  secretsAvailable: true,
  secretsReason: "",
} as unknown as ConfigDoc
const form = (extra: { hide?: string[]; only?: string[] }) =>
  renderToStaticMarkup(<ConfigForm schema={schema} doc={doc} section="ai-tasks" title="t" draft={{}} errors={{}} problem={null} saving={false} onChange={() => {}} onSave={() => {}} onClear={() => {}} {...extra} />)

describe("flood guard card", () => {
  it("renders its key and nothing else", () => {
    const out = form({ only: FLOOD_KEYS })
    expect(out).toContain("Pages per channel per hour (0: off)")
    expect(out).not.toContain("Burst window")
    expect(out).not.toContain("Notification gate on")
    expect(out).not.toContain("Shortest time between runs")
  })
  it("keeps the key out of the triage card, the gate card and the burst card", () => {
    const triage = form({ hide: [...LIMIT_ALIASES.map((a) => a.old), ...SMART_REVIEW_KEYS, ...GATE_KEYS, ...BURST_KEYS, ...FLOOD_KEYS] })
    expect(triage).toContain("Shortest time between runs")
    expect(triage).not.toContain("Pages per channel per hour")
    for (const k of FLOOD_KEYS) {
      expect(GATE_KEYS).not.toContain(k)
      expect(BURST_KEYS).not.toContain(k)
    }
  })
  it("says the guard works with the gate off", () => {
    expect(FLOOD_INTRO).toContain("Works with the gate off too")
  })
  it("is placed after the burst cap card and hidden from the triage card", async () => {
    const { readFileSync } = await import("node:fs")
    const src = readFileSync(new URL("./ai-tasks.tsx", import.meta.url), "utf8")
    expect(src.indexOf('title="Flood guard"')).toBeGreaterThan(src.indexOf('title="Burst cap"'))
    expect(src).toMatch(/title="Triage limits"[^\n]*\.\.\.FLOOD_KEYS/)
  })
})

const delivery = (o: Partial<Delivery>): Delivery => ({ id: 1, eventId: 1, channel: "telegram", kind: "raised", status: "sent", attempts: [], created: "2026-12-21T10:00:00Z", ...o })
const ds = (data: Delivery[]) => ({ data, error: null, signedOut: false, loaded: true })

describe("flooded status", () => {
  it("words a flooded delivery", () => {
    const html = as(<Deliveries ds={ds([delivery({ status: "flooded" })])} onGateChanged={() => {}} />)
    expect(html).toContain("held by the flood guard, in the hour&#x27;s summary")
    expect(html).toContain("1 flooded")
  })
  it("counts flooded rows in the outbox summary", () => {
    expect(outboxSummary({ pending: 0, sent: 3, failed: 0, flooded: 4 })).toBe("4 held by the flood guard")
  })
})
