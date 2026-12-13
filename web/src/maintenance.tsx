import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { Plus, X } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Field, Input, Select } from "@/components/ui/input"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { Picker } from "@/components/picker"
import { SignInAgain } from "@/components/sign-in-again"
import { useJSON } from "@/lib/data"
import { clock } from "@/lib/issues"
import { useCanWrite } from "@/lib/role"
import { ReadOnlyNote, ReadOnlyProvider, useReadOnly } from "@/components/read-only"
import { cn } from "@/lib/utils"
import {
  PRESETS,
  between,
  classify,
  end,
  endedEarly,
  fieldOfError,
  fromLocalInput,
  group,
  parseScope,
  presetEnd,
  rfc3339,
  scopeNodes,
  scopeString,
  toLocalInput,
  tomorrowAt,
  type MaintWindow,
  type Scope,
  type ScopeNode,
  type ScopeType,
  type WindowState,
} from "@/lib/maintenance"

type Result = { ok: boolean; status: number; body: unknown }

async function call(method: string, url: string, body?: unknown): Promise<Result> {
  try {
    const r = await fetch(url, {
      method,
      headers: body === undefined ? { Accept: "application/json" } : { Accept: "application/json", "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    const text = await r.text()
    let parsed: unknown = text
    try {
      parsed = text ? JSON.parse(text) : null
    } catch {
      /* plain text body, such as "maintenance windows are off" */
    }
    return { ok: r.ok, status: r.status, body: parsed }
  } catch {
    return { ok: false, status: 0, body: "Panopticon did not answer. Check the connection and try again" }
  }
}

function errorText(res: Result): string {
  const b = res.body
  if (b && typeof b === "object" && "error" in b && typeof (b as { error: unknown }).error === "string")
    return (b as { error: string }).error
      .replace(/^(invalid|conflict|not found)[:\n]\s*/, "")
      .replace("to end a window now, DELETE it", "to stop a window now, use End now")
  if (res.status === 401) return "Your session has ended. Sign in again"
  return typeof b === "string" && b ? b.trim() : `The server answered ${res.status}`
}

// useNow re-renders every 15 s so "ends in" and the grouping follow the
// clock, and takes a fresh reading whenever fresh data arrives, so a window
// created a moment ago is not classified with a clock older than its start.
function useNow(fresh: unknown, ms = 15000): Date {
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    setNow(new Date())
    const t = window.setInterval(() => setNow(new Date()), ms)
    return () => window.clearInterval(t)
  }, [ms, fresh])
  return now
}

function openFromHash(): number | "new" | null {
  const m = /^#\/maintenance\/(new|\d+)\/?$/.exec(location.hash)
  return m ? (m[1] === "new" ? "new" : Number(m[1])) : null
}

const SCOPE_WORD: Record<ScopeType, string> = { all: "Every node", node: "Node", kind: "Kind", tag: "Tag" }

// ScopeText: the selector as the reader would say it; the value in Mono.
function ScopeText({ scope }: { scope: string }) {
  const sc = parseScope(scope)
  if (sc.type === "all") return sc.value ? <span className="font-mono">{sc.value}</span> : <span>Every node</span>
  return (
    <>
      {sc.type !== "node" && <span className="text-ink-2">{sc.type} </span>}
      <span className="font-mono">{sc.value}</span>
    </>
  )
}

function sourceWords(w: MaintWindow): string {
  if (w.source === "switch") return "Home Assistant switch"
  if (w.source === "agent") return "host agent"
  return ""
}

type Notice = { kind: "ok" | "error"; text: string } | null

const sectionH = "mb-2 text-[0.75rem] font-semibold uppercase tracking-[0.04em] text-ink-2"

export function MaintenanceScreen({ tick }: { tick: number }) {
  const canWrite = useCanWrite()
  const [local, setLocal] = useState(0)
  const refresh = useCallback(() => setLocal((n) => n + 1), [])
  const windows = useJSON<MaintWindow[]>("/api/maintenance", tick + local)
  const nodes = useJSON<ScopeNode[]>("/api/nodes", tick)
  const hosts = useJSON<{ id?: string; name: string }[]>("/api/hosts", tick)
  const now = useNow(windows.data)
  const [open, setOpenState] = useState<number | "new" | null>(openFromHash)
  // The open panel lives in the hash (#/maintenance/new, #/maintenance/<id>)
  // so it survives a reload and can be linked.
  const setOpen = useCallback((o: number | "new" | null) => {
    setOpenState(o)
    history.replaceState(null, "", o === null ? "#/maintenance" : `#/maintenance/${o}`)
  }, [])
  useEffect(() => {
    const on = () => setOpenState(openFromHash())
    window.addEventListener("hashchange", on)
    return () => window.removeEventListener("hashchange", on)
  }, [])
  const [notice, setNotice] = useState<Notice>(null)
  const [confirming, setConfirming] = useState<number | null>(null)
  const [busy, setBusy] = useState<number | null>(null)

  const list = useMemo(() => (Array.isArray(windows.data) ? windows.data : []), [windows.data])
  const g = useMemo(() => group(list, now), [list, now])
  const current = typeof open === "number" ? (list.find((w) => w.id === open) ?? null) : null

  // Nodes the scope picker offers: the map's nodes, plus hosts that only
  // the host list knows (demo data has no map).
  const known = useMemo(() => {
    const out = new Map<string, ScopeNode>()
    for (const n of Array.isArray(nodes.data) ? nodes.data : []) out.set(n.id, n)
    for (const h of Array.isArray(hosts.data) ? hosts.data : []) {
      const id = h.id ?? h.name.toLowerCase()
      if (!out.has(id)) out.set(id, { id, name: h.name, kind: "host", tags: [] })
    }
    return [...out.values()].sort((a, b) => a.id.localeCompare(b.id))
  }, [nodes.data, hosts.data])

  async function endWindow(w: MaintWindow) {
    const state = classify(w, new Date())
    setBusy(w.id)
    const res = await call("DELETE", `/api/maintenance/${w.id}`)
    setBusy(null)
    setConfirming(null)
    if (res.ok)
      setNotice({
        kind: "ok",
        text:
          state === "scheduled"
            ? `Window ${w.id} dropped before it started; no notice goes out.`
            : `Window ${w.id} ended. Paging resumes for ${scopeLabel(w.scope)}; the summary goes to the paging channels.`,
      })
    else setNotice({ kind: "error", text: `Window ${w.id} was not ended: ${errorText(res)}` })
    refresh()
  }

  const nActive = g.active.length
  const nScheduled = g.scheduled.length

  return (
    <main className="mx-auto max-w-[90rem] px-4 py-6 sm:px-6 lg:py-8">
      <h1 className="sr-only">Maintenance</h1>
      <div className={cn("grid gap-x-8 gap-y-6", open !== null && "lg:grid-cols-[minmax(0,1.45fr)_minmax(0,1fr)]")}>
        <section aria-labelledby="maint-h" className={cn("min-w-0", open !== null && "lg:col-start-1 lg:row-start-1")}>
          <div className="mb-1 flex flex-wrap items-baseline gap-x-4 gap-y-2">
            <h2 id="maint-h" className="text-xl font-bold tracking-[-0.01em]">
              Maintenance
            </h2>
            {windows.data && (
              <p className="text-sm text-ink-2">
                <span className="tabular font-semibold text-ink">{nActive}</span> active,{" "}
                <span className="tabular font-semibold text-ink">{nScheduled}</span> scheduled
              </p>
            )}
            {canWrite && (
              <Button
                variant="outline"
                size="sm"
                className="ml-auto"
                onClick={() => {
                  setNotice(null)
                  setOpen("new")
                }}
              >
                <Plus aria-hidden /> New window
              </Button>
            )}
          </div>
          <p className="mb-4 max-w-[68ch] text-[0.8125rem] text-ink-2">
            Inside a window issues are still recorded, but paging for nodes in its scope is held. Each paging channel gets a notice when the window starts and a summary when it ends.
          </p>

          <p
            role={notice?.kind === "error" ? "alert" : "status"}
            className={cn("mb-3 text-sm", notice ? (notice.kind === "error" ? "font-semibold text-blaze" : "text-ink-2") : "sr-only")}
          >
            {notice?.text}
          </p>

          {windows.signedOut ? (
            <SignInAgain />
          ) : windows.error ? (
            <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
              <p className="font-semibold text-blaze">Could not load maintenance windows</p>
              <p className="mt-1 text-ink-2">
                {windows.error}. A 503 means maintenance windows are off because Panopticon runs without a database; this page retries every 30 s.
              </p>
            </div>
          ) : !windows.data ? (
            <div aria-hidden className="space-y-2">
              <span className="skeleton w-24" />
              <span className="skeleton h-12!" />
              <span className="skeleton h-12!" />
            </div>
          ) : (
            <div className="space-y-6">
              {nActive + nScheduled === 0 && (
                <div className="border border-rule-strong bg-surface p-4">
                  <p className="flex items-center gap-2.5 font-semibold">
                    <span className="barrier" data-state="ended" aria-hidden />
                    No window is open or scheduled
                  </p>
                  <p className="mt-1 text-sm text-ink-2">Paging goes out as normal. Open a window before planned work so a reboot does not page you.</p>
                </div>
              )}
              {list.length > 0 && (
                <div className="border border-rule-strong bg-surface">
                  <Table>
                    <TableHeader>
                      <TableRow className="hover:bg-transparent">
                        <TableHead>Scope and reason</TableHead>
                        <TableHead className="hidden md:table-cell">From</TableHead>
                        <TableHead className="hidden sm:table-cell">Until</TableHead>
                        <TableHead className="hidden lg:table-cell">Created by</TableHead>
                        <TableHead className="text-right">
                          <span className="sr-only">Actions</span>
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    {(
                      [
                        ["active", "Active now", g.active],
                        ["scheduled", "Scheduled", g.scheduled],
                        ["ended", "Ended in the last 7 days", g.ended],
                      ] as [WindowState, string, MaintWindow[]][]
                    ).map(([state, title, ws]) =>
                      ws.length === 0 ? null : (
                        <TableBody key={state} aria-label={title}>
                          <TableRow className="border-t border-rule-strong bg-ground hover:bg-ground">
                            <TableCell colSpan={5} className="py-1.5 pl-3">
                              <span className="text-[0.75rem] font-semibold uppercase tracking-[0.04em] text-ink-2">{title}</span>
                            </TableCell>
                          </TableRow>
                          {ws.map((w) => (
                            <WindowRow
                              key={w.id}
                              w={w}
                              state={state}
                              now={now}
                              selected={open === w.id}
                              confirming={confirming === w.id}
                              busy={busy === w.id}
                              canWrite={canWrite}
                              onOpen={() => {
                                setNotice(null)
                                setOpen(w.id)
                              }}
                              onEnd={() => setConfirming(w.id)}
                              onConfirm={() => endWindow(w)}
                              onKeep={() => setConfirming(null)}
                            />
                          ))}
                        </TableBody>
                      ),
                    )}
                  </Table>
                </div>
              )}
              {g.ended.length === 0 && (
                <p className="text-[0.8125rem] text-ink-3">No window ended in the last 7 days.</p>
              )}
            </div>
          )}
        </section>

        {open === "new" && canWrite && (
          <Editor
            key="new"
            win={null}
            now={now}
            nodes={known}
            onClose={() => setOpen(null)}
            onNotice={setNotice}
            onSaved={(w) => {
              setOpen(w.id)
              refresh()
            }}
            onEnd={() => {}}
          />
        )}
        {current && (
          <Editor
            key={current.id}
            win={current}
            now={now}
            nodes={known}
            onClose={() => setOpen(null)}
            onNotice={setNotice}
            onSaved={() => refresh()}
            onEnd={() => endWindow(current)}
          />
        )}
      </div>
    </main>
  )
}

function scopeLabel(scope: string): string {
  const sc = parseScope(scope)
  return sc.type === "all" ? "every node" : `${sc.type} ${sc.value}`
}

function When({ w, state, now }: { w: MaintWindow; state: WindowState; now: Date }) {
  if (state === "active")
    return (
      <>
        ends in <span className="whitespace-nowrap font-mono font-semibold text-ink">{between(now, end(w))}</span>
      </>
    )
  if (state === "scheduled")
    return (
      <>
        starts in <span className="whitespace-nowrap font-mono text-ink">{between(now, new Date(w.from))}</span>
      </>
    )
  const ran = end(w).getTime() - new Date(w.from).getTime() < 60e3 ? "under 1 min" : between(new Date(w.from), end(w))
  return endedEarly(w) ? (
    new Date(w.endedAt!).getTime() <= new Date(w.from).getTime() ? (
      <>dropped before it started</>
    ) : (
      <>ended early, ran {ran}</>
    )
  ) : (
    <>ran {ran}</>
  )
}

// Opener opens the editor of a window; for a viewer it is the window read only.
function Opener({ onClick, selected, className, children }: { onClick: () => void; selected: boolean; className: string; children: React.ReactNode }) {
  return (
    <button type="button" onClick={onClick} aria-pressed={selected} className={cn(className, "hover:underline")}>
      {children}
    </button>
  )
}

function WindowRow({
  w,
  state,
  now,
  selected,
  confirming,
  busy,
  canWrite,
  onOpen,
  onEnd,
  onConfirm,
  onKeep,
}: {
  w: MaintWindow
  state: WindowState
  now: Date
  selected: boolean
  confirming: boolean
  busy: boolean
  canWrite: boolean
  onOpen: () => void
  onEnd: () => void
  onConfirm: () => void
  onKeep: () => void
}) {
  const src = sourceWords(w)
  const ended = state === "ended"
  return (
    <TableRow className={cn(selected && "bg-sunk", ended && "text-ink-2")}>
      <TableCell className={cn("border-l-[3px] py-2", selected ? "border-ink" : "border-transparent")}>
        <Opener
          onClick={onOpen}
          selected={selected}
          className="flex w-full min-w-0 items-start gap-2.5 py-0.5 text-left"
        >
          <span className="barrier mt-[0.3rem]" data-state={state} aria-hidden />
          <span className="min-w-0">
            <span className={cn("block text-[0.875rem]", ended ? "font-normal" : "font-semibold")}>
              <ScopeText scope={w.scope} />
            </span>
            <span className="block break-words text-[0.8125rem] text-ink-2">{w.reason || <span className="text-ink-3">No reason given</span>}</span>
          </span>
        </Opener>
        <span className="mt-0.5 block pl-[1.75rem] text-[0.75rem] text-ink-2 sm:hidden">
          {state === "active" ? "until " : state === "scheduled" ? "from " : "ended "}
          <span className="tabular font-mono text-ink">{clock(state === "scheduled" ? w.from : end(w).toISOString())}</span>
          <span className="mx-1.5 text-ink-3">·</span>
          <When w={w} state={state} now={now} />
        </span>
      </TableCell>
      <TableCell className="tabular hidden whitespace-nowrap font-mono text-[0.8125rem] md:table-cell">{clock(w.from)}</TableCell>
      <TableCell className="hidden whitespace-nowrap text-[0.8125rem] sm:table-cell">
        <span className="tabular block font-mono">
          {ended && endedEarly(w) ? clock(w.endedAt) : clock(w.until)}
          <span className="md:hidden text-ink-3"> from {clock(w.from)}</span>
        </span>
        <span className="block text-[0.75rem] text-ink-2">
          <When w={w} state={state} now={now} />
        </span>
      </TableCell>
      <TableCell className="hidden text-[0.8125rem] lg:table-cell">
        <span className="block">{w.createdBy || <span className="text-ink-3">–</span>}</span>
        {src && <span className="block text-[0.75rem] text-ink-3">via {src}</span>}
      </TableCell>
      <TableCell className="whitespace-nowrap text-right">
        {ended || !canWrite ? null : confirming ? (
            <span role="group" aria-label={`Confirm ending window ${w.id}`} className="inline-flex items-center gap-1.5">
              <Button size="sm" onClick={onConfirm} disabled={busy} autoFocus>
                {state === "scheduled" ? "Drop" : "End now"}
              </Button>
              <Button size="sm" variant="outline" onClick={onKeep}>
                Keep
              </Button>
            </span>
          ) : (
            <Button size="sm" variant="outline" onClick={onEnd} aria-label={`${state === "scheduled" ? "Drop" : "End"} window ${w.id}`}>
              {state === "scheduled" ? "Drop" : "End"}
            </Button>
          )}
      </TableCell>
    </TableRow>
  )
}

// ------------------------------------------------------------------ editor

const FIELD_ID: Record<string, string> = { scope: "m-scope", from: "m-from", until: "m-until", reason: "m-reason" }

type EndChoice = string // a preset id, "custom", or "keep" when editing

function ScopePicker({
  scope,
  onChange,
  nodes,
  error,
}: {
  scope: Scope
  onChange: (s: Scope) => void
  nodes: ScopeNode[]
  error?: string
}) {
  const kinds = useMemo(() => [...new Set(nodes.map((n) => n.kind).filter((k): k is string => !!k))].sort(), [nodes])
  const tags = useMemo(() => [...new Set(nodes.flatMap((n) => n.tags ?? []))].sort(), [nodes])
  const matched = useMemo(() => scopeNodes(scope, nodes), [scope, nodes])
  const shown = matched.slice(0, 6)
  return (
    <fieldset>
      <legend className={sectionH}>Scope</legend>
      <div className="grid gap-3 sm:grid-cols-[9rem_minmax(0,1fr)]">
        <Field id="m-scope-type" label="Covers">
          {(a) => (
            <Select {...a} value={scope.type} onChange={(ev) => onChange({ type: ev.target.value as ScopeType, value: "" })}>
              {(Object.keys(SCOPE_WORD) as ScopeType[]).map((t) => (
                <option key={t} value={t}>
                  {t === "all" ? "Every node" : `${SCOPE_WORD[t]}`}
                </option>
              ))}
            </Select>
          )}
        </Field>
        {scope.type === "node" && (
          <Field id="m-scope" label="Node" hint="A node id, or a glob such as ori*" error={error}>
            {(a) => (
              <Picker
                id={a.id}
                mode="node"
                patterns
                value={scope.value ? { node: scope.value } : null}
                onChange={(v) => onChange({ ...scope, value: v?.node ?? "" })}
                placeholder="orion"
                describedBy={a["aria-describedby"]}
                invalid={a["aria-invalid"]}
              />
            )}
          </Field>
        )}
        {scope.type === "kind" && (
          <Field id="m-scope" label="Kind" error={error}>
            {(a) => (
              <Select {...a} value={scope.value} onChange={(ev) => onChange({ ...scope, value: ev.target.value })}>
                <option value="">Pick a kind</option>
                {kinds.map((k) => (
                  <option key={k} value={k}>
                    {k}
                  </option>
                ))}
              </Select>
            )}
          </Field>
        )}
        {scope.type === "tag" && (
          <Field id="m-scope" label="Tag" hint={tags.length ? undefined : "No node has a tag yet"} error={error}>
            {(a) => (
              <>
                <Input
                  {...a}
                  list="m-tags"
                  value={scope.value}
                  onChange={(ev) => onChange({ ...scope, value: ev.target.value })}
                  placeholder="path:lan"
                  autoComplete="off"
                  spellCheck={false}
                />
                <datalist id="m-tags">
                  {tags.map((t) => (
                    <option key={t} value={t} />
                  ))}
                </datalist>
              </>
            )}
          </Field>
        )}
        {scope.type === "all" && error && (
          <p id="m-scope" tabIndex={-1} className="self-end text-[0.8125rem] font-semibold text-blaze">
            {error}
          </p>
        )}
      </div>
      <p className="mt-2 text-[0.8125rem] text-ink-2">
        {scope.type === "all" ? (
          <>Holds paging for every node, including ones added during the window.</>
        ) : !scope.value ? (
          <>Name a {scope.type} to see what it covers.</>
        ) : (
          <>
            Covers <span className="tabular font-semibold text-ink">{matched.length}</span> known {matched.length === 1 ? "node" : "nodes"} now
            {shown.length > 0 && (
              <>
                {": "}
                <span className="font-mono text-[0.75rem]">{shown.map((n) => n.id).join(", ")}</span>
                {matched.length > shown.length && <> and {matched.length - shown.length} more</>}
              </>
            )}
            {scope.type !== "node" && <>. Nodes that gain this {scope.type} later are covered too</>}
          </>
        )}
      </p>
    </fieldset>
  )
}

function Detail({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="grid grid-cols-[6.5rem_minmax(0,1fr)] gap-x-3 py-1.5">
      <dt className="text-[0.75rem] font-semibold text-ink-2">{label}</dt>
      <dd className="min-w-0 text-[0.8125rem]">{children}</dd>
    </div>
  )
}

function nextHour(now: Date): Date {
  const d = new Date(now)
  d.setMinutes(0, 0, 0)
  d.setHours(d.getHours() + 1)
  return d
}

function Editor({
  win,
  now,
  nodes,
  onClose,
  onNotice,
  onSaved,
  onEnd,
}: {
  win: MaintWindow | null
  now: Date
  nodes: ScopeNode[]
  onClose: () => void
  onNotice: (n: Notice) => void
  onSaved: (w: MaintWindow) => void
  onEnd: () => void
}) {
  const isNew = win === null
  const state: WindowState | null = win ? classify(win, now) : null
  const ended = state === "ended"
  const [scope, setScope] = useState<Scope>(() => (win ? parseScope(win.scope) : { type: "all", value: "" }))
  // A scheduled window keeps a future start: it has no "now" choice, only a
  // time to move it to. "Now" belongs to a new window.
  const [startLater, setStartLater] = useState(state === "scheduled")
  const [fromText, setFromText] = useState(() => toLocalInput(win ? new Date(win.from) : nextHour(new Date())))
  const [endChoice, setEndChoice] = useState<EndChoice>(isNew ? "2h" : "keep")
  const [untilText, setUntilText] = useState(() =>
    toLocalInput(win ? new Date(win.until) : new Date(Date.now() + 2 * 3600e3)),
  )
  const [reason, setReason] = useState(win?.reason ?? "")
  const [errors, setErrors] = useState<Record<string, string>>({})
  // A viewer reads the whole window: every input is disabled and nothing saves.
  const ro = !useCanWrite()
  const [general, setGeneral] = useState("")
  const [saving, setSaving] = useState(false)
  const [confirming, setConfirming] = useState(false)
  const head = useRef<HTMLHeadingElement>(null)

  useEffect(() => {
    head.current?.focus()
  }, [])

  const canMoveFrom = isNew || state === "scheduled"
  const from: Date | null = canMoveFrom && startLater ? fromLocalInput(fromText) : win ? new Date(win.from) : now

  // Presets when editing count from the current planned end, to extend it.
  const editPresets = win
    ? [
        { id: "+30m", label: "+30 min", at: () => new Date(new Date(win.until).getTime() + 30 * 60e3) },
        { id: "+1h", label: "+1 h", at: () => new Date(new Date(win.until).getTime() + 3600e3) },
        { id: "+2h", label: "+2 h", at: () => new Date(new Date(win.until).getTime() + 2 * 3600e3) },
        { id: "tomorrow", label: "Until tomorrow 08:00", at: () => tomorrowAt(now, 8) },
      ]
    : []

  function plannedEnd(): Date | null {
    if (endChoice === "custom") return fromLocalInput(untilText)
    if (endChoice === "keep") return win ? new Date(win.until) : null
    if (isNew) {
      const p = PRESETS.find((x) => x.id === endChoice)
      return p && from ? presetEnd(p, from, now) : null
    }
    return editPresets.find((x) => x.id === endChoice)?.at() ?? null
  }
  const until = plannedEnd()

  function body(): Record<string, string> | null {
    const out: Record<string, string> = {}
    const errs: Record<string, string> = {}
    const sc = scopeString(scope)
    if (scope.type !== "all" && !scope.value.trim()) errs.scope = `Name a ${scope.type}, or cover every node`
    if (isNew || sc !== win?.scope) out.scope = sc
    if (canMoveFrom) {
      if (startLater) {
        const f = fromLocalInput(fromText)
        if (!f) errs.from = "Pick a start date and time"
        else if (f.getTime() <= Date.now() && (isNew || f.getTime() !== new Date(win!.from).getTime()))
          errs.from = "Pick a start in the future, or open the window now"
        else if (isNew || f.getTime() !== new Date(win!.from).getTime()) out.from = rfc3339(f)
      }
    }
    if (endChoice === "custom") {
      const u = fromLocalInput(untilText)
      if (!u) errs.until = "Pick an end date and time"
      else out.until = rfc3339(u)
    } else if (endChoice !== "keep") {
      const p = isNew ? PRESETS.find((x) => x.id === endChoice) : undefined
      if (p?.duration) out.duration = p.duration
      else if (until) out.until = rfc3339(until)
    }
    if (isNew || reason.trim() !== (win?.reason ?? "")) out.reason = reason.trim()
    setErrors(errs)
    const first = Object.keys(errs)[0]
    if (first) {
      window.setTimeout(() => document.getElementById(FIELD_ID[first])?.focus(), 0)
      return null
    }
    return out
  }

  async function save(e: React.FormEvent) {
    e.preventDefault()
    setGeneral("")
    const b = body()
    if (!b) return
    if (!isNew && Object.keys(b).length === 0) {
      onNotice({ kind: "ok", text: "Nothing to save: no field changed." })
      return
    }
    setSaving(true)
    const res = isNew ? await call("POST", "/api/maintenance", b) : await call("PATCH", `/api/maintenance/${win.id}`, b)
    setSaving(false)
    if (res.ok) {
      const w = res.body as MaintWindow
      const st = classify(w, new Date())
      onNotice({
        kind: "ok",
        text: isNew
          ? st === "scheduled"
            ? `Window ${w.id} scheduled for ${scopeLabel(w.scope)}, from ${clock(w.from)} to ${clock(w.until)}.`
            : `Window ${w.id} open for ${scopeLabel(w.scope)} until ${clock(w.until)}. Paging for it is held.`
          : `Window ${w.id} saved; it now ends ${clock(w.until)}.`,
      })
      if (!isNew) {
        setEndChoice("keep")
        setUntilText(toLocalInput(new Date(w.until)))
      }
      onSaved(w)
      return
    }
    const msg = errorText(res)
    const f = fieldOfError(msg)
    if (f) {
      setErrors({ [f]: msg })
      window.setTimeout(() => document.getElementById(FIELD_ID[f])?.focus(), 0)
    } else setGeneral(msg)
    onNotice({ kind: "error", text: `Not saved: ${msg}` })
  }

  const choices: { id: string; label: string }[] = isNew
    ? [...PRESETS.map((p) => ({ id: p.id, label: p.label })), { id: "custom", label: "Set time" }]
    : [{ id: "keep", label: "Keep" }, ...editPresets.map((p) => ({ id: p.id, label: p.label })), { id: "custom", label: "Set time" }]

  const title = isNew ? "New window" : `Window ${win.id}`

  return (
    <section
      aria-labelledby="m-editor-h"
      className="order-first min-w-0 lg:order-none lg:col-start-2 lg:row-start-1"
      onKeyDown={(ev) => {
        if (ev.key === "Escape") onClose()
      }}
    >
      <form onSubmit={save} noValidate className="border border-rule-strong bg-surface">
        <header className="flex items-start gap-3 border-b border-rule px-4 py-3">
          {state && <span className="barrier mt-[0.4rem]" data-state={state} aria-hidden />}
          <div className="min-w-0 flex-1">
            <h2 id="m-editor-h" ref={head} tabIndex={-1} className="text-[0.9375rem] font-bold leading-snug outline-none">
              {title}
            </h2>
            {win && (
              <p className="text-[0.8125rem] text-ink-2">
                {ended ? (
                  <span className="inline-block first-letter:uppercase">
                    <When w={win} state="ended" now={now} />
                  </span>
                ) : (
                  <>
                    {state === "active" ? "Active" : "Scheduled"}
                    <span className="mx-1.5 text-ink-3">·</span>
                    <When w={win} state={state!} now={now} />
                  </>
                )}
              </p>
            )}
          </div>
          <Button type="button" variant="ghost" size="icon" className="-my-1.5 -mr-2 size-8" onClick={onClose} aria-label="Close panel">
            <X aria-hidden />
          </Button>
        </header>

        <ReadOnlyProvider value={ro}>
        <fieldset className="m-0 min-w-0 border-0 p-0">
        <div className="space-y-5 px-4 py-4">
          {ro && <ReadOnlyNote />}
          {general && (
            <p role="alert" className="border border-blaze bg-blaze-wash p-3 text-sm font-semibold text-blaze">
              {general}
            </p>
          )}

          {win && win.source === "agent" && !ended && (
            <p className="border border-rule-strong p-3 text-[0.8125rem] text-ink-2">
              The host's agent opened this window. End it on the host with <span className="font-mono text-ink">server-status maintenance off</span>; a window ended here opens again while the host still asks for it.
            </p>
          )}
          {win && win.source === "switch" && !ended && (
            <p className="border border-rule-strong p-3 text-[0.8125rem] text-ink-2">
              The Home Assistant maintenance switch opened this window and keeps it open while the switch is on. Turning the switch off ends it; ending it here works too, and the next "on" opens a new one.
            </p>
          )}

          {ended && win ? (
            <dl className="divide-y divide-rule">
              <Detail label="Scope">
                <ScopeText scope={win.scope} />
              </Detail>
              <Detail label="Reason">{win.reason || <span className="text-ink-3">None given</span>}</Detail>
              <Detail label="From">
                <span className="font-mono">{clock(win.from)}</span>
              </Detail>
              <Detail label="Planned end">
                <span className="font-mono">{clock(win.until)}</span>
              </Detail>
              {endedEarly(win) && (
                <Detail label="Ended">
                  <span className="font-mono">{clock(win.endedAt)}</span> <span className="text-ink-2">early</span>
                </Detail>
              )}
              <Detail label="Created by">
                {win.createdBy || "–"}
                {sourceWords(win) && <span className="text-ink-2"> via {sourceWords(win)}</span>}
              </Detail>
            </dl>
          ) : (
            <>
              <ScopePicker scope={scope} onChange={setScope} nodes={nodes} error={errors.scope} />

              <fieldset>
                <legend className={sectionH}>Time</legend>
                {canMoveFrom ? (
                  <div className="space-y-3">
                    {isNew && (
                      <div role="radiogroup" aria-label="Starts" className="flex flex-wrap gap-1.5">
                        <span className="mr-1 self-center text-[0.75rem] font-semibold text-ink-2">Starts</span>
                        <Chip pressed={!startLater} onClick={() => setStartLater(false)} radio>
                          Now
                        </Chip>
                        <Chip pressed={startLater} onClick={() => setStartLater(true)} radio>
                          Later
                        </Chip>
                      </div>
                    )}
                    {startLater && (
                      <Field id="m-from" label="From" error={errors.from}>
                        {(a) => <Input {...a} type="datetime-local" value={fromText} onChange={(ev) => setFromText(ev.target.value)} className="max-w-[14rem]" />}
                      </Field>
                    )}
                  </div>
                ) : (
                  <p className="text-[0.8125rem]">
                    <span className="text-ink-2">Started </span>
                    <span className="font-mono">{clock(win!.from)}</span>
                    <span className="text-ink-2">; only the end, the scope and the reason can change now.</span>
                  </p>
                )}

                <div className="mt-4">
                  <div role="radiogroup" aria-label="Ends" className="flex flex-wrap gap-1.5">
                    <span className="mr-1 self-center text-[0.75rem] font-semibold text-ink-2">{isNew ? "Lasts" : "Ends"}</span>
                    {choices.map((c) => (
                      <Chip
                        key={c.id}
                        pressed={endChoice === c.id}
                        radio
                        onClick={() => {
                          if (c.id === "custom" && until) setUntilText(toLocalInput(until))
                          setEndChoice(c.id)
                        }}
                      >
                        {c.label}
                      </Chip>
                    ))}
                  </div>
                  {endChoice === "custom" && (
                    <Field id="m-until" label="Until" error={errors.until} className="mt-3">
                      {(a) => <Input {...a} type="datetime-local" value={untilText} onChange={(ev) => setUntilText(ev.target.value)} className="max-w-[14rem]" />}
                    </Field>
                  )}
                  {endChoice !== "custom" && errors.until && (
                    <p id="m-until" tabIndex={-1} className="mt-2 text-[0.8125rem] font-semibold text-blaze">
                      {errors.until}
                    </p>
                  )}
                  <p className="mt-2 text-[0.8125rem] text-ink-2">
                    {from && until && until.getTime() > from.getTime() ? (
                      <>
                        {canMoveFrom && startLater ? "From " : "Until "}
                        {canMoveFrom && startLater && (
                          <>
                            <span className="font-mono text-ink">{clock(from.toISOString())}</span> to{" "}
                          </>
                        )}
                        <span className="font-mono font-semibold text-ink">{clock(until.toISOString())}</span>, lasts{" "}
                        <span className="font-mono text-ink">{between(from, until)}</span>
                      </>
                    ) : (
                      <span className="text-ink-3">The end must come after the start.</span>
                    )}
                  </p>
                </div>
              </fieldset>

              <Field id="m-reason" label="Reason" hint="Goes into the start notice and the summary" error={errors.reason}>
                {(a) => (
                  <Input
                    {...a}
                    mono={false}
                    value={reason}
                    maxLength={500}
                    onChange={(ev) => setReason(ev.target.value)}
                    placeholder="UPS battery swap"
                    autoComplete="off"
                  />
                )}
              </Field>

              {win && (
                <p className="text-[0.75rem] text-ink-3">
                  Created by {win.createdBy || "unknown"}
                  {sourceWords(win) && <> via {sourceWords(win)}</>}, <span className="font-mono">{clock(win.created)}</span>
                </p>
              )}
            </>
          )}
        </div>
        </fieldset>
        </ReadOnlyProvider>

        <footer className="border-t border-rule px-4 py-3">
          {ro ? (
            <Button type="button" variant="outline" size="sm" onClick={onClose}>
              Close
            </Button>
          ) : confirming && win ? (
            <div role="alertdialog" aria-labelledby="m-end-h" className="flex flex-wrap items-center gap-x-4 gap-y-2">
              <p id="m-end-h" className="min-w-0 flex-1 text-sm">
                {state === "scheduled" ? (
                  <>
                    <span className="font-semibold">Drop window {win.id}?</span> <span className="text-ink-2">It never starts and sends nothing.</span>
                  </>
                ) : (
                  <>
                    <span className="font-semibold">End window {win.id} now?</span> <span className="text-ink-2">Paging resumes and the summary goes out.</span>
                  </>
                )}
              </p>
              <Button
                type="button"
                size="sm"
                autoFocus
                onClick={() => {
                  setConfirming(false)
                  onEnd()
                }}
              >
                {state === "scheduled" ? "Drop window" : "End now"}
              </Button>
              <Button type="button" variant="outline" size="sm" onClick={() => setConfirming(false)}>
                Keep it
              </Button>
            </div>
          ) : (
            <div className="flex flex-wrap items-center gap-2">
              {!ended && (
                <Button type="submit" size="sm" disabled={saving}>
                  {saving ? "Saving" : isNew ? (startLater ? "Schedule window" : "Open window") : "Save changes"}
                </Button>
              )}
              <Button type="button" variant="outline" size="sm" onClick={onClose}>
                {isNew ? "Cancel" : "Close"}
              </Button>
              {win && !ended && (
                <Button type="button" variant="outline" size="sm" className="ml-auto" onClick={() => setConfirming(true)}>
                  {state === "scheduled" ? "Drop window" : "End now"}
                </Button>
              )}
            </div>
          )}
        </footer>
      </form>
    </section>
  )
}

// Chip: one choice in a row of presets, pressed when chosen.
function Chip({
  pressed,
  onClick,
  radio,
  children,
}: {
  pressed: boolean
  onClick: () => void
  radio?: boolean
  children: React.ReactNode
}) {
  // A viewer reads the choice that was made, not the ones that were not.
  if (useReadOnly()) return pressed ? <span className="text-[0.875rem] text-ink">{children}</span> : null
  return (
    <button
      type="button"
      role={radio ? "radio" : undefined}
      aria-checked={radio ? pressed : undefined}
      aria-pressed={radio ? undefined : pressed}
      onClick={onClick}
      className={cn(
        "h-8 rounded-sm border px-2.5 text-[0.8125rem] font-semibold transition-colors duration-150",
        pressed ? "border-ink bg-ink text-surface" : "border-rule-strong bg-surface text-ink hover:border-ink hover:bg-sunk",
      )}
    >
      {children}
    </button>
  )
}
