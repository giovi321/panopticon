import { useCallback, useEffect, useMemo, useState } from "react"
import { ArrowLeft } from "lucide-react"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { ThinkingOrb, TRIAGE_LABEL } from "@/components/thinking-orb"
import { SignInAgain } from "@/components/sign-in-again"
import { MuteUntil } from "@/components/mute-until"
import { IssueActions } from "@/issue-actions"
import { StackLight } from "@/components/stack-light"
import { acknowledge } from "@/lib/stacklight"
import { GateLine } from "@/gate"
import type { IssueGate } from "@/lib/gate"
import { useCanWrite } from "@/lib/role"
import { useJSON } from "@/lib/data"
import {
  ago,
  clock,
  isoTime,
  filterFromHash,
  hashForFilter,
  isHeld,
  canonicalHash,
  earlier,
  issueHref,
  localRef,
  openFor,
  refPath,
  sortIssues,
  splitInformational,
  stampText,
  stateOf,
  useDecide,
  type Delivery,
  type Issue,
} from "@/lib/issues"
import { cn } from "@/lib/utils"
import { StoragePanel } from "@/storage-links"
import { ChecksLink } from "@/map-checks"
import { SmartIssuePanel, diskOfItem } from "@/smart-drive"

// ------------------------------------------------------------------ list

type Show = "open" | "all"

function Severity({ s }: { s: Issue["severity"] }) {
  return s === "critical" ? (
    <span className="font-bold text-blaze">critical</span>
  ) : (
    <span className="font-semibold text-ochre">warning</span>
  )
}

function Stamp({ p }: { p: Issue }) {
  const t = stampText(p)
  return t ? (
    <span className="inline-block whitespace-nowrap border border-rule-strong px-1.5 py-px font-mono text-[0.6875rem] text-ink-2">
      {t}
    </span>
  ) : (
    <span className="text-xs font-semibold text-ink-2">open</span>
  )
}

function nodeOf(p: Issue) {
  const root = p.root && p.root.toLowerCase() !== (p.node ?? "").toLowerCase() ? p.root : ""
  return { node: p.node || p.root, root }
}

export function IssuesScreen({ tick }: { tick: number }) {
  const [show, setShow] = useState<Show>("open")
  const [local, setLocal] = useState(0)
  const refresh = useCallback(() => setLocal((n) => n + 1), [])
  const issues = useJSON<Issue[]>(show === "all" ? "/api/issues?all=1" : "/api/issues", tick + local)
  // The filter chip "Updates available" shows the informational issues
  // (image updates) instead of the regular ones; it is kept in the hash.
  const [updates, setUpdates] = useState(() => filterFromHash(location.hash).updates)
  useEffect(() => {
    const on = () => setUpdates(filterFromHash(location.hash).updates)
    window.addEventListener("hashchange", on)
    return () => window.removeEventListener("hashchange", on)
  }, [])
  const toggleUpdates = () => {
    const next = !updates
    setUpdates(next)
    history.replaceState(null, "", hashForFilter({ updates: next }))
  }
  const split = useMemo(() => splitInformational(sortIssues(issues.data ?? [])), [issues.data])
  const list = updates ? split.updates : split.regular
  const updatesOpen = split.updates.filter((p) => ["open", "snoozed"].includes(stateOf(p))).length
  const n = (s: string) => list.filter((p) => stateOf(p) === s && !(s === "open" && isHeld(p))).length
  const held = list.filter(isHeld).length

  return (
    <>
      <h1 className="sr-only">Issues</h1>
      <main className="mx-auto max-w-[90rem] px-4 py-6 sm:px-6 lg:py-8">
        <section aria-labelledby="issues-list-h">
          <div className="mb-3 flex flex-wrap items-baseline gap-x-4 gap-y-2">
            <h2 id="issues-list-h" className="text-xl font-bold tracking-[-0.01em]">
              Issues
            </h2>
            {issues.data && list.length > 0 && (
              <p className="text-sm text-ink-2" aria-live="polite">
                <span className="tabular font-semibold text-ink">{n("open")}</span> {updates ? "updates available" : "open"}
                {n("snoozed") > 0 && (
                  <>
                    , <span className="tabular font-semibold text-ink">{n("snoozed")}</span> snoozed
                  </>
                )}
                {held > 0 && (
                  <>
                    , <span className="tabular font-semibold text-ink">{held}</span> held
                  </>
                )}
                {show === "all" && list.length - n("open") - n("snoozed") - held > 0 && (
                  <>
                    , <span className="tabular font-semibold text-ink">{list.length - n("open") - n("snoozed") - held}</span> ignored or
                    resolved
                  </>
                )}
              </p>
            )}
            <div role="group" aria-label="Which issues" className="flex sm:ml-auto">
              {(
                [
                  ["open", "Open and snoozed"],
                  ["all", "All"],
                ] as const
              ).map(([v, label]) => (
                <button
                  key={v}
                  type="button"
                  aria-pressed={show === v}
                  onClick={() => setShow(v)}
                  className="seg"
                >
                  {label}
                </button>
              ))}
            </div>
            <div role="group" aria-label="Updates" className="flex">
              <button
                type="button"
                aria-pressed={updates}
                onClick={toggleUpdates}
                title="Image updates waiting for you. They are not counted as open issues."
                className="seg"
              >
                Updates available
                <span className="tabular ml-1.5 font-mono text-xs">{updatesOpen}</span>
              </button>
            </div>
          </div>

          {issues.signedOut ? (
            <SignInAgain />
          ) : issues.error ? (
            <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
              <p className="font-semibold text-blaze">Could not load issues</p>
              <p className="mt-1 text-ink-2">{issues.error}. This page retries every 30 s.</p>
            </div>
          ) : (
            <div className="border border-rule-strong bg-surface">
              <Table>
                <TableHeader>
                  <TableRow className="hover:bg-transparent">
                    <TableHead className="w-7 pr-0">
                      <span className="sr-only">Light</span>
                    </TableHead>
                    <TableHead>Severity</TableHead>
                    <TableHead>Issue</TableHead>
                    <TableHead className="hidden md:table-cell">Node</TableHead>
                    <TableHead className="hidden text-right sm:table-cell">Open for</TableHead>
                    <TableHead className="hidden sm:table-cell">State</TableHead>
                    <TableHead className="w-12 text-right">
                      <span className="sr-only">Actions</span>
                    </TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {!issues.data &&
                    [0, 1, 2].map((i) => (
                      <TableRow key={i} aria-hidden className="hover:bg-transparent">
                        <TableCell className="pr-0">
                          <StackLight tower={null} label="" />
                        </TableCell>
                        <TableCell className="h-10">
                          <span className="skeleton w-14" />
                        </TableCell>
                        <TableCell>
                          <span className="skeleton w-48" />
                        </TableCell>
                        <TableCell className="hidden md:table-cell">
                          <span className="skeleton w-20" />
                        </TableCell>
                        <TableCell className="hidden sm:table-cell">
                          <span className="skeleton ml-auto w-10" />
                        </TableCell>
                        <TableCell className="hidden sm:table-cell">
                          <span className="skeleton w-12" />
                        </TableCell>
                        <TableCell>
                          <span className="skeleton ml-auto w-8" />
                        </TableCell>
                      </TableRow>
                    ))}
                  {issues.data && list.length === 0 && (
                    <TableRow className="hover:bg-transparent">
                      <TableCell colSpan={7} className="py-8">
                        <p className="flex items-center gap-2.5 font-semibold">
                          <span className="lozenge" aria-hidden />
                          {updates ? "No updates available" : show === "all" ? "No issues on record" : "No open issues"}
                        </p>
                        <p className="mt-1 text-sm text-ink-2">
                          {updates
                            ? "No container has a newer image waiting. Updates available are listed apart and never count as open issues."
                            : show === "all"
                            ? "No rule has raised an issue yet. Resolved issues are kept for 400 days."
                            : "Nothing is open or snoozed. Choose All to see ignored and resolved issues."}
                        </p>
                      </TableCell>
                    </TableRow>
                  )}
                  {list.map((p) => {
                    const { node, root } = nodeOf(p)
                    const folded = p.children?.length ?? 0
                    const s = stateOf(p)
                    const quiet = s === "ignored" || s === "resolved"
                    return (
                      <TableRow key={p.id} className={cn(quiet && "text-ink-2")}>
                        <TableCell className="w-7 pr-0 align-top pt-2.5">
                          <StackLight tower={p.light} size="md" className="hidden sm:inline-flex" />
                          <StackLight tower={p.light} size="sm" className="sm:hidden" />
                        </TableCell>
                        <TableCell className="h-10 whitespace-nowrap align-top pt-2.5 text-[0.8125rem]">
                          <Severity s={p.severity} />
                        </TableCell>
                        <TableCell className="min-w-0 py-2 align-top">
                          <span className="flex items-start gap-2">
                          <ThinkingOrb state={p.triage} size={16} className="mt-0.5" />
                          <span className="min-w-0">
                          <a
                            href={issueHref(localRef(p))}
                            className="font-semibold text-ink underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink"
                          >
                            {p.title}
                          </a>
                          <span className="ml-2 font-mono text-xs text-ink-3">{p.ref}</span>
                          <span className="mt-0.5 block text-xs text-ink-2">
                            <span className="md:hidden">
                              <span className="font-mono">{node}</span>
                              {root && <> · root {root}</>}
                              {folded > 0 && <> · {folded} folded in</>}
                            </span>
                            <span className="hidden md:inline">
                              {root && <>root {root}</>}
                              {root && folded > 0 && <> · </>}
                              {folded > 0 && <>{folded} folded in</>}
                            </span>
                            <span className="sm:hidden">
                              {" · "}
                              <span className="tabular font-mono">{openFor(p) || "?"}</span>
                            </span>
                          </span>
                          <span className="mt-1 inline-block sm:hidden">
                            <Stamp p={p} />
                          </span>
                          </span>
                          </span>
                        </TableCell>
                        <TableCell className="hidden align-top pt-2.5 font-mono text-[0.8125rem] md:table-cell">{node}</TableCell>
                        <TableCell className="tabular hidden whitespace-nowrap align-top pt-2.5 text-right font-mono text-[0.8125rem] sm:table-cell">
                          {openFor(p) || <span className="text-ink-3">–</span>}
                        </TableCell>
                        <TableCell className="hidden align-top pt-2.5 sm:table-cell">
                          <Stamp p={p} />
                        </TableCell>
                        <TableCell className="w-12 text-right align-top pt-1.5">
                          {!quiet && <IssueMute p={p} refresh={refresh} iconOnly />}
                        </TableCell>
                      </TableRow>
                    )
                  })}
                </TableBody>
              </Table>
            </div>
          )}
          <p className="mt-2 text-xs text-ink-3">
            Open critical first, then open warning, then snoozed, then ignored and resolved by recency. An issue stays open until its
            rule clears.
          </p>
        </section>
      </main>
    </>
  )
}

// ------------------------------------------------------------------ page

type MapNode = { id: string; name: string }

function useNodeLinks(tick: number) {
  const map = useJSON<{ nodes: MapNode[] }>("/api/map", tick)
  return useCallback(
    (name: string) => {
      const l = name.toLowerCase()
      return map.data?.nodes?.find((n) => n.id === l || n.name.toLowerCase() === l)?.id
    },
    [map.data],
  )
}

function NodeRef({ name, link }: { name: string; link: (n: string) => string | undefined }) {
  const id = link(name)
  return id ? (
    <a href={`#/map/node/${encodeURIComponent(id)}`} className="font-mono text-ink underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
      {name}
    </a>
  ) : (
    <span className="font-mono text-ink">{name}</span>
  )
}

function actorName(who: string) {
  return who ? who[0].toUpperCase() + who.slice(1) : "Core"
}

// RowMute is an issue's "Mute until..." control. The mute is the issue's
// snooze: it uses the same decision, so the thread and the vault note follow.
export function IssueMute({ p, refresh, iconOnly }: { p: Issue; refresh: () => void; iconOnly?: boolean }) {
  const { decide, busy, error } = useDecide(localRef(p), refresh)
  const canWrite = useCanWrite()
  const s = stateOf(p)
  // A viewer reads the list: no snooze on a row.
  if (!canWrite) return null
  return (
    <MuteUntil
      until={s === "snoozed" ? p.snoozedUntil : null}
      subject={`issue ${p.title}`}
      busy={busy}
      error={error}
      iconOnly={iconOnly}
      onMute={async (at) => (await decide({ kind: "snooze", until: at.toISOString() })) !== false}
      onUnmute={async () => (await decide({ kind: "unsnooze" })) !== false}
    />
  )
}

// A superseded delivery was released with another one of the issue on the
// same channel, which carried the page; it is never sent. A capped one was
// over the burst cap and waits for the window's follow-up; a covered one was
// listed in another page or a summary. A flooded one was over the flood
// ceiling of its channel and waits for the hour's summary.
const DELIVERY_WORD: Record<Delivery["status"], string> = {
  sent: "sent",
  pending: "pending",
  failed: "failed",
  gated: "waiting for the gate",
  held: "held by gate",
  superseded: "not sent, covered by another page",
  capped: "over the burst cap, listed at the window's end",
  covered: "listed in another page or a summary",
  flooded: "held by the flood guard, in the hour's summary",
}
const DELIVERY_ORDER = ["sent", "pending", "gated", "held", "capped", "flooded", "superseded", "covered", "failed"] as const

// One row per channel: the newest delivery's state, and how many of the
// issue's deliveries are in each state. The last error is shown for a
// pending or failed delivery.
export function Deliveries({ ds, gate, onGateChanged }: { ds: ReturnType<typeof useJSON<Delivery[]>>; gate?: IssueGate; onGateChanged: () => void }) {
  const list = ds.data ?? []
  const byChannel = new Map<string, Delivery[]>()
  for (const d of list) byChannel.set(d.channel, [...(byChannel.get(d.channel) ?? []), d])

  return (
    <section aria-labelledby="deliveries-h" className="border border-rule-strong bg-surface">
      <h2 id="deliveries-h" className="border-b border-rule px-4 py-2.5 text-[0.9375rem] font-bold">
        Deliveries
      </h2>
      {gate && <GateLine gate={gate} onChanged={onGateChanged} />}
      {ds.signedOut ? (
        <p className="px-4 py-3 text-sm text-ink-2">Your session has ended.</p>
      ) : ds.error ? (
        <p role="alert" className="px-4 py-3 text-sm text-blaze">
          Could not load deliveries. {ds.error}.
        </p>
      ) : !ds.data ? (
        <div aria-hidden className="px-4 py-3">
          <span className="skeleton w-40" />
        </div>
      ) : list.length === 0 ? (
        <p className="px-4 py-3 text-sm text-ink-2">No event of this issue has been routed to a channel.</p>
      ) : (
        <ul>
          {[...byChannel].map(([channel, items]) => {
            const count = (s: Delivery["status"]) => items.filter((d) => d.status === s).length
            const bad = items.filter((d) => d.status !== "sent" && d.lastError)
            const worst = (["failed", "gated", "held", "capped", "flooded", "pending"] as const).find((s) => items.some((d) => d.status === s)) ?? "sent"
            const err = bad[bad.length - 1]
            const held = [...items].reverse().find((d) => d.status === "held" || d.status === "gated")
            return (
              <li key={channel} className="border-b border-rule px-4 py-2.5 last:border-b-0">
                <p className="flex flex-wrap items-baseline gap-x-2">
                  <span className="font-mono text-[0.8125rem] font-medium">{channel}</span>
                  <span
                    className={cn(
                      "text-xs font-semibold",
                      worst === "failed" && "text-blaze",
                      (worst === "pending" || worst === "gated" || worst === "held" || worst === "capped" || worst === "flooded") && "text-ochre",
                      worst === "sent" && "text-ink-2",
                    )}
                  >
                    {worst === "sent" ? (count("superseded") > 0 || count("covered") > 0 ? "sent" : "all sent") : DELIVERY_WORD[worst]}
                  </span>
                  <span className="tabular font-mono text-xs text-ink-3">
                    {DELIVERY_ORDER
                      .filter((s) => count(s) > 0)
                      .map((s) => `${count(s)} ${s}`)
                      .join(", ")}
                  </span>
                </p>
                {held && (
                  <p className="mt-1 break-words text-xs text-ink-2">
                    {held.status === "held" ? "Held" : "Waiting for the gate"}
                    {held.gateReason ? `: ${held.gateReason}` : ""}
                    {held.status === "gated" && held.gateUntil && (
                      <>
                        {" "}
                        · sent anyway at <span className="tabular font-mono">{clock(held.gateUntil)}</span>
                      </>
                    )}
                  </p>
                )}
                {err && (
                  <p className="mt-1 break-words text-xs text-ink-2">
                    Last error: <span className="font-mono">{err.lastError}</span>
                    {err.status === "pending" && err.nextAt && (
                      <>
                        {" "}
                        · retry at <span className="tabular font-mono">{clock(err.nextAt)}</span>
                      </>
                    )}
                  </p>
                )}
              </li>
            )
          })}
        </ul>
      )}
    </section>
  )
}

function NoteField({ label, value }: { label: string; value?: string }) {
  return (
    <>
      <dt className="text-ink-2">{label}</dt>
      <dd>{value ? <span className="break-words">{value}</span> : <span className="text-ink-3">–</span>}</dd>
    </>
  )
}

// Occurrences lists the other rows of the issue's number, newest first. A page opened by
// the local reference moves its address to the number, unless the issue is an
// earlier row of that number.
function Occurrences({ p, requested, tick }: { p: Issue; requested: string; tick: number }) {
  const rows = useJSON<Issue[]>(`/api/issues?number=${p.number}`, tick)
  const others = rows.data ? earlier(rows.data, p) : []
  const newest = rows.data ? !rows.data.some((r) => r.id > p.id) : false
  useEffect(() => {
    if (!newest) return
    const h = canonicalHash(requested, p)
    if (h && location.hash !== h) history.replaceState(null, "", h)
  }, [newest, requested, p])
  if (others.length === 0) return null
  return (
    <div className="border-t border-rule px-4 py-3">
      <h3 className="text-sm font-bold">Other occurrences</h3>
      <ul className="mt-1 space-y-1 text-sm">
        {others.map((o) => (
          <li key={o.id}>
            <a href={issueHref(localRef(o))} className="font-mono underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
              {localRef(o)}
            </a>{" "}
            <span className="text-ink-2">
              opened <time className="tabular font-mono">{clock(o.opened)}</time>
              {o.resolved ? (
                <>
                  , resolved <time className="tabular font-mono">{clock(o.resolved)}</time>
                </>
              ) : null}
            </span>
          </li>
        ))}
      </ul>
    </div>
  )
}

// VaultPanel shows the issue's note: its name (linked when vault.note_link is
// set), the fields read from it, and the other occurrences of its number.
function VaultPanel({ p, requested, tick, vaultDeliveries }: { p: Issue; requested: string; tick: number; vaultDeliveries: Delivery[] | null }) {
  return (
    <section aria-labelledby="vault-h" className="border border-rule-strong bg-surface">
      <h2 id="vault-h" className="border-b border-rule px-4 py-2.5 text-[0.9375rem] font-bold">
        Vault note
      </h2>
      {p.number && p.note ? (
        <>
          <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5 px-4 py-3 text-sm">
            <dt className="text-ink-2">Note</dt>
            <dd className="break-words">
              {p.noteLink ? (
                <a href={p.noteLink} className="font-mono underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
                  {p.note}
                </a>
              ) : (
                <span className="font-mono">{p.note}</span>
              )}
            </dd>
            <NoteField label="Status" value={p.noteFields?.status} />
            <NoteField label="Priority" value={p.noteFields?.priority} />
            <NoteField label="Next action" value={p.noteFields?.nextAction} />
          </dl>
          <Occurrences p={p} requested={requested} tick={tick} />
        </>
      ) : (
        <p className="px-4 py-3 text-sm text-ink-2">
          {vaultDeliveries && vaultDeliveries.some((d) => d.status === "failed")
            ? "A vault note is meant to track this issue, but writing it failed. See the vault delivery."
            : "No vault note yet: issues get one when they last 10 minutes"}
        </p>
      )}
    </section>
  )
}

export function IssuePage({ issueRef: ref, tick }: { issueRef: string; tick: number }) {
  const [local, setLocal] = useState(0)
  const refresh = useCallback(() => setLocal((n) => n + 1), [])
  const issue = useJSON<Issue>(`/api/issues/${ref}`, tick + local)
  const deliveries = useJSON<Delivery[]>(`/api/issues/${refPath(ref)}/deliveries`, tick + local)
  const link = useNodeLinks(tick)
  const p = issue.data

  // Opening the page acknowledges the issue: its lamps stop blinking. An
  // explicit call once per opened issue, not a side effect of the GET.
  // A viewer cannot acknowledge: it only reads.
  const canAck = useCanWrite()
  useEffect(() => {
    if (!canAck) return
    let live = true
    acknowledge(ref).then((ok) => ok && live && refresh())
    return () => {
      live = false
    }
  }, [ref, refresh, canAck])

  const back = (
    <a href="#/issues" className="mb-3 inline-flex items-center gap-1.5 text-sm font-semibold text-ink hover:underline">
      <ArrowLeft className="size-4" aria-hidden /> All issues
    </a>
  )

  if (issue.signedOut)
    return (
      <main className="mx-auto max-w-[90rem] px-4 py-6 sm:px-6 lg:py-8">
        <h1 className="sr-only">Issue {ref}</h1>
        {back}
        <SignInAgain />
      </main>
    )
  if (issue.error)
    return (
      <main className="mx-auto max-w-[90rem] px-4 py-6 sm:px-6 lg:py-8">
        <h1 className="sr-only">Issue {ref}</h1>
        {back}
        {issue.error.endsWith("answered 404") ? (
          <div role="alert" className="border border-rule-strong bg-surface p-4">
            <p className="font-semibold">No issue {ref}</p>
            <p className="mt-1 text-sm text-ink-2">It never existed, or its record is older than the 400 days Panopticon keeps.</p>
          </div>
        ) : (
          <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
            <p className="font-semibold text-blaze">Could not load this issue</p>
            <p className="mt-1 text-ink-2">{issue.error}. This page retries every 30 s.</p>
          </div>
        )}
      </main>
    )
  if (!p)
    return (
      <main aria-busy="true" className="mx-auto max-w-[90rem] px-4 py-6 sm:px-6 lg:py-8">
        <h1 className="sr-only">Issue {ref}</h1>
        {back}
        <div aria-hidden className="space-y-2">
          <span className="skeleton h-14!" />
          <span className="skeleton h-24!" />
        </div>
      </main>
    )

  const s = stateOf(p)
  const folded = p.children ?? []
  const vault = (deliveries.data ?? []).filter((d) => d.channel === "vault")
  const events = p.events ?? []

  return (
    <main className="mx-auto max-w-[90rem] px-4 py-6 sm:px-6 lg:py-8">
      {back}
      <div className="grid gap-x-8 gap-y-6 lg:grid-cols-[minmax(0,1.45fr)_minmax(0,1fr)] lg:items-start">
        {/* Below lg the article's header, the Actions and the thread are separate grid items, in this order, so mute and hold come before the thread. */}
        <div className="contents lg:block lg:min-w-0 lg:space-y-6">
        <article aria-labelledby="issue-h" className="contents lg:block lg:min-w-0 lg:border lg:border-rule-strong lg:bg-surface">
          <header className="order-1 flex min-w-0 items-start gap-3 px-4 py-3 max-lg:border max-lg:border-rule-strong max-lg:bg-surface lg:order-none lg:border-b lg:border-rule">
            <StackLight tower={p.light} size="ml" className="mt-1" />
            <ThinkingOrb state={p.triage} size={24} className="mt-0.5" />
            <div className="min-w-0 flex-1">
              <h1 id="issue-h" className="text-xl font-bold leading-snug tracking-[-0.01em]">
                <span className="mr-2 font-mono text-base text-ink-2">{p.ref}</span>
                {p.title}
                {p.number ? <span className="ml-2 font-mono text-xs font-normal text-ink-3">{p.local}</span> : null}
              </h1>
              <dl className="mt-1.5 grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5 text-sm">
                <dt className="text-ink-2">Severity</dt>
                <dd>
                  <Severity s={p.severity} />
                </dd>
                <dt className="text-ink-2">State</dt>
                <dd>
                  <Stamp p={p} />
                </dd>
                <dt className="text-ink-2">Node</dt>
                <dd>
                  {p.node ? <NodeRef name={p.node} link={link} /> : <span className="text-ink-3">–</span>}
                  <ChecksLink node={p.node ? (link(p.node) ?? p.node) : null} tick={tick} />
                </dd>
                <dt className="text-ink-2">Root cause</dt>
                <dd>
                  {p.root ? <NodeRef name={p.root} link={link} /> : <span className="text-ink-3">–</span>}
                  {p.node && p.root && p.node.toLowerCase() !== p.root.toLowerCase() && link(p.root) !== p.node && (
                    <span className="ml-2 text-xs text-ink-2">this node is folded into it</span>
                  )}
                </dd>
                <dt className="text-ink-2">Opened</dt>
                <dd>
                  <time dateTime={isoTime(p.opened)?.toISOString()} className="tabular font-mono">
                    {clock(p.opened)}
                  </time>
                  {isoTime(p.opened) && <span className="text-ink-2"> ({ago(p.opened) === "now" ? "just now" : `${ago(p.opened)} ago`})</span>}
                </dd>
                {s === "resolved" && (
                  <>
                    <dt className="text-ink-2">Resolved</dt>
                    <dd>
                      <time dateTime={isoTime(p.resolved)?.toISOString()} className="tabular font-mono">
                        {clock(p.resolved)}
                      </time>
                      {isoTime(p.resolved) && <span className="text-ink-2"> ({ago(p.resolved)} ago, open for {openFor(p)})</span>}
                    </dd>
                  </>
                )}
                {isHeld(p) && (
                  <>
                    <dt className="text-ink-2">Held until</dt>
                    <dd>
                      <time dateTime={isoTime(p.heldUntil)?.toISOString()} className="tabular font-mono">
                        {clock(p.heldUntil)}
                      </time>
                      {p.node && (
                        <>
                          {" "}
                          <a href={`#/map/node/${encodeURIComponent(p.node)}`} className="underline">
                            node hold
                          </a>
                        </>
                      )}
                    </dd>
                  </>
                )}
                {s === "snoozed" && p.snoozedUntil && (
                  <>
                    <dt className="text-ink-2">Snoozed until</dt>
                    <dd>
                      <time dateTime={isoTime(p.snoozedUntil)?.toISOString()} className="tabular font-mono">
                        {clock(p.snoozedUntil)}
                      </time>
                    </dd>
                  </>
                )}
              </dl>
              <p className="mt-1.5 text-xs text-alpine">{TRIAGE_LABEL[p.triage]}</p>
            </div>
          </header>

          <div className="order-3 min-w-0 max-lg:border max-lg:border-rule-strong max-lg:bg-surface lg:order-none">
          <h2 className="sr-only">Thread</h2>
          {events.length === 0 ? (
            <p className="px-4 py-3 text-sm text-ink-2">No events recorded.</p>
          ) : (
            <ol className="px-4 py-2">
              {events.map((e, i) => (
                <li key={i} className="grid grid-cols-[auto_minmax(0,1fr)] gap-3 py-1.5 text-sm">
                  <time dateTime={isoTime(e.at)?.toISOString()} className="tabular pt-px font-mono text-xs text-ink-3">
                    {clock(e.at)}
                  </time>
                  {e.who === "agent" || e.kind === "agent_note" ? (
                    <div className="bg-alpine-wash px-3 py-2">
                      <p className="flex items-baseline gap-2 text-xs font-bold text-alpine">
                        Agent{e.who !== "agent" && <span className="font-mono font-normal">{e.who}</span>}
                        {e.kind && <span className="font-mono font-normal">{e.kind}</span>}
                      </p>
                      <p className="mt-0.5 max-w-[65ch] whitespace-pre-wrap break-words">{e.text}</p>
                    </div>
                  ) : (
                    <p className={cn("max-w-[65ch] break-words", e.who === "core" && "text-ink-2")}>
                      <span className="mr-1.5 font-semibold text-ink">{actorName(e.who)}</span>
                      {e.kind && (
                        <span className="mr-1.5 inline-block border border-rule-strong px-1 font-mono text-[0.6875rem] text-ink-2">
                          {e.kind}
                        </span>
                      )}
                      {e.text}
                    </p>
                  )}
                </li>
              ))}
            </ol>
          )}
          </div>
        </article>

          {p.node && p.itemKey && diskOfItem(p.itemKey) && (
            <div className="order-3 min-w-0 space-y-6 lg:order-none">
              <SmartIssuePanel node={p.node} itemKey={p.itemKey} tick={tick} />
              <StoragePanel node={p.node} itemKey={p.itemKey} tick={tick} />
            </div>
          )}
        </div>

        <div className="contents lg:block lg:min-w-0 lg:space-y-6">
          <div className="order-2 min-w-0 lg:order-none">
            <IssueActions issue={p} tick={tick + local} refresh={refresh} />
          </div>
          <div className="order-4 min-w-0 space-y-6 lg:order-none">
          <section aria-labelledby="folded-h" className="border border-rule-strong bg-surface">
            <h2 id="folded-h" className="border-b border-rule px-4 py-2.5 text-[0.9375rem] font-bold">
              Folded in{" "}
              <span className="tabular font-mono text-sm font-medium text-ink-2">{folded.length}</span>
            </h2>
            {folded.length === 0 ? (
              <p className="px-4 py-3 text-sm text-ink-2">No other node's failure is folded into this issue.</p>
            ) : (
              <ul>
                {folded.map((c) => (
                  <li key={c} className="border-b border-rule px-4 py-2 text-sm last:border-b-0">
                    <NodeRef name={c} link={link} />
                    {link(c) && <span className="ml-2 text-xs text-ink-2">on the map</span>}
                  </li>
                ))}
              </ul>
            )}
          </section>

          {p.node && p.itemKey && !diskOfItem(p.itemKey) && <StoragePanel node={p.node} itemKey={p.itemKey} tick={tick} />}

          <Deliveries ds={deliveries} gate={p.gate} onGateChanged={refresh} />

          <VaultPanel p={p} requested={ref} tick={tick + local} vaultDeliveries={deliveries.data ? vault : null} />
          </div>
        </div>
      </div>
    </main>
  )
}
