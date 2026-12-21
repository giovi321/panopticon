import { useState } from "react"
import { ImportButton } from "@/settings-import"
import { Button } from "@/components/ui/button"
import { ConfirmPanel, useFocusBack } from "@/components/confirm-panel"
import { SignInAgain } from "@/components/sign-in-again"
import { ConfigSection } from "@/settings-config"
import { BackupBanner, SecretsKeyCard, useSecretsKey } from "@/secrets-key-card"
import { useJSON } from "@/lib/data"
import { bytes, when } from "@/lib/about"
import { formatDuration, parseGoDuration, sourceText, type ConfigValue } from "@/lib/config"
import type { SchemaKey } from "@/lib/config"

// Data and retention (#/settings/data): one row per store with its size, its
// oldest row, its retention and the last retention run, the actions that run
// the nightly steps now, and the keys of the page.

export type Store = {
  id: string
  label: string
  tables: string[]
  rows: number
  bytes: number
  oldest?: string
  retentionKey?: string
  lastRun?: string
  lastResult?: string
  retention?: ConfigValue
}

// retentionWord is a retention value in words: 0 keeps everything.
export function retentionWord(key: string, v: unknown): string {
  if (key.endsWith("_days")) return v === 0 ? "keep everything" : `${v} days`
  if (key === "storage.snapshot.keep") return v === 0 ? "none kept" : `${v} kept`
  if (typeof v === "string") {
    const s = parseGoDuration(v)
    return s === null ? v : s === 0 ? "keep everything" : formatDuration(s)
  }
  return String(v)
}

// rowsLabel names the count of a store: files for the snapshots, rows for tables.
export function rowsLabel(s: Store): string {
  return s.id === "snapshots" ? "Files" : "Rows"
}

// deletedText words what an apply deleted: rows, or files for the snapshots.
export function deletedText(s: Pick<Store, "id">, n: number): string {
  const unit = s.id === "snapshots" ? (n === 1 ? "file" : "files") : n === 1 ? "row" : "rows"
  return `${n.toLocaleString("en")} ${unit} deleted`
}

// targets are the stores "Apply retention to all stores" runs: those with a
// retention that deletes something.
export function targets(stores: Store[]): Store[] {
  return stores.filter((s) => s.retentionKey && !keepsAll(s))
}

// The Telegram buttons store has no retention key: its rows go 30 days after they expire.
export const TELEGRAM_BUTTONS_STORE = "telegram_actions"
export const TELEGRAM_BUTTONS_RETENTION = "30 days after expiry"

export const COMPACT_NOTE = "Locks the database while it runs: pages and writes wait until it ends. Needs free disk space about the size of the database."

// deleteQuestion is the confirmation of one store's retention: what goes, and
// how old it must be.
export function deleteQuestion(s: Store): string {
  const k = s.retentionKey ?? ""
  const v = s.retention?.value
  if (k === "storage.snapshot.keep") return `Delete ${s.label.toLowerCase()} beyond the newest ${String(v)}? This cannot be undone.`
  return `Delete ${s.label.toLowerCase()} older than ${retentionWord(k, v)}? This cannot be undone.`
}

// keepsAll says whether a store's retention deletes nothing.
export function keepsAll(s: Store): boolean {
  const v = s.retention?.value
  if (!s.retentionKey || v === undefined) return true
  return v === 0 || (typeof v === "string" && parseGoDuration(v) === 0)
}

type Outcome = { tone: "ok" | "error"; text: string }

async function act(url: string): Promise<{ ok: boolean; data: Record<string, unknown> }> {
  try {
    const r = await fetch(url, { method: "POST", headers: { Accept: "application/json" } })
    const data = (await r.json().catch(() => ({}))) as Record<string, unknown>
    return { ok: r.ok, data }
  } catch {
    return { ok: false, data: { error: "Panopticon could not be reached" } }
  }
}

export function StoreRow({ s, busy, confirming, onApply, onConfirm, onCancel, result }: { s: Store; busy: boolean; confirming: boolean; onApply: () => void; onConfirm: () => void; onCancel: () => void; result?: Outcome }) {
  const k = s.retentionKey
  const r = s.retention
  const apply = Boolean(k)
  const trigger = useFocusBack<HTMLButtonElement>(confirming)
  return (
    <li className="border-b border-rule px-4 py-3 last:border-b-0">
      <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
        <div className="min-w-0">
          <p className="text-[0.9375rem] font-semibold">{s.label}</p>
          <p className="mt-0.5 break-words font-mono text-[0.6875rem] text-ink-3">{(s.tables ?? []).join(", ")}</p>
        </div>
        {apply && (
          <div className="min-w-0 sm:text-right">
            {confirming ? (
              <ConfirmPanel label={`Confirm applying retention to ${s.label.toLowerCase()}`} confirm="Apply retention" disabled={busy} onConfirm={onApply} onCancel={onCancel} className="text-[0.8125rem]">
                <p>{deleteQuestion(s)}</p>
              </ConfirmPanel>
            ) : (
              <Button ref={trigger} size="sm" variant="outline" disabled={busy || keepsAll(s)} title={keepsAll(s) ? "Retention 0 keeps everything" : undefined} onClick={onConfirm}>
                Apply retention now
              </Button>
            )}
            {result && (
              <p role={result.tone === "error" ? "alert" : "status"} className={result.tone === "error" ? "mt-1 text-[0.8125rem] font-semibold text-blaze" : "mt-1 font-mono text-[0.8125rem] tabular text-ink-2"}>
                {result.text}
              </p>
            )}
          </div>
        )}
      </div>
      <dl className="mt-2 grid grid-cols-2 gap-x-6 gap-y-2 font-mono text-[0.8125rem] tabular sm:grid-cols-[6rem_6rem_10rem_minmax(0,1fr)]">
        <div>
          <dt className="font-sans text-[0.75rem] font-semibold text-ink-2">{rowsLabel(s)}</dt>
          <dd>{s.rows.toLocaleString("en")}</dd>
        </div>
        <div>
          <dt className="font-sans text-[0.75rem] font-semibold text-ink-2">Size</dt>
          <dd>{bytes(s.bytes)}</dd>
        </div>
        <div>
          <dt className="font-sans text-[0.75rem] font-semibold text-ink-2">Oldest</dt>
          <dd>{when(s.oldest, true) ?? <span className="text-ink-3">–</span>}</dd>
        </div>
        <div className="col-span-2 min-w-0 sm:col-span-1">
          <dt className="font-sans text-[0.75rem] font-semibold text-ink-2">Retention</dt>
          {k && r ? (
            <dd>
              {retentionWord(k, r.value)}
              <span className="block break-all text-[0.75rem] text-ink-3">{sourceText({ path: k } as SchemaKey, r)}</span>
            </dd>
          ) : (
            <dd className="font-sans text-ink-2">{s.id === TELEGRAM_BUTTONS_STORE ? TELEGRAM_BUTTONS_RETENTION : "No retention setting"}</dd>
          )}
        </div>
      </dl>
      <p className="mt-1.5 font-mono text-[0.75rem] text-ink-3 tabular">
        {s.lastRun ? `Last run ${when(s.lastRun, false) ?? s.lastRun}${s.lastResult ? `, ${s.lastResult}` : ""}` : "No run since the start"}
      </p>
    </li>
  )
}

export function DataRetentionSection({ tick }: { tick: number }) {
  const sk = useSecretsKey(tick)
  const [version, setVersion] = useState(0)
  const stores = useJSON<Store[]>("/api/data/stores", tick + version * 1000003)
  const [busy, setBusy] = useState<string | null>(null)
  const [confirm, setConfirm] = useState<string | null>(null)
  const [confirmCompact, setConfirmCompact] = useState(false)
  const [confirmAll, setConfirmAll] = useState(false)
  const [results, setResults] = useState<Record<string, Outcome>>({})
  const allTrigger = useFocusBack<HTMLButtonElement>(confirmAll)
  const compactTrigger = useFocusBack<HTMLButtonElement>(confirmCompact)
  const set = (id: string, o: Outcome) => setResults((r) => ({ ...r, [id]: o }))

  const apply = async (id: string) => {
    setBusy(id)
    setConfirm(null)
    const r = await act(`/api/data/stores/${encodeURIComponent(id)}/apply-retention`)
    set(id, r.ok ? { tone: "ok", text: deletedText({ id }, Number(r.data.deleted ?? 0)) } : { tone: "error", text: String(r.data.error ?? "failed") })
    setBusy(null)
    setVersion((v) => v + 1)
  }
  const applyAll = async () => {
    setBusy("all")
    setConfirmAll(false)
    let total = 0
    let failed = 0
    for (const s of targets(stores.data ?? [])) {
      const r = await act(`/api/data/stores/${encodeURIComponent(s.id)}/apply-retention`)
      if (r.ok) {
        const n = Number(r.data.deleted ?? 0)
        total += n
        set(s.id, { tone: "ok", text: deletedText(s, n) })
      } else {
        failed++
        set(s.id, { tone: "error", text: String(r.data.error ?? "failed") })
      }
    }
    set("all", failed ? { tone: "error", text: `${failed} ${failed === 1 ? "store" : "stores"} failed; ${total.toLocaleString("en")} deleted from the others` } : { tone: "ok", text: `${total.toLocaleString("en")} deleted in all` })
    setBusy(null)
    setVersion((v) => v + 1)
  }
  const compact = async () => {
    setBusy("compact")
    setConfirmCompact(false)
    const r = await act("/api/data/compact")
    const d = r.data as { before?: number; after?: number; error?: string }
    set("compact", r.ok ? { tone: "ok", text: `Compacted: ${bytes(d.before ?? 0)} to ${bytes(d.after ?? 0)}` } : { tone: "error", text: d.error ?? "failed" })
    setBusy(null)
    setVersion((v) => v + 1)
  }
  const snapshot = async () => {
    setBusy("snapshot")
    const r = await act("/api/data/snapshot")
    set("snapshot", r.ok ? { tone: "ok", text: `Snapshot taken: ${String(r.data.name)}` } : { tone: "error", text: String(r.data.error ?? "failed") })
    setBusy(null)
    setVersion((v) => v + 1)
  }

  return (
    <div className="min-w-0 max-w-[60rem] space-y-8">
      <BackupBanner state={sk.state} />
      <section aria-labelledby="data-stores-h">
        <div className="mb-4 flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
          <div className="min-w-0 flex-1 basis-[18rem]">
            <h2 id="data-stores-h" className="text-xl font-bold tracking-[-0.01em]">
              Data and retention
            </h2>
            <p className="mt-0.5 text-sm text-ink-2">What Panopticon keeps, how much space it takes, and for how long. A retention of 0 keeps everything.</p>
          </div>
          <ImportButton />
        </div>
        {stores.signedOut ? (
          <SignInAgain />
        ) : stores.error ? (
          <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
            <p className="font-semibold text-blaze">Could not load the stores</p>
            <p className="mt-1 text-ink-2">{stores.error}.</p>
          </div>
        ) : !stores.data ? (
          <span aria-hidden className="skeleton h-40!" />
        ) : (
          <>
            <div className="mb-3 flex flex-wrap items-center gap-x-4 gap-y-2">
              {confirmAll ? (
                <ConfirmPanel label="Confirm applying retention to all stores" confirm="Apply retention" disabled={busy !== null} onConfirm={applyAll} onCancel={() => setConfirmAll(false)} className="text-[0.8125rem]">
                  <p>Delete what the retention of each store allows? This cannot be undone.</p>
                  <ul className="mt-1 font-mono text-[0.75rem]">
                    {targets(stores.data).map((t) => (
                      <li key={t.id}>{deleteQuestion(t).replace(/\? This cannot be undone\.$/, "")}</li>
                    ))}
                  </ul>
                </ConfirmPanel>
              ) : (
                <Button ref={allTrigger} size="sm" variant="outline" disabled={busy !== null || targets(stores.data).length === 0} title={targets(stores.data).length === 0 ? "Every retention is 0: nothing to delete" : undefined} onClick={() => setConfirmAll(true)}>
                  Apply retention to all stores
                </Button>
              )}
              {results.all && (
                <p role={results.all.tone === "error" ? "alert" : "status"} className={results.all.tone === "error" ? "text-[0.8125rem] font-semibold text-blaze" : "font-mono text-[0.8125rem] tabular text-ink-2"}>
                  {results.all.text}
                </p>
              )}
            </div>
            <ul className="border border-rule-strong bg-surface">
              {stores.data.map((s) => (
                <StoreRow
                  key={s.id}
                  s={s}
                  busy={busy !== null}
                  confirming={confirm === s.id}
                  onConfirm={() => setConfirm(s.id)}
                  onCancel={() => setConfirm(null)}
                  onApply={() => apply(s.id)}
                  result={results[s.id]}
                />
              ))}
            </ul>
            <div className="mt-4 grid gap-4 sm:grid-cols-2">
              <div className="border border-rule-strong bg-surface p-4">
                <h3 className="text-base font-bold">Compact the database</h3>
                <p className="mt-0.5 text-[0.8125rem] text-ink-2">{COMPACT_NOTE}</p>
                {confirmCompact ? (
                  <ConfirmPanel label="Confirm compacting the database" confirm="Compact now" disabled={busy !== null} onConfirm={compact} onCancel={() => setConfirmCompact(false)}>
                    <p className="text-[0.8125rem]">Compact the database now? Pages and writes wait until it ends.</p>
                  </ConfirmPanel>
                ) : (
                  <Button ref={compactTrigger} className="mt-2" size="sm" variant="outline" disabled={busy !== null} onClick={() => setConfirmCompact(true)}>
                    Compact database
                  </Button>
                )}
                {results.compact && (
                  <p role={results.compact.tone === "error" ? "alert" : "status"} className={results.compact.tone === "error" ? "mt-2 text-[0.8125rem] font-semibold text-blaze" : "mt-2 font-mono text-[0.8125rem] tabular text-ink-2"}>
                    {results.compact.text}
                  </p>
                )}
              </div>
              <div className="border border-rule-strong bg-surface p-4">
                <h3 className="text-base font-bold">Snapshot</h3>
                <p className="mt-0.5 text-[0.8125rem] text-ink-2">Takes the nightly snapshot now. The oldest ones beyond the number to keep are removed.</p>
                <Button className="mt-2" size="sm" variant="outline" disabled={busy !== null} onClick={snapshot}>
                  Take snapshot now
                </Button>
                {results.snapshot && (
                  <p role={results.snapshot.tone === "error" ? "alert" : "status"} className={results.snapshot.tone === "error" ? "mt-2 text-[0.8125rem] font-semibold text-blaze" : "mt-2 break-all font-mono text-[0.8125rem] text-ink-2"}>
                    {results.snapshot.text}
                  </p>
                )}
              </div>
            </div>
          </>
        )}
      </section>
      <SecretsKeyCard sk={sk} />
      <ConfigSection section="data" title="Retention and snapshot settings" tick={tick} embedded />
    </div>
  )
}
