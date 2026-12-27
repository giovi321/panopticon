import { useEffect, useMemo, useState, useSyncExternalStore, type ReactNode } from "react"
import { MoreHorizontal, Plus, X } from "lucide-react"
import { CheckDetail, PauseForm, submitPause } from "@/check-detail"
import { CheckEditorPane, MapCheckView } from "@/check-editor"
import { RefusedChecks } from "@/check-refused"
import { BeatStrip } from "@/components/beat-strip"
import { SignInAgain } from "@/components/sign-in-again"
import { Button } from "@/components/ui/button"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { Input, Select } from "@/components/ui/input"
import { SignedOut, liveMonitor } from "@/lib/data"
import { useCanWrite } from "@/lib/role"
import {
  checkHref,
  checkRefFromHash,
  dayText,
  fetchChecks,
  filterChecks,
  resumeCheck,
  sortChecks,
  uptimeText,
  type CheckFilter,
  type CheckRow,
} from "@/lib/checks"
import { cn } from "@/lib/utils"

const POLL_MS = 10000

const FILTERS: [CheckFilter, string][] = [
  ["all", "All"],
  ["down", "Down"],
  ["up", "Up"],
  ["paused", "Paused"],
  ["explicit", "Explicit"],
  ["map", "Map"],
]

// The lozenge of each state; up is the plain one, paused the flat grey "off".
const LOZENGE: Record<CheckRow["state"], string> = { up: "up", down: "down", unknown: "unknown", paused: "off" }

// useChecks reads the list now and every 10 s while the tab is visible. As in
// useJSON, a fetch that does not reach the server keeps the rows on screen:
// the header says so.
// A new version reads the list at once.
function useChecks(version: number): { rows: CheckRow[] | null; error: string | null; signedOut: boolean } {
  const [state, setState] = useState<{ rows: CheckRow[] | null; error: string | null; signedOut: boolean }>({
    rows: null,
    error: null,
    signedOut: false,
  })
  useEffect(() => {
    let live = true
    let busy = false
    const load = () => {
      if (busy || document.visibilityState !== "visible") return
      busy = true
      fetchChecks(fetch)
        .then((rows) => {
          if (!live) return
          liveMonitor.fetched()
          setState({ rows, error: null, signedOut: false })
        })
        .catch((e: Error) => {
          if (!live) return
          if (e instanceof SignedOut) setState((s) => ({ ...s, signedOut: true }))
          else setState((s) => (e instanceof TypeError && s.rows ? s : { ...s, error: e.message }))
        })
        .finally(() => {
          busy = false
        })
    }
    load()
    const every = window.setInterval(load, POLL_MS)
    document.addEventListener("visibilitychange", load)
    return () => {
      live = false
      window.clearInterval(every)
      document.removeEventListener("visibilitychange", load)
    }
  }, [version])
  return state
}

type RowPause = {
  pausing: string | null // the ref whose pause form is open
  busy: boolean
  error: { ref: string; message: string } | null
}

// createRowPauseStore pauses and resumes from the list, with the calls of the
// detail. onChanged runs after each, also after an error: the server can hold
// the pause and still answer with one.
export function createRowPauseStore(f: typeof fetch, onChanged: () => void) {
  let state: RowPause = { pausing: null, busy: false, error: null }
  const listeners = new Set<() => void>()
  const set = (part: Partial<RowPause>) => {
    state = { ...state, ...part }
    listeners.forEach((l) => l())
  }
  async function act(ref: string, what: string, run: () => Promise<void>) {
    if (state.busy) return
    set({ busy: true, error: null })
    try {
      await run()
      set({ pausing: null })
    } catch (e) {
      set({ error: { ref, message: `${what}: ${e instanceof SignedOut ? "you are signed out" : (e as Error).message}` } })
    }
    set({ busy: false })
    onChanged()
  }
  return {
    get: () => state,
    subscribe: (l: () => void) => {
      listeners.add(l)
      return () => {
        listeners.delete(l)
      }
    },
    open: (ref: string) => set({ pausing: ref, error: null }),
    close: () => set({ pausing: null }),
    pause(until: string, note: string) {
      const ref = state.pausing
      return ref === null ? Promise.resolve() : act(ref, "Not paused", () => submitPause(f, ref, until, note))
    },
    resume: (ref: string) => act(ref, "Not resumed", () => resumeCheck(f, ref)),
  }
}

export function RowMenu({ r, busy, onPause, onResume }: { r: CheckRow; busy: boolean; onPause: () => void; onResume: () => void }) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        aria-label={`Actions for ${r.id} on ${r.nodeName}`}
        className="mr-1 mt-1 grid size-8 shrink-0 place-items-center rounded-sm text-ink-2 hover:bg-sunk hover:text-ink max-sm:size-11"
      >
        <MoreHorizontal className="size-4" aria-hidden />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {r.paused ? (
          <DropdownMenuItem disabled={busy} onSelect={onResume}>
            Resume
          </DropdownMenuItem>
        ) : (
          <DropdownMenuItem disabled={busy} onSelect={onPause}>
            Pause
          </DropdownMenuItem>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

const nodeFromHash = (hash: string) => new URLSearchParams(hash.split("?")[1] ?? "").get("node")

export function ChecksScreen() {
  const [version, setVersion] = useState(0)
  const { rows, error, signedOut } = useChecks(version)
  const [filter, setFilter] = useState<CheckFilter>("all")
  const [query, setQuery] = useState("")
  // #/checks?node=<id> keeps only that node's checks.
  const [node, setNode] = useState(() => nodeFromHash(location.hash))
  const [selected, setSelected] = useState(() => checkRefFromHash(location.hash))
  // The open editor: ref is null for a new check. stored marks a config row
  // that does not run, whatever check the map has under the same ref.
  const [editing, setEditing] = useState<{ ref: string | null; stored?: boolean } | null>(null)
  useEffect(() => {
    const on = () => {
      setEditing(null)
      setSelected(checkRefFromHash(location.hash))
      const next = nodeFromHash(location.hash)
      if (next !== null) setNode(next)
    }
    window.addEventListener("hashchange", on)
    return () => window.removeEventListener("hashchange", on)
  }, [])
  const close = () => setEditing(null)
  const saved = (ref: string) => {
    close()
    setVersion((v) => v + 1)
    const cut = ref.lastIndexOf("/")
    location.hash = checkHref({ node: ref.slice(0, cut), id: ref.slice(cut + 1) })
  }
  const deleted = () => {
    close()
    setSelected(null)
    setVersion((v) => v + 1)
    location.hash = "#/checks"
  }
  const fromMap = editing?.stored ? undefined : rows?.find((r) => r.ref === editing?.ref && r.origin === "map")
  return (
    <ChecksView
      notices={<RefusedChecks version={version} onEdit={(ref) => setEditing({ ref, stored: true })} onRemoved={() => setVersion((v) => v + 1)} />}
      editor={
        editing &&
        (fromMap ? <MapCheckView check={fromMap} onCancel={close} /> : <CheckEditorPane key={editing.ref ?? ""} refId={editing.ref} onSaved={saved} onCancel={close} onDeleted={deleted} />)
      }
      onEdit={() => setEditing({ ref: selected })}
      rows={rows}
      error={error}
      signedOut={signedOut}
      filter={filter}
      query={query}
      selected={selected}
      onFilter={setFilter}
      onQuery={setQuery}
      node={node}
      onClearNode={() => {
        setNode(null)
        if (nodeFromHash(location.hash) !== null) history.replaceState(null, "", location.hash.split("?")[0])
      }}
      onChanged={() => setVersion((v) => v + 1)}
      onNew={() => setEditing({ ref: null })}
    />
  )
}

export type ChecksViewProps = {
  rows: CheckRow[] | null
  error?: string | null
  signedOut?: boolean
  filter: CheckFilter
  query: string
  selected: string | null
  onFilter: (f: CheckFilter) => void
  onQuery: (q: string) => void
  onNew: () => void
  node?: string | null
  onClearNode?: () => void
  onChanged?: () => void
  // The editor takes the place of the detail while it is open.
  editor?: ReactNode
  onEdit?: () => void
  // Shown above the list, also when the list cannot be read.
  notices?: ReactNode
}

export function ChecksView({ rows, error, signedOut, filter, query, selected, onFilter, onQuery, onNew, node, onClearNode, onChanged, editor, onEdit, notices }: ChecksViewProps) {
  const canWrite = useCanWrite()
  const list = useMemo(() => filterChecks(sortChecks(rows ?? []), filter, query, node), [rows, filter, query, node])
  const down = (rows ?? []).filter((r) => r.state === "down").length
  const [rowPause] = useState(() => createRowPauseStore((input, init) => fetch(input, init), () => onChanged?.()))
  const paused = useSyncExternalStore(rowPause.subscribe, rowPause.get, rowPause.get)
  return (
    <>
      <h1 className="sr-only">Checks</h1>
      <main className="mx-auto max-w-[90rem] px-4 py-6 sm:px-6 lg:py-8">
        <div className="mb-3 flex flex-wrap items-center gap-x-4 gap-y-2">
          <h2 className="text-xl font-bold tracking-[-0.01em]">Checks</h2>
          {rows && rows.length > 0 && (
            <p className="text-sm text-ink-2" aria-live="polite">
              <span className="tabular font-semibold text-ink">{rows.length}</span> {rows.length === 1 ? "check" : "checks"},{" "}
              <span className="tabular font-semibold text-ink">{down}</span> down
            </p>
          )}
          {node && (
            <span className="inline-flex items-center gap-1 rounded-sm border border-rule-strong bg-surface py-0.5 pl-2 pr-0.5 text-[0.8125rem]">
              <span className="break-all">Node: {rows?.find((r) => r.node === node)?.nodeName ?? node}</span>
              <Button type="button" variant="ghost" size="icon" className="size-6" aria-label="Remove the node filter" onClick={onClearNode}>
                <X aria-hidden />
              </Button>
            </span>
          )}
          <div className="flex w-full flex-wrap items-center gap-2 sm:ml-auto sm:w-auto">
            <div className="min-w-0 flex-1 sm:w-56 sm:flex-none">
              <Input type="search" aria-label="Search checks" placeholder="Node, id or target" value={query} onChange={(e) => onQuery(e.target.value)} />
            </div>
            <div className="w-28">
              <Select aria-label="Filter checks" value={filter} onChange={(e) => onFilter(e.target.value as CheckFilter)}>
                {FILTERS.map(([v, label]) => (
                  <option key={v} value={v}>
                    {label}
                  </option>
                ))}
              </Select>
            </div>
            {canWrite && (
              <Button type="button" variant="outline" size="sm" onClick={onNew}>
                <Plus aria-hidden /> New check
              </Button>
            )}
          </div>
        </div>

        {!signedOut && notices}

        {signedOut ? (
          <SignInAgain />
        ) : error && !editor ? (
          <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
            <p className="font-semibold text-blaze">Could not load checks</p>
            <p className="mt-1 text-ink-2">{error}. This page retries every 10 s.</p>
          </div>
        ) : (
          <div className={cn("grid items-start gap-4", (selected || editor) && "lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]")}>
            <div className="min-w-0 border border-rule-strong bg-surface">
              {!rows ? (
                <div aria-busy="true" className="space-y-4 p-4">
                  <span className="skeleton w-48" />
                  <span className="skeleton w-64" />
                  <span className="skeleton w-40" />
                </div>
              ) : list.length === 0 ? (
                <div className="px-4 py-8">
                  <p className="font-semibold">{rows.length === 0 ? "No checks yet" : "No checks match"}</p>
                  <p className="mt-1 text-sm text-ink-2">
                    {rows.length === 0 ? "Probe checks from the settings and the map appear here" : "Change the search or the filter"}
                  </p>
                </div>
              ) : (
                <ul className="divide-y divide-rule">
                  {list.map((r) => (
                    <li key={r.ref}>
                      <div className="flex items-start">
                        <div className="min-w-0 flex-1">
                          <Row r={r} selected={r.ref === selected} />
                        </div>
                        {canWrite && <RowMenu r={r} busy={paused.busy} onPause={() => rowPause.open(r.ref)} onResume={() => rowPause.resume(r.ref)} />}
                      </div>
                      {paused.error?.ref === r.ref && (
                        <p role="alert" className="px-3 pb-2 text-sm font-semibold text-blaze">
                          {paused.error.message}
                        </p>
                      )}
                      {canWrite && paused.pausing === r.ref && !r.paused && (
                        <div className="px-3 pb-3">
                          <PauseForm id={`row-pause-${r.ref}`} node={r.node} busy={paused.busy} onPause={rowPause.pause} onCancel={rowPause.close} />
                        </div>
                      )}
                    </li>
                  ))}
                </ul>
              )}
            </div>
            {(selected || editor) && (
              <section aria-label={selected ? `Check ${selected}` : "New check"} className="order-first min-w-0 border border-rule-strong bg-surface p-4 lg:order-none">
                {editor || <CheckDetail key={selected} refId={selected!} onChanged={onChanged} onEdit={onEdit} />}
              </section>
            )}
          </div>
        )}
      </main>
    </>
  )
}

function Row({ r, selected }: { r: CheckRow; selected: boolean }) {
  const latency = r.state !== "paused" && r.last?.latencyMs !== undefined ? `${Math.round(r.last.latencyMs)} ms` : "-"
  return (
    <a href={checkHref(r)} aria-current={selected ? "true" : undefined} className={cn("block px-3 py-2 hover:bg-sunk", selected && "bg-sunk")}>
      <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span className="flex w-3 justify-center" title={r.state}>
          <span className="lozenge" data-state={LOZENGE[r.state]} aria-hidden />
          <span className="sr-only">{r.state}</span>
        </span>
        <span className="min-w-0 break-all font-mono text-[0.875rem] font-bold">{r.id}</span>
        <span className="min-w-0 break-all text-[0.8125rem] text-ink-2">{r.nodeName}</span>
        <span className="font-mono text-[0.75rem] text-ink-3">{r.type}</span>
        {r.expectFailure && <span className="border border-rule-strong px-1 text-[0.6875rem] text-ink-2">must not answer</span>}
        <span className="ml-auto md:hidden">
          <BeatStrip beats={r.beats} max={30} />
        </span>
        <span className="ml-auto hidden md:block">
          <BeatStrip beats={r.beats} max={60} />
        </span>
      </span>
      <span className="tabular mt-1 flex flex-wrap gap-x-4 pl-6 font-mono text-[0.75rem] text-ink-2">
        <span>{uptimeText(r.uptime["24h"])} 24h</span>
        <span>{uptimeText(r.uptime["30d"])} 30d</span>
        <span>
          <span className="sr-only">Last latency </span>
          {latency}
        </span>
        {r.state === "paused" && <span>{r.paused?.until ? `paused until ${dayText(r.paused.until)}` : "paused"}</span>}
      </span>
    </a>
  )
}
