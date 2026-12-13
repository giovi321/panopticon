import { beforeAll, describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { MeContext, canWrite, type Me } from "@/lib/role"
import { IssueActions } from "@/issue-actions"
import { MaintenanceScreen } from "@/maintenance"
import { RulesScreen } from "@/rules"
import { visibleSections } from "@/settings"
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
  it("reads Settings as Your account and About only", () => {
    expect(visibleSections("viewer").map((s) => s.slug)).toEqual(["account", "about"])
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
