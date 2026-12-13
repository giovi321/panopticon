import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { YourAccountView, type YourAccountProps } from "@/your-account"
import type { MySession } from "@/lib/accounts"

const s = (id: string, current: boolean): MySession => ({ id, method: "local", current, createdAt: "2026-12-12T09:00:00Z", lastSeenAt: "2026-12-12T10:00:00Z", expiresAt: "2027-01-11T09:00:00Z", remote: "192.0.2.4", userAgent: "Firefox on Linux" })
const base: YourAccountProps = {
  me: { name: "alex", method: "local", role: "viewer", canChangePassword: true },
  sessions: [s("aaaa", true), s("bbbb", false)],
  password: <span>password form</span>,
  everywhere: "idle",
  onEnd: () => {},
  onEverywhere: () => {},
  onConfirmEverywhere: () => {},
  onCancelEverywhere: () => {},
  error: null,
}
const view = (over: Partial<YourAccountProps> = {}) => renderToStaticMarkup(<YourAccountView {...base} {...over} />)

describe("YourAccountView", () => {
  it("shows name, role and method", () => {
    const html = view()
    expect(html).toContain("alex")
    expect(html).toContain("viewer")
    expect(html).toContain("Local account")
  })
  it("offers Sign out per other session and Sign out everywhere", () => {
    const html = view()
    expect(html).toContain("Sign out everywhere")
    expect(html.match(/>Sign out</g)?.length).toBe(2)
    expect(html).toContain("This browser")
  })
  it("shows the password form for local users only", () => {
    expect(view()).toContain("password form")
    expect(view({ me: { ...base.me, canChangePassword: false, method: "oidc" } })).not.toContain("password form")
    expect(view({ me: { ...base.me, canChangePassword: false, method: "oidc" } })).toContain("identity provider")
  })
})
