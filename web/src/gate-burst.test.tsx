import { beforeAll, describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { MeContext, type Me } from "@/lib/role"
import { Deliveries } from "@/issues"
import { ConfigForm } from "@/settings-config"
import { BURST_INTRO, BURST_KEYS, GATE_KEYS, LIMIT_ALIASES, SMART_REVIEW_KEYS } from "@/lib/ai"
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
  key("gate.burst.max_pages", "int", 1, "Pages per rule and node in the window (0: off)"),
  key("gate.burst.window", "duration", "15m", "Burst window"),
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

describe("burst cap card", () => {
  it("renders both burst keys and nothing else", () => {
    const out = form({ only: BURST_KEYS })
    expect(out).toContain("Pages per rule and node in the window (0: off)")
    expect(out).toContain("Burst window")
    expect(out).not.toContain("Notification gate on")
    expect(out).not.toContain("Shortest time between runs")
  })
  it("keeps the burst keys out of the triage card and the gate card", () => {
    const triage = form({ hide: [...LIMIT_ALIASES.map((a) => a.old), ...SMART_REVIEW_KEYS, ...GATE_KEYS, ...BURST_KEYS] })
    expect(triage).toContain("Shortest time between runs")
    expect(triage).not.toContain("Burst window")
    for (const k of BURST_KEYS) expect(GATE_KEYS).not.toContain(k)
  })
  it("says the cap works with the gate off and spares the owner's releases", () => {
    expect(BURST_INTRO).toContain("Works with the gate off too")
    expect(BURST_INTRO).toContain("Page me")
  })
  it("is placed after the notification gate card and hidden from the triage card", async () => {
    const { readFileSync } = await import("node:fs")
    const src = readFileSync(new URL("./ai-tasks.tsx", import.meta.url), "utf8")
    expect(src.indexOf('title="Burst cap"')).toBeGreaterThan(src.indexOf('title="Notification gate"'))
    expect(src).toMatch(/title="Triage limits"[^\n]*\.\.\.BURST_KEYS/)
  })
})

const delivery = (o: Partial<Delivery>): Delivery => ({ id: 1, eventId: 1, channel: "telegram", kind: "raised", status: "sent", attempts: [], created: "2026-12-21T10:00:00Z", ...o })
const ds = (data: Delivery[]) => ({ data, error: null, signedOut: false, loaded: true })

describe("burst statuses", () => {
  it("words a capped delivery", () => {
    const html = as(<Deliveries ds={ds([delivery({ status: "capped" })])} onGateChanged={() => {}} />)
    expect(html).toContain("over the burst cap, listed at the window&#x27;s end")
    expect(html).toContain("1 capped")
  })
  it("heads a channel of sent and covered rows sent, not all sent", () => {
    const html = as(<Deliveries ds={ds([delivery({ id: 1, status: "covered" }), delivery({ id: 2, status: "sent", kind: "recovered" })])} onGateChanged={() => {}} />)
    expect(html).toContain(">sent<")
    expect(html).not.toContain("all sent")
    expect(html).toContain("1 sent, 1 covered")
  })
  it("counts capped rows in the outbox summary", () => {
    expect(outboxSummary({ pending: 0, sent: 3, failed: 0, capped: 2, covered: 4 })).toBe("2 over the burst cap")
  })
})
