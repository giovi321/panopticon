import { useEffect, useId, useMemo, useState } from "react"
import { ArrowRight, Bell, ChevronDown, EyeOff, MessageSquareText } from "lucide-react"
import { LimitMeter } from "@/components/limit-meter"
import { MuteUntil } from "@/components/mute-until"
import { RuleTest } from "@/components/rule-test"
import { ThinkingOrb, TRIAGE_LABEL } from "@/components/thinking-orb"
import { Button } from "@/components/ui/button"
import { Dialog } from "@/components/ui/dialog"
import { Field, Input } from "@/components/ui/input"
import { useJSON } from "@/lib/data"
import {
  checkBody,
  parseDur,
  opOf,
  limitText,
  savedText,
  draftKey,
  limitValue,
  meterRange,
  needsOwnDialog,
  routeLine,
  saveSteps,
  scopeChoices,
  wasText,
  withLimitValue,
  groupState,
  type SaveStep,
  type Scope,
} from "@/lib/actions"
import { endHold, HOLD_QUICK, HOLD_WORDS, setHold } from "@/lib/holds"
import { useCanWrite } from "@/lib/role"
import { clock, isoTime, localRef, stateOf, useAskAgent, useDecide, type CheckResult, type Issue, type IssueRule, type Limits } from "@/lib/issues"
import { call, errorText } from "@/lib/map"
import { activeUntil, untilText } from "@/lib/mute"
import { dur, type Severity } from "@/lib/rules"
import { cn } from "@/lib/utils"

// The Actions section of the issue page: what the owner can do about this
// issue, in four groups. Notifications (mute, ignore), Node (hold), Rule
// (change the limits, test, save) and Agent (ask). It stands above the
// thread; on a phone the rule editor stays folded until asked for.

const sectionH = "text-[0.875rem] font-bold"
const ctxText = "text-[0.8125rem] text-ink-2"

function useMediaQuery(query: string): boolean {
  const get = () => (typeof window !== "undefined" && typeof window.matchMedia === "function" ? window.matchMedia(query).matches : true)
  const [match, setMatch] = useState(get)
  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return
    const m = window.matchMedia(query)
    const on = () => setMatch(m.matches)
    on()
    m.addEventListener("change", on)
    return () => m.removeEventListener("change", on)
  }, [query])
  return match
}

function joinWords(a: string[]): string {
  if (a.length <= 1) return a.join("")
  return `${a.slice(0, -1).join(", ")} and ${a[a.length - 1]}`
}

function Group({ title, ctx, children, id }: { title: string; ctx?: React.ReactNode; children: React.ReactNode; id: string }) {
  return (
    <div role="group" aria-labelledby={id} className="border-b border-rule px-4 py-3 last:border-b-0">
      <div className="mb-2 flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5">
        <h3 id={id} className={sectionH}>
          {title}
        </h3>
        {ctx !== undefined && <span className={cn(ctxText, "min-w-0 break-words")}>{ctx}</span>}
      </div>
      {children}
    </div>
  )
}

const help = "mt-2 max-w-[60ch] text-[0.8125rem] text-ink-2"

export function IssueActions({ issue, tick, refresh }: { issue: Issue; tick: number; refresh: () => void }) {
  // A viewer reads the issue and its thread: every action is for administrators.
  if (!useCanWrite()) return null
  return (
    <section aria-labelledby="actions-h" className="min-w-0 border border-ink bg-surface">
      <h2 id="actions-h" className="border-b border-rule px-4 py-2.5 text-[0.9375rem] font-bold">
        Actions
      </h2>
      <NotificationsGroup issue={issue} refresh={refresh} />
      <NodeGroup issue={issue} tick={tick} refresh={refresh} />
      <RuleGroup issue={issue} tick={tick} refresh={refresh} />
      <AgentGroup issue={issue} refresh={refresh} />
    </section>
  )
}

// ---------------------------------------------------------- notifications

export function NotificationsGroup({ issue: p, refresh }: { issue: Issue; refresh: () => void }) {
  const { decide, busy, error } = useDecide(localRef(p), refresh)
  const s = stateOf(p)
  const closed = s === "resolved"
  const r = p.rule
  const now = new Date()
  const ruleMuted = r ? activeUntil(r.mutedUntil, now) : null
  return (
    <Group id="act-notify" title="Notifications" ctx={r?.routes ? routeLine(r.routes, r.digest) : undefined}>
      <div className="flex flex-wrap items-center gap-2">
        {!closed && s !== "ignored" && (
          <MuteUntil
            until={s === "snoozed" ? p.snoozedUntil : null}
            subject={`issue ${p.title}`}
            busy={busy}
            error={error}
            onMute={async (at) => (await decide({ kind: "snooze", until: at.toISOString() })) !== false}
            onUnmute={async () => (await decide({ kind: "unsnooze" })) !== false}
          />
        )}
        {s === "ignored" && (
          <Button variant="outline" size="sm" disabled={busy} onClick={() => decide({ kind: "unsnooze" })}>
            <Bell aria-hidden /> Stop ignoring
          </Button>
        )}
        {s !== "ignored" && (
          <Button variant="outline" size="sm" disabled={busy || closed} onClick={() => decide({ kind: "ignore" })}>
            <EyeOff aria-hidden /> Ignore
          </Button>
        )}
      </div>
      <p className={help}>Mute stops pages and reminders until the time you pick; the issue stays open. Ignore keeps it out of the counts until it resolves.</p>
      {ruleMuted && r && (
        <p className={help}>
          <a href={`#/rules/${r.id}`} className="underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
            Rule muted until <span className="tabular font-mono font-semibold text-ink">{untilText(ruleMuted, now)}</span>
          </a>
        </p>
      )}
      {error && (
        <p role="alert" className="mt-2 text-sm font-semibold text-blaze">
          {error}
        </p>
      )}
    </Group>
  )
}

// ------------------------------------------------------------------- node

type MapNode = { id: string; name: string }

function useNode(p: Issue, tick: number): { id: string; name: string } | null {
  const map = useJSON<{ nodes: MapNode[] }>("/api/map", tick)
  if (!p.node) return null
  const l = p.node.toLowerCase()
  const n = map.data?.nodes?.find((x) => x.id === l || x.name.toLowerCase() === l)
  return { id: n?.id ?? p.node, name: n?.name ?? p.node }
}

export function NodeGroup({ issue: p, tick, refresh }: { issue: Issue; tick: number; refresh: () => void }) {
  const node = useNode(p, tick)
  const facts = p.nodeFacts
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  if (!node) return null
  const now = new Date()
  const heldEnd = activeUntil(facts?.heldUntil, now)
  const others = facts?.others ?? []

  async function hold(until: Date, note: string) {
    setError(null)
    const r = await setHold(node!.id, until, note)
    if (!r.ok) setError(`Hold not set: ${errorText(r)}`)
    refresh()
    return r.ok
  }
  async function release() {
    setBusy(true)
    setError(null)
    const r = await endHold(node!.id)
    setBusy(false)
    if (!r.ok) setError(`Hold not ended: ${errorText(r)}`)
    refresh()
    return r.ok
  }

  const n = facts?.openIssues
  return (
    <Group
      id="act-node"
      title="Node"
      ctx={
        <>
          <span className="font-mono text-ink">{node.name}</span>
          {n !== undefined && `, ${n} open ${n === 1 ? "issue" : "issues"}`}
        </>
      }
    >
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        {heldEnd ? (
          <>
            <p role="status" className="min-w-0 text-[0.8125rem]">
              Held until <span className="tabular font-mono font-semibold">{untilText(heldEnd, now)}</span>
            </p>
            <Button type="button" variant="outline" size="sm" disabled={busy} onClick={release}>
              End hold
            </Button>
          </>
        ) : (
          <MuteUntil
            subject={`node ${node.name}`}
            words={{ ...HOLD_WORDS, button: "Put node on hold" }}
            quick={HOLD_QUICK}
            note={{ label: "Note (optional)", max: 500 }}
            error={error}
            iconOnly={false}
            onMute={(at, note) => hold(at, note)}
            onUnmute={release}
          />
        )}
        <a href={`#/map/node/${encodeURIComponent(node.id)}`} className="inline-flex items-center gap-1 text-sm font-semibold underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
          Open on the map <ArrowRight className="size-3.5" aria-hidden />
        </a>
      </div>
      {others.length > 0 && (
        <p className={help}>
          A hold pauses paging for every issue on this node, {joinWords(others)} included.
        </p>
      )}
      {error && heldEnd && (
        <p role="alert" className="mt-2 text-sm font-semibold text-blaze">
          {error}
        </p>
      )}
    </Group>
  )
}

// ------------------------------------------------------------------- rule

const FIELD_FOR = { raise: "raiseFor", clear: "clearFor", worse: "worseFor" } as const
type CondField = keyof typeof FIELD_FOR
const LABEL: Record<CondField, string> = { raise: "Raise", clear: "Clear", worse: "Worse" }

function DurInput({ id, label, value, onChange, onInvalid }: { id: string; label: string; value: string; onChange: (v: string) => void; onInvalid: (bad: boolean) => void }) {
  const [raw, setRaw] = useState<string | null>(null)
  const bad = raw !== null && parseDur(raw) === null
  useEffect(() => onInvalid(bad), [bad, onInvalid])
  return (
    <Input
      id={id}
      aria-label={label}
      aria-invalid={bad || undefined}
      className="h-8 w-[5.5rem]"
      value={raw ?? dur(value)}
      onFocus={() => setRaw(dur(value) === "–" ? "" : dur(value))}
      onChange={(e) => {
        setRaw(e.target.value)
        const d = parseDur(e.target.value)
        if (d !== null) onChange(d)
      }}
      onBlur={() => setRaw(null)}
    />
  )
}

function NumInput({ id, label, value, onChange, onInvalid, changed }: { id: string; label: string; value: number; onChange: (v: number) => void; onInvalid: (bad: boolean) => void; changed: boolean }) {
  const [raw, setRaw] = useState<string | null>(null)
  const bad = raw !== null && !Number.isFinite(Number(raw.trim() === "" ? NaN : raw))
  useEffect(() => onInvalid(bad), [bad, onInvalid])
  return (
    <Input
      id={id}
      aria-label={label}
      aria-invalid={bad || undefined}
      inputMode="decimal"
      className={cn("h-8 w-16 text-right", changed && "border-ink shadow-[inset_0_0_0_1px_var(--ink)]")}
      value={raw ?? String(value)}
      onFocus={() => setRaw(String(value))}
      onChange={(e) => {
        setRaw(e.target.value)
        const v = e.target.value.trim() === "" ? NaN : Number(e.target.value)
        if (Number.isFinite(v)) onChange(v)
      }}
      onBlur={() => setRaw(null)}
    />
  )
}

type Verdict = { key: string; res: CheckResult } | { key: string; error: string }

function deletedLine(r: IssueRule) {
  return r.deleted ? "Rule deleted" : ""
}

export function RuleGroup({ issue: p, tick, refresh }: { issue: Issue; tick: number; refresh: () => void }) {
  const node = useNode(p, tick)
  const wide = useMediaQuery("(min-width: 640px)")
  const [open, setOpen] = useState(false)
  const r = p.rule
  const ids = useId()
  if (!r) return null
  const state = groupState(r)
  const ruleLink = (
    <a href={`#/rules/${r.id}`} className="inline-flex items-center gap-1 text-sm font-semibold underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
      {r.name || `Rule ${r.id}`} <ArrowRight className="size-3.5" aria-hidden />
    </a>
  )
  const title = "Rule"

  if (state === "deleted")
    return (
      <Group id={`${ids}-h`} title={title}>
        <p className="text-sm text-ink-2">{deletedLine(r)}</p>
      </Group>
    )
  if (state === "informational")
    return (
      <Group id={`${ids}-h`} title={title} ctx={ruleLink}>
        <p className="text-sm text-ink-2">
          Limits: <span className="font-mono text-ink">{[r.inForce?.raise, r.inForce?.clear].filter(Boolean).map((c) => limitText(c)).join(", ") || "none"}</span>
        </p>
      </Group>
    )

  const summary = (
    <p className="text-[0.8125rem] text-ink-2">
      raise <span className="font-mono text-ink">{limitText(r.inForce?.raise, state === "editable" ? r.unit : undefined)}</span>
      {r.value != null && (
        <>
          {" "}
          · now <span className="font-mono text-ink tabular">{r.value}{r.unit ? ` ${r.unit}` : ""}</span>
        </>
      )}
    </p>
  )
  if (!wide)
    return (
      <Group id={`${ids}-h`} title={title} ctx={ruleLink}>
        {!open && summary}
        <Button type="button" variant="outline" size="sm" className="mt-2" aria-expanded={open} aria-controls={`${ids}-editor`} onClick={() => setOpen((o) => !o)}>
          Change threshold <ChevronDown aria-hidden className={open ? "rotate-180" : undefined} />
        </Button>
        {open && (
          <div id={`${ids}-editor`} className="mt-3">
            <RuleEditor issue={p} rule={r} state={state} node={node} refresh={refresh} />
          </div>
        )}
      </Group>
    )
  return (
    <Group id={`${ids}-h`} title={title} ctx={ruleLink}>
      <RuleEditor issue={p} rule={r} state={state} node={node} refresh={refresh} />
    </Group>
  )
}

function RuleEditor({ issue: p, rule: r, state, node, refresh }: { issue: Issue; rule: IssueRule; state: "editable" | "durations" | "condition"; node: { id: string; name: string } | null; refresh: () => void }) {
  const ids = useId()
  const original: Limits = useMemo(() => r.inForce ?? {}, [r.inForce])
  const originalKey = JSON.stringify(original) + "|" + String(!!r.own) + "|" + String(r.own?.key ?? "") + "|" + JSON.stringify(r.ruleLimits ?? {})
  const nodeId = p.node ?? node?.id ?? ""
  const nodeName = node?.name ?? nodeId
  const itemKey = p.itemKey ?? ""
  const itemName = itemKey || "item"
  const ownLabel = r.own?.key ? `${r.own.key} on ${nodeName}` : nodeName
  const base = useMemo(() => ({ ruleLimits: r.ruleLimits ?? {}, own: r.own ?? null }), [r.ruleLimits, r.own])
  const choices = scopeChoices(r, nodeName, itemName, itemKey || undefined)
  const initialScope: Scope = r.own ? (r.own.key ? { kind: "item", key: r.own.key } : { kind: "node" }) : { kind: "every" }

  const [draft, setDraft] = useState<Limits>(original)
  const [scope, setScope] = useState<Scope>(initialScope)
  const [alsoRemoveOwn, setAlsoRemoveOwn] = useState(false)
  const [verdict, setVerdict] = useState<Verdict | null>(null)
  const [testing, setTesting] = useState(false)
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState<string | null>(null)
  const [dialog, setDialog] = useState(false)
  const [saved, setSaved] = useState<string | null>(null)
  const [bad, setBad] = useState<Record<string, boolean>>({})

  // A refresh that changes what is in force starts the draft over.
  useEffect(() => {
    setDraft(original)
    setScope(initialScope)
    setAlsoRemoveOwn(false)
    setVerdict(null)
    setSaveError(null)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [originalKey])

  const anyBad = Object.values(bad).some(Boolean)
  const setInvalid = (id: string) => (b: boolean) => setBad((o) => (o[id] === b ? o : { ...o, [id]: b }))

  const steps: SaveStep[] = anyBad ? [] : saveSteps(r.id, nodeId, scope, draft, original, alsoRemoveOwn, base)
  const changed = steps.length > 0
  // Switching to "Every node" with an own limit in force can save with no edit:
  // the dialog then offers removing that limit.
  const canSave = !anyBad && (changed || (needsOwnDialog(r, scope) && !alsoRemoveOwn))
  const scopeMoved = JSON.stringify(scope) !== JSON.stringify(initialScope) || alsoRemoveOwn
  const dirty = changed || scopeMoved || draftKey(scope, draft) !== draftKey(scope, original)
  const curKey = `${draftKey(scope, draft)}|${alsoRemoveOwn}`

  const cb = checkBody(scope, nodeId, draft, original, p.ref, base, alsoRemoveOwn)
  const { rule: ruleBody, issue: _issue, ...extra } = cb as { rule?: Record<string, unknown>; issue?: string } & Record<string, unknown>
  void _issue
  const body = ruleBody ?? {}

  const fields: CondField[] = ["raise", ...((["clear", "worse"] as CondField[]).filter((f) => !!original[f]))]
  const unit = r.unit ?? ""

  function edit(patch: Partial<Limits>) {
    setDraft((d) => ({ ...d, ...patch }))
  }
  const draftNum = (f: CondField) => limitValue(draft[f])
  const op = (f: CondField) => opOf(draft[f] ?? original[f])

  async function test() {
    setTesting(true)
    const key = curKey
    const res = await call("POST", `/api/rules/${r.id}/check`, cb)
    setTesting(false)
    setVerdict(res.ok ? { key, res: res.body as CheckResult } : { key, error: errorText(res) })
  }

  async function save() {
    setDialog(false)
    setSaving(true)
    setSaveError(null)
    setSaved(null)
    let failed = false
    const landed: string[] = []
    for (const st of steps) {
      const res = await call(st.method, st.url, st.body)
      if (!res.ok) {
        const what = st.method === "DELETE" ? "own limit not removed" : st.method === "PATCH" ? "rule not saved" : "limit not saved"
        setSaveError(landed.length > 0 ? `${landed.join("; ")}; ${what}: ${errorText(res)}` : `Not saved: ${errorText(res)}`)
        failed = true
        break
      }
      landed.push(st.method === "DELETE" ? "Own limit removed" : st.method === "PATCH" ? "Rule saved" : "Limit saved")
    }
    setSaving(false)
    refresh()
    if (!failed) {
      setVerdict(null)
      setSaved(savedText(steps, draft, original, unit, scope, r.own && !alsoRemoveOwn ? ownLabel : null))
    }
  }

  const numeric = state === "editable"
  const raiseV = draftNum("raise")
  const clearV = draftNum("clear")
  const worseV = draftNum("worse")
  const wasRaise = limitValue(original.raise)
  const showMeter = numeric && raiseV !== null && !anyBad
  const range = showMeter
    ? meterRange(unit, [raiseV!, clearV, worseV, wasRaise, r.value].filter((v): v is number => typeof v === "number"))
    : null

  const stale = verdict !== null && verdict.key !== curKey

  return (
    <div>
      <div className="flex flex-col gap-2 text-sm" role="group" aria-label="Thresholds">
        {fields.map((f) => {
          const forKey = FIELD_FOR[f]
          const was = numeric ? wasText(draft[f], original[f]) : null
          const afterLabel = state === "durations" ? `${LABEL[f]} after` : `${LABEL[f]} for`
          return (
            <div key={f} className="flex flex-wrap items-center gap-2">
              <span className="min-w-11 font-semibold text-ink-2">{LABEL[f]}</span>
              {numeric && draftNum(f) !== null ? (
                <>
                  <span className="font-mono text-ink-2">{op(f)}</span>
                  <NumInput
                    id={`${ids}-${f}`}
                    label={`${LABEL[f]} ${f === "clear" ? "below" : "above"}${unit ? `, ${unit === "%" ? "percent" : unit}` : ""}`}
                    value={draftNum(f)!}
                    changed={draft[f] !== original[f]}
                    onInvalid={setInvalid(`${f}-n`)}
                    onChange={(v) => edit({ [f]: withLimitValue(draft[f] ?? original[f] ?? "", v) })}
                  />
                  {unit && <span>{unit}</span>}
                </>
              ) : state === "condition" ? (
                <>
                  <span className="font-mono">{limitText(draft[f])}</span>
                  {f === "raise" && <span className="text-[0.8125rem] text-ink-2">(no meter: the condition is not a number)</span>}
                </>
              ) : null}
              {(state !== "durations" || forKey) && (
                <>
                  {state !== "durations" && <span>for</span>}
                  <DurInput
                    id={`${ids}-${f}-for`}
                    label={afterLabel}
                    value={draft[forKey] ?? ""}
                    onInvalid={setInvalid(`${f}-d`)}
                    onChange={(v) => edit({ [forKey]: v })}
                  />
                </>
              )}
              {was && <span className="text-[0.8125rem] text-ink-2">{was}</span>}
            </div>
          )
        })}
      </div>

      {showMeter && range && (
        <LimitMeter
          min={range.min}
          max={range.max}
          value={r.value ?? null}
          raise={raiseV!}
          clear={clearV ?? undefined}
          worse={worseV ?? undefined}
          was={wasRaise !== null && wasRaise !== raiseV ? wasRaise : undefined}
          unit={unit}
        />
      )}

      <fieldset className="mt-3 border border-rule px-2.5 py-2">
        <legend className="px-1 text-[0.8125rem] font-bold">Apply to</legend>
        {choices.map((c) => {
          const id = `${ids}-scope-${c.scope.kind}`
          const on = JSON.stringify(c.scope) === JSON.stringify(scope)
          return (
            <label key={id} htmlFor={id} className="flex items-baseline gap-2 py-[3px] text-sm">
              <input
                id={id}
                type="radio"
                name={`${ids}-scope`}
                checked={on}
                onChange={() => {
                  setScope(c.scope)
                  setAlsoRemoveOwn(false)
                }}
                className="translate-y-0.5 accent-ink"
              />
              <span className="min-w-0">
                {c.scope.kind === "every" ? c.label : labelWithMono(c.label)}
                <small className="block text-[0.78rem] text-ink-2">{c.hint}</small>
              </span>
            </label>
          )
        })}
      </fieldset>

      <div aria-live="polite">
        {verdict && "error" in verdict && (
          <p role="alert" className="mt-3 border border-blaze bg-blaze-wash px-2.5 py-2 text-[0.8125rem] font-semibold text-blaze">
            {verdict.error}
          </p>
        )}
        {verdict && "res" in verdict && <VerdictBox res={verdict.res} issueRef={p.ref} stale={stale} />}
        {saveError && (
          <p role="alert" className="mt-3 border border-blaze bg-blaze-wash px-2.5 py-2 text-[0.8125rem] font-semibold text-blaze">
            {saveError}
          </p>
        )}
        {saved && !dirty && (
          <p role="status" className="mt-3 text-[0.8125rem] font-semibold text-ink">
            {saved}
          </p>
        )}
      </div>

      <div className="mt-3 flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <Button type="button" variant="outline" size="sm" disabled={!changed || testing} onClick={test}>
            {testing ? "Testing" : "Test"}
          </Button>
          <Button
            type="button"
            size="sm"
            disabled={!canSave || saving}
            onClick={() => (needsOwnDialog(r, scope) ? setDialog(true) : save())}
          >
            {saving ? "Saving" : "Save rule"}
          </Button>
        </div>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          disabled={!dirty || saving}
          onClick={() => {
            setDraft(original)
            setScope(initialScope)
            setAlsoRemoveOwn(false)
            setVerdict(null)
            setSaveError(null)
          }}
        >
          Discard
        </Button>
      </div>

      {changed && state !== "durations" && (
        <details className="mt-3 border-t border-rule pt-2">
          <summary className="cursor-pointer text-[0.8125rem] font-semibold text-ink-2 hover:text-ink">Test against the last 7 days</summary>
          <div className="mt-2">
            <RuleTest
              ruleId={r.id}
              body={body}
              extra={extra}
              availability={false}
              raise={draft.raise ?? ""}
              clear={draft.clear ?? ""}
              worse={draft.worse ?? ""}
              severity={p.severity as Severity}
            />
          </div>
        </details>
      )}

      <Dialog
        open={dialog}
        onClose={() => setDialog(false)}
        title={`${ownLabel} has its own limit`}
        footer={
          <>
            <Button type="button" variant="outline" size="sm" onClick={() => setDialog(false)}>
              Cancel
            </Button>
            <Button type="button" size="sm" disabled={!changed} onClick={save}>
              Save rule
            </Button>
          </>
        }
      >
        <div className="space-y-3 px-4 py-3 text-sm">
          <p>
            {ownLabel} has its own limit (<span className="font-mono">{limitValue(r.inForce?.raise) ?? r.inForce?.raise}{unit ? ` ${unit}` : ""}</span>). It keeps it.
          </p>
          <label className="flex items-baseline gap-2">
            <input type="checkbox" className="translate-y-0.5 accent-ink" checked={alsoRemoveOwn} onChange={(e) => setAlsoRemoveOwn(e.target.checked)} />
            <span>Also remove {ownLabel}&apos;s own limit</span>
          </label>
        </div>
      </Dialog>
    </div>
  )
}

// labelWithMono sets the node or item name in the mono face: "Only <name>".
function labelWithMono(label: string) {
  const m = /^Only (.+?)( on (.+))?$/.exec(label)
  if (!m) return label
  return (
    <>
      Only <span className="font-mono">{m[1]}</span>
      {m[3] && (
        <>
          {" on "}
          <span className="font-mono">{m[3]}</span>
        </>
      )}
    </>
  )
}

function VerdictBox({ res, issueRef, stale }: { res: CheckResult; issueRef: string; stale: boolean }) {
  const interesting = res.items.filter((i) => i.issue?.ref === issueRef || i.verdict === "would_open" || i.verdict === "would_resolve" || i.verdict === "would_worsen")
  const own = interesting.filter((i) => i.issue?.ref === issueRef)
  const rest = interesting.filter((i) => i.issue?.ref !== issueRef)
  const list = [...own, ...rest].slice(0, 8)
  return (
    <div className={cn("mt-3 bg-sunk px-2.5 py-2 text-[0.84rem]", stale && "border border-dashed border-rule-strong text-ink-2")}>
      {stale && <p className="mb-1 font-semibold text-ink">Test again: the draft changed</p>}
      {list.map((i, n) => (
        <p key={`${i.node}-${i.key ?? ""}-${n}`} className={n > 0 ? "mt-0.5" : undefined}>
          <span className="font-mono">{i.nodeName || i.node}</span>
          {i.key && <span className="font-mono text-ink-2"> {i.key}</span>}
          {i.issue && <span className="font-mono text-ink-2"> {i.issue.ref}</span>}: {i.text}
        </p>
      ))}
      {res.items.length > list.length && list.length > 0 && <p className="mt-0.5 text-ink-2">{res.items.length - list.length} more items stay as they are.</p>}
      <p className={cn(list.length > 0 && "mt-1", "text-ink-2")}>{res.summary}</p>
    </div>
  )
}

// ------------------------------------------------------------------ agent

export function AgentGroup({ issue: p, refresh }: { issue: Issue; refresh: () => void }) {
  const { ask, busy, error, sent } = useAskAgent(localRef(p), refresh)
  const [question, setQuestion] = useState("")
  const thinking = p.triage === "thinking"
  const last = [...(p.events ?? [])].reverse().find((e) => e.who === "agent" || e.kind === "agent_note" || e.kind?.startsWith("triage"))
  const when = last && isoTime(last.at) ? clock(last.at) : null
  const state = TRIAGE_LABEL[p.triage]
  return (
    <Group id="act-agent" title="Agent" ctx={<span className="text-alpine">{state}{when ? `, ${when}` : ""}</span>}>
      <form
        className="flex flex-wrap items-end gap-2"
        onSubmit={(e) => {
          e.preventDefault()
          ask(question).then((ok) => ok && setQuestion(""))
        }}
      >
        <Field
          id="agent-question"
          label="Question for the agent (optional)"
          hint="The agent reads the issue, the map and the vault notes. It can mute or snooze, hold a node, edit a rule and bind a map node, and says so in the thread."
          className="min-w-0 flex-1 basis-60"
        >
          {(a) => (
            <Input {...a} mono={false} value={question} maxLength={2000} placeholder="For example: is this the known RAID issue?" onChange={(e) => setQuestion(e.target.value)} />
          )}
        </Field>
        <span className="flex items-center gap-2">
          <ThinkingOrb state={p.triage} size={18} />
          <Button type="submit" variant="agent" size="sm" disabled={busy || thinking} aria-describedby="agent-state" className="mb-px">
            <MessageSquareText aria-hidden /> Ask the agent
          </Button>
        </span>
        <p id="agent-state" role="status" className="basis-full text-xs text-alpine">
          {thinking ? "The agent is working on it. Its answer appears in the thread." : sent ? "Sent. The agent starts in a few seconds." : ""}
        </p>
        {error && (
          <p role="alert" className="basis-full text-sm font-semibold text-blaze">
            {error}
          </p>
        )}
      </form>
    </Group>
  )
}
