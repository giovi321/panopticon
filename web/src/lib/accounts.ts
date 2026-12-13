// Accounts (Settings, Accounts and Your account): the types of /api/users,
// /api/auth/events and /api/me/sessions, the words of a row, and the calls.

export type AccountUser = {
  id: string
  username: string
  source: "local" | "oidc" | "environment"
  role: "admin" | "viewer"
  disabled: boolean
  mustChangePassword: boolean
  locked: boolean
  lockedUntil?: string
  readOnly: boolean
  hasPassword: boolean
  createdAt?: string
  createdBy?: string
  lastSignInAt?: string
  lastSignInMethod?: string
  // Only in the answer to a create or a reset, the one time it is shown.
  password?: string
}

export type AuthEvent = { id: number; at: string; event: string; actor?: string; subject?: string; method?: string; remote?: string; outcome: string; detail?: string }

export type MySession = { id: string; method: string; current: boolean; createdAt: string; lastSeenAt: string; expiresAt: string; remote?: string; userAgent?: string }

const pad = (n: number) => String(n).padStart(2, "0")

// hhmm is a time as 14:20 in local time.
export function hhmm(iso: string | undefined): string {
  if (!iso) return ""
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? iso : `${pad(d.getHours())}:${pad(d.getMinutes())}`
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]

// dayTime is "09:00" for today and "12 Dec, 09:00" for other days, in local
// time (the Trail Time Rule); the text as it is when it is not a time.
export function dayTime(iso: string | undefined, now: Date = new Date()): string {
  if (!iso) return ""
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const today = d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate()
  return today ? hhmm(iso) : `${d.getDate()} ${MONTHS[d.getMonth()]}, ${hhmm(iso)}`
}

export function lockedLine(u: Pick<AccountUser, "locked" | "lockedUntil">): string | null {
  return u.locked && u.lockedUntil ? `Locked until ${hhmm(u.lockedUntil)}` : null
}

export type StateWord = { text: string; tone: "active" | "disabled" | "locked" }

// stateWord is the State column: Disabled in ink 2, a lock in ochre, and
// Active for the rest.
export function stateWord(u: AccountUser): StateWord {
  if (u.disabled) return { text: "Disabled", tone: "disabled" }
  const l = lockedLine(u)
  if (l) return { text: l, tone: "locked" }
  return { text: "Active", tone: "active" }
}

export function sourceWord(s: AccountUser["source"]): string {
  return s === "local" ? "Local" : s === "oidc" ? "OIDC" : "Environment"
}

export type UserAction = "own-account" | "reset" | "make-admin" | "make-viewer" | "disable" | "enable" | "unlock" | "revoke" | "delete"

// menuActions are the row menu of a user, in the order the spec lists them.
// An environment user has none. On your own row there is only a pointer to
// Your account: a role change, a disable, a delete or a sign-out of your own
// account is done from another administrator or from Your account.
export function menuActions(u: AccountUser, isSelf = false): UserAction[] {
  if (u.readOnly || u.source === "environment") return []
  if (isSelf) return ["own-account"]
  const out: UserAction[] = []
  if (u.source === "local") out.push("reset")
  out.push(u.role === "admin" ? "make-viewer" : "make-admin")
  out.push(u.disabled ? "enable" : "disable")
  if (u.locked) out.push("unlock")
  out.push("revoke", "delete")
  return out
}

export const ACTION_LABEL: Record<UserAction, string> = {
  "own-account": "Sign out in Your account",
  reset: "Reset password",
  "make-admin": "Make admin",
  "make-viewer": "Make viewer",
  disable: "Disable",
  enable: "Enable",
  unlock: "Unlock",
  revoke: "Sign out sessions",
  delete: "Delete",
}

// Actions that ask first, with the username in the button.
export const CONFIRMED: UserAction[] = ["delete", "disable", "reset", "make-admin", "make-viewer", "revoke"]

export function deleteLabel(u: Pick<AccountUser, "username">): string {
  return `Delete ${u.username}`
}

export function confirmLabel(a: UserAction, u: Pick<AccountUser, "username">): string {
  switch (a) {
    case "delete":
      return deleteLabel(u)
    case "disable":
      return `Disable ${u.username}`
    case "make-admin":
      return `Make ${u.username} admin`
    case "make-viewer":
      return `Make ${u.username} viewer`
    case "revoke":
      return `Sign out ${u.username}`
    default:
      return `Reset password of ${u.username}`
  }
}

export function confirmText(a: UserAction, u: Pick<AccountUser, "username">): string {
  switch (a) {
    case "delete":
      return `Delete ${u.username}? Their sessions end now. The sign-in log and the MCP tokens they created stay.`
    case "disable":
      return `Disable ${u.username}? Their sessions end now and they cannot sign in until you enable the account.`
    case "make-admin":
      return `Make ${u.username} an admin? Their sessions end now and they sign in again with the new role.`
    case "make-viewer":
      return `Make ${u.username} a viewer? Their sessions end now and they sign in again with the new role.`
    case "revoke":
      return `Sign out ${u.username}? Their sessions end now and they sign in again.`
    default:
      return `Reset the password of ${u.username}? A new one is shown once, their sessions end now, and they must change it at the next sign-in.`
  }
}

// methodWord is how a session or sign-in came about.
export function methodWord(m: string | undefined): string {
  switch (m) {
    case "local":
      return "password"
    case "env":
      return "environment password"
    case "oidc":
      return "identity provider"
    case "basic":
      return "HTTP basic"
    default:
      return m || ""
  }
}

export function sessionLine(s: MySession): string {
  if (!s.userAgent) return s.remote ? `Unknown browser from ${s.remote}` : "Unknown browser"
  return s.remote ? `${s.userAgent} from ${s.remote}` : s.userAgent
}

// withHead puts a fresh first page of events on top of the pages already
// open: the events newer than the oldest of the fresh page replace their own
// copies, older pages stay as they are.
export function withHead(open: AuthEvent[], head: AuthEvent[]): AuthEvent[] {
  if (head.length === 0) return open
  const oldest = head[head.length - 1].id
  return [...head, ...open.filter((e) => e.id < oldest)]
}

// ---- calls ----

export type Answer<T> = { ok: true; data: T } | { ok: false; status: number; message: string }

async function call<T>(f: typeof fetch, method: string, url: string, body?: unknown, headers: Record<string, string> = {}): Promise<Answer<T>> {
  let res: Response
  try {
    res = await f(url, {
      method,
      headers: { Accept: "application/json", ...(body !== undefined ? { "Content-Type": "application/json" } : {}), ...headers },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    return { ok: false, status: 0, message: "Panopticon could not be reached" }
  }
  const data = (await res.json().catch(() => ({}))) as { error?: string }
  if (!res.ok) return { ok: false, status: res.status, message: data.error || `the request answered ${res.status}` }
  return { ok: true, data: data as T }
}

export const accountsApi = {
  create: (f: typeof fetch, b: { username: string; role: string; password?: string; generate?: boolean }) => call<AccountUser>(f, "POST", "/api/users", b),
  patch: (f: typeof fetch, id: string, b: { role?: string; disabled?: boolean; unlock?: boolean }) => call<AccountUser>(f, "PATCH", `/api/users/${encodeURIComponent(id)}`, b),
  remove: (f: typeof fetch, id: string) => call<{ deleted: boolean }>(f, "DELETE", `/api/users/${encodeURIComponent(id)}`),
  reset: (f: typeof fetch, id: string) => call<AccountUser>(f, "POST", `/api/users/${encodeURIComponent(id)}/reset-password`, {}),
  revoke: (f: typeof fetch, id: string) => call<{ revoked: number }>(f, "POST", `/api/users/${encodeURIComponent(id)}/revoke-sessions`, {}),
  events: (f: typeof fetch, before?: number) => call<{ events: AuthEvent[]; next: number }>(f, "GET", `/api/auth/events?limit=50${before ? `&before=${before}` : ""}`),
  changePassword: (f: typeof fetch, current: string, next: string) => call<{ sessionsEnded: number }>(f, "POST", "/api/me/password", { current, new: next }),
  endSession: (f: typeof fetch, id: string) => call<{ revoked: boolean }>(f, "DELETE", `/api/me/sessions/${encodeURIComponent(id)}`),
  endAll: (f: typeof fetch) => call<{ revoked: number; signedOut: boolean }>(f, "POST", "/api/me/sessions/revoke-all", {}),
}
