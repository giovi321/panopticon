// Sign-in settings: the draft of the provider values, the rule that a change
// enabling the provider needs a matching admin test, and the save with the
// current password.

export type OidcDraft = {
  issuer: string
  clientId: string
  redirectUrl: string
  scopes: string
  allowedGroups: string
  adminGroups: string
  // updatedAt of the stored client secret: a replaced secret is another draft.
  secretStamp: string
}

export type Mode = "local" | "oidc" | "both" | "none" | ""

export const MODES: { id: "local" | "oidc" | "both"; label: string }[] = [
  { id: "local", label: "Local accounts" },
  { id: "oidc", label: "OIDC" },
  { id: "both", label: "Both" },
]

const list = (s: string) =>
  s
    .split(/[,\n]/)
    .map((x) => x.trim())
    .filter(Boolean)
    .join(",")

// fingerprint is what a test is bound to. The label on the sign-in page is not part of it.
export function fingerprint(d: OidcDraft): string {
  return JSON.stringify([d.issuer.trim(), d.clientId.trim(), d.redirectUrl.trim(), list(d.scopes), list(d.allowedGroups), list(d.adminGroups), d.secretStamp])
}

const usesOidc = (m: string) => m === "oidc" || m === "both"

// needsTest: a change that enables the provider (to oidc or both, or other
// provider values while it is on) needs a successful test of this draft.
export function needsTest(savedMode: string, draftMode: string, savedFp: string, draftFp: string): boolean {
  if (!usesOidc(draftMode)) return false
  return !usesOidc(savedMode) || savedFp !== draftFp
}

export type TestResult = { done: boolean; username?: string; groups?: string[]; allowed?: boolean; role?: string; error?: string }
export type TestRun = { result: TestResult; fingerprint: string; at: number }

// A test counts for 10 minutes.
export const TEST_VALID_MS = 10 * 60 * 1000

// self is the name of an administrator who signed in through the provider:
// the server counts only a test made by that same person.
export function acceptedTest(t: TestRun | null, fp: string, now: number, self?: string | null): boolean {
  if (!t || t.fingerprint !== fp) return false
  if (now - t.at > TEST_VALID_MS) return false
  const r = t.result
  if (self && (r.username ?? "").toLowerCase() !== self.toLowerCase()) return false
  return r.done && !r.error && r.allowed === true && r.role === "admin"
}

// secretStamp stands for the client secret in the fingerprint: the time the
// stored one was set, or a short hash of a typed one that is not saved yet.
// The typed value itself is never kept in the fingerprint.
export function secretStamp(stored: string, typed: string | null): string {
  if (typed === null) return stored
  let h = 0x811c9dc5
  for (let i = 0; i < typed.length; i++) h = Math.imul(h ^ typed.charCodeAt(i), 0x01000193) >>> 0
  return `typed:${h.toString(16)}:${typed.length}`
}

// needsPassword: a local or environment session proves itself with the
// current password; a provider session with a recent sign-in.
export function needsPassword(method: string | undefined): boolean {
  return method === "local" || method === "env"
}

export type SignInSave =
  | { kind: "saved"; changed: string[]; signedOut: boolean }
  | { kind: "refused"; message: string; rule?: string }
  | { kind: "failed"; message: string }

// saveSignIn is one PUT of the changed keys. The refusal text is the
// server's own and is shown as it is.
export async function saveSignIn(f: typeof fetch, body: Record<string, unknown>, password: string): Promise<SignInSave> {
  const headers: Record<string, string> = { "Content-Type": "application/json", Accept: "application/json" }
  if (password) headers["X-Current-Password"] = password
  let res: Response
  try {
    res = await f("/api/config/sign-in", { method: "PUT", headers, body: JSON.stringify(body) })
  } catch {
    return { kind: "failed", message: "Panopticon could not be reached" }
  }
  const data = (await res.json().catch(() => ({}))) as { error?: string; rule?: string; changed?: string[]; signedOut?: boolean }
  if (res.ok) return { kind: "saved", changed: data.changed ?? [], signedOut: data.signedOut === true }
  const message = data.error || `the save answered ${res.status}`
  if ([400, 403, 409, 429].includes(res.status)) return data.rule ? { kind: "refused", message, rule: data.rule } : { kind: "refused", message }
  return { kind: "failed", message }
}

// testBody is the body of a test: the changed provider values, and a client
// secret typed but not saved yet. The mode is not part of a test.
export function testBody(changes: Record<string, unknown>, typedSecret: string | null): Record<string, unknown> {
  const b = { ...changes }
  delete b["auth.mode"]
  if (typedSecret !== null) b["auth.oidc.client_secret"] = typedSecret
  return b
}

// saveBody is the body of a save: the changed values and, when one was typed,
// the client secret, which the server judges and stores with them.
export function saveBody(changes: Record<string, unknown>, typedSecret: string | null): Record<string, unknown> {
  return typedSecret === null ? { ...changes } : { ...changes, "auth.oidc.client_secret": typedSecret }
}

// wantsPassword: the server's answer to a sign-in change that needs the
// current password of a local or environment administrator.
export function wantsPassword(status: number, message: string | undefined): boolean {
  return status === 403 && /current password/i.test(message ?? "")
}

export type TestStart = { ok: true; id: string; url: string } | { ok: false; message: string }

export async function startTest(f: typeof fetch, body: Record<string, unknown>): Promise<TestStart> {
  let res: Response
  try {
    res = await f("/api/auth/oidc/test", { method: "POST", headers: { "Content-Type": "application/json", Accept: "application/json" }, body: JSON.stringify(body) })
  } catch {
    return { ok: false, message: "Panopticon could not be reached" }
  }
  const data = (await res.json().catch(() => ({}))) as { error?: string; id?: string; url?: string }
  if (!res.ok || !data.id || !data.url) return { ok: false, message: data.error || `the test answered ${res.status}` }
  return { ok: true, id: data.id, url: data.url }
}

// pollTest reads one test: null when it is unknown or older than 10 minutes,
// "retry" when the answer did not come (a network error or a server error).
export async function pollTest(f: typeof fetch, id: string): Promise<TestResult | null | "retry"> {
  try {
    const res = await f(`/api/auth/oidc/test/${encodeURIComponent(id)}`, { headers: { Accept: "application/json" } })
    if (res.status === 404) return null
    if (!res.ok) return "retry"
    return (await res.json()) as TestResult
  } catch {
    return "retry"
  }
}
