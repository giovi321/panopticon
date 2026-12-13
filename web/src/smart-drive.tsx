import { useState } from "react"
import { Button } from "@/components/ui/button"
import { call } from "@/lib/ai"
import { useJSON } from "@/lib/data"
import { when } from "@/lib/about"
import { cn } from "@/lib/utils"
import { storageHash } from "@/lib/storage"
import type { Disk } from "@/lib/disks"

// SMART on a drive: the verdict chip of the Storage rows and the Disks card,
// and the issue page's panel with the latest review and the test it judged.

type Shown = "watch" | "replace_soon" | "replace_now"

// Healthy is not here: a healthy drive shows no chip.
const CHIP: Record<Shown, { word: string; tone: string }> = {
  watch: { word: "watch", tone: "border-rule-strong text-ink-2" },
  replace_soon: { word: "replace soon", tone: "border-ochre font-semibold text-ochre" },
  replace_now: { word: "replace now", tone: "border-blaze font-bold text-blaze" },
}

const shown = (v: string | null | undefined): Shown | null => (v === "watch" || v === "replace_soon" || v === "replace_now" ? v : null)

// verdictText is the chip's word, empty for healthy, none or an unknown word.
export function verdictText(v: string | null | undefined): string {
  const s = shown(v)
  return s ? CHIP[s].word : ""
}

export function VerdictChip({ verdict }: { verdict?: string | null }) {
  const s = shown(verdict)
  if (!s) return null
  return <span className={cn("inline-block whitespace-nowrap rounded-sm border px-1.5 py-px text-xs leading-4", CHIP[s].tone)}>{CHIP[s].word}</span>
}

// DiskVerdict is the chip of one disk of /api/disks.
export function DiskVerdict({ d }: { d: Pick<Disk, "verdict"> }) {
  return <VerdictChip verdict={d.verdict} />
}

// ------------------------------------------------------------- the panel

export type SmartReview = {
  id: number
  testId?: number
  node: string
  component: string
  trigger: string
  state: string
  verdict?: string
  confidence?: string
  summary?: string
  reasons?: { signal?: string; evidence?: string; weight?: string }[]
  arrayRisk?: string
  actions?: string[]
  costUsd?: number
  createdAt?: string
  finishedAt?: string
}

export type SmartTest = {
  id: number
  node: string
  component: string
  type: string
  result: string
  startedAt?: string
  endedAt?: string
  detail?: string
}

const STATE_WORD: Record<string, string> = { pending: "waiting to run", deferred: "deferred to the next day", failed: "failed" }

function duration(t: SmartTest): string {
  if (!t.startedAt || !t.endedAt) return ""
  const min = Math.round((Date.parse(t.endedAt) - Date.parse(t.startedAt)) / 60000)
  if (!Number.isFinite(min) || min < 0) return ""
  return min < 120 ? `${min} min` : `${Math.floor(min / 60)} h ${min % 60} min`
}

export function SmartTestLine({ t }: { t: SmartTest }) {
  const bad = t.result === "failed"
  return (
    <p className="text-[0.8125rem]">
      <span className="font-semibold">{t.type} test</span>
      <span className={cn("ml-2", bad && "font-bold text-blaze")}>{t.result}</span>
      <span className="ml-2 font-mono text-xs text-ink-2">{[when(t.endedAt ?? t.startedAt, false), duration(t)].filter(Boolean).join(", ")}</span>
    </p>
  )
}

export function SmartReviewBlock({ review: r }: { review: SmartReview }) {
  const reasons = Array.isArray(r.reasons) ? r.reasons : []
  const actions = Array.isArray(r.actions) ? r.actions : []
  const meta = [when(r.finishedAt ?? r.createdAt, false), r.confidence && `${r.confidence} confidence`, r.arrayRisk && r.arrayRisk !== "none" && `array risk ${r.arrayRisk}`, r.costUsd ? `USD ${r.costUsd.toFixed(2)}` : ""].filter(Boolean).join(", ")
  return (
    <div className="space-y-2">
      <p className="flex flex-wrap items-baseline gap-x-3 gap-y-1 text-[0.8125rem]">
        <span className="font-semibold">Review</span>
        {r.state === "done" ? (
          verdictText(r.verdict) ? <VerdictChip verdict={r.verdict} /> : <span className="text-ink-2">{r.verdict === "healthy" ? "healthy" : "no verdict"}</span>
        ) : (
          <span className={cn(r.state === "failed" ? "font-semibold text-ochre" : "text-ink-2")}>{STATE_WORD[r.state] ?? r.state}</span>
        )}
        <span className="font-mono text-xs text-ink-2">{meta}</span>
      </p>
      {r.summary && <p className="max-w-[65ch] text-sm">{r.summary}</p>}
      {reasons.length > 0 && (
        <ul className="space-y-0.5 text-[0.8125rem]">
          {reasons.map((x, i) => (
            <li key={i}>
              <span className="font-mono text-xs">{x.signal}</span>
              {x.evidence && <span className="text-ink-2">: {x.evidence}</span>}
              {x.weight === "major" && <span className="ml-1.5 text-xs font-semibold text-ink-2">major</span>}
            </li>
          ))}
        </ul>
      )}
      {actions.length > 0 && (
        <ul className="list-disc space-y-0.5 pl-5 text-[0.8125rem]">
          {actions.map((a, i) => (
            <li key={i}>{a}</li>
          ))}
        </ul>
      )}
    </div>
  )
}

const DISK_ITEM = /^(disk-[^/]+)\/(smart_verdict|disk_health_score)$/

// diskOfItem is the disk component of an issue's item, for the two items the
// panel covers; empty for any other.
export function diskOfItem(itemKey: string): string {
  return DISK_ITEM.exec(itemKey)?.[1] ?? ""
}

type HostsAnswer = { hosts: { node: string; feature: boolean }[] }

function Actions({ node, component, canTest, onDone }: { node: string; component: string; canTest: boolean; onDone: () => void }) {
  const [busy, setBusy] = useState("")
  const [note, setNote] = useState("")
  const go = async (what: "review" | "test") => {
    setBusy(what)
    setNote("")
    const r =
      what === "review"
        ? await call(fetch, "POST", "/api/smart/reviews", { component })
        : await call(fetch, "POST", `/api/smart/hosts/${encodeURIComponent(node)}/run`, { disks: [component], type: "short" })
    setBusy("")
    if (r.ok) {
      setNote(what === "review" ? "Review queued" : "Test requested")
      onDone()
    } else setNote(r.message)
  }
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Button type="button" size="sm" variant="outline" disabled={busy !== ""} onClick={() => go("review")}>
        Review now
      </Button>
      {canTest && (
        <Button type="button" size="sm" variant="outline" disabled={busy !== ""} onClick={() => go("test")}>
          Test now
        </Button>
      )}
      {note && (
        <span role="status" className="text-[0.8125rem] text-ink-2">
          {note}
        </span>
      )}
    </div>
  )
}

// The issue page's SMART panel: the latest review of the disk an issue is on
// and the test it judged, with the way to the drive on the Storage screen.
// Nothing for any other item, while loading, on an error or for a disk with no
// test and no review.
export function SmartIssuePanel({ node, itemKey, tick }: { node: string; itemKey: string; tick: number }) {
  const component = diskOfItem(itemKey)
  if (!component || !node) return null
  return <LoadedPanel node={node} component={component} tick={tick} />
}

function LoadedPanel({ node, component, tick }: { node: string; component: string; tick: number }) {
  const [version, setVersion] = useState(0)
  const n = tick + version * 1000003
  const q = `component=${encodeURIComponent(component)}`
  const reviews = useJSON<SmartReview[]>(`/api/smart/reviews?${q}&limit=1`, n)
  const tests = useJSON<SmartTest[]>(`/api/smart/tests?node=${encodeURIComponent(node)}&${q}&limit=10`, n)
  const hosts = useJSON<HostsAnswer>("/api/smart/hosts", tick)
  if (reviews.error || tests.error || !reviews.data || !tests.data) return null
  const review = reviews.data[0]
  const judged = review?.testId !== undefined ? tests.data.find((t) => t.id === review.testId) : undefined
  const last = judged ?? tests.data[0]
  const canTest = hosts.data?.hosts.find((h) => h.node === node)?.feature === true
  if (!review && !last && !canTest) return null
  return (
    <section aria-labelledby="smart-h" className="border border-rule-strong bg-surface">
      <h2 id="smart-h" className="border-b border-rule px-4 py-2.5 text-[0.9375rem] font-bold">
        SMART
      </h2>
      <div className="space-y-3 px-4 py-3">
        {last && (
          <div>
            <p className="text-xs text-ink-2">{judged ? "Test the review judged" : "Last test"}</p>
            <SmartTestLine t={last} />
          </div>
        )}
        {review ? <SmartReviewBlock review={review} /> : <p className="text-[0.8125rem] text-ink-2">No review yet</p>}
        <Actions node={node} component={component} canTest={canTest} onDone={() => setVersion((v) => v + 1)} />
        <p className="text-[0.8125rem]">
          <a href={storageHash(node, component)} className="font-mono underline underline-offset-2">
            Open the drive in Storage
          </a>
        </p>
      </div>
    </section>
  )
}
