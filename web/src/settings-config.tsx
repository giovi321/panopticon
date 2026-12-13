import { useCallback, useState } from "react"
import { ImportButton } from "@/settings-import"
import { ConfirmPanel, useFocusBack } from "@/components/confirm-panel"
import { SettingRow, SecretRow } from "@/components/setting-row"
import { CopyButton } from "@/components/copy-button"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { SignInAgain } from "@/components/sign-in-again"
import { ListEditor } from "@/components/list-editor"
import { LIST_SPECS, withSaved } from "@/lib/lists"
import { useJSON } from "@/lib/data"
import {
  afterEdit,
  changedKeys,
  fieldErrors,
  footerText,
  groupLabel,
  groupOf,
  restartCount,
  saveSection,
  type ConfigDoc,
  type Draft,
  type Raw,
  type SaveResult,
  type Schema,
  type SchemaKey,
} from "@/lib/config"

// A generic Settings page: the scalar keys of one registry section as rows,
// one save for the page, and the page actions. Lists keep their own pages.

export type Problem = Extract<SaveResult, { kind: "conflict" | "invalid" | "failed" }>

function ProblemBox({ p }: { p: Problem }) {
  return (
    <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
      <p className="font-semibold text-blaze">{p.kind === "conflict" ? "Not saved" : p.kind === "invalid" ? "Not saved: a value is not accepted" : "Not saved"}</p>
      <p className="mt-1 text-ink-2">{p.message}</p>
      {p.kind === "conflict" && p.keys.length > 0 && (
        <ul className="mt-2 space-y-0.5 font-mono text-[0.8125rem]">
          {p.keys.map((k) => (
            <li key={k}>{k}</li>
          ))}
        </ul>
      )}
    </div>
  )
}

function postJSON(url: string, f: typeof fetch = fetch) {
  return f(url, { method: "POST", headers: { Accept: "application/json" } })
}

// RestartNow asks for confirmation, then stops Panopticon with exit 75. It
// comes back only when the container runs with a restart policy.
function RestartNow() {
  const [step, setStep] = useState<"idle" | "confirm" | "sent" | "failed">("idle")
  const trigger = useFocusBack<HTMLButtonElement>(step === "confirm")
  if (step === "sent") return <p role="status" className="text-[0.8125rem] text-ink-2">Restart requested. This page reconnects when Panopticon is back.</p>
  if (step === "confirm")
    return (
      <ConfirmPanel
        label="Confirm restart"
        confirm="Restart now"
        className="max-w-[26rem] border border-rule-strong bg-surface p-3 text-[0.8125rem]"
        onConfirm={async () => {
          try {
            const r = await postJSON("/api/config/restart")
            setStep(r.ok ? "sent" : "failed")
          } catch {
            setStep("failed")
          }
        }}
        onCancel={() => setStep("idle")}
      >
        <p>Panopticon stops and starts again. This needs a restart policy on the container (restart: unless-stopped or on-failure); without one it stays stopped.</p>
      </ConfirmPanel>
    )
  return (
    <>
      <Button ref={trigger} size="sm" variant="outline" onClick={() => setStep("confirm")}>
        Restart now
      </Button>
      {step === "failed" && <p role="alert" className="mt-1 text-[0.8125rem] font-semibold text-blaze">Restart is not available</p>}
    </>
  )
}

// YamlButton copies the page's stored values as YAML for panopticon.yaml.
function YamlButton({ section }: { section: string }) {
  const [text, setText] = useState<string | null>(null)
  const [err, setErr] = useState<string | null>(null)
  const load = async () => {
    try {
      const r = await fetch(`/api/config/export?section=${encodeURIComponent(section)}`)
      if (!r.ok) throw new Error(`the export answered ${r.status}`)
      setText(await r.text())
      setErr(null)
    } catch (e) {
      setErr((e as Error).message)
    }
  }
  if (text !== null) return <CopyButton text={text} label="Copy as YAML" />
  return (
    <>
      <Button size="sm" variant="outline" onClick={load}>
        Copy as YAML
      </Button>
      {err && <p role="alert" className="text-[0.8125rem] font-semibold text-blaze">{err}</p>}
    </>
  )
}

// ClearStored deletes the stored value of each key of the page that the
// database holds, after a confirmation.
function ClearStored({ keys, onDone }: { keys: string[]; onDone: () => void }) {
  const [confirm, setConfirm] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const trigger = useFocusBack<HTMLButtonElement>(confirm)
  if (keys.length === 0)
    return (
      <Button size="sm" variant="outline" disabled>
        Clear stored values
      </Button>
    )
  if (!confirm)
    return (
      <Button ref={trigger} size="sm" variant="outline" onClick={() => setConfirm(true)}>
        Clear stored values
      </Button>
    )
  return (
    <ConfirmPanel
      label="Confirm clearing stored values"
      confirm="Clear stored values"
      className="max-w-[26rem] border border-rule-strong bg-surface p-3 text-[0.8125rem]"
      onConfirm={async () => {
        for (const k of keys) {
          const r = await fetch(`/api/config/${encodeURIComponent(k)}`, { method: "DELETE" }).catch(() => null)
          if (!r || !r.ok) {
            setErr(`${k} could not be cleared`)
            return
          }
        }
        setConfirm(false)
        onDone()
      }}
      onCancel={() => setConfirm(false)}
    >
      <p>Clear these stored values and lists, including values the file now overrides. Each key returns to the file, the environment or its default; stored rows of a list are removed. Stored secrets are kept. This cannot be undone.</p>
      <ul className="mt-1 break-all font-mono text-[0.75rem]">
        {keys.map((k) => (
          <li key={k}>{k}</li>
        ))}
      </ul>
      {err && <p role="alert" className="mt-1 font-semibold text-blaze">{err}</p>}
    </ConfirmPanel>
  )
}

function Lists({ keys, doc, section, onSaved, onDirty }: { keys: SchemaKey[]; doc: ConfigDoc; section: string; onSaved: () => void; onDirty: (list: string, dirty: boolean) => void }) {
  const [savedLists, setSavedLists] = useState<string[]>([])
  if (keys.length === 0) return null
  return (
    <section aria-labelledby={`${section}-lists-h`} className="mt-6 border border-rule-strong bg-surface">
      <div className="bg-sunk px-4 py-2">
        <h3 id={`${section}-lists-h`} className="text-[0.8125rem] font-bold">
          Lists
        </h3>
        <p className="text-[0.75rem] text-ink-2">Each list saves on its own.</p>
      </div>
      {keys.map((k) => {
        const spec = LIST_SPECS[k.path]
        const items = doc.lists[k.path] ?? []
        if (spec)
          return (
            <ListEditor
              key={`${k.path}:${JSON.stringify(items.map((i) => [i.id, i.source, i.updatedAt, i.hidden, i.error]))}`}
              k={k}
              spec={spec}
              items={items}
              section={section}
              secretsAvailable={doc.secretsAvailable}
              secretsReason={doc.secretsReason}
              onSaved={onSaved}
              savedNotice={savedLists.includes(k.path)}
              onDirty={onDirty}
              onSavedNotice={(shown) => setSavedLists((l) => withSaved(l, k.path, shown))}
            />
          )
        return (
          <div key={k.path} className="grid gap-x-6 gap-y-1.5 border-b border-rule px-4 py-3 last:border-b-0 md:grid-cols-[minmax(0,15rem)_minmax(0,1fr)]">
            <div className="min-w-0">
              <span className="text-[0.9375rem] font-semibold">{k.label}</span>
              <p className="mt-0.5 break-all font-mono text-[0.6875rem] text-ink-3">{k.path}</p>
            </div>
            <div className="min-w-0 text-[0.8125rem]">
              {items.length === 0 ? (
                <p className="text-ink-2">Not set. Set it in the config file ({k.path})</p>
              ) : (
                <>
                  <p className="font-mono font-medium tabular">{`${items.length} ${items.length === 1 ? "item" : "items"}`}</p>
                  <p className="mt-1 break-words font-mono text-[0.75rem] text-ink-2">{items.map((i) => i.id).join(", ")}</p>
                  <p className="mt-1 text-ink-2">Set in the config file ({k.path}). Change it there</p>
                </>
              )}
            </div>
          </div>
        )
      })}
    </section>
  )
}

export type FormProps = {
  schema: Schema
  doc: ConfigDoc
  section: string
  title: string
  intro?: string
  embedded?: boolean
  draft: Draft
  errors: Record<string, string>
  problem: Problem | null
  notice?: string | null
  saving: boolean
  onChange: (path: string, raw: Raw) => void
  onSave: () => void
  onDiscard?: () => void
  onClear: (path: string) => void
  onSecretSave?: (path: string, value: string) => void
  onSecretClear?: (path: string) => void
  onReload?: () => void
  hide?: string[]
  // Only these keys of the section, when given.
  only?: string[]
}

// ConfigForm is the page itself, with everything it shows passed in.
export function ConfigForm(p: FormProps) {
  const [dirtyLists, setDirtyLists] = useState<string[]>([])
  const onListDirty = useCallback((list: string, d: boolean) => setDirtyLists((l) => (d ? (l.includes(list) ? l : [...l, list]) : l.filter((x) => x !== list))), [])
  const keys = p.schema.keys.filter((k) => k.section === p.section && !p.hide?.includes(k.path) && (!p.only || p.only.includes(k.path)))
  const scalars = keys.filter((k) => k.type !== "list" && k.type !== "map")
  const lists = keys.filter((k) => k.type === "list")
  const pending = scalars.filter((k) => (k.secret ? p.doc.secrets[k.path]?.restartPending : p.doc.values[k.path]?.restartPending)).length
  const storedLists = lists.filter((k) => (p.doc.lists[k.path] ?? []).some((i) => i.source === "db")).map((k) => k.path)
  const stored = [
    ...scalars.filter((k) => !k.secret && (p.doc.values[k.path]?.source === "db" || p.doc.values[k.path]?.overridden)).map((k) => k.path),
    ...storedLists,
  ]
  const dirty = changedKeys(scalars, p.draft, p.doc).length
  const groups: { id: string; keys: SchemaKey[] }[] = []
  for (const k of scalars) {
    const id = groupOf(k.path)
    const g = groups.find((x) => x.id === id) ?? (groups.push({ id, keys: [] }), groups[groups.length - 1])
    g.keys.push(k)
  }
  const Heading = p.embedded ? "h3" : "h2"
  return (
    <section aria-labelledby={`${p.section}-h`} className="min-w-0 max-w-[60rem]">
      <div className="mb-4 flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
        <div className="min-w-0 flex-1 basis-[18rem]">
          <Heading id={`${p.section}-h`} className={p.embedded ? "text-base font-bold" : "text-xl font-bold tracking-[-0.01em]"}>
            {p.title}
          </Heading>
          {p.intro && <p className="mt-0.5 text-sm text-ink-2">{p.intro}</p>}
          {pending > 0 && (
            <p className="mt-1.5">
              <Badge variant="warning">{restartCount(pending)}</Badge>
            </p>
          )}
        </div>
        <div className="flex flex-wrap items-start gap-2">
          <YamlButton section={p.section} />
          {!p.embedded && <ImportButton />}
          {pending > 0 && <RestartNow />}
          <div className="sm:ml-2 sm:border-l sm:border-rule sm:pl-2">
            <ClearStored keys={stored} onDone={p.onReload ?? (() => {})} />
          </div>
        </div>
      </div>
      {p.problem && !(p.problem.kind === "invalid" && p.problem.field && p.errors[p.problem.field]) && (
        <div className="mb-4">
          <ProblemBox p={p.problem} />
        </div>
      )}
      {p.notice && (
        <p role="status" className="mb-4 border border-rule-strong bg-surface p-3 text-sm text-ink-2">
          {p.notice}
        </p>
      )}
      <form
        onSubmit={(e) => {
          e.preventDefault()
          p.onSave()
        }}
      >
        <div className="border border-rule-strong bg-surface">
          {groups.map((g) => (
            <div key={g.id} className="border-b border-rule-strong last:border-b-0">
              {groups.length > 1 && groupLabel(g.id) !== p.title && <h3 className="bg-sunk px-4 py-2 text-[0.8125rem] font-bold">{groupLabel(g.id)}</h3>}
              {g.keys.map((k) =>
                k.secret ? (
                  <SecretRow
                    key={k.path}
                    k={k}
                    s={p.doc.secrets[k.path] ?? { set: false, source: "default", unreadable: false, restartPending: false }}
                    available={p.doc.secretsAvailable}
                    reason={p.doc.secretsReason}
                    onSave={(v) => p.onSecretSave?.(k.path, v)}
                    onClear={() => p.onSecretClear?.(k.path)}
                    error={p.errors[k.path]}
                  />
                ) : p.doc.values[k.path] ? (
                  <SettingRow key={k.path} k={k} r={p.doc.values[k.path]} value={p.draft[k.path]} onChange={(v) => p.onChange(k.path, v)} error={p.errors[k.path]} onClear={() => p.onClear(k.path)} />
                ) : null,
              )}
            </div>
          ))}
        </div>
        <div
          className={
            dirty > 0
              ? "mt-4 flex flex-wrap items-center gap-3 max-sm:sticky max-sm:bottom-0 max-sm:z-10 max-sm:-mx-4 max-sm:border-t max-sm:border-rule-strong max-sm:bg-ground max-sm:px-4 max-sm:py-3"
              : "mt-4 flex flex-wrap items-center gap-3"
          }
        >
          <Button type="submit" disabled={dirty === 0 || p.saving}>
            {p.saving ? "Saving" : "Save"}
          </Button>
          {dirty > 0 && (
            <Button type="button" variant="ghost" onClick={p.onDiscard}>
              Discard
            </Button>
          )}
          <span className="text-[0.75rem] text-ink-3">{footerText(dirty, dirtyLists.length)}</span>
        </div>
      </form>
      <Lists keys={lists} doc={p.doc} section={p.section} onSaved={p.onReload ?? (() => {})} onDirty={onListDirty} />
    </section>
  )
}

// ConfigSection loads one registry section and keeps its draft. The save is
// one PUT for the page; a refusal leaves the draft as it is.
export function ConfigSection({ section, title, intro, tick, embedded = false, hide, only }: { section: string; title: string; intro?: string; tick: number; embedded?: boolean; hide?: string[]; only?: string[] }) {
  const [version, setVersion] = useState(0)
  const schema = useJSON<Schema>("/api/config/schema", 0)
  const config = useJSON<ConfigDoc>("/api/config", tick + version * 1000003)
  const [draft, setDraft] = useState<Draft>({})
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [problem, setProblem] = useState<Problem | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  const reload = useCallback(() => setVersion((v) => v + 1), [])

  if (schema.signedOut || config.signedOut) return <SignInAgain />
  const failure = schema.error ?? config.error
  if (failure)
    return (
      <div role="alert" className="max-w-[60rem] border border-blaze bg-blaze-wash p-4 text-sm">
        <p className="font-semibold text-blaze">Could not load the settings</p>
        <p className="mt-1 text-ink-2">{failure}.</p>
      </div>
    )
  if (!schema.data || !config.data) return <span aria-hidden className="skeleton h-40!" />

  const keys = schema.data.keys.filter((k) => k.section === section)
  const save = async () => {
    setSaving(true)
    setNotice(null)
    const r = await saveSection(fetch, section, keys, draft, config.data!)
    setSaving(false)
    if (r.kind === "saved") {
      setDraft({})
      setErrors({})
      setProblem(null)
      setNotice(r.restartPending.length > 0 ? `Saved. ${r.restartPending.length} ${r.restartPending.length === 1 ? "key needs" : "keys need"} a restart.` : "Saved.")
      reload()
    } else if (r.kind === "nothing") {
      setProblem(null)
    } else {
      setProblem(r)
      setErrors(r.kind === "invalid" ? fieldErrors(r.message, keys) : {})
    }
  }
  const secret = async (path: string, value: string | null) => {
    const r = await fetch(`/api/config/secrets/${encodeURIComponent(path)}`, {
      method: value === null ? "DELETE" : "PUT",
      headers: { "Content-Type": "application/json" },
      body: value === null ? undefined : JSON.stringify({ value }),
    }).catch(() => null)
    if (r && r.ok) {
      setErrors((e) => ({ ...e, [path]: "" }))
      reload()
      return
    }
    const msg = r ? ((await r.json().catch(() => ({}))) as { error?: string }).error : "Panopticon could not be reached"
    setErrors((e) => ({ ...e, [path]: msg || `the change answered ${r?.status}` }))
  }
  return (
    <>
      <ConfigForm
        schema={schema.data}
        doc={config.data}
        section={section}
        title={title}
        intro={intro}
        embedded={embedded}
        hide={hide}
        only={only}
        draft={draft}
        errors={errors}
        problem={problem}
        notice={notice}
        saving={saving}
        onChange={(path, raw) => {
          setDraft((d) => ({ ...d, [path]: raw }))
          setErrors((e) => ({ ...e, [path]: "" }))
          setProblem((pr) => afterEdit(pr, path))
        }}
        onSave={save}
        onDiscard={() => {
          setDraft({})
          setErrors({})
          setProblem(null)
        }}
        onClear={async (path) => {
          await fetch(`/api/config/${encodeURIComponent(path)}`, { method: "DELETE" }).catch(() => null)
          reload()
        }}
        onSecretSave={(path, v) => secret(path, v)}
        onSecretClear={(path) => secret(path, null)}
        onReload={reload}
      />
    </>
  )
}
