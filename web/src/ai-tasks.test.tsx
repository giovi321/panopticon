import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { TaskPanel } from "@/ai-tasks"
import { ConfigForm } from "@/settings-config"
import { LIMIT_ALIASES, SMART_LIMITS_INTRO, SMART_REVIEW_KEYS, TASKS, type TargetView, type TaskView } from "@/lib/ai"
import type { ConfigDoc, Schema } from "@/lib/config"

const t = (id: string, type: string): TargetView => ({ id, source: "db", hidden: false, config: { type }, apiKeySet: false, sshKeySet: false })
const targets = [t("host1", "ssh-agent"), t("hook1", "webhook"), t("cloud1", "anthropic"), t("cloud2", "openai")]
const review = TASKS[1]
const reviewView: TaskView = { task: "smart-review", targets: ["host1"], saved: true, accepts: ["ssh-agent", "anthropic", "openai", "openrouter", "ollama", "openai-compatible"] }

describe("TaskPanel", () => {
  it("offers smart-review no webhook target", () => {
    const html = renderToStaticMarkup(<TaskPanel task={review} view={reviewView} targets={targets} onSaved={() => {}} />)
    expect(html).not.toContain("hook1")
    expect(html).toContain("cloud1 (Anthropic API)")
    expect(html).toContain("cannot be added")
  })
  it("lists the order with move and remove buttons", () => {
    const v = { ...reviewView, targets: ["host1", "cloud1"] }
    const html = renderToStaticMarkup(<TaskPanel task={review} view={v} targets={targets} onSaved={() => {}} />)
    expect(html).toContain("Move host1 up")
    expect(html).toContain("Move cloud1 down")
    expect(html).toMatch(/<button[^>]*aria-label="Move host1 up"[^>]*disabled/)
    expect(html).toMatch(/<button[^>]*aria-label="Move cloud1 down"[^>]*disabled/)
  })
  it("says what an unsaved triage list falls back to", () => {
    const v: TaskView = { task: "triage", targets: [], saved: false, accepts: ["webhook"] }
    const html = renderToStaticMarkup(<TaskPanel task={TASKS[0]} view={v} targets={targets} onSaved={() => {}} />)
    expect(html).toContain("No list is saved")
    expect(html).toContain("hook1 (Webhook)")
  })
})

describe("SMART review task", () => {
  it("names the task for what it reviews", () => {
    expect(review.label).toBe("SMART review")
    expect(review.intro).toContain("SMART self-test")
    expect(review.intro).not.toContain("suggested change")
  })
  const keys = [
    { path: "ai.tasks.triage.min_interval", label: "Shortest time between runs of one issue", type: "duration", default: "5m" },
    { path: "ai.tasks.smart-review.cap_share", label: "Share of a target's daily cap", type: "float", default: 0.5 },
    { path: "ai.tasks.smart-review.model", label: "Model hint", type: "string", default: "sonnet" },
  ].map((k) => ({ ...k, section: "ai-tasks", class: "hot", secret: false }))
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
  it("keeps the SMART keys out of the Triage limits", () => {
    const out = form({ hide: [...LIMIT_ALIASES.map((a) => a.old), ...SMART_REVIEW_KEYS] })
    expect(out).toContain("Shortest time between runs")
    expect(out).not.toContain("cap_share")
    expect(out).not.toContain("Model hint")
  })
  it("shows only the SMART keys in the SMART review panel", () => {
    const out = form({ only: SMART_REVIEW_KEYS })
    expect(out).toContain("Share of a target&#x27;s daily cap")
    expect(out).toContain("Model hint")
    expect(out).not.toContain("Shortest time between runs")
  })
  it("says the share cannot be enforced on an unmetered target", () => {
    expect(SMART_LIMITS_INTRO).toContain("applies only to targets with a daily cap")
    expect(SMART_LIMITS_INTRO).toContain("claudecode")
  })
})
