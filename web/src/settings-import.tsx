import { createContext, useContext, useState } from "react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { useJSON } from "@/lib/data"
import { wantsPassword } from "@/lib/signin"
import { restartCount, sectionTitles, skipReason, titleOf, type ImportPlan, type Schema } from "@/lib/config"

// Import YAML: paste a block in the shape of panopticon.yaml, check what it
// would do, then apply it as one change. A secret value in it is refused.

function KeyName({ k, sections }: { k: string; sections?: Record<string, string> }) {
  const page = titleOf(sections, k)
  return (
    <>
      {k}
      {page && <span className="font-sans text-ink-3"> ({page})</span>}
    </>
  )
}

function Keys({ title, keys, sections }: { title: string; keys: string[]; sections?: Record<string, string> }) {
  if (keys.length === 0) return null
  return (
    <div>
      <h4 className="text-[0.8125rem] font-bold">
        {title} <span className="font-mono font-normal tabular text-ink-3">{keys.length}</span>
      </h4>
      <ul className="mt-1 space-y-0.5 font-mono text-[0.8125rem]">
        {keys.map((k) => (
          <li key={k}>
            <KeyName k={k} sections={sections} />
          </li>
        ))}
      </ul>
    </div>
  )
}

// ImportResult is what an import did or would do. Each skipped key carries
// the reason it was left out.
export function ImportResult({ plan, sections }: { plan: ImportPlan; sections?: Record<string, string> }) {
  return (
    <div className="space-y-3 text-sm">
      <p className="text-ink-2">{plan.dryRun ? "Nothing is saved yet. This is what the import would do." : "Imported."}</p>
      <Keys title="Added" keys={plan.added} sections={sections} />
      <Keys title="Changed" keys={plan.changed} sections={sections} />
      <Keys title="Unchanged" keys={plan.unchanged} sections={sections} />
      {plan.skipped.length > 0 && (
        <div>
          <h4 className="text-[0.8125rem] font-bold">
            Skipped <span className="font-mono font-normal tabular text-ink-3">{plan.skipped.length}</span>
          </h4>
          <ul className="mt-1 space-y-1">
            {plan.skipped.map((k) => (
              <li key={k} className="grid gap-x-4 sm:grid-cols-[minmax(0,22rem)_minmax(0,1fr)]">
                <span className="break-all font-mono text-[0.8125rem]">
                  <KeyName k={k} sections={sections} />
                </span>
                <span className="text-[0.8125rem] text-ink-2">{skipReason(plan.skippedWhy?.[k])}</span>
              </li>
            ))}
          </ul>
        </div>
      )}
      {plan.restartPending.length > 0 && <p className="text-ink-2">{restartCount(plan.restartPending.length)}</p>}
    </div>
  )
}

// The Settings screen opens the import panel; a page header shows the button
// next to its own actions, so every action of the page sits on one row. Pages
// that do not hold configuration get no context and show no button.
export const ImportContext = createContext<{ open: () => void; isOpen: boolean } | null>(null)

export function ImportButton() {
  const c = useContext(ImportContext)
  if (!c) return null
  return (
    <Button variant="outline" size="sm" onClick={c.open} aria-expanded={c.isOpen} aria-controls="settings-import">
      Import YAML
    </Button>
  )
}

export function SettingsImport({ onApplied, onClose }: { onApplied: () => void; onClose: () => void }) {
  const schema = useJSON<Schema>("/api/config/schema", 0)
  const [text, setText] = useState("")
  const [plan, setPlan] = useState<ImportPlan | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  // An import that changes sign-in keys asks a local or environment admin for the password.
  const [askPassword, setAskPassword] = useState(false)
  const [password, setPassword] = useState("")
  const run = async (dry: boolean) => {
    setBusy(true)
    setError(null)
    try {
      const headers: Record<string, string> = { "Content-Type": "text/yaml", Accept: "application/json" }
      if (password) headers["X-Current-Password"] = password
      const r = await fetch(`/api/config/import?dry_run=${dry ? 1 : 0}`, { method: "POST", headers, body: text })
      const data = (await r.json().catch(() => ({}))) as ImportPlan & { error?: string }
      if (!r.ok) {
        const needPassword = wantsPassword(r.status, data.error)
        // The checked plan stays, so Apply can be pressed again with the password.
        if (!needPassword) setPlan(null)
        setError(data.error || `the import answered ${r.status}`)
        if (needPassword) setAskPassword(true)
      } else {
        setPlan(data)
        if (!dry) onApplied()
      }
    } catch {
      setError("Panopticon could not be reached")
    }
    setBusy(false)
  }
  const applied = plan !== null && !plan.dryRun
  return (
    <section id="settings-import" aria-label="Import YAML" className="mb-6 max-w-[60rem] border border-rule-strong bg-surface p-4">
      <h3 className="text-base font-bold">Import YAML</h3>
      <p className="mt-0.5 text-sm text-ink-2">Paste values in the shape of panopticon.yaml. The import applies to all settings, whatever page is open. Keys the file or the environment sets are skipped. A secret value is refused.</p>
      <textarea
        aria-label="YAML to import"
        value={text}
        spellCheck={false}
        onChange={(e) => {
          setText(e.target.value)
          setPlan(null)
        }}
        rows={8}
        autoFocus
        className="mt-3 w-full rounded-sm border border-rule-strong bg-surface p-2.5 font-mono text-[0.8125rem] hover:border-ink"
      />
      {error && (
        <p role="alert" className="mt-2 text-[0.8125rem] font-semibold text-blaze">
          {error}
        </p>
      )}
      {askPassword && (
        <div className="mt-3 max-w-[24rem]">
          <label htmlFor="import-password" className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
            Your current password
          </label>
          <Input id="import-password" type="password" mono={false} autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
        </div>
      )}
      {plan && (
        <div className="mt-3 border-t border-rule pt-3">
          <ImportResult plan={plan} sections={schema.data ? sectionTitles(schema.data.keys) : undefined} />
        </div>
      )}
      <div className="mt-3 flex flex-wrap gap-2">
        <Button size="sm" variant="outline" disabled={!text.trim() || busy} onClick={() => run(true)}>
          Check
        </Button>
        <Button size="sm" disabled={!plan || !plan.dryRun || busy || plan.added.length + plan.changed.length === 0} onClick={() => run(false)}>
          Apply
        </Button>
        <Button size="sm" variant="ghost" onClick={onClose}>
          {applied ? "Close" : "Cancel"}
        </Button>
      </div>
    </section>
  )
}
