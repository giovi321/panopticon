import { useState } from "react"
import { EyeOff } from "lucide-react"
import { MuteUntil, type MuteWords } from "@/components/mute-until"
import { Button } from "@/components/ui/button"
import { useJSON } from "@/lib/data"
import { endHold, HOLD_QUICK, HOLD_WORDS, latestPerChannel, nodeIssues, setHold, type Hold } from "@/lib/holds"
import { errorText, type MapNode } from "@/lib/map"
import { activeUntil, untilText } from "@/lib/mute"
import { useCanWrite } from "@/lib/role"
import { ago, clock, issueHref, openFor, refPath, stateOf, useDecide, type Delivery, type Issue } from "@/lib/issues"
import { cn } from "@/lib/utils"

type Notice = { kind: "ok" | "error"; text: string } | null

const SNOOZE_WORDS: MuteWords = { button: "On hold until...", heading: "On hold until...", active: "On hold until", end: "Resume", submit: "Hold" }

// sentAgo: how long ago a delivery was sent ("2 d ago", "now").
function sentAgo(d: Delivery) {
  const a = ago(d.done ?? d.created)
  return a === "now" || a === "never" ? "now" : `${a} ago`
}

const sectionH = "text-[0.75rem] font-semibold uppercase tracking-wide text-ink-2"

// NodeOps is the operational top of the node panel: the node hold, the node's
// issues with what was sent and what can be decided, and the folded case.
export function NodeOps({ node, tick, onChanged, onNotice }: { node: MapNode; tick: number; onChanged: () => void; onNotice: (n: Notice) => void }) {
  const all = useJSON<Issue[]>("/api/issues", tick)
  const holds = useJSON<Hold[]>("/api/holds", tick)
  const [ending, setEnding] = useState(false)
  // A viewer reads the hold: no way to put one or end it.
  const canWrite = useCanWrite()
  const now = new Date()
  const heldEnd = activeUntil(node.heldUntil, now)
  const heldHold = heldEnd ? holds.data?.find((h) => h.node === node.id) : undefined
  const note = heldHold?.note ?? ""
  const mine = nodeIssues(all.data ?? [], node.id)
  const foldedOnly = mine.length === 0 && node.foldedInto !== null

  async function hold(until: Date, text: string) {
    const r = await setHold(node.id, until, text)
    if (!r.ok) onNotice({ kind: "error", text: `Hold not set: ${errorText(r)}` })
    onChanged()
    return r.ok
  }
  async function release() {
    setEnding(true)
    const r = await endHold(node.id)
    setEnding(false)
    if (!r.ok) onNotice({ kind: "error", text: `Hold not ended: ${errorText(r)}` })
    onChanged()
    return r.ok
  }

  return (
    <div className="space-y-4">
      <div>
        {heldEnd ? (
          <div className="flex flex-wrap items-center gap-2">
            <p role="status" className="min-w-0 flex-1 text-[0.8125rem]">
              Held until <span className="tabular font-mono font-semibold">{untilText(heldEnd, now)}</span>
              {note ? <span className="text-ink-2"> · {note}</span> : null}
              {heldHold && heldHold.source !== "web" ? <span className="text-ink-2"> · by {heldHold.setBy}</span> : null}
            </p>
            {canWrite && (
              <Button type="button" variant="outline" size="sm" disabled={ending} onClick={() => release()}>
                End hold
              </Button>
            )}
          </div>
        ) : !canWrite ? (
          <p className="text-[0.8125rem] text-ink-3">Not on hold</p>
        ) : (
          <MuteUntil subject={`node ${node.name}`} words={HOLD_WORDS} quick={HOLD_QUICK} note={{ label: "Note (optional)", max: 500 }} onMute={(at, n) => hold(at, n)} onUnmute={release} />
        )}
      </div>

      <div>
        <h3 className={sectionH}>Issues</h3>
        {all.error && !all.data ? (
          <p className="mt-1 text-[0.8125rem] text-blaze">Could not load issues. {all.error}.</p>
        ) : mine.length > 0 ? (
          <ul className="mt-1 border-y border-rule">
            {mine.map((p) => (
              <IssueRow key={p.id} p={p} tick={tick} onChanged={onChanged} />
            ))}
          </ul>
        ) : foldedOnly ? (
          <FoldedInto id={node.foldedInto!} tick={tick} onChanged={onChanged} />
        ) : (
          <p className="mt-1 text-[0.8125rem] text-ink-3">No open issues</p>
        )}
      </div>
    </div>
  )
}

function FoldedInto({ id, tick, onChanged }: { id: number; tick: number; onChanged: () => void }) {
  const p = useJSON<Issue>(`/api/issues/L${id}`, tick)
  if (!p.data) return <p className="mt-1 text-[0.8125rem] text-ink-3">{p.error ? `Folded into issue L${id}. Could not load it.` : "Folded into..."}</p>
  return (
    <div className="mt-1 border-y border-rule">
      <p className="px-0 pt-2 text-[0.8125rem] text-ink-2">
        Folded into <span className="font-mono">{p.data.ref}</span> {p.data.title} on <span className="font-mono">{p.data.root}</span>
      </p>
      <IssueBody p={p.data} tick={tick} onChanged={onChanged} />
    </div>
  )
}

function IssueRow({ p, tick, onChanged }: { p: Issue; tick: number; onChanged: () => void }) {
  return (
    <li className="border-b border-rule last:border-b-0">
      <IssueBody p={p} tick={tick} onChanged={onChanged} />
    </li>
  )
}

function IssueBody({ p, tick, onChanged }: { p: Issue; tick: number; onChanged: () => void }) {
  const { decide, busy, error } = useDecide(p.ref, onChanged)
  const canWrite = useCanWrite()
  const ds = useJSON<Delivery[]>(`/api/issues/${refPath(p.ref)}/deliveries`, tick)
  const s = stateOf(p)
  const sent = latestPerChannel((ds.data ?? []).filter((d) => d.status === "sent"))
  const children = p.children ?? []
  return (
    <div className="py-2.5">
      <p className="flex flex-wrap items-baseline gap-x-2 text-[0.8125rem]">
        <span className="font-mono text-ink-2">{p.ref}</span>
        <span className="min-w-0 break-words font-semibold">{p.title}</span>
      </p>
      <p className="mt-0.5 text-[0.75rem] text-ink-2">
        <span className={cn("font-semibold", p.severity === "critical" ? "text-blaze" : "text-ochre")}>{p.severity}</span>
        {" · "}
        open <span className="tabular">{openFor(p)}</span>
        {s === "snoozed" && p.snoozedUntil ? ` · on hold until ${clock(p.snoozedUntil)}` : ""}
      </p>
      <p className="mt-0.5 text-[0.75rem] text-ink-3">
        {ds.data === null ? (ds.error ? "deliveries unavailable" : "...") : sent.length === 0 ? "not sent yet" : `sent: ${sent.map((d) => `${d.channel} ${sentAgo(d)}`).join(" · ")}`}
      </p>
      {children.length > 0 && <p className="mt-0.5 text-[0.75rem] text-ink-3">folded in: {children.join(", ")}</p>}
      <div className="mt-2 flex flex-wrap items-center gap-2">
        {canWrite && (
          <>
            <MuteUntil
              until={s === "snoozed" ? p.snoozedUntil : null}
              subject={`issue ${p.title}`}
              words={SNOOZE_WORDS}
              quick={HOLD_QUICK}
              busy={busy}
              onMute={async (at) => (await decide({ kind: "snooze", until: at.toISOString() })) !== false}
              onUnmute={async () => (await decide({ kind: "unsnooze" })) !== false}
            />
            <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => decide({ kind: "ignore" })}>
              <EyeOff aria-hidden /> Ignore
            </Button>
          </>
        )}
        <a href={issueHref(p.ref)} className="text-[0.8125rem] font-semibold underline underline-offset-2">
          Open thread
        </a>
      </div>
      {error && (
        <p role="alert" className="mt-2 text-[0.8125rem] font-semibold text-blaze">
          {error}
        </p>
      )}
    </div>
  )
}

