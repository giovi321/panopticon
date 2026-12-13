import { useCallback, useEffect, useRef, useState, type ReactNode } from "react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { SecretRow, SettingRow } from "@/components/setting-row"
import { SignInAgain } from "@/components/sign-in-again"
import { useJSON } from "@/lib/data"
import { useMe } from "@/lib/role"
import {
  changedKeys,
  fieldErrors,
  fromWire,
  isEditable,
  sourceText,
  toWire,
  type ConfigDoc,
  type Draft,
  type Raw,
  type Schema,
  type SchemaKey,
} from "@/lib/config"
import {
  MODES,
  TEST_VALID_MS,
  acceptedTest,
  fingerprint,
  needsPassword,
  needsTest as needsTestFor,
  pollTest,
  saveSignIn,
  saveBody,
  secretStamp,
  testBody,
  startTest,
  type OidcDraft,
  type TestRun,
} from "@/lib/signin"
import { cn } from "@/lib/utils"

// Settings, Sign-in: the method people sign in with and the OIDC provider.
// A change that enables the provider is saved only after a test sign-in of
// the same values by an administrator.

// ProxyWarning is the notice for administrators when every request seems to
// come from one address: the failed-sign-in limits then count the proxy.
export function ProxyWarning() {
  const me = useMe()
  if (!me?.proxyWarning) return null
  return (
    <div role="status" className="mb-4 max-w-[60rem] border border-ochre bg-ochre-wash px-4 py-3 text-[0.875rem]">
      <p className="font-semibold text-ink">Requests with forwarded headers all come from one address, and trusted_proxies is empty.</p>
      <p className="mt-1 text-ink-2">
        Behind a reverse proxy every client then looks like the proxy: 20 failed sign-ins by anyone block everyone for 15 minutes, and the sign-in log shows the proxy as the source. Set{" "}
        <span className="font-mono text-[0.8125rem] text-ink">auth.trusted_proxies</span> in the config file to the proxy address.
      </p>
    </div>
  )
}

export type SignInViewProps = {
  mode: string
  savedMode: string
  modeEditable: boolean
  // Why the method cannot be changed here (file, environment, sign-in off).
  modeLine: string | null
  modeSource?: string
  onMode: (m: string) => void
  fields: ReactNode
  secret: ReactNode
  keyLine: string | null
  needsTest: boolean
  fingerprint: string
  test: TestRun | null
  testing: boolean
  onTest: () => void
  testLink?: string | null
  askPassword: boolean
  // The password is needed to save (default: whenever it is asked for).
  passwordRequired?: boolean
  password: string
  onPassword: (v: string) => void
  // Name of an administrator who signed in through the provider.
  self?: string | null
  dirty: boolean
  saving: boolean
  onSave: () => void
  onDiscard?: () => void
  problem: string | null
  notice: string | null
  now: number
}

function Segments({ mode, editable, onMode }: { mode: string; editable: boolean; onMode: (m: string) => void }) {
  return (
    <div role="radiogroup" aria-label="Sign-in method" className="inline-flex max-w-full flex-wrap border border-rule-strong">
      {MODES.map((m) => (
        <label key={m.id} className={cn("relative block", !editable && "opacity-60")}>
          <input type="radio" name="auth-mode" value={m.id} checked={mode === m.id} disabled={!editable} onChange={() => onMode(m.id)} className="peer sr-only" />
          <span className="flex h-9 cursor-pointer items-center border-r border-rule-strong bg-surface px-4 text-[0.875rem] font-semibold text-ink-2 peer-checked:bg-ink peer-checked:text-surface peer-focus-visible:outline-2 peer-focus-visible:-outline-offset-2 peer-focus-visible:outline-ring peer-disabled:cursor-default hover:bg-sunk peer-checked:hover:bg-ink">
            {m.label}
          </span>
        </label>
      ))}
    </div>
  )
}

type Verdict = { tone: "ok" | "warn" | "wait"; text: string; facts?: [string, string][] }

// verdict is the outcome of a test first, then the facts it found.
function verdict(t: TestRun | null, fp: string, now: number, self?: string | null): Verdict | null {
  if (!t) return null
  const r = t.result
  if (!r.done) return { tone: "wait", text: "Waiting for you to sign in at the provider, in the other tab." }
  if (r.error) return { tone: "warn", text: `The test failed: ${r.error}` }
  const facts: [string, string][] = [
    ["Signed in as", r.username || "unknown"],
    ["Groups", r.groups && r.groups.length ? r.groups.join(", ") : "none"],
    ["Allowed by the allowed groups", r.allowed ? "yes" : "no"],
    ["Role", r.role || "none"],
  ]
  const warn = (text: string): Verdict => ({ tone: "warn", text, facts })
  if (t.fingerprint !== fp) return warn("The values changed since this test. Test again.")
  if (now - t.at > TEST_VALID_MS) return warn("The test is older than 10 minutes. Test again.")
  if (self && (r.username ?? "").toLowerCase() !== self.toLowerCase()) return warn(`You are signed in as ${self}: test with your own account. Save stays off.`)
  if (!r.allowed) return warn("The allowed groups would refuse this user. Save stays off.")
  if (r.role !== "admin") return warn("This user would be a viewer: switching would lock you out of these settings. Save stays off.")
  return { tone: "ok", text: "Save is on for 10 minutes.", facts }
}

export function SignInView(p: SignInViewProps) {
  const ok = acceptedTest(p.test, p.fingerprint, p.now, p.self)
  const passwordNeeded = p.askPassword && (p.passwordRequired ?? true)
  const canSave = p.dirty && !p.saving && (!p.needsTest || ok) && (!passwordNeeded || p.password !== "")
  const v = verdict(p.test, p.fingerprint, p.now, p.self)
  const why = !p.dirty || p.saving ? null : p.needsTest && !ok ? "Test sign-in first." : passwordNeeded && p.password === "" ? "Enter your current password to save." : null
  const usesProvider = p.mode === "oidc" || p.mode === "both"
  return (
    <section aria-labelledby="signin-h" className="min-w-0 max-w-[60rem]">
      <div className="mb-4">
        <h2 id="signin-h" className="text-xl font-bold tracking-[-0.01em]">
          Sign-in
        </h2>
        <p className="mt-0.5 text-sm text-ink-2">How people sign in, and the identity provider for OIDC.</p>
      </div>
      {p.notice && (
        <p role="status" className="mb-4 border border-rule-strong bg-surface p-3 text-sm text-ink-2">
          {p.notice}
        </p>
      )}
      <div className="border border-rule-strong bg-surface">
        <div className="grid gap-x-6 gap-y-1.5 border-b border-rule px-4 py-3 md:grid-cols-[minmax(0,15rem)_minmax(0,1fr)_minmax(0,15rem)]">
          <div className="min-w-0">
            <span className="text-[0.9375rem] font-semibold">Sign-in method</span>
            <p className="mt-0.5 font-mono text-[0.6875rem] text-ink-3">auth.mode</p>
          </div>
          <div className="min-w-0">
            <Segments mode={p.mode} editable={p.modeEditable} onMode={p.onMode} />
            {p.modeLine ? (
              <p className="mt-1.5 text-[0.8125rem] text-ink-2">{p.modeLine}</p>
            ) : (
              <p className="mt-1.5 max-w-[48ch] text-[0.75rem] text-ink-3">
                {p.mode === "local" ? "People sign in with a username and password kept here." : p.mode === "oidc" ? "People sign in at the identity provider only." : "The form and the identity provider both work."}
              </p>
            )}
          </div>
          <p className="min-w-0 break-words font-mono text-[0.75rem] leading-5 text-ink-3 md:text-right">{p.modeSource}</p>
        </div>
        <h3 className="bg-sunk px-4 py-2 text-[0.8125rem] font-bold">OIDC provider</h3>
        {!usesProvider && <p className="border-b border-rule px-4 py-2 text-[0.8125rem] text-ink-2">Not used while the method is Local accounts.</p>}
        {p.fields}
        {p.secret}
      </div>
      {p.keyLine && <p className="mt-2 text-[0.75rem] text-ink-3">{p.keyLine}</p>}

      {usesProvider && (
        <div className="mt-6 border border-rule-strong bg-surface p-4">
          <h3 className="text-base font-bold">Test sign-in</h3>
          <p className="mt-0.5 max-w-[60ch] text-[0.8125rem] text-ink-2">
            Opens the provider in a new tab with these values and signs nobody in. Saving a change that turns the provider on needs a test of the same values by an administrator, within the last 10 minutes.
          </p>
          <div className="mt-3 flex flex-wrap items-center gap-3">
            <Button type="button" variant="outline" size="sm" onClick={p.onTest}>
              {p.testing ? "Test again" : "Test sign-in"}
            </Button>
            {p.testLink && (
              <a href={p.testLink} target="_blank" rel="noreferrer" className="text-[0.8125rem] font-semibold underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
                Open the provider sign-in
              </a>
            )}
            {!p.needsTest && <span className="text-[0.8125rem] text-ink-3">These values need no new test.</span>}
          </div>
          {v && (
            <div role="status" className="mt-3 max-w-[70ch]">
              <p className={cn("text-[0.8125rem] font-semibold", v.tone === "warn" && "text-ochre", v.tone === "wait" && "font-normal text-ink-2")}>{v.text}</p>
              {v.facts && (
                <dl className="mt-1.5 grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-0.5 text-[0.8125rem]">
                  {v.facts.map(([k, val]) => (
                    <div key={k} className="contents">
                      <dt className="text-ink-2">{k}</dt>
                      <dd className="min-w-0 break-words font-mono">{val}</dd>
                    </div>
                  ))}
                </dl>
              )}
            </div>
          )}
        </div>
      )}

      {p.problem && (
        <div role="alert" className="mt-4 border border-blaze bg-blaze-wash p-4 text-sm">
          <p className="font-semibold text-blaze">Not saved</p>
          <p className="mt-1 text-ink-2">{p.problem}</p>
        </div>
      )}
      <form
        className="mt-4 flex flex-wrap items-end gap-3 max-sm:sticky max-sm:bottom-0 max-sm:z-10 max-sm:-mx-4 max-sm:border-t max-sm:border-rule-strong max-sm:bg-ground max-sm:px-4 max-sm:py-3"
        onSubmit={(e) => {
          e.preventDefault()
          if (canSave) p.onSave()
        }}
      >
        {p.askPassword && (
          <div className="min-w-0 max-sm:basis-full sm:basis-64">
            <label htmlFor="signin-password" className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
              Your current password
            </label>
            <Input id="signin-password" type="password" mono={false} aria-describedby="signin-password-h" autoComplete="current-password" value={p.password} onChange={(e) => p.onPassword(e.target.value)} />
            <p id="signin-password-h" className="mt-1 text-[0.75rem] text-ink-3">
              Needed to change how people sign in.
            </p>
          </div>
        )}
        <div className="flex items-center gap-3">
          <Button type="submit" disabled={!canSave}>
            {p.saving ? "Saving" : "Save"}
          </Button>
          {p.dirty && p.onDiscard && (
            <Button type="button" variant="ghost" onClick={p.onDiscard}>
              Discard
            </Button>
          )}
        </div>
        {why && <span className="text-[0.75rem] text-ink-3">{why}</span>}
      </form>
    </section>
  )
}

const OIDC_FIELDS = ["auth.oidc.issuer", "auth.oidc.client_id", "auth.oidc.redirect_url", "auth.oidc.scopes", "auth.oidc.allowed_groups", "auth.oidc.admin_groups", "auth.oidc.name"]
const SECRET = "auth.oidc.client_secret_env"
const usesOidc = (m: string) => m === "oidc" || m === "both"

function textOf(keys: SchemaKey[], doc: ConfigDoc, draft: Draft, path: string): string {
  const k = keys.find((x) => x.path === path)
  const v = doc.values[path]
  if (!k || !v) return ""
  return String(path in draft ? draft[path] : fromWire(k, v.value))
}

function oidcDraft(keys: SchemaKey[], doc: ConfigDoc, draft: Draft, typedSecret: string | null): OidcDraft {
  const t = (p: string) => textOf(keys, doc, draft, p)
  const s = doc.secrets[SECRET]
  return {
    issuer: t("auth.oidc.issuer"),
    clientId: t("auth.oidc.client_id"),
    redirectUrl: t("auth.oidc.redirect_url"),
    scopes: t("auth.oidc.scopes"),
    allowedGroups: t("auth.oidc.allowed_groups"),
    adminGroups: t("auth.oidc.admin_groups"),
    secretStamp: secretStamp(s?.set ? (s.updatedAt ?? s.source) : "", typedSecret),
  }
}

export function SignInSection({ tick }: { tick: number }) {
  const me = useMe()
  const [version, setVersion] = useState(0)
  const schema = useJSON<Schema>("/api/config/schema", 0)
  const config = useJSON<ConfigDoc>("/api/config", tick + version * 1000003)
  const [draft, setDraft] = useState<Draft>({})
  const [modeDraft, setModeDraft] = useState<string | null>(null)
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [problem, setProblem] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  const [password, setPassword] = useState("")
  // A secret typed on this page is held here until Save, so a test can use it.
  const [secretDraft, setSecretDraft] = useState<string | null>(null)
  const [test, setTest] = useState<TestRun | null>(null)
  const [testing, setTesting] = useState(false)
  const [link, setLink] = useState<string | null>(null)
  const [now, setNow] = useState(() => Date.now())
  const stop = useRef<(() => void) | null>(null)
  useEffect(() => {
    const id = window.setInterval(() => setNow(Date.now()), 15000)
    return () => {
      window.clearInterval(id)
      stop.current?.()
    }
  }, [])
  const reload = useCallback(() => setVersion((v) => v + 1), [])

  const keys = schema.data?.keys.filter((k) => k.section === "sign-in") ?? []
  const doc = config.data
  const modeKey = keys.find((k) => k.path === "auth.mode")
  const secretKey = keys.find((k) => k.path === SECRET)
  const fieldKeys = OIDC_FIELDS.map((p) => keys.find((k) => k.path === p)).filter((k): k is SchemaKey => !!k)

  if (schema.signedOut || config.signedOut) return <SignInAgain />
  const failure = schema.error ?? config.error
  if (failure)
    return (
      <div role="alert" className="max-w-[60rem] border border-blaze bg-blaze-wash p-4 text-sm">
        <p className="font-semibold text-blaze">Could not load the sign-in settings</p>
        <p className="mt-1 text-ink-2">{failure}.</p>
      </div>
    )
  if (!schema.data || !doc || !modeKey) return <span aria-hidden className="skeleton h-40!" />

  const modeVal = doc.values["auth.mode"]
  const saved = draftlessSavedMode(modeVal?.value, doc, keys)
  const mode = modeDraft ?? saved
  const modeEditable = isEditable(modeKey, modeVal) && saved !== "none"
  const modeLine =
    saved === "none"
      ? "Sign-in is off: the console answers on loopback only. Change auth.mode in the config file or the environment, then restart."
      : modeVal && !modeEditable
        ? modeVal.source === "env"
          ? `Set in the environment (${modeVal.envName || modeKey.envName || ""}). Change it there`
          : `Set in the config file (${modeVal.filePath || modeKey.path}). Change it there`
        : null
  const changed = changedKeys(fieldKeys, draft, doc)
  const modeChanged = modeEditable && modeDraft !== null && modeDraft !== saved
  const dirty = changed.length > 0 || modeChanged || secretDraft !== null
  const draftFp = fingerprint(oidcDraft(keys, doc, draft, secretDraft))
  const savedFp = fingerprint(oidcDraft(keys, doc, {}, null))
  const mustTest = needsTestFor(saved, mode, savedFp, draftFp)

  const body = (): Record<string, unknown> => {
    const b: Record<string, unknown> = {}
    for (const k of changed) b[k.path] = toWire(k, draft[k.path])
    if (modeChanged) b["auth.mode"] = mode
    return b
  }
  const runTest = async () => {
    setProblem(null)
    setLink(null)
    // Opened first, in the click, so a pop-up blocker lets it through.
    const w = window.open("", "_blank")
    if (w) w.opener = null
    const fp = draftFp
    // The typed secret is only for the test: Save stores it first.
    const s = await startTest(fetch, testBody(body(), secretDraft))
    if (!s.ok) {
      w?.close()
      setProblem(s.message)
      return
    }
    if (w) w.location.href = s.url
    else setLink(s.url)
    setTesting(true)
    setTest({ result: { done: false }, fingerprint: fp, at: Date.now() })
    stop.current?.()
    let live = true
    stop.current = () => {
      live = false
    }
    const started = Date.now()
    const tickPoll = async () => {
      if (!live) return
      const r = await pollTest(fetch, s.id)
      if (!live) return
      if (r === "retry" && Date.now() - started <= TEST_VALID_MS) {
        window.setTimeout(tickPoll, 4000)
        return
      }
      if (r === null || r === "retry" || Date.now() - started > TEST_VALID_MS) {
        setTesting(false)
        setTest(null)
        setProblem("The test expired. Start it again.")
        return
      }
      if (r.done) {
        setTesting(false)
        setTest({ result: r, fingerprint: fp, at: Date.now() })
        return
      }
      window.setTimeout(tickPoll, 2000)
    }
    window.setTimeout(tickPoll, 2000)
  }

  // sendSecret stores or clears the client secret. It answers the server's
  // message when the change is refused, else null.
  const sendSecret = async (value: string | null): Promise<string | null> => {
    const headers: Record<string, string> = { "Content-Type": "application/json" }
    if (password) headers["X-Current-Password"] = password
    const res = await fetch(`/api/config/secrets/${encodeURIComponent(SECRET)}`, {
      method: value === null ? "DELETE" : "PUT",
      headers,
      body: value === null ? undefined : JSON.stringify({ value }),
    }).catch(() => null)
    if (res && res.ok) return null
    const msg = res ? ((await res.json().catch(() => ({}))) as { error?: string }).error : "Panopticon could not be reached"
    return msg || `the change answered ${res?.status}`
  }
  // A delete answers 204 and says nothing about the sessions it ended.
  const checkSignedIn = async () => {
    const me = await fetch("/api/me", { headers: { Accept: "application/json" } }).catch(() => null)
    if (me && me.status === 401) {
      location.assign("/auth/sign-in")
      return false
    }
    return true
  }

  // Save is one request: the changed values and a typed client secret, judged
  // together against the test that was made with both.
  const save = async () => {
    setSaving(true)
    setNotice(null)
    setProblem(null)
    const r = await saveSignIn(fetch, saveBody(body(), secretDraft), password)
    setSaving(false)
    if (r.kind === "saved") {
      if (r.signedOut) {
        location.assign("/auth/sign-in")
        return
      }
      setSecretDraft(null)
      finish()
      return
    }
    setProblem(r.message)
    setErrors(fieldErrors(r.message, keys))
    reload()
  }
  const finish = () => {
    setDraft({})
    setModeDraft(null)
    setErrors({})
    setPassword("")
    setTest(null)
    setNotice("Saved.")
    reload()
  }

  // Clear acts at once; the server asks for a test first when the secret is in use.
  const clearSecret = async () => {
    const err = await sendSecret(null)
    if (err) {
      setErrors((e) => ({ ...e, [SECRET]: err }))
      return
    }
    setErrors((e) => ({ ...e, [SECRET]: "" }))
    setTest(null)
    reload()
    await checkSignedIn()
  }

  return (
    <SignInView
      mode={mode}
      savedMode={saved}
      modeEditable={modeEditable}
      modeLine={modeLine}
      modeSource={sourceText(modeKey, modeVal ?? ({ source: "default" } as never))}
      onMode={(m) => {
        setModeDraft(m)
        setProblem(null)
      }}
      fields={fieldKeys.map((k) =>
        doc.values[k.path] ? (
          <SettingRow
            key={k.path}
            k={k}
            r={doc.values[k.path]}
            value={draft[k.path] as Raw | undefined}
            onChange={(v) => {
              setDraft((d) => ({ ...d, [k.path]: v }))
              setErrors((e) => ({ ...e, [k.path]: "" }))
              setProblem(null)
            }}
            error={errors[k.path]}
          />
        ) : null,
      )}
      secret={
        secretKey ? (
          <>
            <SecretRow
              k={secretKey}
              s={doc.secrets[SECRET] ?? { set: false, source: "default", unreadable: false, restartPending: false }}
              available={doc.secretsAvailable}
              reason={doc.secretsReason}
              onSave={(v) => {
                setSecretDraft(v)
                setErrors((e) => ({ ...e, [SECRET]: "" }))
                setProblem(null)
              }}
              onClear={() => void clearSecret()}
              error={errors[SECRET]}
            />
            {secretDraft !== null && (
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-rule bg-sunk px-4 py-2 text-[0.8125rem]">
                <p className="min-w-0 flex-1 font-semibold">A new client secret is waiting. It is stored with Save, together with the other values{mustTest ? ", after a test sign-in with them" : ""}.</p>
                <Button type="button" size="sm" variant="ghost" onClick={() => setSecretDraft(null)}>
                  Discard the new secret
                </Button>
              </div>
            )}
          </>
        ) : null
      }
      keyLine={doc.secretsKey?.set ? "Secrets are encrypted with PANOPTICON_SECRETS_KEY" : null}
      needsTest={mustTest}
      fingerprint={draftFp}
      test={test}
      testing={testing}
      testLink={link}
      onTest={() => void runTest()}
      askPassword={needsPassword(me?.method)}
      passwordRequired={modeChanged || mustTest || usesOidc(saved)}
      self={me?.method === "oidc" ? me.name : null}
      password={password}
      onPassword={setPassword}
      dirty={dirty}
      saving={saving}
      onSave={() => void save()}
      onDiscard={() => {
        setDraft({})
        setModeDraft(null)
        setErrors({})
        setProblem(null)
        setTest(null)
        setSecretDraft(null)
      }}
      problem={problem}
      notice={notice}
      now={now}
    />
  )
}

// draftlessSavedMode is the method the server runs now. An empty value means
// the stored choice is missing: the start default is OIDC when a provider is
// set up, else local accounts.
function draftlessSavedMode(v: unknown, doc: ConfigDoc, keys: SchemaKey[]): string {
  if (typeof v === "string" && v !== "") return v
  return textOf(keys, doc, {}, "auth.oidc.issuer") ? "oidc" : "local"
}
