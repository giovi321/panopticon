import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { ProxyWarning, SignInView, type SignInViewProps } from "@/signin-settings"
import { MeContext, type Me } from "@/lib/role"
import { fingerprint, type OidcDraft } from "@/lib/signin"

const draft: OidcDraft = { issuer: "https://id.example.net", clientId: "panopticon", redirectUrl: "", scopes: "openid", allowedGroups: "", adminGroups: "", secretStamp: "" }
const base: SignInViewProps = {
  mode: "oidc",
  savedMode: "local",
  modeEditable: true,
  modeLine: null,
  onMode: () => {},
  fields: <span />,
  secret: <span />,
  keyLine: "Secrets are encrypted with PANOPTICON_SECRETS_KEY",
  needsTest: true,
  fingerprint: fingerprint(draft),
  test: null,
  testing: false,
  onTest: () => {},
  askPassword: true,
  password: "",
  onPassword: () => {},
  dirty: true,
  saving: false,
  onSave: () => {},
  problem: null,
  notice: null,
  now: 0,
}
const save = (over: Partial<SignInViewProps> = {}) => {
  const html = renderToStaticMarkup(<SignInView {...base} {...over} />)
  return /<button[^>]*>Save<\/button>/.exec(html)?.[0] ?? ""
}

describe("SignInView", () => {
  it("keeps Save disabled until a matching admin test exists", () => {
    expect(save()).toMatch(/\sdisabled=""/)
  })
  it("enables Save after an accepted test of this draft", () => {
    const test = { result: { done: true, username: "admin1", groups: [], allowed: true, role: "admin" }, fingerprint: fingerprint(draft), at: 1000 }
    expect(save({ test, now: 2000, password: "a long current password" })).not.toMatch(/\sdisabled=""/)
  })
  it("keeps Save disabled when the test was of another draft", () => {
    const test = { result: { done: true, username: "admin1", groups: [], allowed: true, role: "admin" }, fingerprint: "other", at: 1000 }
    expect(save({ test, now: 2000, password: "a long current password" })).toMatch(/\sdisabled=""/)
  })
  it("needs no test for a change that does not enable the provider", () => {
    expect(save({ needsTest: false, mode: "local", password: "a long current password" })).not.toMatch(/\sdisabled=""/)
  })
  it("shows the three modes as a segmented control", () => {
    const html = renderToStaticMarkup(<SignInView {...base} />)
    for (const w of ["Local accounts", "OIDC", "Both"]) expect(html).toContain(w)
  })
  it("shows the verdict of a test: who, groups, role", () => {
    const test = { result: { done: true, username: "admin1", groups: ["ops"], allowed: true, role: "admin" }, fingerprint: fingerprint(draft), at: 1000 }
    const html = renderToStaticMarkup(<SignInView {...base} test={test} now={2000} />)
    expect(html).toContain("admin1")
    expect(html).toContain("admin")
  })
  it("puts the outcome first and the facts in a list", () => {
    const test = { result: { done: true, username: "admin1", groups: ["ops"], allowed: true, role: "admin" }, fingerprint: fingerprint(draft), at: 1000 }
    const html = renderToStaticMarkup(<SignInView {...base} test={test} now={2000} />)
    expect(html.indexOf("Save is on for 10 minutes")).toBeLessThan(html.indexOf("Signed in as"))
    expect(html).toContain("<dl")
  })
  it("says why Save is off when only the password is missing", () => {
    const test = { result: { done: true, username: "admin1", groups: [], allowed: true, role: "admin" }, fingerprint: fingerprint(draft), at: 1000 }
    expect(renderToStaticMarkup(<SignInView {...base} test={test} now={2000} password="" />)).toContain("Enter your current password to save")
  })
  it("prints a refusal text as the server sent it", () => {
    const html = renderToStaticMarkup(<SignInView {...base} problem="Add a local administrator before you switch to OIDC" />)
    expect(html).toContain("Add a local administrator before you switch to OIDC")
  })
})

describe("ProxyWarning", () => {
  const me = (proxyWarning?: boolean): Me => ({ name: "admin1", method: "local", role: "admin", proxyWarning })
  const html = (m: Me) => renderToStaticMarkup(<MeContext.Provider value={m}><ProxyWarning /></MeContext.Provider>)
  it("renders when /api/me reports proxyWarning", () => {
    const h = html(me(true))
    expect(h).toContain("trusted_proxies")
    expect(h).toContain("PANOPTICON_AUTH_TRUSTED_PROXIES")
    expect(h).not.toContain("config file")
    expect(h).toContain('role="status"')
  })
  it("is absent without the flag", () => {
    expect(html(me(false))).toBe("")
    expect(html(me(undefined))).toBe("")
  })
})
