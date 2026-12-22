import { createContext, useState } from "react"
import { Button } from "@/components/ui/button"
import { Select } from "@/components/ui/input"
import { SignInAgain } from "@/components/sign-in-again"
import { call } from "@/lib/ai"
import { useJSON } from "@/lib/data"
import { when } from "@/lib/about"
import { cn } from "@/lib/utils"
import { useCanWrite } from "@/lib/role"
import { smartHash } from "@/lib/storage"
import type { Disk } from "@/lib/disks"
import { DiskLifecycle } from "@/disk-retire"

// SMART on a drive: the verdict chip of the Storage rows and the Disks card,
// and the issue page's panel with the latest review and the test it judged.

type Shown = "watch" | "replace_soon" | "replace_now"

// Healthy is not here: a healthy drive shows no chip.
const CHIP: Record<Shown, { word: string; tone: string }> = {
  watch: { word: "watch", tone: "border-rule-strong text-ink-2" },
  replace_soon: { word: "replace soon", tone: "border-ochre font-semibold text-ochre" },
  replace_now: { word: "replace now", tone: "border-blaze bg-blaze font-bold text-surface" },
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

// The verdict of each disk by component, from /api/disks, for the Storage
// rows that carry a health score but not the verdict.
export const VerdictsContext = createContext<ReadonlyMap<string, string>>(new Map())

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

export const TRIGGER_WORD: Record<string, string> = { test: "after a test", manual: "asked", score_drop: "after a score drop" }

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

// useCanTest says whether the agent of the host can run a self-test, read
// once from the host's disk rows (smartTests) when the block opens. It does
// not follow the tick: the answer changes only with an agent update.
function useCanTest(node: string, component: string): boolean {
  const rows = useJSON<Pick<Disk, "id" | "smartTests">[]>(`/api/disks?host=${encodeURIComponent(node)}`, 0)
  return rows.data?.find((d) => d.id === component)?.smartTests === true
}

// splitReviews keeps the last review with a verdict as the latest, and a newer
// one that is waiting, deferred or failed apart, so a review in flight does
// not hide the verdict the drive has.
export function splitReviews(list: SmartReview[]): { latest?: SmartReview; newer?: SmartReview } {
  const latest = list.find((r) => r.state === "done")
  const newer = list.find((r) => r.state !== "done" && (!latest || r.id > latest.id))
  return { latest, newer }
}

function Actions({ node, component, canTest, onDone }: { node: string; component: string; canTest: boolean; onDone: () => void }) {
  const [busy, setBusy] = useState("")
  const [type, setType] = useState("short")
  const [note, setNote] = useState("")
  const canWrite = useCanWrite()
  const go = async (what: "review" | "test") => {
    setBusy(what)
    setNote("")
    const r =
      what === "review"
        ? await call(fetch, "POST", "/api/smart/reviews", { component })
        : await call(fetch, "POST", `/api/smart/hosts/${encodeURIComponent(node)}/run`, { disks: [component], type })
    setBusy("")
    if (r.ok) {
      setNote(what === "review" ? "Review queued" : "Test requested")
      onDone()
    } else setNote(r.message)
  }
  // The writes are for administrators; a viewer reads the verdict and the tests.
  if (!canWrite) return null
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Button type="button" size="sm" variant="outline" disabled={busy !== ""} onClick={() => go("review")}>
        Review now
      </Button>
      {canTest && (
        <>
          <label htmlFor={`smart-type-${component}`} className="sr-only">
            Test type
          </label>
          <Select id={`smart-type-${component}`} value={type} onChange={(e) => setType(e.target.value)} className="w-auto">
            <option value="short">Short test</option>
            <option value="long">Long test</option>
          </Select>
          <Button type="button" size="sm" variant="outline" disabled={busy !== ""} onClick={() => go("test")}>
            Test now
          </Button>
        </>
      )}
      {note && (
        <span role="status" className="text-[0.8125rem] text-ink-2">
          {note}
        </span>
      )}
    </div>
  )
}

function PastTests({ tests }: { tests: SmartTest[] }) {
  if (tests.length === 0) return null
  return (
    <div>
      <p className="text-xs text-ink-2">Past tests</p>
      <ul className="mt-0.5 space-y-0.5">
        {tests.map((t) => (
          <li key={t.id}>
            <SmartTestLine t={t} />
          </li>
        ))}
      </ul>
    </div>
  )
}

function PastReviews({ reviews }: { reviews: SmartReview[] }) {
  if (reviews.length === 0) return null
  return (
    <div>
      <p className="text-xs text-ink-2">Past reviews</p>
      <ul className="mt-0.5 space-y-0.5 text-[0.8125rem]">
        {reviews.map((r) => (
          <li key={r.id} className="flex flex-wrap items-baseline gap-x-2">
            <span className="font-mono text-xs text-ink-2">{when(r.finishedAt ?? r.createdAt, false)}</span>
            {r.state === "done" ? verdictText(r.verdict) ? <VerdictChip verdict={r.verdict} /> : <span>{r.verdict ?? "no verdict"}</span> : <span className="text-ink-2">{STATE_WORD[r.state] ?? r.state}</span>}
            <span className="text-ink-2">{TRIGGER_WORD[r.trigger] ?? r.trigger}</span>
            {r.summary && <span className="min-w-0 max-w-[65ch] truncate" title={r.summary}>{r.summary}</span>}
          </li>
        ))}
      </ul>
    </div>
  )
}

// What the agent knows of one drive: the last test, the latest review and,
// with full, the lists of past tests and reviews. The issue panel and the
// drive's block on the Storage screen both show it.
function SmartDetail({ node, component, tick, full }: { node: string; component: string; tick: number; full: boolean }) {
  const [version, setVersion] = useState(0)
  const n = tick + version * 1000003
  const q = `component=${encodeURIComponent(component)}`
  const reviews = useJSON<SmartReview[]>(`/api/smart/reviews?${q}&limit=6`, n)
  const tests = useJSON<SmartTest[]>(`/api/smart/tests?node=${encodeURIComponent(node)}&${q}&limit=50`, n)
  const canTest = useCanTest(node, component)
  if (reviews.signedOut || tests.signedOut) return <SignInAgain />
  if (reviews.error || tests.error) return <p className="px-4 py-3 text-[0.8125rem] text-ink-2">SMART data could not be loaded</p>
  if (!reviews.data || !tests.data) return <span aria-hidden className="skeleton m-4 h-16!" />
  const { latest, newer } = splitReviews(reviews.data)
  const judged = latest?.testId !== undefined ? tests.data.find((t) => t.id === latest.testId) : undefined
  const last = judged ?? tests.data[0]
  return (
    <div className="space-y-3 px-4 py-3">
      {last ? (
        <div>
          <p className="text-xs text-ink-2">{judged ? "Test the review judged" : "Last test"}</p>
          <SmartTestLine t={last} />
        </div>
      ) : (
        <p className="text-[0.8125rem] text-ink-2">No SMART test is stored for this drive</p>
      )}
      {newer && (
        <p role="status" className="text-[0.8125rem] text-ink-2">
          A newer review is {STATE_WORD[newer.state] ?? newer.state}
        </p>
      )}
      {latest ? <SmartReviewBlock review={latest} /> : <p className="text-[0.8125rem] text-ink-2">No review yet</p>}
      {full && <PastTests tests={tests.data.filter((t) => t.id !== last?.id).slice(0, 12)} />}
      {full && <PastReviews reviews={reviews.data.filter((r) => r.id !== latest?.id && r.id !== newer?.id)} />}
      <Actions node={node} component={component} canTest={canTest} onDone={() => setVersion((v) => v + 1)} />
    </div>
  )
}

// The drive's block on the Storage screen, opened from its row. It loads only
// while it is on screen.
export function SmartDriveBlock({ node, component, tick }: { node: string; component: string; tick: number }) {
  return (
    <section aria-label="SMART tests" className="border-t border-rule bg-sunk/40">
      <h3 className="px-4 pt-3 text-[0.8125rem] font-bold">SMART tests</h3>
      <SmartDetail node={node} component={component} tick={tick} full />
      <div className="px-4 pb-3">
        <DiskLifecycle node={node} component={component} tick={tick} />
      </div>
    </section>
  )
}

// The issue page's SMART panel: the latest review of the disk an issue is on
// and the test it judged, with the way to the drive on the Storage screen.
// Nothing for any other item.
export function SmartIssuePanel({ node, itemKey, tick }: { node: string; itemKey: string; tick: number }) {
  const component = diskOfItem(itemKey)
  if (!component || !node) return null
  return (
    <section aria-labelledby="smart-h" className="border border-rule-strong bg-surface">
      <h2 id="smart-h" className="border-b border-rule px-4 py-2.5 text-[0.9375rem] font-bold">
        SMART
      </h2>
      <SmartDetail node={node} component={component} tick={tick} full={false} />
      <p className="px-4 pb-3 text-[0.8125rem]">
        <a href={smartHash(node, component)} className="underline underline-offset-2">
          Open the drive in Storage
        </a>
      </p>
    </section>
  )
}
