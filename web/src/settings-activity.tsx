import { useState } from "react"
import { Button } from "@/components/ui/button"
import { SignInAgain } from "@/components/sign-in-again"
import { useJSON } from "@/lib/data"
import { changeText, stamp, type AuditRow } from "@/lib/config"

// Settings activity (#/settings/settings-activity): what was changed in the
// settings, newest first, with who changed it and how. A secret shows as set,
// replaced or cleared, never as a value.

const PAGE = 100

export function AuditList({ rows }: { rows: AuditRow[] }) {
  if (rows.length === 0) return <p className="border border-rule-strong bg-surface p-4 text-sm text-ink-2">No setting has been changed yet.</p>
  return (
    <ul className="border border-rule-strong bg-surface">
      {rows.map((r) => (
        <li key={r.id} className="grid gap-x-4 gap-y-1 border-b border-rule px-4 py-3 last:border-b-0 sm:grid-cols-[9.5rem_minmax(0,1fr)_minmax(0,1.2fr)]">
          <div className="min-w-0 font-mono text-[0.75rem] leading-5 text-ink-3 tabular">
            <time dateTime={r.at}>{stamp(r.at)}</time>
            <p>
              {r.actor || "unknown"}, {r.via}
            </p>
          </div>
          <p className="min-w-0 break-all font-mono text-[0.8125rem] font-semibold">{r.key}</p>
          <div className="min-w-0">
            <p className="break-words font-mono text-[0.8125rem] tabular">{changeText(r)}</p>
            {r.note && <p className="mt-0.5 text-[0.75rem] text-ink-3">{r.note}</p>}
          </div>
        </li>
      ))}
    </ul>
  )
}

export function SettingsActivitySection({ tick }: { tick: number }) {
  const first = useJSON<AuditRow[]>(`/api/config/audit?limit=${PAGE}`, tick)
  const [older, setOlder] = useState<AuditRow[]>([])
  const [more, setMore] = useState(true)
  const [busy, setBusy] = useState(false)
  const rows = first.data ? [...first.data, ...older] : null
  const loadOlder = async () => {
    if (!rows || rows.length === 0) return
    setBusy(true)
    try {
      const r = await fetch(`/api/config/audit?limit=${PAGE}&before=${rows[rows.length - 1].id}`, { headers: { Accept: "application/json" } })
      const page = r.ok ? ((await r.json()) as AuditRow[]) : []
      setOlder((o) => [...o, ...page])
      if (page.length < PAGE) setMore(false)
    } finally {
      setBusy(false)
    }
  }
  return (
    <section aria-labelledby="settings-activity-h" className="min-w-0 max-w-[60rem]">
      <div className="mb-4">
        <h2 id="settings-activity-h" className="text-xl font-bold tracking-[-0.01em]">
          Settings activity
        </h2>
        <p className="mt-0.5 text-sm text-ink-2">What was changed in the settings, by the screen, the API or an import. Secret values are never recorded.</p>
      </div>
      {first.signedOut ? (
        <SignInAgain />
      ) : first.error ? (
        <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
          <p className="font-semibold text-blaze">Could not load the activity</p>
          <p className="mt-1 text-ink-2">{first.error}.</p>
        </div>
      ) : !rows ? (
        <span aria-hidden className="skeleton h-40!" />
      ) : (
        <>
          <AuditList rows={rows} />
          {more && first.data && first.data.length >= PAGE && (
            <div className="mt-3">
              <Button variant="outline" size="sm" disabled={busy} onClick={loadOlder}>
                Show older
              </Button>
            </div>
          )}
        </>
      )}
    </section>
  )
}
