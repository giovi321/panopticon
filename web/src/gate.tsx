import { useMemo, useState } from "react"
import { Button } from "@/components/ui/button"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { SignInAgain } from "@/components/sign-in-again"
import { useJSON } from "@/lib/data"
import { useCanWrite } from "@/lib/role"
import { ago, clock, isoTime, issueHref } from "@/lib/issues"
import { DECISION_WORD, VERDICT_WORD, canJudge, mergeOpen, orderDecisions, ownerVerdict, sendVerdict, sourceWord, verdictsFor, type GateDecision, type GateVerdict, type IssueGate } from "@/lib/gate"
import { cn } from "@/lib/utils"

// The notification gate: the feedback buttons, the Gate line of an issue and
// the read-only list at #/gate.

// FeedbackButtons sends the owner's verdict on one decision. A viewer sees
// none: the server refuses them too.
export function FeedbackButtons({ decisionId, decision, onDone }: { decisionId: number; decision: GateDecision["decision"]; onDone: () => void }) {
  const canWrite = useCanWrite()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [sent, setSent] = useState<GateVerdict | null>(null)
  if (!canWrite) return null
  const send = async (verdict: GateVerdict) => {
    setBusy(true)
    setError(null)
    const r = await sendVerdict(fetch, decisionId, verdict)
    setBusy(false)
    if (!r.ok) return setError(r.message)
    setSent(verdict)
    onDone()
  }
  return (
    <span className="inline-flex flex-wrap items-center gap-2">
      {verdictsFor(decision).map((v) => (
        <Button key={v} type="button" size="sm" variant="outline" aria-pressed={sent === v} disabled={busy} onClick={() => send(v)}>
          {VERDICT_WORD[v]}
        </Button>
      ))}
      {error && (
        <span role="alert" className="text-[0.8125rem] font-semibold text-blaze">
          Not saved: {error}
        </span>
      )}
    </span>
  )
}

// GateLine is the last gate decision of an issue, with its reason and the
// buttons that judge it.
export function GateLine({ gate, onChanged }: { gate: IssueGate; onChanged: () => void }) {
  return (
    <div className="border-b border-rule px-4 py-2.5 last:border-b-0" data-gate-line>
      <p className="flex flex-wrap items-baseline gap-x-2 text-sm">
        <span className="font-semibold">Gate</span>
        <span className={cn("text-xs font-semibold", gate.decision === "notify" ? "text-ink-2" : "text-ochre")}>{DECISION_WORD[gate.decision]}</span>
        <span className="text-xs text-ink-2">{sourceWord(gate.source)}</span>
        <time dateTime={isoTime(gate.at)?.toISOString()} className="tabular font-mono text-xs text-ink-3">
          {clock(gate.at)}
        </time>
        <a href="#/gate" className="ml-auto text-xs underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
          All gate decisions
        </a>
      </p>
      {gate.reason && <p className="mt-1 max-w-[65ch] break-words text-sm text-ink-2">{gate.reason}</p>}
      {canJudge(gate) && (
        <p className="mt-1.5">
          <FeedbackButtons key={gate.decisionId} decisionId={gate.decisionId} decision={gate.decision} onDone={onChanged} />
        </p>
      )}
    </div>
  )
}

// GateTable is the list, with the still-open holds first.
// The list only reads: a verdict is given on the issue page.
export function GateTable({ rows, openIds }: { rows: GateDecision[]; openIds: ReadonlySet<number> }) {
  const ordered = useMemo(() => orderDecisions(rows, openIds), [rows, openIds])
  return (
    <div className="border border-rule-strong bg-surface">
      <Table>
        <TableHeader>
          <TableRow className="hover:bg-transparent">
            <TableHead>Issue</TableHead>
            <TableHead className="hidden md:table-cell">Node</TableHead>
            <TableHead>Title</TableHead>
            <TableHead>Decision</TableHead>
            <TableHead className="hidden sm:table-cell">Source</TableHead>
            <TableHead>Reason</TableHead>
            <TableHead className="text-right">Time</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {ordered.length === 0 && (
            <TableRow className="hover:bg-transparent">
              <TableCell colSpan={7} className="py-8">
                <p className="font-semibold">No gate decision yet</p>
                <p className="mt-1 text-sm text-ink-2">The gate records one for every page it judges, once it is switched on in Settings.</p>
              </TableCell>
            </TableRow>
          )}
          {ordered.map((d) => {
            const open = openIds.has(d.id)
            return (
              <TableRow key={d.id} data-open={open ? "true" : undefined}>
                <TableCell className="py-2 align-top font-mono text-[0.8125rem]">
                  {d.issueRef ? (
                    <a href={issueHref(d.issueRef)} className="underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
                      {d.issueRef}
                    </a>
                  ) : (
                    <span className="text-ink-3">gone</span>
                  )}
                </TableCell>
                <TableCell className="hidden py-2 align-top font-mono text-[0.8125rem] md:table-cell">{d.node || <span className="text-ink-3">–</span>}</TableCell>
                <TableCell className="min-w-0 py-2 align-top text-[0.8125rem]">{d.title || <span className="text-ink-3">–</span>}</TableCell>
                <TableCell className="py-2 align-top text-[0.8125rem]">
                  <span className={cn("font-semibold", d.decision !== "notify" && "text-ochre")}>{DECISION_WORD[d.decision]}</span>
                  {open && <span className="block text-[0.75rem] font-semibold text-blaze">still held</span>}
                  {ownerVerdict(d) && <span className="block text-[0.75rem] text-ink-2">{VERDICT_WORD[ownerVerdict(d)!]}</span>}
                </TableCell>
                <TableCell className="hidden py-2 align-top text-[0.8125rem] sm:table-cell">{sourceWord(d.source)}</TableCell>
                <TableCell className="min-w-0 max-w-[28rem] break-words py-2 align-top text-[0.8125rem]">
                  {d.reason}
                </TableCell>
                <TableCell className="whitespace-nowrap py-2 text-right align-top text-[0.8125rem]">
                  <time dateTime={isoTime(d.created)?.toISOString()} title={clock(d.created)} className="tabular font-mono">
                    {ago(d.created) === "now" ? "now" : `${ago(d.created)} ago`}
                  </time>
                </TableCell>
              </TableRow>
            )
          })}
        </TableBody>
      </Table>
    </div>
  )
}

const LIMIT = 200

export function GateScreen({ tick }: { tick: number }) {
  const n = tick
  const all = useJSON<GateDecision[]>(`/api/gate/decisions?limit=${LIMIT}`, n)
  const open = useJSON<GateDecision[]>(`/api/gate/decisions?open=1&limit=${LIMIT}`, n)
  const openIds = useMemo(() => new Set((open.data ?? []).map((d) => d.id)), [open.data])
  // A hold that is still open may be older than the newest page of decisions.
  const rows = useMemo(() => mergeOpen(all.data ?? [], open.data ?? []), [all.data, open.data])
  const failure = all.error ?? open.error
  return (
    <>
      <h1 className="sr-only">Notification gate</h1>
      <main className="mx-auto max-w-[90rem] px-4 py-6 sm:px-6 lg:py-8">
        <section aria-labelledby="gate-list-h">
          <div className="mb-3 flex flex-wrap items-baseline gap-x-4 gap-y-2">
            <h2 id="gate-list-h" className="text-xl font-bold tracking-[-0.01em]">
              Gate decisions
            </h2>
            {all.data && (
              <p className="text-sm text-ink-2" aria-live="polite">
                <span className="tabular font-semibold text-ink">{openIds.size}</span> still held
              </p>
            )}
            <a href="#/settings/ai-tasks" className="text-sm underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink sm:ml-auto">
              Notification gate settings
            </a>
          </div>
          {all.signedOut || open.signedOut ? (
            <SignInAgain />
          ) : failure ? (
            <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
              <p className="font-semibold text-blaze">Could not load the gate decisions</p>
              <p className="mt-1 text-ink-2">{failure}. This page retries every 30 s.</p>
            </div>
          ) : !all.data ? (
            <span aria-hidden className="skeleton h-40!" />
          ) : (
            <GateTable rows={rows} openIds={openIds} />
          )}
          <p className="mt-2 text-xs text-ink-3">The newest {LIMIT} decisions, and every hold still open.</p>
        </section>
      </main>
    </>
  )
}
