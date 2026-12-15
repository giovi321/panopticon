import { useEffect, useRef, useState, type RefObject } from "react"
import { History } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Select } from "@/components/ui/input"
import { useJSON } from "@/lib/data"
import { clock } from "@/lib/issues"
import { parseCondition, type Severity } from "@/lib/rules"
import {
  bars,
  dayTicks,
  drawnItems,
  fmtValue,
  lasted,
  outcome,
  sourceLabel,
  sourceOption,
  sourceSentence,
  testURL,
  tickText,
  valueRange,
  type HistorySources,
  type TestResult,
} from "@/lib/ruletest"
import { sourceChoices } from "@/lib/history-sources"
import { cn } from "@/lib/utils"

// Test against last 7 days: replays the draft rule over the history of the
// items it matches (Home Assistant, OpenObserve or the own history) and
// draws when issues would have opened and closed, above the hysteresis
// preview.

type State =
  | { kind: "idle" }
  | { kind: "loading" }
  | { kind: "error"; text: string }
  | { kind: "done"; res: TestResult; body: string }

async function post(url: string, body: unknown): Promise<{ ok: boolean; status: number; body: unknown }> {
  const r = await fetch(url, {
    method: "POST",
    headers: { Accept: "application/json", "Content-Type": "application/json" },
    body: JSON.stringify(body),
  })
  const text = await r.text()
  let parsed: unknown = text
  try {
    parsed = text ? JSON.parse(text) : null
  } catch {
    /* plain text, such as "rule tests are off: no history source" */
  }
  return { ok: r.ok, status: r.status, body: parsed }
}

function failure(status: number, b: unknown): string {
  if (status === 401) return "Your session has ended. Sign in again, then test again."
  if (b && typeof b === "object" && "error" in b) return String((b as { error: unknown }).error).replace(/^invalid[:\n]\s*/, "")
  if (typeof b === "string" && b.trim()) return b.trim()
  return `The server answered ${status}.`
}

export function RuleTest({
  ruleId,
  autoRun = false,
  body,
  extra,
  availability,
  raise,
  clear,
  worse,
  severity,
}: {
  ruleId: number | null
  autoRun?: boolean
  body: Record<string, unknown>
  // extra is merged into the posted body: an override or removeOverrides
  // next to the draft rule.
  extra?: Record<string, unknown>
  availability: boolean
  raise: string
  clear: string
  worse: string
  severity: Severity
}) {
  const sources = useJSON<HistorySources>("/api/history/sources", 0)
  const [source, setSource] = useState("auto")
  const [st, setSt] = useState<State>({ kind: "idle" })
  const order = sources.data?.order ?? []
  const labels = sources.data?.labels
  const off = sources.data !== null && !sources.data.enabled
  const key = JSON.stringify([body, extra ?? null])

  async function run() {
    setSt({ kind: "loading" })
    try {
      const res = await post(testURL(ruleId), { ...extra, rule: body, days: 7, source })
      if (res.ok) setSt({ kind: "done", res: res.body as TestResult, body: key })
      else setSt({ kind: "error", text: failure(res.status, res.body) })
    } catch {
      setSt({ kind: "error", text: "Panopticon did not answer. Check that it is running, then test again." })
    }
  }

  // A deep link (#/rules/<id>/test) runs the test once on open.
  const ran = useRef(false)
  useEffect(() => {
    if (autoRun && !availability && !ran.current) {
      ran.current = true
      run()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [autoRun, availability])

  const sectionH = "mb-2 text-[0.75rem] font-semibold uppercase tracking-[0.04em] text-ink-2"
  return (
    <section aria-labelledby="rt-h" className="space-y-3">
      <h3 id="rt-h" className={sectionH}>
        Test against history
      </h3>
      {availability ? (
        <p className="text-[0.8125rem] text-ink-2">
          A test replays item values. An availability rule watches whether hosts are up, which has no history yet, so it cannot be tested.
        </p>
      ) : off ? (
        <p className="text-[0.8125rem] text-ink-2">
          Tests are off: no history source is configured. Add a Home Assistant or OpenObserve integration under Settings &gt; Integrations and list it under Settings &gt; History sources, or keep the own history on.
        </p>
      ) : (
        <div className="flex flex-wrap items-end gap-2">
          {order.length > 1 && (
            <div className="min-w-0 flex-1 basis-48">
              <label htmlFor="rt-src" className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
                Source
              </label>
              <Select id="rt-src" value={source} onChange={(e) => setSource(e.target.value)}>
                {sourceChoices(sources.data).map((s) => (
                  <option key={s} value={s}>
                    {sourceOption(s, order, labels)}
                  </option>
                ))}
              </Select>
            </div>
          )}
          <Button type="button" variant="outline" size="sm" className="h-9" onClick={run} disabled={st.kind === "loading"}>
            <History aria-hidden /> {st.kind === "loading" ? "Replaying 7 days" : "Test against last 7 days"}
          </Button>
        </div>
      )}

      <div aria-live="polite">
        {st.kind === "loading" && (
          <div className="border border-rule-strong bg-surface p-3" aria-busy="true">
            <p className="text-[0.8125rem] text-ink-2">Reading history and replaying the rule on the engine. This can take a few seconds.</p>
            <span className="skeleton mt-3 h-24 w-full" aria-hidden />
          </div>
        )}
        {st.kind === "error" && (
          <div role="alert" className="border border-blaze bg-blaze-wash p-3 text-sm">
            <p className="font-semibold text-blaze">The test did not run</p>
            <p className="mt-1 text-ink-2">{st.text}</p>
          </div>
        )}
        {st.kind === "done" && (
          <Outcome res={st.res} labels={st.res.labels ?? labels} stale={st.body !== key} raise={raise} clear={clear} worse={worse} severity={severity} />
        )}
      </div>
    </section>
  )
}

const X0 = 34
const LANE = 9

// useWidth follows an element's width, so the chart is drawn at its real
// size and its 11px labels stay 11px on a phone.
function useWidth(fallback: number): [RefObject<HTMLDivElement | null>, number] {
  const ref = useRef<HTMLDivElement | null>(null)
  const [w, setW] = useState(fallback)
  useEffect(() => {
    const el = ref.current
    if (!el || typeof ResizeObserver === "undefined") return
    const ro = new ResizeObserver(([e]) => setW(Math.round(e.contentRect.width)))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  return [ref, w]
}

// axisLabels are the values written on the scale: the levels first, then
// the top and bottom, each dropped when it would touch one already placed.
function axisLabels(levels: number[], lo: number, hi: number, y: (v: number) => number): { v: number; level: boolean }[] {
  const out: { v: number; level: boolean }[] = []
  for (const [v, level] of [...levels.map((v) => [v, true] as const), [hi, false] as const, [lo, false] as const]) {
    if (out.some((o) => o.v === v || Math.abs(y(o.v) - y(v)) < 11)) continue
    out.push({ v, level })
  }
  return out
}

function fmtAxis(v: number): string {
  return Number.isInteger(v) ? String(v) : String(Math.round(v))
}

function Outcome({ res, labels, stale, raise, clear, worse, severity }: { res: TestResult; labels?: Record<string, string>; stale: boolean; raise: string; clear: string; worse: string; severity: Severity }) {
  const [box, width] = useWidth(520)
  const W = Math.max(300, width)
  const X1 = W - 6
  const r = parseCondition(raise)
  const c = parseCondition(clear)
  const w = parseCondition(worse)
  const levels = [r, c, w].filter((x): x is NonNullable<typeof x> => !!x && !x.bool).map((x) => x.value)
  const items = drawnItems(res)
  const units = [...new Set(res.items.map((i) => i.unit ?? ""))]
  const unit = units.length === 1 ? units[0] : ""
  const [lo, hi] = valueRange(items, levels)
  const issueItems = [...new Set(res.issues.map((p) => p.item))].slice(0, 5)
  const lanes = Math.max(issueItems.length, 1)
  const PT = 8 // plot top, below the lanes
  const top = PT + lanes * LANE + 10
  const bot = top + 132
  const H = bot + 20
  const y = (v: number) => top + ((hi - v) / (hi - lo || 1)) * (bot - top)
  const from = Date.parse(res.from)
  const to = Date.parse(res.to)
  const xt = (iso: string) => X0 + ((Date.parse(iso) - from) / (to - from || 1)) * (X1 - X0)
  const bs = bars(res, X0, X1)
  const sev = severity === "critical" ? "var(--blaze)" : "var(--ochre)"
  const days = dayTicks(res.from, res.to)
  // "Wed 2" where a day is wide enough for it, the day number on a phone
  const roomy = (X1 - X0) / Math.max(days.length + 1, 1) >= 52
  const DAY = new Intl.DateTimeFormat(undefined, roomy ? { weekday: "short", day: "numeric" } : { day: "numeric" })
  const shown = res.issues.slice(0, 12)

  return (
    <figure className={cn("border border-rule-strong bg-surface", stale && "border-dashed")}>
      <div className="border-b border-rule px-3 py-2.5">
        <p className="text-[0.9375rem] font-bold leading-snug">{outcome(res)}</p>
        <p className="mt-0.5 text-[0.8125rem] text-ink-2">
          {sourceSentence(res, labels)}{" "}
          {res.requested !== "auto" && <>Only {sourceLabel(res.requested, labels)} was asked. </>}
          Replayed from <span className="whitespace-nowrap font-mono tabular text-ink">{clock(res.from)}</span> to <span className="whitespace-nowrap font-mono tabular text-ink">{clock(res.to)}</span>, every <span className="whitespace-nowrap font-mono tabular">{tickText(res.tick)}</span>.
        </p>
        {stale && <p className="mt-1 text-[0.8125rem] font-semibold text-ink">The rule changed since this test. Test again to see the new levels.</p>}
      </div>

      {items.length > 0 && (
        <div ref={box} className="px-3 pt-2">
          <svg viewBox={`0 0 ${W} ${H}`} className="block h-auto w-full" fontSize="11" fontFamily="var(--font-mono)" role="img"
            aria-label={`${outcome(res)} Timeline of ${items.length} items with the raise and clear levels.`}>
            <defs>
              <pattern id="rt-hatch" width="5" height="5" patternUnits="userSpaceOnUse" patternTransform="rotate(135)">
                <line x1="0" y1="0" x2="0" y2="5" stroke="var(--rule-strong)" strokeWidth="1" />
              </pattern>
            </defs>
            {/* day grid */}
            {days.map((d) => {
              const x = xt(d.toISOString())
              return (
                <g key={d.getTime()}>
                  <line x1={x} x2={x} y1={PT} y2={bot} stroke="var(--rule)" />
                  <text x={x + 3} y={H - 6} fill="var(--ink-3)">{DAY.format(d)}</text>
                </g>
              )
            })}
            {/* issue lanes: one per item, a finger sign whose tip points on while still open */}
            {issueItems.length === 0 && <text x={X0} y={PT + 7} fill="var(--ink-3)" fontFamily="var(--font-sans)">no issue</text>}
            {bs.map((b, i) => {
              if (!issueItems.includes(b.item)) return null
              const ly = PT + issueItems.indexOf(b.item) * LANE
              const h = LANE - 3
              const tip = b.open ? 5 : 0
              const wx = b.worseX ?? b.x1
              const pts = (a: number, z: number, pointed: boolean) =>
                pointed ? `${a},${ly} ${z - tip},${ly} ${z},${ly + h / 2} ${z - tip},${ly + h} ${a},${ly + h}` : `${a},${ly} ${z},${ly} ${z},${ly + h} ${a},${ly + h}`
              return (
                <g key={i}>
                  <title>{`${res.issues[i].node} ${res.issues[i].key}: opened ${clock(res.issues[i].opened)}${res.issues[i].closed ? `, closed ${clock(res.issues[i].closed)}` : ", still open"}`}</title>
                  {/* the lane's own span shades the plot behind the lines */}
                  <rect x={b.x0} y={top} width={Math.max(b.x1 - b.x0, 1)} height={bot - top} fill={b.severity === "critical" && b.worseX === null ? "var(--blaze-wash)" : "var(--ochre-wash)"} />
                  {b.worseX !== null ? (
                    <>
                      <polygon points={pts(b.x0, wx, false)} fill="var(--ochre)" />
                      <polygon points={pts(wx, Math.max(b.x1, wx + tip + 1), b.open)} fill="var(--blaze)" />
                    </>
                  ) : (
                    <polygon points={pts(b.x0, Math.max(b.x1, b.x0 + tip + 1), b.open)} fill={b.severity === "critical" ? "var(--blaze)" : "var(--ochre)"} />
                  )}
                </g>
              )
            })}
            {/* scale */}
            {axisLabels(levels, lo, hi, y).map((l) => (
              <text key={l.v} x={X0 - 4} y={y(l.v) + 3.5} textAnchor="end" fill={l.level ? "var(--ink-2)" : "var(--ink-3)"}>
                {fmtAxis(l.v)}
              </text>
            ))}
            <line x1={X0} x2={X1} y1={bot} y2={bot} stroke="var(--rule-strong)" />
            {/* levels */}
            {r && c && !r.bool && !c.bool && r.value !== c.value && (
              <rect x={X0} width={X1 - X0} y={Math.min(y(r.value), y(c.value))} height={Math.abs(y(r.value) - y(c.value))} fill="url(#rt-hatch)" />
            )}
            {w && !w.bool && <line x1={X0} x2={X1} y1={y(w.value)} y2={y(w.value)} stroke="var(--ink-2)" strokeDasharray="4 3" />}
            {c && !c.bool && <line x1={X0} x2={X1} y1={y(c.value)} y2={y(c.value)} stroke="var(--ink)" strokeWidth="1" />}
            {r && !r.bool && <line x1={X0} x2={X1} y1={y(r.value)} y2={y(r.value)} stroke={sev} strokeWidth="2" />}
            {/* values: the band between each bucket's low and high */}
            {items.map((it) => {
              const half = (X1 - X0) / 168 / 2
              const up = it.buckets.map((b) => `${(xt(b.t) + half).toFixed(1)},${y(b.max).toFixed(1)}`)
              const down = [...it.buckets].reverse().map((b) => `${(xt(b.t) + half).toFixed(1)},${y(b.min).toFixed(1)}`)
              return (
                <g key={it.item}>
                  <title>{`${it.node} ${it.key} (${sourceLabel(it.source, labels)})`}</title>
                  <polygon points={[...up, ...down].join(" ")} fill="var(--ink-3)" fillOpacity="0.18" />
                  <polyline points={up.join(" ")} fill="none" stroke="var(--ink-2)" strokeWidth="1" strokeLinejoin="round" />
                </g>
              )
            })}
            {unit && <text x={X0 - 4} y={bot + 15} textAnchor="end" fill="var(--ink-3)">{unit}</text>}
          </svg>
          <p className="pb-2 text-[0.75rem] text-ink-3">
            {issueItems.length > 0 ? "Bars: when an issue was open, one row per item; a pointed end is still open. " : ""}
            {items.length < res.items.length ? `Lines for ${items.length} of ${res.items.length} items. ` : ""}
            Lines show each hour's low and high.
          </p>
        </div>
      )}

      {shown.length > 0 && (
        <ol className="divide-y divide-rule border-t border-rule">
          {shown.map((p, i) => (
            <li key={i} className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 px-3 py-2 text-[0.8125rem]">
              <span className="min-w-0 truncate font-mono text-ink" title={p.item}>
                {p.node} <span className="text-ink-2">{p.key}</span>
              </span>
              <span className={cn("font-semibold", p.severity === "critical" ? "text-blaze" : "text-ochre")}>{p.severity}</span>
              <span className="col-span-2 text-ink-2">
                Opened <span className="whitespace-nowrap font-mono tabular text-ink">{clock(p.opened)}</span> at <span className="whitespace-nowrap font-mono tabular text-ink">{fmtValue(p.openedValue, res.items.find((x) => x.item === p.item)?.unit)}</span>
                {p.worse && (
                  <>
                    , worse <span className="whitespace-nowrap font-mono tabular text-ink">{clock(p.worse)}</span>
                  </>
                )}
                {p.closed ? (
                  <>
                    , closed <span className="whitespace-nowrap font-mono tabular text-ink">{clock(p.closed)}</span> at <span className="whitespace-nowrap font-mono tabular text-ink">{fmtValue(p.closedValue, res.items.find((x) => x.item === p.item)?.unit)}</span>
                  </>
                ) : (
                  ", still open at the end"
                )}
                . Lasted <span className="whitespace-nowrap font-mono tabular text-ink">{lasted(p, res.to)}</span>
              </span>
            </li>
          ))}
          {res.issues.length > shown.length && <li className="px-3 py-2 text-[0.8125rem] text-ink-2">and {res.issues.length - shown.length} more</li>}
        </ol>
      )}

      {res.notes.length > 0 && (
        <ul className="space-y-1 border-t border-rule px-3 py-2 text-[0.8125rem] text-ink-2">
          {res.notes.map((n, i) => (
            <li key={i}>{n}</li>
          ))}
        </ul>
      )}

      {res.items.length > 0 && (
        <details className="border-t border-rule px-3 py-2 text-[0.8125rem]">
          <summary className="cursor-pointer font-semibold text-ink-2 hover:text-ink">Source per item ({res.items.length})</summary>
          <ul className="mt-2 space-y-1.5">
            {res.items.map((it) => (
              <li key={it.item} className="min-w-0">
                <span className="font-mono text-ink">{it.node} {it.key}</span>{" "}
                <span className="text-ink-2">{sourceLabel(it.source, labels)}</span>
                {it.ref && <span className="block truncate font-mono text-[0.75rem] text-ink-3" title={it.ref}>{it.ref}</span>}
                {it.note && <span className="block text-[0.75rem] text-ink-3">{it.note}</span>}
              </li>
            ))}
          </ul>
        </details>
      )}
    </figure>
  )
}
