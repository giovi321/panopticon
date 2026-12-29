import { createContext, useState, type ReactNode } from "react"
import { Play, ScanSearch } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Select } from "@/components/ui/input"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { ThinkingOrb, type TriageState } from "@/components/thinking-orb"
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
// and the panel with the agent's latest review, the evidence it weighed and
// the tests, on the drive's block in Storage and on the issue page.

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

// The orb of a review: the agent is at work while a review waits to run, it
// answered once a review is done, and a failed review is the no-entry disc.
// A deferred review waits for tomorrow, so the orb is idle.
export function reviewOrb(state: string | undefined): TriageState {
  if (state === "done") return "answered"
  if (state === "pending") return "thinking"
  if (state === "failed") return "failed"
  return "idle"
}

function duration(t: SmartTest): string {
  if (!t.startedAt || !t.endedAt) return ""
  const min = Math.round((Date.parse(t.endedAt) - Date.parse(t.startedAt)) / 60000)
  if (!Number.isFinite(min) || min < 0) return ""
  return min < 120 ? `${min} min` : `${Math.floor(min / 60)} h ${min % 60} min`
}

const RESULT_TONE: Record<string, string> = { failed: "font-bold text-blaze", aborted: "font-semibold text-ochre", timeout: "font-semibold text-ochre" }

function Result({ result }: { result: string }) {
  return <span className={cn(RESULT_TONE[result] ?? "text-ink-2")}>{result}</span>
}

// A signal is set in Mono when it is a SMART attribute or field name
// (Reallocated_Sector_Ct, smart_status), and in words otherwise ("Self-test",
// "Change since last review").
const isFieldName = (s: string) => /_/.test(s)

export function SmartTestLine({ t }: { t: SmartTest }) {
  return (
    <p className="flex flex-wrap items-baseline gap-x-2.5 text-[0.8125rem]">
      <span className="font-semibold">{t.type} test</span>
      <Result result={t.result} />
      <span className="tabular font-mono text-xs text-ink-2">{[when(t.endedAt ?? t.startedAt, false), duration(t)].filter(Boolean).join(", ")}</span>
    </p>
  )
}

function Verdict({ review: r }: { review: SmartReview }) {
  if (r.state !== "done") return <span className={cn(r.state === "failed" ? "font-semibold text-ochre" : "text-ink-2")}>{STATE_WORD[r.state] ?? r.state}</span>
  if (verdictText(r.verdict)) return <VerdictChip verdict={r.verdict} />
  return <span className="text-ink-2">{r.verdict === "healthy" ? "healthy" : "no verdict"}</span>
}

function Evidence({ reasons }: { reasons: NonNullable<SmartReview["reasons"]> }) {
  const major = reasons.filter((x) => x.weight === "major")
  const other = reasons.filter((x) => x.weight !== "major")
  const grouped = major.length > 0 && other.length > 0
  const rows = (list: typeof reasons, from: number) =>
    list.map((x, i) => (
      <TableRow key={from + i} className="block py-1.5 hover:bg-transparent @lg:table-row @lg:py-0">
        <TableCell className={cn("block py-0 align-top text-[0.8125rem] [overflow-wrap:anywhere] @lg:table-cell @lg:w-[34%] @lg:py-1.5", x.signal && isFieldName(x.signal) ? "font-mono font-medium" : "font-semibold")}>{x.signal}</TableCell>
        <TableCell className="block py-0.5 align-top text-[0.8125rem] text-ink-2 @lg:table-cell @lg:py-1.5">{x.evidence}</TableCell>
      </TableRow>
    ))
  const group = (label: string) => (
    <TableRow className="block border-b-0 hover:bg-transparent @lg:table-row">
      <TableHead colSpan={2} scope="colgroup" className="block h-auto pt-3 pb-1 @lg:table-cell">
        {label}
      </TableHead>
    </TableRow>
  )
  return (
    <div className="@container border border-rule-strong bg-surface">
      <Table>
        <caption className="sr-only">Evidence the review weighed</caption>
        <TableHeader className="hidden @lg:table-header-group">
          <TableRow className="border-b border-rule-strong hover:bg-transparent">
            <TableHead scope="col">Signal</TableHead>
            <TableHead scope="col">Reading</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {grouped && group("Decides the verdict")}
          {rows(major.length > 0 ? major : other, 0)}
          {grouped && group("Other readings")}
          {grouped && rows(other, major.length)}
        </TableBody>
      </Table>
    </div>
  )
}

// SmartReviewBlock is the agent's review of a drive: its orb and verdict, the
// meta line, the summary and next steps in the agent's panel, and the evidence.
export function SmartReviewBlock({ review: r }: { review: SmartReview }) {
  const reasons = Array.isArray(r.reasons) ? r.reasons : []
  const actions = Array.isArray(r.actions) ? r.actions : []
  const at = when(r.finishedAt ?? r.createdAt, false)
  return (
    <div className="space-y-3">
      <div className="flex items-start gap-3">
        <ThinkingOrb state={reviewOrb(r.state)} size={20} className="mt-0.5" />
        <div className="min-w-0 space-y-0.5">
          <p className="flex flex-wrap items-baseline gap-x-2.5 gap-y-1">
            <span className="text-[0.9375rem] font-bold">Agent review</span>
            <Verdict review={r} />
          </p>
          <p className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5 text-xs text-ink-2">
            {r.confidence && <span>{r.confidence} confidence</span>}
            {r.arrayRisk && r.arrayRisk !== "none" && <span className="font-semibold text-ochre">array risk {r.arrayRisk}</span>}
            {TRIGGER_WORD[r.trigger] && <span>{TRIGGER_WORD[r.trigger]}</span>}
            {at && <span className="tabular font-mono">{at}</span>}
            {r.costUsd ? <span className="tabular font-mono">USD {r.costUsd.toFixed(2)}</span> : null}
          </p>
        </div>
      </div>
      {(r.summary || actions.length > 0) && (
        <div className="space-y-2 bg-alpine-wash px-3 py-2.5">
          <p className="text-xs font-bold text-alpine">Agent</p>
          {r.summary && <p className="max-w-[70ch] text-sm leading-relaxed">{r.summary}</p>}
          {actions.length > 0 && (
            <div>
              <p className="text-xs font-semibold text-ink-2">Next steps</p>
              <ol className="mt-1 max-w-[70ch] list-decimal space-y-0.5 pl-5 text-[0.8125rem] marker:font-mono marker:text-ink-3">
                {actions.map((a, i) => (
                  <li key={i}>{a}</li>
                ))}
              </ol>
            </div>
          )}
        </div>
      )}
      {reasons.length > 0 && <Evidence reasons={reasons} />}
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

// The decision row: the self-test on the left in outline buttons, the review
// on the right as the agent's button with its orb, as in an issue thread.
function Actions({ node, component, canTest, reviewing, onDone }: { node: string; component: string; canTest: boolean; reviewing: boolean; onDone: () => void }) {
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
      setNote(what === "review" ? "Review queued. The agent's answer replaces the one above." : "Test requested. The result shows under Tests when the drive finishes it.")
      onDone()
    } else setNote(r.message)
  }
  // The writes are for administrators; a viewer reads the verdict and the tests.
  if (!canWrite) return null
  const thinking = busy === "review" || reviewing
  return (
    <div className="space-y-1.5 border-t border-rule pt-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          {canTest && (
            <>
              <label htmlFor={`smart-type-${component}`} className="sr-only">
                Test type
              </label>
              <Select id={`smart-type-${component}`} value={type} onChange={(e) => setType(e.target.value)} className="h-8 w-auto text-[0.8125rem]">
                <option value="short">Short test</option>
                <option value="long">Long test</option>
              </Select>
              <Button type="button" size="sm" variant="outline" disabled={busy !== ""} onClick={() => go("test")}>
                <Play aria-hidden /> Test now
              </Button>
            </>
          )}
        </div>
        <span className="flex items-center gap-2">
          <ThinkingOrb state={thinking ? "thinking" : "idle"} size={18} />
          <Button type="button" size="sm" variant="agent" disabled={busy !== "" || reviewing} onClick={() => go("review")}>
            <ScanSearch aria-hidden /> Review now
          </Button>
        </span>
      </div>
      {note && (
        <p role="status" className="text-[0.8125rem] text-ink-2">
          {note}
        </p>
      )}
    </div>
  )
}

function History({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section aria-label={title}>
      <h4 className="mb-1 text-xs font-semibold text-ink-2">{title}</h4>
      <div className="border border-rule-strong bg-surface">{children}</div>
    </section>
  )
}

function PastTests({ tests }: { tests: SmartTest[] }) {
  if (tests.length === 0) return null
  return (
    <Table>
      <caption className="sr-only">Earlier tests</caption>
      <TableHeader>
        <TableRow className="hover:bg-transparent">
          <TableHead scope="col">Finished</TableHead>
          <TableHead scope="col">Test</TableHead>
          <TableHead scope="col" className="text-right">
            Took
          </TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {tests.map((t) => (
          <TableRow key={t.id}>
            <TableCell className="tabular whitespace-nowrap font-mono text-xs text-ink-2">{when(t.endedAt ?? t.startedAt, false)}</TableCell>
            <TableCell className="text-[0.8125rem]">
              {t.type} <Result result={t.result} />
            </TableCell>
            <TableCell className="tabular whitespace-nowrap text-right font-mono text-xs text-ink-2">{duration(t) || "–"}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

function PastReviews({ reviews }: { reviews: SmartReview[] }) {
  if (reviews.length === 0) return null
  return (
    <ul className="divide-y divide-rule">
      {reviews.map((r) => (
        <li key={r.id} className="flex gap-2.5 px-3 py-2">
          <ThinkingOrb state={reviewOrb(r.state)} size={14} className="mt-0.5" />
          <div className="min-w-0 flex-1">
            <p className="flex flex-wrap items-baseline gap-x-2.5 text-[0.8125rem]">
              <span className="tabular font-mono text-xs text-ink-2">{when(r.finishedAt ?? r.createdAt, false)}</span>
              <Verdict review={r} />
              <span className="text-xs text-ink-2">{TRIGGER_WORD[r.trigger] ?? r.trigger}</span>
            </p>
            {r.summary && (
              <p className="mt-0.5 line-clamp-2 text-[0.8125rem] text-ink-2" title={r.summary}>
                {r.summary}
              </p>
            )}
          </div>
        </li>
      ))}
    </ul>
  )
}

// What the agent knows of one drive: the latest review with its evidence, the
// last test and, with full, the earlier tests and reviews beside it from
// 56rem of width. The issue panel and the drive's block in Storage both show it.
function SmartDetail({ node, component, tick, full }: { node: string; component: string; tick: number; full: boolean }) {
  const [version, setVersion] = useState(0)
  const n = tick + version * 1000003
  const q = `component=${encodeURIComponent(component)}`
  const reviews = useJSON<SmartReview[]>(`/api/smart/reviews?${q}&limit=6`, n)
  const tests = useJSON<SmartTest[]>(`/api/smart/tests?node=${encodeURIComponent(node)}&${q}&limit=50`, n)
  const canTest = useCanTest(node, component)
  if (reviews.signedOut || tests.signedOut) return <SignInAgain />
  if (reviews.error || tests.error) return <p className="px-4 py-3 text-[0.8125rem] text-ink-2">SMART data could not be loaded. The panel retries with the next refresh.</p>
  if (!reviews.data || !tests.data) return <span aria-hidden className="skeleton m-4 h-16!" />
  const { latest, newer } = splitReviews(reviews.data)
  const judged = latest?.testId !== undefined ? tests.data.find((t) => t.id === latest.testId) : undefined
  const last = judged ?? tests.data[0]
  const pastTests = full ? tests.data.filter((t) => t.id !== last?.id).slice(0, 12) : []
  const pastReviews = full ? reviews.data.filter((r) => r.id !== latest?.id && r.id !== newer?.id) : []
  return (
    <div className="@container space-y-3 px-4 py-3">
      <div className={cn("grid gap-x-8 gap-y-4", full && "@4xl:grid-cols-[1.45fr_1fr]")}>
        <div className="min-w-0 space-y-3">
          {newer && (
            <p role="status" className="flex items-center gap-2 text-[0.8125rem] text-ink-2">
              <ThinkingOrb state={reviewOrb(newer.state)} size={14} />A newer review is {STATE_WORD[newer.state] ?? newer.state}
            </p>
          )}
          {latest ? (
            <SmartReviewBlock review={latest} />
          ) : (
            <p className="flex items-center gap-2 text-[0.8125rem] text-ink-2">
              <ThinkingOrb state="idle" size={14} />
              No review yet
            </p>
          )}
        </div>
        <div className="min-w-0 space-y-4">
          <section aria-label={judged ? "Test the review judged" : "Last test"}>
            <h4 className="mb-1 text-xs font-semibold text-ink-2">{judged ? "Test the review judged" : "Last test"}</h4>
            {last ? <SmartTestLine t={last} /> : <p className="text-[0.8125rem] text-ink-2">No SMART test is stored for this drive</p>}
          </section>
          {pastTests.length > 0 && (
            <History title="Earlier tests">
              <PastTests tests={pastTests} />
            </History>
          )}
          {pastReviews.length > 0 && (
            <History title="Earlier reviews">
              <PastReviews reviews={pastReviews} />
            </History>
          )}
        </div>
      </div>
      <Actions node={node} component={component} canTest={canTest} reviewing={newer?.state === "pending"} onDone={() => setVersion((v) => v + 1)} />
    </div>
  )
}

// The drive's block on the Storage screen, opened from its row. It loads only
// while it is on screen.
export function SmartDriveBlock({ node, component, tick }: { node: string; component: string; tick: number }) {
  return (
    <section aria-label="SMART tests" className="border-t border-rule bg-sunk/40">
      <h3 className="px-4 pt-3 text-[0.9375rem] font-bold">
        SMART tests
      </h3>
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
