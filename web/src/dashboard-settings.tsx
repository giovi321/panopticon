import { useCanWrite } from "@/lib/role"
import { useEffect, useRef, useState } from "react"
import { History, RotateCcw } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Dialog } from "@/components/ui/dialog"
import { Select } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { SignInAgain } from "@/components/sign-in-again"
import { useJSON } from "@/lib/data"
import { MAX_BOARD_CSS, checkCSS, resetDashboard, rollbackDashboard, saveDashboard, saveDashboardSettings, type Dashboard } from "@/lib/dashboard"
import { HOME_ID, pickPage, type DashboardPage } from "@/lib/dashboard-pages"
import { when } from "@/lib/about"
import { SOURCE_LABEL, type LayoutVersion, type VersionList } from "@/lib/mcp-activity"
import { cn } from "@/lib/utils"

const HM = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" })

// DashboardSection is Settings, Dashboard (#/settings/dashboard): advanced
// mode (decision 50), the dashboard-wide CSS and the reset to the default
// layout.
export function DashboardSection({ tick }: { tick: number }) {
  // A viewer reads the settings: switches disabled, no save, reset or roll back.
  const canWrite = useCanWrite()
  const [reload, setReload] = useState(0)
  const pages = useJSON<DashboardPage[]>("/api/dashboards", tick)
  const [pageId, setPageId] = useState<string | null>(null)
  const order = [...(pages.data ?? [])].sort((a, b) => a.position - b.position)
  const id = pickPage(pages.data, pageId).id
  const page = order.find((p) => p.id === id) ?? null
  const isHome = id === HOME_ID
  const board = useJSON<Dashboard>(`/api/dashboards/${encodeURIComponent(id ?? HOME_ID)}`, tick + reload * 1e6)
  const [advanced, setAdvanced] = useState<boolean | null>(null)
  const [css, setCSS] = useState<string | null>(null)
  const [status, setStatus] = useState<{ ok: boolean; text: string } | null>(null)
  const [confirmReset, setConfirmReset] = useState(false)
  const [busy, setBusy] = useState(false)
  const [rollTo, setRollTo] = useState<LayoutVersion | null>(null)

  // Every change of the effective page, picked or not (a deleted page, a page moved to the front), drops what was in progress for the old one.
  const prevId = useRef(id)
  useEffect(() => {
    if (prevId.current === id) return
    if (prevId.current !== null) {
      setCSS(null)
      setStatus(null)
      setConfirmReset(false)
      setRollTo(null)
    }
    prevId.current = id
  }, [id])

  useEffect(() => {
    if (!board.data) return
    setAdvanced((a) => a ?? board.data!.advanced)
    if (board.data.id === id) setCSS((c) => c ?? board.data!.layout.css)
  }, [board.data, id])

  const pick = (next: string) => setPageId(next)

  if (board.signedOut || pages.signedOut) return <SignInAgain />
  if (pages.error && !pages.data) {
    return (
      <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
        <p className="font-semibold text-blaze">Could not load the dashboard</p>
        <p className="mt-1 text-ink-2">{pages.error}.</p>
      </div>
    )
  }
  // The hooks keep the last answer while the next page loads: show it only for the selected page.
  const d = board.data?.id === id ? board.data : null
  const boardError = board.error && !d ? board.error : null
  const cssError = css === null ? null : checkCSS(css, MAX_BOARD_CSS)
  const saved = (text: string) => setStatus({ ok: true, text: `${text} at ${HM.format(new Date())}` })
  const failed = (e: unknown) => setStatus({ ok: false, text: (e as Error).message })

  const toggle = async (on: boolean) => {
    setAdvanced(on)
    try {
      await saveDashboardSettings({ advanced: on })
      saved(on ? "Advanced mode on" : "Advanced mode off")
    } catch (e) {
      setAdvanced(!on)
      failed(e)
    }
  }
  const saveCSS = async () => {
    if (!d || css === null || cssError) return
    setBusy(true)
    try {
      await saveDashboard(d.id, { ...d.layout, css })
      setReload((r) => r + 1)
      saved("Dashboard CSS saved")
    } catch (e) {
      failed(e)
    } finally {
      setBusy(false)
    }
  }
  const reset = async () => {
    if (!d) return
    setBusy(true)
    try {
      const fresh = await resetDashboard(d.id)
      setCSS(fresh.layout.css)
      setConfirmReset(false)
      setReload((r) => r + 1)
      saved("Dashboard reset")
    } catch (e) {
      failed(e)
    } finally {
      setBusy(false)
    }
  }

  const rollback = async () => {
    if (!d || !rollTo) return
    setBusy(true)
    try {
      const fresh = await rollbackDashboard(d.id, rollTo.n)
      setCSS(fresh.layout.css)
      const n = rollTo.n
      setRollTo(null)
      setReload((r) => r + 1)
      saved(`Rolled back to version ${n}`)
    } catch (e) {
      setRollTo(null)
      failed(e)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="max-w-3xl space-y-6">
      <div>
        <h2 className="text-xl font-bold tracking-[-0.01em]">Dashboard</h2>
        <p className={cn("mt-1 min-h-5 text-sm", status && !status.ok ? "font-semibold text-blaze" : "text-ink-2")} role="status">
          {status?.text ?? "The Status screen's cards are arranged there with Edit dashboard."}
        </p>
      </div>

      <section aria-labelledby="dash-adv-h" className="border border-rule-strong bg-surface">
        <div className="flex items-start justify-between gap-4 p-4">
          <div>
            <h3 id="dash-adv-h" className="font-bold">
              <label htmlFor="dash-advanced">Advanced mode</label>
            </h3>
            <p className="mt-1 text-sm text-ink-2">
              Adds an Advanced tab to each card's settings, for CSS that applies to that card only, and applies the CSS saved with the dashboard. Off
              keeps the saved CSS but does not apply it.
            </p>
          </div>
          <Switch id="dash-advanced" checked={!!advanced} disabled={advanced === null || !canWrite} onCheckedChange={toggle} />
        </div>
      </section>

      <div>
        <label htmlFor="dash-page" className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
          Page
        </label>
        <Select id="dash-page" className="max-w-xs" value={id ?? ""} disabled={busy || order.length === 0} onChange={(e) => pick(e.target.value)}>
          {order.length === 0 && <option value="">Home</option>}
          {order.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </Select>
        <p className="mt-1 text-[0.75rem] text-ink-3">The CSS, reset and layout history below belong to this page.</p>
      </div>

      {boardError && (
        <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
          <p className="font-semibold text-blaze">Could not load {page?.name ?? "the page"}</p>
          <p className="mt-1 text-ink-2">{boardError}.</p>
        </div>
      )}

      {advanced && !boardError && (
        <section className="border border-rule-strong bg-surface p-4">
          <label htmlFor="dash-css" className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
            Dashboard CSS
          </label>
          <textarea
            id="dash-css"
            value={css ?? ""}
            onChange={(e) => setCSS(e.target.value)}
            readOnly={!canWrite}
            spellCheck={false}
            rows={8}
            placeholder={":scope { --rule-strong: var(--ink-3); }\nh2 { letter-spacing: 0; }"}
            aria-invalid={cssError ? true : undefined}
            aria-describedby="dash-css-help"
            className="block w-full resize-y rounded-sm border border-rule-strong bg-surface p-2.5 font-mono text-[0.8125rem] leading-5 text-ink placeholder:text-ink-3 hover:border-ink aria-[invalid=true]:border-blaze"
          />
          <p id="dash-css-help" className={cn("mt-1 text-[0.8125rem]", cssError ? "font-semibold text-blaze" : "text-ink-3")}>
            {cssError ??
              `Applies to the ${page?.name ?? "Home"} page only and nothing outside it; :scope is the page. url() may point only at this server or a data:image. @import is refused.`}
          </p>
          {canWrite && (
          <div className="mt-3 flex gap-2">
            <Button type="button" size="sm" disabled={busy || !!cssError || css === d?.layout.css} onClick={saveCSS}>
              Save CSS
            </Button>
            <Button type="button" variant="outline" size="sm" disabled={busy || !css} onClick={() => setCSS("")}>
              Clear
            </Button>
          </div>
          )}
        </section>
      )}

      {canWrite && (
      <section aria-labelledby="dash-reset-h" className="border border-rule-strong bg-surface p-4">
        <h3 id="dash-reset-h" className="font-bold">
          Reset the dashboard
        </h3>
        <p className="mt-1 text-sm text-ink-2">
          {isHome ? (
            <>
              Puts back the default layout: Fleet on the left and Issues on the right, as the Status screen first shipped. Every card, its settings
              and all CSS are removed. {d?.isDefault && "The dashboard shows the default layout now."}
            </>
          ) : (
            <>
              Removes every card and the CSS of {page?.name ?? d?.name}. The page stays, empty. {d?.isDefault && "The page is empty now."}
            </>
          )}
        </p>
        <div className="mt-3 flex flex-wrap items-center gap-2">
          {!confirmReset ? (
            <Button type="button" variant="outline" size="sm" disabled={busy || !d || d.isDefault} onClick={() => setConfirmReset(true)}>
              <RotateCcw aria-hidden />
              {isHome ? "Reset dashboard" : "Reset page"}
            </Button>
          ) : (
            <>
              <Button type="button" size="sm" className="bg-blaze text-surface hover:bg-blaze/88" disabled={busy} onClick={reset} autoFocus>
                Reset and remove {d?.layout.cards.length ?? 0} cards
              </Button>
              <Button type="button" variant="outline" size="sm" onClick={() => setConfirmReset(false)}>
                {isHome ? "Keep the dashboard" : "Keep the page"}
              </Button>
            </>
          )}
        </div>
      </section>
      )}

      <VersionsSection key={id ?? HOME_ID} id={id ?? HOME_ID} stamp={tick + reload * 1e6} busy={busy} onRoll={canWrite ? setRollTo : undefined} />

      <Dialog
        open={rollTo !== null}
        onClose={() => setRollTo(null)}
        title={`Roll back to version ${rollTo?.n ?? ""}`}
        footer={
          <div className="flex justify-end gap-2">
            <Button type="button" variant="outline" size="sm" onClick={() => setRollTo(null)}>
              Keep the current layout
            </Button>
            <Button type="button" size="sm" disabled={busy} onClick={rollback} autoFocus>
              Roll back
            </Button>
          </div>
        }
      >
        <p className="p-4 text-sm text-ink-2">
          The dashboard gets the {rollTo?.cards} {rollTo?.cards === 1 ? "card" : "cards"} and the CSS that version #{rollTo?.n} had, saved by{" "}
          {rollTo?.actor} at {rollTo ? (when(rollTo.at, false) ?? rollTo.at) : ""}. The layout now is kept as a version too.
        </p>
      </Dialog>
    </div>
  )
}

// VersionsSection is keyed by page, so a page change never shows (or rolls
// back to) the versions of the page before.
function VersionsSection({ id, stamp, busy, onRoll }: { id: string; stamp: number; busy: boolean; onRoll?: (v: LayoutVersion) => void }) {
  const versions = useJSON<VersionList>(`/api/dashboards/${encodeURIComponent(id)}/versions`, stamp)
  return (
    <section aria-labelledby="dash-versions-h" className="border border-rule-strong bg-surface">
      <div className="p-4 pb-3">
        <h3 id="dash-versions-h" className="font-bold">
          Layout history
        </h3>
        <p className="mt-1 text-sm text-ink-2">
          Every save from the Status screen and every change by an MCP client is kept as a numbered version
          {versions.data ? `, the newest ${versions.data.keep}` : ""}. Rolling back applies an old layout again as a new version, so nothing is lost.
        </p>
      </div>
      {versions.error && !versions.data ? (
        <p role="alert" className="border-t border-rule p-4 text-sm text-blaze">
          Could not load the history: {versions.error}.
        </p>
      ) : !versions.data ? (
        <span aria-hidden className="skeleton m-4 h-24!" />
      ) : versions.data.versions.length === 0 ? (
        <p className="border-t border-rule p-4 text-sm text-ink-2">No version yet. The first save of the dashboard creates one.</p>
      ) : (
        <ul className="max-h-[28rem] overflow-y-auto border-t border-rule">
          {versions.data.versions.map((v, i) => (
            <li key={v.n} className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-rule px-4 py-2.5 last:border-b-0">
              <span className="w-10 font-mono text-[0.8125rem] font-semibold">#{v.n}</span>
              <span className="min-w-0 flex-1 text-sm">
                <span className="block truncate">
                  {v.actor} <span className="text-ink-3">via {SOURCE_LABEL[v.source] ?? v.source}</span>
                  {i === 0 && <span className="ml-2 text-[0.75rem] font-semibold text-ink-2">current</span>}
                </span>
                <span className="block truncate text-[0.75rem] text-ink-3">
                  {when(v.at, false) ?? v.at}, {v.cards} {v.cards === 1 ? "card" : "cards"}
                  {v.note ? `, ${v.note}` : ""}
                </span>
              </span>
              {onRoll && (
                <Button type="button" variant="outline" size="sm" disabled={busy || i === 0} onClick={() => onRoll(v)}>
                  <History aria-hidden />
                  Roll back
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
