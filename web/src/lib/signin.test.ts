import { describe, expect, it, vi } from "vitest"
import { acceptedTest, saveBody, fingerprint, needsPassword, needsTest, pollTest, saveSignIn, secretStamp, testBody, TEST_VALID_MS, wantsPassword, type OidcDraft, type TestResult } from "@/lib/signin"

const d: OidcDraft = { issuer: "https://id.example.net", clientId: "panopticon", redirectUrl: "", scopes: "openid, profile", allowedGroups: "", adminGroups: "ops", secretStamp: "2026-12-11T10:00:00Z" }
const ok: TestResult = { done: true, username: "admin1", groups: ["ops"], allowed: true, role: "admin" }

describe("needsTest", () => {
  it("needs a test when the draft turns OIDC on", () => {
    expect(needsTest("local", "oidc", fingerprint(d), fingerprint(d))).toBe(true)
    expect(needsTest("local", "both", fingerprint(d), fingerprint(d))).toBe(true)
  })
  it("needs a test when a provider value changes in an OIDC mode, not otherwise", () => {
    expect(needsTest("both", "both", fingerprint(d), fingerprint({ ...d, clientId: "other" }))).toBe(true)
    expect(needsTest("both", "oidc", fingerprint(d), fingerprint(d))).toBe(false)
    expect(needsTest("oidc", "local", fingerprint(d), fingerprint({ ...d, clientId: "other" }))).toBe(false)
    expect(needsTest("local", "local", fingerprint(d), fingerprint({ ...d, clientId: "other" }))).toBe(false)
  })
  it("ignores the provider name on the sign-in page", () => {
    expect(fingerprint({ ...d, name: "Company" } as OidcDraft)).toBe(fingerprint(d))
  })
})

describe("acceptedTest", () => {
  const now = 1_000_000
  it("accepts a finished test of the same draft by an admin the groups allow", () => {
    expect(acceptedTest({ result: ok, fingerprint: fingerprint(d), at: now - 1000 }, fingerprint(d), now)).toBe(true)
  })
  it("refuses a test of another draft, an old one, a viewer, a refused group and an error", () => {
    const t = { result: ok, fingerprint: fingerprint(d), at: now - 1000 }
    expect(acceptedTest(t, fingerprint({ ...d, issuer: "https://other.example.net" }), now)).toBe(false)
    expect(acceptedTest({ ...t, at: now - TEST_VALID_MS - 1 }, fingerprint(d), now)).toBe(false)
    expect(acceptedTest({ ...t, result: { ...ok, role: "viewer" } }, fingerprint(d), now)).toBe(false)
    expect(acceptedTest({ ...t, result: { ...ok, allowed: false } }, fingerprint(d), now)).toBe(false)
    expect(acceptedTest({ ...t, result: { ...ok, error: "denied" } }, fingerprint(d), now)).toBe(false)
    expect(acceptedTest({ ...t, result: { ...ok, done: false } }, fingerprint(d), now)).toBe(false)
    expect(acceptedTest(null, fingerprint(d), now)).toBe(false)
  })
})

describe("needsPassword", () => {
  it("asks local and environment sessions only", () => {
    expect(needsPassword("local")).toBe(true)
    expect(needsPassword("env")).toBe(true)
    expect(needsPassword("oidc")).toBe(false)
    expect(needsPassword("basic")).toBe(false)
    expect(needsPassword("none")).toBe(false)
  })
})

describe("saveSignIn", () => {
  it("sends the password in the header and reads the sign-out flag", async () => {
    const f = vi.fn(async () => new Response(JSON.stringify({ changed: ["auth.mode"], restartPending: [], signedOut: true }), { status: 200 }))
    const r = await saveSignIn(f as unknown as typeof fetch, { "auth.mode": "oidc" }, "hunter2 hunter2")
    expect(r).toEqual({ kind: "saved", changed: ["auth.mode"], signedOut: true })
    const [url, init] = f.mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toBe("/api/config/sign-in")
    expect((init.headers as Record<string, string>)["X-Current-Password"]).toBe("hunter2 hunter2")
  })
  it("passes the refusal text through as it is", async () => {
    const f = async () => new Response(JSON.stringify({ error: "Test the sign-in first", rule: "test" }), { status: 409 })
    expect(await saveSignIn(f as unknown as typeof fetch, { "auth.mode": "oidc" }, "")).toEqual({ kind: "refused", message: "Test the sign-in first", rule: "test" })
    const g = async () => new Response(JSON.stringify({ error: "Enter your current password" }), { status: 403 })
    expect(await saveSignIn(g as unknown as typeof fetch, { "auth.mode": "oidc" }, "")).toEqual({ kind: "refused", message: "Enter your current password" })
  })
  it("sends no password header without one", async () => {
    const f = vi.fn(async () => new Response("{}", { status: 200 }))
    await saveSignIn(f as unknown as typeof fetch, {}, "")
    expect((f.mock.calls[0] as unknown as [string, RequestInit])[1].headers).not.toHaveProperty("X-Current-Password")
  })
})

describe("a typed client secret", () => {
  it("is part of the draft: another secret is another fingerprint, the same secret the same", () => {
    const a = fingerprint({ ...d, secretStamp: secretStamp("2026-12-11T10:00:00Z", "first secret value") })
    const b = fingerprint({ ...d, secretStamp: secretStamp("2026-12-11T10:00:00Z", "second secret value") })
    expect(a).not.toBe(b)
    expect(a).not.toBe(fingerprint(d))
    expect(a).toBe(fingerprint({ ...d, secretStamp: secretStamp("2026-12-11T10:00:00Z", "first secret value") }))
    expect(secretStamp("2026-12-11T10:00:00Z", null)).toBe("2026-12-11T10:00:00Z")
  })
  it("keeps the value itself out of the fingerprint", () => {
    expect(fingerprint({ ...d, secretStamp: secretStamp("", "hunter2-hunter2-hunter2") })).not.toContain("hunter2")
  })
  it("needs a test when the provider is in use and the secret changes", () => {
    const typed = fingerprint({ ...d, secretStamp: secretStamp(d.secretStamp, "a new secret value") })
    expect(needsTest("oidc", "oidc", fingerprint(d), typed)).toBe(true)
    expect(needsTest("local", "local", fingerprint(d), typed)).toBe(false)
  })
  it("goes into the test body without the mode, and only when typed", () => {
    expect(testBody({ "auth.mode": "oidc", "auth.oidc.issuer": "https://id.example.net" }, "a new secret value")).toEqual({
      "auth.oidc.issuer": "https://id.example.net",
      "auth.oidc.client_secret": "a new secret value",
    })
    expect(testBody({ "auth.oidc.issuer": "x" }, null)).toEqual({ "auth.oidc.issuer": "x" })
  })
})

describe("acceptedTest by a provider administrator", () => {
  const now = 1_000_000
  const t = { result: ok, fingerprint: fingerprint(d), at: now - 1000 }
  it("counts only a test made by the same person", () => {
    expect(acceptedTest(t, fingerprint(d), now, "Admin1")).toBe(true)
    expect(acceptedTest(t, fingerprint(d), now, "someone-else")).toBe(false)
  })
})

describe("pollTest", () => {
  it("tells an expired test from an answer that did not come", async () => {
    expect(await pollTest((async () => new Response("{}", { status: 404 })) as unknown as typeof fetch, "x")).toBeNull()
    expect(await pollTest((async () => new Response("{}", { status: 502 })) as unknown as typeof fetch, "x")).toBe("retry")
    expect(await pollTest((async () => { throw new TypeError("offline") }) as unknown as typeof fetch, "x")).toBe("retry")
    expect(await pollTest((async () => new Response(JSON.stringify({ done: false }), { status: 200 })) as unknown as typeof fetch, "x")).toEqual({ done: false })
  })
})

describe("wantsPassword", () => {
  it("recognises the server asking for the current password", () => {
    expect(wantsPassword(403, "Enter your current password to confirm this change")).toBe(true)
    expect(wantsPassword(403, "Sign in again first: this change needs a sign-in within the last 15 minutes")).toBe(false)
    expect(wantsPassword(409, "Enter your current password")).toBe(false)
  })
})

describe("saveBody", () => {
  it("sends a typed secret with the changed values in one body, and nothing when none was typed", () => {
    expect(saveBody({ "auth.oidc.client_id": "other", "auth.mode": "oidc" }, "a new secret value")).toEqual({
      "auth.oidc.client_id": "other",
      "auth.mode": "oidc",
      "auth.oidc.client_secret": "a new secret value",
    })
    expect(saveBody({ "auth.mode": "oidc" }, null)).toEqual({ "auth.mode": "oidc" })
  })
})
