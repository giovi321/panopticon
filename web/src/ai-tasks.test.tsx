import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { TaskPanel } from "@/ai-tasks"
import { TASKS, type TargetView, type TaskView } from "@/lib/ai"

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
