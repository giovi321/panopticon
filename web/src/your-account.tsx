import { useId, useState, type ReactNode } from "react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { ConfirmPanel } from "@/components/confirm-panel"
import { SignInAgain } from "@/components/sign-in-again"
import { useJSON } from "@/lib/data"
import { useMe, type Me } from "@/lib/role"
import { accountsApi, dayTime, type MySession } from "@/lib/accounts"

// Settings, Your account: who you are here, the password, and the sessions.

const METHOD: Record<string, string> = {
  local: "Local account",
  env: "Environment account",
  oidc: "Identity provider",
  basic: "HTTP basic",
  none: "Sign-in is off",
}

function noPasswordLine(me: NonNullable<Me>): string {
  if (me.method === "oidc") return "Your password is kept at the identity provider. Change it there."
  if (me.method === "env") return "Your password is set in the environment. Change it there."
  return "Sign in through the form to change your password."
}

export type YourAccountProps = {
  me: NonNullable<Me>
  // null while the list loads
  sessions: MySession[] | null
  // Why the list did not load.
  sessionsError?: string | null
  password: ReactNode
  everywhere: "idle" | "confirm" | "busy"
  onEnd: (s: MySession) => void
  onEverywhere: () => void
  onConfirmEverywhere: () => void
  onCancelEverywhere: () => void
  error: string | null
}

export function YourAccountView(p: YourAccountProps) {
  const { me } = p
  return (
    <div className="max-w-[60rem] space-y-8">
      <div>
        <h2 className="mb-3 text-xl font-bold tracking-[-0.01em]">Your account</h2>
      <dl className="grid grid-cols-[7rem_minmax(0,1fr)] gap-x-6 gap-y-2 border border-rule-strong bg-surface px-4 py-3 text-[0.875rem]">
        <dt className="text-[0.75rem] font-semibold text-ink-2">Name</dt>
        <dd className="break-all font-mono font-medium">{me.name}</dd>
        <dt className="text-[0.75rem] font-semibold text-ink-2">Role</dt>
        <dd>{me.role ?? "admin"}</dd>
        <dt className="text-[0.75rem] font-semibold text-ink-2">Signed in with</dt>
        <dd>{METHOD[me.method] ?? me.method}</dd>
      </dl>
      </div>

      <section aria-labelledby="pw-h">
        <h3 id="pw-h" className="mb-3 text-base font-bold">
          Password
        </h3>
        {me.canChangePassword ? p.password : <p className="text-[0.875rem] text-ink-2">{noPasswordLine(me)}</p>}
      </section>

      <section aria-labelledby="sess-h">
        <div className="mb-3 flex flex-wrap items-baseline gap-x-4 gap-y-2">
          <h3 id="sess-h" className="text-base font-bold">
            Sessions
          </h3>
          {!p.sessionsError && p.sessions && p.sessions.length > 0 && p.everywhere === "idle" && (
            <Button type="button" variant="outline" size="sm" className="ml-auto" onClick={p.onEverywhere}>
              Sign out everywhere
            </Button>
          )}
        </div>
        {p.everywhere !== "idle" && (
          <ConfirmPanel
            label="Confirm sign out everywhere"
            confirm="Sign out everywhere"
            disabled={p.everywhere === "busy"}
            onConfirm={p.onConfirmEverywhere}
            onCancel={p.onCancelEverywhere}
            className="mb-3 max-w-[40rem] border border-rule-strong bg-surface p-3 text-[0.8125rem]"
          >
            <p>Every session of {me.name} ends, this browser included. You go to the sign-in page.</p>
          </ConfirmPanel>
        )}
        {p.error && (
          <p role="alert" className="mb-3 text-[0.8125rem] font-semibold text-blaze">
            {p.error}
          </p>
        )}
        {p.sessionsError ? (
          <p role="alert" className="border border-blaze bg-blaze-wash px-4 py-3 text-[0.875rem] font-semibold text-blaze">
            Could not load the sessions: {p.sessionsError}
          </p>
        ) : p.sessions === null ? (
          <span aria-hidden className="skeleton h-12!" />
        ) : p.sessions.length === 0 ? (
          <p className="border border-rule-strong bg-surface px-4 py-3 text-[0.875rem] text-ink-2">This sign-in has no session list: it uses HTTP basic or the environment.</p>
        ) : (
          <ul className="border border-rule-strong bg-surface">
            {p.sessions.map((s) => (
              <li key={s.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-rule px-4 py-2.5 last:border-b-0">
                <div className="min-w-0 flex-1 basis-60">
                  <p className="flex flex-wrap items-baseline gap-x-2 text-[0.875rem]">
                    <span className="font-semibold">
                      {s.userAgent ? s.userAgent : "Unknown browser"}
                      {s.remote && (
                        <>
                          {" from "}
                          <span className="tabular font-mono">{s.remote}</span>
                        </>
                      )}
                    </span>
                    {s.current && <span className="text-[0.75rem] font-semibold text-ink-2">This browser</span>}
                  </p>
                  <p className="mt-0.5 text-[0.75rem] text-ink-2">
                    Signed in <span className="tabular font-mono">{dayTime(s.createdAt)}</span>, last seen <span className="tabular font-mono">{dayTime(s.lastSeenAt)}</span>
                  </p>
                </div>
                {s.current ? (
                  // Through the same form as the menu, so an identity provider session also leaves the provider.
                  <form method="post" action="/auth/logout">
                    <Button type="submit" variant="outline" size="sm">
                      Sign out
                    </Button>
                  </form>
                ) : (
                  <Button type="button" variant="outline" size="sm" onClick={() => p.onEnd(s)}>
                    Sign out
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  )
}

export function ChangePasswordForm({ onChanged }: { onChanged?: () => void }) {
  const id = useId()
  const [cur, setCur] = useState("")
  const [next, setNext] = useState("")
  const [again, setAgain] = useState("")
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [done, setDone] = useState(false)
  const mismatch = again !== "" && again !== next
  return (
    <form
      className="max-w-[26rem] space-y-3"
      onSubmit={async (e) => {
        e.preventDefault()
        if (mismatch) return
        setBusy(true)
        setError(null)
        setDone(false)
        const r = await accountsApi.changePassword(fetch, cur, next)
        setBusy(false)
        if (!r.ok) {
          setError(r.message)
          return
        }
        setCur("")
        setNext("")
        setAgain("")
        setDone(true)
        onChanged?.()
      }}
    >
      {(
        [
          ["Current password", cur, setCur, "current-password"],
          ["New password", next, setNext, "new-password"],
          ["New password again", again, setAgain, "new-password"],
        ] as const
      ).map(([label, v, set, ac], i) => (
        <div key={label}>
          <label htmlFor={`${id}-${i}`} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
            {label}
          </label>
          <Input id={`${id}-${i}`} type="password" autoComplete={ac} mono={false} value={v} onChange={(e) => set(e.target.value)} aria-invalid={i === 2 && mismatch ? true : undefined} aria-describedby={i === 2 && mismatch ? `${id}-mismatch` : undefined} />
        </div>
      ))}
      <p className="text-[0.75rem] text-ink-3">12 to 256 characters, not your username, not a common password. Your other sessions end when you change it.</p>
      {mismatch && (
        <p id={`${id}-mismatch`} role="alert" className="text-[0.8125rem] font-semibold text-blaze">
          The two new passwords differ
        </p>
      )}
      {error && (
        <p role="alert" className="text-[0.8125rem] font-semibold text-blaze">
          {error}
        </p>
      )}
      {done && (
        <p role="status" className="text-[0.8125rem] text-ink-2">
          Password changed. Your other sessions ended.
        </p>
      )}
      <Button type="submit" size="sm" disabled={busy || !cur || !next || !again || mismatch}>
        {busy ? "Changing" : "Change password"}
      </Button>
    </form>
  )
}

export function YourAccountSection({ tick }: { tick: number }) {
  const me = useMe()
  const [version, setVersion] = useState(0)
  const sessions = useJSON<MySession[]>("/api/me/sessions", tick + version * 1000003)
  const [everywhere, setEverywhere] = useState<"idle" | "confirm" | "busy">("idle")
  const [error, setError] = useState<string | null>(null)
  if (!me) return <p className="text-sm text-ink-2">Sign-in is off, so there is no account here.</p>
  if (sessions.signedOut) return <SignInAgain />
  const list = Array.isArray(sessions.data) ? sessions.data : sessions.loaded || sessions.error ? [] : null
  return (
    <YourAccountView
      me={me}
      sessions={list}
      sessionsError={sessions.error}
      password={<ChangePasswordForm onChanged={() => setVersion((v) => v + 1)} />}
      everywhere={everywhere}
      error={error}
      onEnd={async (s) => {
        setError(null)
        const r = await accountsApi.endSession(fetch, s.id)
        if (!r.ok) {
          setError(r.message)
          return
        }
        setVersion((v) => v + 1)
      }}
      onEverywhere={() => setEverywhere("confirm")}
      onCancelEverywhere={() => setEverywhere("idle")}
      onConfirmEverywhere={async () => {
        setEverywhere("busy")
        const r = await accountsApi.endAll(fetch)
        if (!r.ok) {
          setEverywhere("idle")
          setError(r.message)
          return
        }
        location.assign("/auth/sign-in")
      }}
    />
  )
}
