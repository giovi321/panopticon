import { useEffect, useState, useSyncExternalStore, type FormEvent } from "react"
import { LatencyChart, UptimeBars } from "@/components/latency-chart"
import { SignInAgain } from "@/components/sign-in-again"
import { Button } from "@/components/ui/button"
import { Field, Input } from "@/components/ui/input"
import {
  RANGES,
  dayText,
  fetchChanges,
  fetchCheck,
  pauseCheck,
  resumeCheck,
  timeText,
  uptimeText,
  type CheckChange,
  type CheckDetail as Detail,
  type Range,
} from "@/lib/checks"
import { SignedOut, liveMonitor, useJSON } from "@/lib/data"
import { nodeIssues } from "@/lib/holds"
import { issueHref, span, type Issue } from "@/lib/issues"
import { rfc3339 } from "@/lib/maintenance"
import { useCanWrite } from "@/lib/role"
import { cn } from "@/lib/utils"

const POLL_MS = 10000
// The detail holds the newest 20 changes, a page of older ones at least 50
// when there is more.
const FIRST_PAGE = 20
const PAGE = 50

export type DetailState = {
  range: Range
  detail: Detail | null
  changes: CheckChange[] // newest first
  more: boolean
  error: string | null // of the last read
  actionError: string | null // of the last pause, resume or older page
  signedOut: boolean
  pausing: boolean // the pause form is open
  busy: boolean
}

const changeKey = (c: CheckChange) => `${c.t} ${c.state}`

function merge(a: CheckChange[], b: CheckChange[]): CheckChange[] {
  const all = new Map([...a, ...b].map((c) => [changeKey(c), c]))
  return [...all.values()].sort((x, y) => Date.parse(y.t) - Date.parse(x.t))
}

// createDetailStore holds what the pane of one check shows and does its
// requests with f. onChanged runs after a pause or a resume.
export function createDetailStore(f: typeof fetch, ref: string, onChanged: () => void = () => {}) {
  let state: DetailState = { range: "24h", detail: null, changes: [], more: false, error: null, actionError: null, signedOut: false, pausing: false, busy: false }
  const listeners = new Set<() => void>()
  const set = (part: Partial<DetailState>) => {
    state = { ...state, ...part }
    listeners.forEach((l) => l())
  }
  // Only the answer to the newest read counts: the range may have changed.
  let asked = 0
  let loading = false
  let paged = false

  async function load() {
    const mine = ++asked
    loading = true
    try {
      const detail = await fetchCheck(f, ref, state.range)
      if (mine !== asked) return
      liveMonitor.fetched()
      // A tab that was hidden for long can miss more than a page of changes:
      // start over, or the list would have a hole that no older page fills.
      const known = new Set(state.changes.map(changeKey))
      const hole = known.size > 0 && detail.changes.length >= FIRST_PAGE && !detail.changes.some((c) => known.has(changeKey(c)))
      if (hole) paged = false
      set({
        detail,
        changes: hole ? detail.changes : merge(state.changes, detail.changes),
        more: paged ? state.more : detail.changes.length >= FIRST_PAGE,
        error: null,
        signedOut: false,
      })
    } catch (e) {
      if (mine !== asked) return
      if (e instanceof SignedOut) set({ signedOut: true })
      else if (!(e instanceof TypeError && state.detail)) set({ error: (e as Error).message })
    } finally {
      if (mine === asked) loading = false
    }
  }

  // act runs a pause or a resume and reads the check again, also after an
  // error: the server can hold the pause and still answer with one.
  async function act(what: string, run: () => Promise<void>) {
    set({ busy: true, actionError: null })
    try {
      await run()
      set({ pausing: false })
    } catch (e) {
      if (e instanceof SignedOut) set({ signedOut: true })
      else set({ actionError: `${what}: ${(e as Error).message}` })
    }
    await load()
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
    load,
    // poll reads again unless a read is still on its way.
    poll: () => (loading ? Promise.resolve() : load()),
    setRange(range: Range) {
      set({ range })
      return load()
    },
    async older() {
      const oldest = state.changes.at(-1)
      if (!oldest || state.busy) return
      set({ busy: true, actionError: null })
      try {
        const page = await fetchChanges(f, ref, oldest.t)
        paged = true
        set({ changes: merge(state.changes, page), more: page.length >= PAGE })
      } catch (e) {
        if (e instanceof SignedOut) set({ signedOut: true })
        else set({ actionError: `Older changes not loaded: ${(e as Error).message}` })
      }
      set({ busy: false })
    },
    openPause: () => set({ pausing: true, actionError: null }),
    closePause: () => set({ pausing: false }),
    pause: (until: string, note: string) => act("Not paused", () => submitPause(f, ref, until, note)),
    resume: () => act("Not resumed", () => resumeCheck(f, ref)),
  }
}

// submitPause pauses a check with what the pause form holds: until is the value
// of a date and time input, "" for until resumed.
export function submitPause(f: typeof fetch, ref: string, until: string, note: string): Promise<void> {
  return pauseCheck(f, ref, { until: until === "" ? "" : rfc3339(new Date(until)), note: note.trim() })
}

// CheckDetail is the pane of the check "node/id". Give it the ref as its key.
export function CheckDetail({ refId, onChanged, onEdit = () => {} }: { refId: string; onChanged?: () => void; onEdit?: () => void }) {
  const canWrite = useCanWrite()
  const [store] = useState(() => createDetailStore((input, init) => fetch(input, init), refId, onChanged))
  const state = useSyncExternalStore(store.subscribe, store.get, store.get)
  const [tick, setTick] = useState(0)
  const issues = useJSON<Issue[]>("/api/issues", tick)
  useEffect(() => {
    store.load()
    const poll = () => {
      if (document.visibilityState !== "visible") return
      store.poll()
      setTick((t) => t + 1)
    }
    const every = window.setInterval(poll, POLL_MS)
    document.addEventListener("visibilitychange", poll)
    return () => {
      window.clearInterval(every)
      document.removeEventListener("visibilitychange", poll)
    }
  }, [store])
  return (
    <CheckDetailView
      refId={refId}
      state={state}
      canWrite={canWrite}
      issues={issues.data && state.detail ? nodeIssues(issues.data, state.detail.node) : null}
      issuesError={issues.data ? null : issues.error}
      onRange={(r) => store.setRange(r)}
      onOlder={() => store.older()}
      onPauseOpen={store.openPause}
      onPauseClose={store.closePause}
      onPause={(until, note) => store.pause(until, note)}
      onResume={() => store.resume()}
      onEdit={onEdit}
    />
  )
}

export type CheckDetailViewProps = {
  refId: string
  state: DetailState
  canWrite: boolean
  issues: Issue[] | null // the open issues of the node; null while loading
  issuesError?: string | null
  onRange: (r: Range) => void
  onOlder: () => void
  onPauseOpen: () => void
  onPauseClose: () => void
  onPause: (until: string, note: string) => void
  onResume: () => void
  onEdit: () => void
}

const sectionH = "mb-1.5 text-[0.75rem] font-semibold uppercase tracking-[0.04em] text-ink-2"
const link = "font-semibold underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink"

const STATE_WORD: Record<Detail["state"], string> = { up: "Up", down: "Down", unknown: "Unknown", paused: "Paused" }

// stateLine is "Up since Thu 24 Dec 10:02, 2 d", or the pause and its end.
function stateLine(d: Detail, newest: CheckChange | undefined): string {
  if (d.paused) {
    const until = d.paused.until ? timeText(d.paused.until) : "resumed"
    return [`Paused until ${until}`, d.paused.setBy && `by ${d.paused.setBy}`, d.paused.note].filter(Boolean).join(", ")
  }
  if (newest?.state !== d.state) return STATE_WORD[d.state]
  const secs = Math.round((Date.now() - Date.parse(newest.t)) / 1000)
  return `${STATE_WORD[d.state]} since ${timeText(newest.t)}${secs >= 60 ? `, ${span(secs)}` : ""}`
}

// The end of the range is the end of its last bucket.
function bounds(d: Detail): { from: string; to: string } {
  const [first, second] = d.buckets
  if (!first) return { from: "", to: "" }
  const width = second ? Date.parse(second.at) - Date.parse(first.at) : 0
  return { from: first.at, to: new Date(Date.parse(d.buckets[d.buckets.length - 1].at) + width).toISOString() }
}

export function CheckDetailView({
  refId,
  state,
  canWrite,
  issues,
  issuesError,
  onRange,
  onOlder,
  onPauseOpen,
  onPauseClose,
  onPause,
  onResume,
  onEdit,
}: CheckDetailViewProps) {
  const { detail: d, changes, range, busy } = state
  const close = (
    <a href="#/checks" className={cn("shrink-0 text-[0.8125rem]", link)}>
      Close
    </a>
  )
  if (!d)
    return (
      <div className="space-y-3">
        <div className="flex items-start gap-3">
          <h3 className="min-w-0 flex-1 break-words font-mono text-[0.9375rem] font-bold">{refId}</h3>
          {close}
        </div>
        {state.signedOut ? (
          <SignInAgain />
        ) : state.error ? (
          <p role="alert" className="text-sm font-semibold text-blaze">
            Could not load the check. {state.error}
          </p>
        ) : (
          <div aria-busy="true" className="space-y-3">
            <span className="skeleton w-48" />
            <span className="skeleton w-64" />
          </div>
        )}
      </div>
    )
  return (
    <div className="space-y-4">
      {state.signedOut && <SignInAgain />}
      <header className="space-y-1">
        <div className="flex items-start gap-3">
          <h3 className="min-w-0 flex-1 break-words font-mono text-[0.9375rem] font-bold">
            {d.id} on {d.nodeName}
          </h3>
          {close}
        </div>
        <p className="break-all font-mono text-[0.8125rem] text-ink-2">{d.target}</p>
        <p role="status" className="text-sm font-semibold">
          {stateLine(d, changes[0])}
        </p>
        {d.rule === "none" ? (
          <p className="text-sm text-ink-2">
            No rule pages for this check
            {canWrite && (
              <>
                {". "}
                <a href={`#/rules?new=1&key=probe/${encodeURIComponent(d.id)}/up`} className={link}>
                  Add a rule
                </a>
              </>
            )}
          </p>
        ) : (
          <p className="text-sm text-ink-2">Pages through: rule "{d.ruleName}"</p>
        )}
        {canWrite && (
          <div className="flex flex-wrap gap-2 pt-1">
            {d.paused ? (
              <Button type="button" variant="outline" size="sm" disabled={busy} onClick={onResume}>
                Resume
              </Button>
            ) : (
              <Button type="button" variant="outline" size="sm" disabled={busy || state.pausing} onClick={onPauseOpen}>
                Pause
              </Button>
            )}
            <Button type="button" variant="outline" size="sm" onClick={onEdit}>
              {d.origin === "config" ? "Edit" : "Check settings"}
            </Button>
          </div>
        )}
      </header>

      {state.actionError && (
        <p role="alert" className="border border-blaze bg-blaze-wash p-3 text-sm font-semibold text-blaze">
          {state.actionError}
        </p>
      )}
      {canWrite && state.pausing && !d.paused && <PauseForm node={d.node} busy={busy} onPause={onPause} onCancel={onPauseClose} />}
      {state.error && (
        <p role="alert" className="text-sm font-semibold text-blaze">
          Could not refresh. {state.error}
        </p>
      )}

      <dl className="flex flex-wrap gap-x-6 gap-y-1 border-y border-rule py-2">
        {(["24h", "30d", "1y"] as const).map((k) => (
          <div key={k}>
            <dt className="text-[0.75rem] text-ink-3">Uptime {k}</dt>
            <dd className="tabular font-mono text-sm font-bold">{uptimeText(d.uptime[k])}</dd>
          </div>
        ))}
      </dl>

      <div role="group" aria-label="Range" className="flex gap-1">
        {RANGES.map((r) => (
          <Button key={r} type="button" variant={r === range ? "default" : "outline"} size="sm" aria-pressed={r === range} onClick={() => onRange(r)}>
            {r}
          </Button>
        ))}
      </div>

      <div className={cn("space-y-4", d.range !== range && "opacity-50")}>
        <div>
          <h4 className={sectionH}>Response time</h4>
          <LatencyChart buckets={d.buckets} {...bounds(d)} />
        </div>
        <div>
          <h4 className={sectionH}>Uptime</h4>
          <UptimeBars buckets={d.buckets} />
          {d.buckets.length > 0 && (
            <p className="mt-1 flex justify-between text-[0.6875rem] text-ink-3">
              <span>{dayText(d.buckets[0].at)}</span>
              <span>{dayText(d.buckets[d.buckets.length - 1].at)}</span>
            </p>
          )}
        </div>
      </div>

      <div>
        <h4 className={sectionH}>State changes</h4>
        {changes.length === 0 ? (
          <p className="text-[0.8125rem] text-ink-3">No state changes yet</p>
        ) : (
          <ul className="divide-y divide-rule border-y border-rule">
            {changes.map((c) => (
              <li key={changeKey(c)} className="flex flex-wrap gap-x-3 py-1 font-mono text-[0.75rem]">
                <span className="tabular text-ink-2">{timeText(c.t)}</span>
                <span className={cn("min-w-0 break-all", c.state === "down" && "font-bold text-blaze")}>{c.err ? `${c.state}: ${c.err}` : c.state}</span>
              </li>
            ))}
          </ul>
        )}
        {state.more && (
          <Button type="button" variant="link" size="sm" className="px-0" disabled={busy} onClick={onOlder}>
            Show older
          </Button>
        )}
      </div>

      <div>
        <h4 className={sectionH}>Open issues on {d.nodeName}</h4>
        {issuesError ? (
          <p className="text-[0.8125rem] text-blaze">Could not load issues. {issuesError}</p>
        ) : !issues ? (
          <span className="skeleton w-40" />
        ) : issues.length === 0 ? (
          <p className="text-[0.8125rem] text-ink-3">No open issues</p>
        ) : (
          <ul className="space-y-1">
            {issues.map((p) => (
              <li key={p.id} className="text-[0.8125rem]">
                <a href={issueHref(p.ref)} className={link}>
                  <span className="font-mono">{p.ref}</span> {p.title}
                </a>
              </li>
            ))}
          </ul>
        )}
      </div>
    </div>
  )
}

// PauseForm asks for the end of a pause and a note.
export function PauseForm({ node, busy, onPause, onCancel, id = "pause" }: { id?: string; node: string; busy: boolean; onPause: (until: string, note: string) => void; onCancel: () => void }) {
  const [until, setUntil] = useState("")
  const [note, setNote] = useState("")
  const submit = (e: FormEvent) => {
    e.preventDefault()
    onPause(until, note)
  }
  return (
    <form onSubmit={submit} aria-label="Pause this check" className="space-y-3 border border-rule-strong p-3">
      <Field id={`${id}-until`} label="Until" hint="Empty: until you resume it">
        {(a) => <Input {...a} type="datetime-local" value={until} onChange={(e) => setUntil(e.target.value)} />}
      </Field>
      <Field id={`${id}-note`} label="Note (optional)">
        {(a) => <Input {...a} mono={false} maxLength={500} value={note} onChange={(e) => setNote(e.target.value)} />}
      </Field>
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" size="sm" disabled={busy}>
          Pause check
        </Button>
        <Button type="button" variant="ghost" size="sm" onClick={onCancel}>
          Cancel
        </Button>
        <a href={`#/map/node/${encodeURIComponent(node)}`} className={cn("ml-auto text-[0.8125rem]", link)}>
          Hold the node instead
        </a>
      </div>
    </form>
  )
}
