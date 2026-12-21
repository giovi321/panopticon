import { beforeAll, describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { MeContext, type Me } from "@/lib/role"
import { readFileSync } from "node:fs"
import { FeedbackButtons, GateLine, GateTable } from "@/gate"
import { Deliveries } from "@/issues"
import { RuleEditor, toBody, toDraft } from "@/rules"
import { ConfigForm } from "@/settings-config"
import { BURST_KEYS, FLOOD_KEYS, GATE_KEYS, LIMIT_ALIASES, SMART_REVIEW_KEYS, TASKS } from "@/lib/ai"
import { TELEGRAM_KEYS } from "@/lib/channels"
import { mergeOpen, orderDecisions, sendVerdict, verdictsFor, type GateDecision, type IssueGate } from "@/lib/gate"
import { StoreRow, TELEGRAM_BUTTONS_RETENTION, TELEGRAM_BUTTONS_STORE, type Store } from "@/data-retention"
import { TelegramButtonsCard } from "@/channels"
import { outboxSummary } from "@/lib/channels"
import type { Delivery } from "@/lib/issues"
import type { Rule } from "@/lib/rules"
import type { ConfigDoc, Schema } from "@/lib/config"

beforeAll(() => {
  vi.stubGlobal("location", { hash: "", pathname: "/" })
})

const as = (role: "admin" | "viewer", node: React.ReactNode) => {
  const me: Me = { name: "alex", method: "local", role }
  return renderToStaticMarkup(<MeContext.Provider value={me}>{node}</MeContext.Provider>)
}

const gate: IssueGate = { decisionId: 12, decision: "hold", reason: "Review tooling failure, not disk health", source: "ai", confidence: "high", at: "2026-12-21T10:00:00Z" }

describe("gate line", () => {
  it("gate line shows reason and feedback buttons", () => {
    const html = as("admin", <GateLine gate={gate} onChanged={() => {}} />)
    expect(html).toContain("Review tooling failure, not disk health")
    expect(html).toContain("held")
    expect(html).toContain("Should have paged me")
    expect(html).toContain("Fine to hold")
    expect(html).toContain('href="#/gate"')
  })
  it("offers other buttons on a page that was sent", () => {
    const html = as("admin", <GateLine gate={{ ...gate, decision: "notify", reason: "Disk is failing" }} onChanged={() => {}} />)
    expect(html).toContain("Did not need this page")
    expect(html).toContain("Useful")
    expect(html).not.toContain("Should have paged me")
    expect(verdictsFor("attach")).toEqual(["missed", "ok_hold"])
  })
  it("hides the buttons from a viewer but keeps the line", () => {
    const html = as("viewer", <GateLine gate={gate} onChanged={() => {}} />)
    expect(html).toContain("Review tooling failure")
    expect(html).not.toContain("Fine to hold")
    expect(as("viewer", <FeedbackButtons decisionId={1} decision="hold" onDone={() => {}} />)).toBe("")
  })
})

const delivery = (o: Partial<Delivery>): Delivery => ({ id: 1, eventId: 1, channel: "telegram", kind: "raised", status: "sent", attempts: [], created: "2026-12-21T10:00:00Z", ...o })
const ds = (data: Delivery[]) => ({ data, error: null, signedOut: false, loaded: true })

describe("deliveries", () => {
  it("held delivery shows reason", () => {
    const html = as("admin", <Deliveries ds={ds([delivery({ status: "held", gateDecisionId: 12, gateReason: "Review tooling failure", gateSource: "ai" })])} onGateChanged={() => {}} />)
    expect(html).toContain("held by gate")
    expect(html).toContain("Held: Review tooling failure")
  })
  it("says a waiting row waits for the gate and when it goes out anyway", () => {
    const html = as("admin", <Deliveries ds={ds([delivery({ status: "gated", gateUntil: "2026-12-21T10:02:30Z" })])} onGateChanged={() => {}} />)
    expect(html).toContain("waiting for the gate")
    expect(html).toContain("sent anyway at")
  })
  it("counts superseded rows of a release and does not call them held", () => {
    const rows = [1, 2, 3].map((id) => delivery({ id, status: "superseded", gateDecisionId: 20 + id }))
    const html = as("admin", <Deliveries ds={ds([...rows, delivery({ id: 4, status: "pending", gateDecisionId: 24 })])} onGateChanged={() => {}} />)
    expect(html).toContain("1 pending, 3 superseded")
    expect(html).not.toContain("Held")
  })
  it("heads a channel of sent and superseded rows sent, not all sent", () => {
    const html = as("admin", <Deliveries ds={ds([delivery({ id: 1, status: "superseded" }), delivery({ id: 2, status: "sent" })])} onGateChanged={() => {}} />)
    expect(html).toContain(">sent<")
    expect(html).not.toContain("all sent")
  })
  it("puts the gate line in the panel", () => {
    const html = as("admin", <Deliveries ds={ds([delivery({})])} gate={gate} onGateChanged={() => {}} />)
    expect(html).toContain("data-gate-line")
  })
})

const rule = { id: 4, name: "Disk temperature", type: "threshold", selector: { node: "*", key: "temp" }, raise: "[VALUE] > 60", raiseFor: "5m", clear: "[VALUE] < 55", clearFor: "5m", severity: "warning", enabled: true, gate: "never" } as Rule

describe("rule editor", () => {
  const editor = (r: Rule | null) => <RuleEditor rule={r} autoTest={false} nodes={[]} items={[]} onClose={() => {}} onMute={async () => true} muteError={null} onNotice={() => {}} onSaved={() => {}} onDeleted={() => {}} />
  it("rule editor saves gate", () => {
    expect(toBody(toDraft(rule)).gate).toBe("never")
    expect(toBody({ ...toDraft(rule), gate: "always" }).gate).toBe("always")
    expect(toBody(toDraft({ ...rule, gate: undefined })).gate).toBe("ai")
  })
  it("offers the three gate modes", () => {
    const html = as("admin", editor(rule))
    expect(html).toContain("AI decides")
    expect(html).toContain("Always page")
    expect(html).toContain("Never page")
    expect(html).toMatch(/<option[^>]*value="never"[^>]*selected|<option[^>]*selected[^>]*value="never"/)
  })
})

const key = (path: string, type: string, def: unknown, label: string) => ({ path, label, type, default: def, section: "ai-tasks", class: "hot", secret: false })
const keys = [
  key("ai.tasks.triage.min_interval", "duration", "5m", "Shortest time between runs of one issue"),
  key("ai.tasks.smart-review.model", "string", "sonnet", "SMART model hint"),
  key("gate.enabled", "bool", false, "Notification gate on"),
  key("gate.max_hold", "duration", "72h", "Page a held issue still open after"),
  key("gate.max_hold_critical", "duration", "12h", "Page a held critical issue still open after"),
  key("gate.late_review.at", "string", "07:30", "Late review time"),
  key("gate.late_review.critical_every", "duration", "1h", "Late review of critical holds every (0s: off)"),
  { ...key("telegram.button_ttl", "duration", "168h", "Page buttons work for"), section: "channels" },
  { ...key("channels", "list", [], "Channels"), section: "channels" },
]
const schema = { sections: ["ai-tasks", "channels"], keys } as unknown as Schema
const doc = {
  values: Object.fromEntries(keys.filter((k) => k.type !== "list").map((k) => [k.path, { value: k.default, source: "default", restartPending: false, overridden: false }])),
  secrets: {},
  lists: {},
  secretsAvailable: true,
  secretsReason: "",
} as unknown as ConfigDoc
const form = (section: string, extra: { hide?: string[]; only?: string[] }) =>
  renderToStaticMarkup(<ConfigForm schema={schema} doc={doc} section={section} title="t" draft={{}} errors={{}} problem={null} saving={false} onChange={() => {}} onSave={() => {}} onClear={() => {}} {...extra} />)

describe("settings", () => {
  it("notification gate settings render the late review and max hold keys", () => {
    const out = form("ai-tasks", { only: GATE_KEYS })
    for (const l of ["Late review time", "Late review of critical holds every", "Page a held issue still open after", "Page a held critical issue still open after"]) expect(out).toContain(l)
    expect(out).not.toContain("Shortest time between runs")
    expect(out).not.toContain("SMART model hint")
  })
  it("keeps the gate keys out of the triage section", () => {
    const out = form("ai-tasks", { hide: [...LIMIT_ALIASES.map((a) => a.old), ...SMART_REVIEW_KEYS, ...GATE_KEYS] })
    expect(out).toContain("Shortest time between runs")
    expect(out).not.toContain("Late review time")
    expect(out).not.toContain("Notification gate on")
  })
  it("lists the gate keys the registry holds late review and max holds under", () => {
    for (const k of ["gate.late_review.at", "gate.late_review.critical_every", "gate.max_hold", "gate.max_hold_critical"]) expect(GATE_KEYS).toContain(k)
  })
  it("lists the related-issue limits of the bundle next to the bundle limit", () => {
    for (const k of ["gate.bundle.related_max", "gate.bundle.related_max_bytes", "ai.tasks.notify-gate.max_bundle_bytes"]) expect(GATE_KEYS).toContain(k)
  })
  it("lists the notification gate task", () => {
    expect(TASKS.map((t) => t.id)).toContain("notify-gate")
    expect(TASKS.find((t) => t.id === "notify-gate")?.label).toBe("Notification gate")
  })
  it("shows only the telegram keys in the Telegram buttons card", () => {
    const out = form("channels", { only: TELEGRAM_KEYS })
    expect(out).toContain("Page buttons work for")
  })
  it("words the retention of the Telegram buttons store", () => {
    expect(TELEGRAM_BUTTONS_STORE).toBe("telegram_actions")
    expect(TELEGRAM_BUTTONS_RETENTION).toBe("30 days after expiry")
  })
})

const dec = (id: number, o: Partial<GateDecision> = {}): GateDecision => ({
  id,
  eventId: id,
  issueId: id,
  decision: "hold",
  reason: `reason ${id}`,
  source: "ai",
  applied: true,
  created: "2026-12-21T10:00:00Z",
  issueRef: `L${id}`,
  title: `title ${id}`,
  node: "node-a",
  feedback: [],
  ...o,
})

describe("#/gate list", () => {
  it("lists the still-open holds first, then the rest newest first", () => {
    const rows = [dec(9, { decision: "notify" }), dec(7), dec(5), dec(8, { decision: "notify" })]
    expect(orderDecisions(rows, new Set([5, 7])).map((d) => d.id)).toEqual([7, 5, 9, 8])
    expect(orderDecisions(rows, new Set()).map((d) => d.id)).toEqual([9, 8, 7, 5])
  })
  it("renders the rows in that order with the columns", () => {
    const rows = [dec(9, { decision: "notify" }), dec(5)]
    const html = as("viewer", <GateTable rows={rows} openIds={new Set([5])} />)
    expect(html.indexOf("L5")).toBeLessThan(html.indexOf("L9"))
    for (const c of ["Issue", "Node", "Title", "Decision", "Source", "Reason", "Time"]) expect(html).toContain(`>${c}<`)
    expect(html).toContain("still held")
    expect(html).not.toContain("Fine to hold")
  })
  it("says so when there is nothing", () => {
    expect(as("admin", <GateTable rows={[]} openIds={new Set()} />)).toContain("No gate decision yet")
  })
})

describe("round 1", () => {
  it("links a numbered issue to its page", () => {
    const html = as("viewer", <GateTable rows={[dec(3, { issueRef: "#306" })]} openIds={new Set()} />)
    expect(html).toContain('href="#/issues/306"')
    expect(html).not.toContain("#/issues/#306")
  })
  it("keeps the list read only: no feedback buttons for an admin", () => {
    const html = as("admin", <GateTable rows={[dec(3), dec(4, { decision: "notify" })]} openIds={new Set()} />)
    expect(html).not.toContain("Fine to hold")
    expect(html).not.toContain("Should have paged me")
    expect(html).not.toContain("Useful")
  })
  it("offers no verdict on a decision that moved nothing", () => {
    expect(as("admin", <GateLine gate={{ ...gate, applied: false }} onChanged={() => {}} />)).not.toContain("Fine to hold")
    expect(as("admin", <GateLine gate={{ ...gate, applied: true }} onChanged={() => {}} />)).toContain("Fine to hold")
  })
  it("offers no verdict on the release of a page", () => {
    const html = as("admin", <GateLine gate={{ ...gate, decision: "notify", source: "released" }} onChanged={() => {}} />)
    expect(html).not.toContain("Useful")
    expect(html).not.toContain("Did not need this page")
  })
  it("does not mark a verdict as given before the owner presses one", () => {
    const html = as("admin", <GateLine gate={{ ...gate, feedback: ["ai_review" as never] }} onChanged={() => {}} />)
    expect(html).not.toContain('aria-pressed="true"')
  })
  it("sends the verdict to the decision's feedback route", async () => {
    const calls: { url: string; init?: RequestInit }[] = []
    const f = (async (url: string, init?: RequestInit) => {
      calls.push({ url, init })
      return new Response(JSON.stringify({ id: 5, decisionId: 12, verdict: "missed", released: 1 }), { status: 200 })
    }) as unknown as typeof fetch
    const r = await sendVerdict(f, 12, "missed")
    expect(r.ok).toBe(true)
    expect(calls[0].url).toBe("/api/gate/decisions/12/feedback")
    expect(calls[0].init?.method).toBe("POST")
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({ verdict: "missed" })
  })
  it("reports the server's refusal", async () => {
    const f = (async () => new Response(JSON.stringify({ error: "this decision moved no delivery" }), { status: 400 })) as unknown as typeof fetch
    const r = await sendVerdict(f, 12, "ok_hold")
    expect(r).toMatchObject({ ok: false, message: "this decision moved no delivery" })
  })
  it("adds an open hold older than the newest page", () => {
    const merged = mergeOpen([dec(9), dec(8)], [dec(2), dec(8)])
    expect(merged.map((d) => d.id)).toEqual([9, 8, 2])
  })
  it("renders the Telegram buttons card for an admin only", () => {
    expect(as("viewer", <TelegramButtonsCard tick={0} />)).toBe("")
    expect(as("admin", <TelegramButtonsCard tick={0} />)).not.toBe("")
  })
  it("renders the retention of the Telegram buttons store", () => {
    const s: Store = { id: TELEGRAM_BUTTONS_STORE, label: "Telegram buttons", tables: ["telegram_actions"], rows: 0, bytes: 0 }
    const html = as("admin", <StoreRow s={s} busy={false} confirming={false} onApply={() => {}} onConfirm={() => {}} onCancel={() => {}} />)
    expect(html).toContain("30 days after expiry")
  })
  it("keeps the channels list out of the Telegram card keys", () => {
    expect(form("channels", { only: TELEGRAM_KEYS })).not.toContain("Channels")
  })
  it("covers every gate key of the registry", () => {
    const src = readFileSync(new URL("../../internal/settings/registry.go", import.meta.url), "utf8")
    const paths = [...src.matchAll(/k\("([^"]+)"/g)].map((m) => m[1])
    // Every gate key is on the Notification gate, Burst cap or Flood guard card.
    expect([...GATE_KEYS, ...BURST_KEYS, ...FLOOD_KEYS].sort()).toEqual(paths.filter((p) => p.startsWith("gate.") || p.startsWith("ai.tasks.notify-gate.")).sort())
    expect([...TELEGRAM_KEYS].sort()).toEqual(paths.filter((p) => p.startsWith("telegram.")).sort())
  })
  it("counts gated and held pages in the outbox summary", () => {
    expect(outboxSummary({ pending: 1, sent: 4, failed: 0, gated: 2, held: 3 })).toBe("1 pending, 2 waiting for the gate, 3 held")
    expect(outboxSummary({ pending: 0, sent: 4, failed: 0 })).toBe("")
  })
})
