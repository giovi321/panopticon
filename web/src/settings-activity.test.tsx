import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { AuditList } from "@/settings-activity"
import { changeText } from "@/lib/config"

describe("settings activity", () => {
  const rows = [
    { id: 2, at: "2026-12-11T14:02:00Z", actor: "admin", via: "ui", key: "storage.retention.notices_days", old: "0", new: "30" },
    { id: 1, at: "2026-12-11T13:00:00Z", actor: "admin", via: "ui", key: "triage.claudeapi.api_key_env", new: "set" },
  ]
  it("shows who changed which key, how, and from what to what", () => {
    const html = renderToStaticMarkup(<AuditList rows={rows} />)
    expect(html).toContain("storage.retention.notices_days")
    expect(html).toContain("admin")
    expect(html).toContain("0 → 30")
  })
  it("shows a secret as set, replaced or cleared, never a value", () => {
    const html = renderToStaticMarkup(<AuditList rows={rows} />)
    expect(html).toContain(">set<")
    expect(html).not.toMatch(/sk-|password/i)
  })
  it("shows a duration without zero units", () => {
    const html = renderToStaticMarkup(<AuditList rows={[{ id: 3, at: "2026-12-11T14:02:00Z", actor: "admin", via: "ui", key: "stale_after", old: "5m0s", new: "10m0s" }]} />)
    expect(html).toContain("5m → 10m")
  })
  it("says so when nothing was changed yet", () => {
    expect(renderToStaticMarkup(<AuditList rows={[]} />)).toContain("No setting has been changed yet")
  })
  it("words a change", () => {
    expect(changeText({ old: "a", new: "b" })).toBe("a → b")
    expect(changeText({ new: "b" })).toBe("b")
    expect(changeText({ old: "a" })).toBe("a → cleared")
  })
})
