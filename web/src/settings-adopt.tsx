import { useState } from "react"
import { Button } from "@/components/ui/button"
import { CopyButton } from "@/components/copy-button"
import { useJSON } from "@/lib/data"
import type { ConfigDoc, Schema } from "@/lib/config"
import { fileSettings } from "@/lib/settings-adopt"

type AdoptPlan = { added: string[]; changed: string[]; unchanged: string[]; skipped: string[]; skippedWhy: Record<string, string> }

// FileSettingsNotice: settings the config file sets cannot be changed here.
// "Copy to the database" stores a copy of each (POST /api/config/adopt); the
// copies take over once the lines are deleted from the file, so nothing in
// use changes in between.
export function FileSettingsNotice({ tick }: { tick: number }) {
  const [version, setVersion] = useState(0)
  const doc = useJSON<ConfigDoc>("/api/config", tick + version)
  const schema = useJSON<Schema>("/api/config/schema", 0)
  const [busy, setBusy] = useState(false)
  const [done, setDone] = useState<AdoptPlan | null>(null)
  const [error, setError] = useState<string | null>(null)
  if (!doc.data || !schema.data) return null
  const { total: n, copied } = fileSettings(doc.data, schema.data.keys)
  if (n === 0 && !done) return null
  const adopt = async () => {
    setBusy(true)
    setError(null)
    try {
      const r = await fetch("/api/config/adopt", { method: "POST", headers: { Accept: "application/json" } })
      const data = (await r.json().catch(() => ({}))) as AdoptPlan & { error?: string }
      if (!r.ok) setError(data.error || `the copy answered ${r.status}`)
      else {
        setDone(data)
        setVersion((v) => v + 1)
      }
    } catch {
      setError("Panopticon could not be reached")
    }
    setBusy(false)
  }
  if (done) {
    const copied = [...done.added, ...done.changed, ...done.unchanged]
    const kept = done.skipped.filter((k) => done.skippedWhy[k] !== "bootstrap" && !done.skippedWhy[k]?.startsWith("config-file setting"))
    return (
      <section role="status" aria-label="Settings copied" className="mb-6 max-w-[60rem] border border-rule-strong bg-surface p-4 text-sm">
        <h3 className="text-base font-bold">Copied to the database</h3>
        <p className="mt-0.5 text-ink-2">
          {copied.length} {copied.length === 1 ? "setting is" : "settings are"} stored. They take over once you delete their lines from panopticon.yaml and restart; until then the file still applies.
        </p>
        {copied.length > 0 && (
          <div className="mt-3 flex flex-wrap items-start gap-3">
            <ul className="max-h-40 min-w-0 flex-1 overflow-y-auto font-mono text-[0.8125rem]">
              {copied.map((k) => (
                <li key={k}>{k}</li>
              ))}
            </ul>
            <CopyButton text={copied.join("\n")} label="Copy the list" />
          </div>
        )}
        {kept.length > 0 && (
          <div className="mt-3 border-t border-rule pt-3">
            <p className="font-semibold">Left in the file</p>
            <ul className="mt-1 space-y-1">
              {kept.map((k) => (
                <li key={k} className="grid gap-x-4 sm:grid-cols-[minmax(0,16rem)_minmax(0,1fr)]">
                  <span className="break-all font-mono text-[0.8125rem]">{k}</span>
                  <span className="text-[0.8125rem] text-ink-2">{done.skippedWhy[k]}</span>
                </li>
              ))}
            </ul>
          </div>
        )}
        <Button className="mt-3" size="sm" variant="ghost" onClick={() => setDone(null)}>
          Close
        </Button>
      </section>
    )
  }
  return (
    <section aria-label="Settings from the config file" className="mb-6 flex max-w-[60rem] flex-wrap items-center gap-x-6 gap-y-3 border border-rule-strong bg-surface px-4 py-3 text-sm">
      <p className="min-w-0 flex-1 basis-[24rem] text-ink-2">
        <span className="font-mono font-semibold tabular text-ink">{n}</span> {n === 1 ? "setting comes" : "settings come"} from panopticon.yaml and cannot be changed here.{" "}
        {copied === n
          ? "Each has a stored copy: delete their lines from the file and restart to edit them on these pages."
          : copied > 0
            ? `${copied} already have a stored copy. Copy the rest, then delete the lines from the file to edit them on these pages.`
            : "Copy them to the database, then delete their lines from the file to edit them on these pages."}
      </p>
      {copied < n && (
        <Button size="sm" variant="outline" disabled={busy} onClick={adopt}>
          {busy ? "Copying" : "Copy to the database"}
        </Button>
      )}
      {error && (
        <p role="alert" className="basis-full text-[0.8125rem] font-semibold text-blaze">
          {error}
        </p>
      )}
    </section>
  )
}
