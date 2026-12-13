import { beforeAll, describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { MeContext, canWrite, type Me } from "@/lib/role"
import { IssueActions } from "@/issue-actions"
import { MaintenanceScreen } from "@/maintenance"
import { RulesScreen } from "@/rules"
import { visibleSections } from "@/settings"
import { IssueMute } from "@/issues"
import { RuleEditor } from "@/rules"
import { Detail } from "@/channels"
import { NodeOps } from "@/map-issues"
import { BindingRow } from "@/map-bindings"
import type { MapNode } from "@/lib/map"
import type { Binding } from "@/lib/bindings"
import type { Rule } from "@/lib/rules"
import type { Channel } from "@/lib/channels"
import type { Issue } from "@/lib/issues"

beforeAll(() => {
  // The screens read the address at their first render.
  vi.stubGlobal("location", { hash: "", pathname: "/" })
})

const issue = { id: 1, title: "disk full", severity: "warning", root: "host1", children: null, opened: "2026-12-12T09:00:00Z", triage: "idle", ref: "L1", events: [] } as Issue
const as = (role: "admin" | "viewer", node: React.ReactNode) => {
  const me: Me = { name: "alex", method: "local", role }
  return renderToStaticMarkup(<MeContext.Provider value={me}>{node}</MeContext.Provider>)
}

describe("viewer", () => {
  it("sees no snooze, ignore or ask buttons on an issue", () => {
    const html = as("viewer", <IssueActions issue={issue} tick={0} refresh={() => {}} />)
    expect(html).not.toContain("Ignore")
    expect(html).not.toContain("Ask the agent")
    expect(html).not.toMatch(/[Ss]nooze|Mute/)
  })
  it("sees them as an admin", () => {
    const html = as("admin", <IssueActions issue={issue} tick={0} refresh={() => {}} />)
    expect(html).toContain("Ignore")
    expect(html).toContain("Ask the agent")
  })
  it("sees no New window and no New rule", () => {
    expect(as("viewer", <MaintenanceScreen tick={0} />)).not.toContain("New window")
    expect(as("admin", <MaintenanceScreen tick={0} />)).toContain("New window")
    expect(as("viewer", <RulesScreen tick={0} />)).not.toContain("New rule")
    expect(as("admin", <RulesScreen tick={0} />)).toContain("New rule")
  })
  it("sees no snooze on a row of the Issues list", () => {
    expect(as("viewer", <IssueMute p={issue} refresh={() => {}} iconOnly />)).toBe("")
    expect(as("admin", <IssueMute p={issue} refresh={() => {}} iconOnly />)).toContain("Mute")
  })
  it("reads a rule in full, as text, with no inputs and nothing to save", () => {
    const rule: Rule = { id: 4, name: "Disk almost full", type: "threshold", selector: { node: "host1", key: "fs_usage/*" }, raise: "[VALUE] > 90", raiseFor: "5m", clear: "[VALUE] < 80", clearFor: "5m", severity: "warning", enabled: true }
    const html = as("viewer", <RuleEditor rule={rule} autoTest={false} nodes={[]} items={[]} onClose={() => {}} onMute={async () => true} muteError={null} onNotice={() => {}} onSaved={() => {}} onDeleted={() => {}} />)
    expect(html).toContain("Disk almost full")
    expect(html).toContain("fs_usage/*")
    expect(html).not.toContain("<input")
    expect(html).not.toContain("<select")
    expect(html).not.toContain(`disabled=""`)
    expect(html).toContain("Read only: your account is a viewer")
    expect(html).toMatch(/text-ink-3[^>]*>not set</)
    expect(html).not.toContain("[VALUE] &gt; 95")
    expect(html).not.toContain("Save changes")
    expect(html).not.toContain("Delete")
    expect(html).toContain("Close")
    const admin = as("admin", <RuleEditor rule={rule} autoTest={false} nodes={[]} items={[]} onClose={() => {}} onMute={async () => true} muteError={null} onNotice={() => {}} onSaved={() => {}} onDeleted={() => {}} />)
    expect(admin).toContain("Save changes")
  })
  it("opens a Settings section without its edit controls", () => {
    const c: Channel = { id: "ops", type: "webhook", enabled: true, events: ["issue_opened"], trackedOnly: false, settings: {}, status: "ok" }
    const view = as("viewer", <Detail c={c} tick={0} rules={[]} onTest={() => {}} />)
    expect(view).toContain("ops")
    expect(view).not.toContain("Send a test message")
    expect(as("admin", <Detail c={c} tick={0} rules={[]} onTest={() => {}} />)).toContain("Send a test message")
  })
  it("reads a node's hold and bindings on the map without the buttons that change them", () => {
    const node = { id: "host1", name: "host1", kind: "host", state: "up", heldUntil: new Date(Date.now() + 3600_000).toISOString(), foldedInto: null, issues: 0 } as unknown as MapNode
    const ops = (role: "admin" | "viewer") => as(role, <NodeOps node={node} tick={0} onChanged={() => {}} onNotice={() => {}} />)
    expect(ops("viewer")).toContain("Held until")
    expect(ops("viewer")).not.toContain("End hold")
    expect(ops("admin")).toContain("End hold")
    const b = { ref: "host:host1", label: "host1", provider: "host", state: "up", items: [], providerLabel: "Host", missing: false, stored: "node" } as unknown as Binding
    const row = (role: "admin" | "viewer") => as(role, <BindingRow b={b} busy={false} canWrite={role === "admin"} onUnbind={() => {}} />)
    expect(row("viewer")).toContain("host1")
    expect(row("viewer")).not.toContain("Unbind")
    expect(row("admin")).toContain("Unbind")
  })
  it("reads Settings as the sections whose reads a viewer may make", () => {
    const slugs = visibleSections("viewer").map((s) => s.slug)
    expect(slugs).toEqual(["account", "channels", "agents", "dashboard", "status-light", "mcp-activity", "about"])
    for (const hidden of ["sign-in", "accounts", "general", "integrations", "mcp", "ai-targets", "data"]) expect(slugs).not.toContain(hidden)
  })
})

describe("canWrite", () => {
  it("is false for a viewer only", () => {
    expect(canWrite({ name: "a", method: "local", role: "viewer" })).toBe(false)
    expect(canWrite({ name: "a", method: "local", role: "admin" })).toBe(true)
    expect(canWrite({ name: "a", method: "none" })).toBe(true)
    expect(canWrite(null)).toBe(true)
  })
})

describe("admin sections", () => {
  it("adds Sign-in and Accounts for an admin, Your account for everyone", () => {
    const slugs = visibleSections("admin").map((s) => s.slug)
    expect(slugs).toContain("sign-in")
    expect(slugs).toContain("accounts")
    expect(slugs).toContain("account")
    expect(slugs.indexOf("account")).toBeGreaterThan(-1)
  })
})
