import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { ActivityView, UsersView, type UsersViewProps } from "@/accounts"
import { CONFIRMED, confirmText, menuActions, type AccountUser, type AuthEvent } from "@/lib/accounts"

const alex: AccountUser = { id: "7", username: "alex", source: "local", role: "viewer", disabled: false, mustChangePassword: false, locked: false, readOnly: false, hasPassword: true, lastSignInAt: "2026-12-12T09:00:00Z" }
const ops: AccountUser = { id: "env:ops", username: "ops", source: "environment", role: "admin", disabled: false, mustChangePassword: false, locked: false, readOnly: true, hasPassword: false }
const base: UsersViewProps = { users: [alex, ops], self: "ops", pending: null, busy: false, error: null, shown: null, onPick: () => {}, onConfirm: () => {}, onCancelPending: () => {}, onDismissShown: () => {}, adding: false, onAdd: () => {}, add: <span /> }
const view = (over: Partial<UsersViewProps> = {}) => renderToStaticMarkup(<UsersView {...base} {...over} />)

describe("UsersView", () => {
  it("gives a database user a row menu and an environment user none", () => {
    const html = view()
    expect(html).toContain("Actions for alex")
    expect(html).not.toContain("Actions for ops")
    expect(html).toContain("Change it in the environment")
  })
  it("shows Locked until in ochre and Disabled in ink 2", () => {
    const locked = view({ users: [{ ...alex, locked: true, lockedUntil: new Date(2026, 11, 13, 14, 20).toISOString() }] })
    expect(locked).toMatch(/text-ochre[^>]*>Locked until 14:20</)
    const off = view({ users: [{ ...alex, disabled: true }] })
    expect(off).toMatch(/text-ink-2[^>]*>Disabled</)
    expect(off).not.toMatch(/text-blaze[^>]*>Disabled</)
  })
  it("offers only a pointer to Your account on your own row", () => {
    const me: AccountUser = { ...alex, id: "1", username: "admin1", role: "admin" }
    expect(menuActions(me, true)).toEqual(["own-account"])
    expect(menuActions(me, false)).toContain("make-viewer")
    const html = view({ users: [me], self: "Admin1" })
    expect(html).toContain("Actions for admin1")
  })
  it("confirms a role change and a sign-out, saying the sessions end", () => {
    for (const a of ["make-admin", "make-viewer", "revoke"] as const) {
      expect(CONFIRMED).toContain(a)
      expect(confirmText(a, alex)).toContain("sessions end now")
    }
    const html = view({ pending: { id: "7", action: "make-viewer" } })
    expect(html).toContain("Make alex viewer</button>")
  })
  it("confirms a delete with the username in the button", () => {
    const html = view({ pending: { id: "7", action: "delete" } })
    expect(html).toContain("Delete alex</button>")
  })
  it("shows a generated password once, with a copy button", () => {
    const html = view({ shown: { username: "alex", password: "Gen-Erated-Pass-1234" } })
    expect(html).toContain("Gen-Erated-Pass-1234")
    expect(html).toContain("Copy password")
    // A generated password is not announced aloud as an alert.
    expect(html).not.toContain('role="alert"')
    expect(html).not.toContain('role="status"')
    expect(html).not.toContain("ochre")
  })
})

describe("ActivityView", () => {
  it("says so when there are no events", () => {
    expect(renderToStaticMarkup(<ActivityView events={[]} more={false} loading={false} onMore={() => {}} />)).toContain("No sign-in events yet")
    expect(renderToStaticMarkup(<ActivityView events={[]} more={false} loading={false} onMore={() => {}} />)).toContain("appear here")
  })
  it("lists an event with its outcome", () => {
    const e: AuthEvent = { id: 1, at: "2026-12-12T09:00:00Z", event: "sign_in", subject: "alex", method: "local", remote: "192.0.2.4", outcome: "failed" }
    const html = renderToStaticMarkup(<ActivityView events={[e]} more={false} loading={false} onMore={() => {}} />)
    expect(html).toContain("alex")
    expect(html).toContain("192.0.2.4")
    expect(html).not.toContain("No sign-in events yet")
  })
})
