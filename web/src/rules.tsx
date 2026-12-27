import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react"
import { Plus, Trash2, X } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Field, Input, Select } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { Picker } from "@/components/picker"
import { MuteUntil } from "@/components/mute-until"
import { Hysteresis } from "@/components/hysteresis"
import { RuleTest } from "@/components/rule-test"
import { SignInAgain } from "@/components/sign-in-again"
import { activeUntil, untilText } from "@/lib/mute"
import { useJSON } from "@/lib/data"
import { rfc3339 } from "@/lib/maintenance"
import { ago, type Issue } from "@/lib/issues"
import { useCanWrite } from "@/lib/role"
import { ReadOnlyNote, ReadOnlyProvider, ReadValue, useReadOnly } from "@/components/read-only"
import { cn } from "@/lib/utils"
import {
  GATE_MODES,
  dur,
  fieldOfError,
  gateModeOf,
  level,
  matchItems,
  kindChoices,
  matchNodes,
  newRuleKeyFromHash,
  overrideCount,
  overrideWords,
  tagChoices,
  toggle,
  selectorWords,
  type GateMode,
  type Override,
  type Rule,
  type RuleItem,
  type RuleNode,
  type RuleType,
  type Severity,
} from "@/lib/rules"

type Draft = {
  name: string
  type: RuleType
  node: string
  key: string
  kinds: string[]
  tags: string[]
  raise: string
  raiseFor: string
  clear: string
  clearFor: string
  worse: string
  worseFor: string
  staleAfter: string
  severity: Severity
  enabled: boolean
  gate: GateMode
}

const BLANK: Draft = {
  name: "",
  type: "threshold",
  node: "*",
  key: "",
  kinds: [],
  tags: [],
  raise: "",
  raiseFor: "5m",
  clear: "",
  clearFor: "5m",
  worse: "",
  worseFor: "",
  staleAfter: "",
  severity: "warning",
  enabled: true,
  gate: "ai",
}

export function toDraft(r: Rule): Draft {
  return {
    name: r.name,
    type: r.type,
    node: r.selector.node,
    key: r.selector.key ?? "",
    kinds: r.selector.kinds ?? [],
    tags: r.selector.tags ?? [],
    raise: r.raise ?? "",
    raiseFor: r.raiseFor ?? "",
    clear: r.clear ?? "",
    clearFor: r.clearFor ?? "",
    worse: r.worse ?? "",
    worseFor: r.worseFor ?? "",
    staleAfter: r.staleAfter ?? "",
    severity: r.severity,
    enabled: r.enabled,
    gate: gateModeOf(r),
  }
}

export function toBody(d: Draft) {
  const base = {
    name: d.name,
    type: d.type,
    severity: d.severity,
    enabled: d.enabled,
    gate: d.gate,
    raiseFor: d.raiseFor,
    clearFor: d.clearFor,
    staleAfter: d.staleAfter,
  }
  if (d.type === "availability") return { ...base, selector: { node: d.node, key: "", kinds: d.kinds, tags: d.tags } }
  return {
    ...base,
    selector: { node: d.node, key: d.key, kinds: d.kinds, tags: d.tags },
    raise: d.raise,
    clear: d.clear,
    worse: d.worse,
    worseFor: d.worse ? d.worseFor : "",
  }
}

type Result = { ok: boolean; status: number; body: unknown }

async function call(method: string, url: string, body?: unknown): Promise<Result> {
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
    /* plain text body, such as "rule engine is off" */
  }
  return { ok: r.ok, status: r.status, body: parsed }
}

function errorText(res: Result): string {
  const b = res.body
  if (b && typeof b === "object" && "error" in b && typeof (b as { error: unknown }).error === "string")
    return (b as { error: string }).error.replace(/^invalid[:\n]\s*/, "")
  if (res.status === 401) return "Your session has ended. Sign in again."
  return typeof b === "string" && b ? b.trim() : `The server answered ${res.status}`
}

// Order of attention: switched-on rules first, critical before warning, then by name.
function sorted(rs: Rule[]): Rule[] {
  return [...rs].sort(
    (a, b) =>
      Number(b.enabled) - Number(a.enabled) ||
      Number(b.severity === "critical") - Number(a.severity === "critical") ||
      a.name.localeCompare(b.name),
  )
}

const FIELD_ID: Record<string, string> = {
  name: "f-name",
  type: "f-type",
  severity: "f-sev",
  gate: "f-gate",
  "selector.node": "f-node",
  "selector.key": "f-key",
  "selector.kinds": "f-kind",
  "selector.tags": "f-tag",
  raise: "f-raise",
  raiseFor: "f-raisefor",
  clear: "f-clear",
  clearFor: "f-clearfor",
  worse: "f-worse",
  worseFor: "f-worsefor",
  staleAfter: "f-stale",
}

const pick =
  "inline-flex h-7 max-w-[16rem] items-center rounded-sm border border-rule-strong bg-surface px-2 font-mono text-[0.75rem] font-medium text-ink hover:border-ink hover:bg-sunk focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring aria-pressed:border-ink aria-pressed:bg-ink aria-pressed:text-surface"

// ChipPicker: several values from a list, each a toggle button. The group is
// named by its label, so a screen reader hears "Node kinds, group" and then
// each chip with its pressed state.
function ChipPicker({
  id,
  label,
  hint,
  error,
  choices,
  chosen,
  onToggle,
}: {
  id: string
  label: string
  hint: string
  error?: string
  choices: string[]
  chosen: string[]
  onToggle: (v: string) => void
}) {
  const ro = useReadOnly()
  return (
    <div className="mt-3" role="group" aria-labelledby={`${id}-l`} aria-describedby={error ? `${id}-err` : `${id}-hint`} id={id} tabIndex={-1}>
      <span id={`${id}-l`} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
        {label}
      </span>
      {ro ? (
        <ReadValue id={`${id}-v`} value={chosen.join(", ")} />
      ) : (
        choices.length > 0 && (
        <div className="flex flex-wrap gap-1.5">
          {choices.map((c) => (
            <button key={c} type="button" aria-pressed={chosen.includes(c)} onClick={() => onToggle(c)} className={pick}>
              <span className="truncate">{c}</span>
            </button>
          ))}
        </div>
        )
      )}
      {error ? (
        <p id={`${id}-err`} className="mt-1 text-[0.8125rem] font-semibold text-blaze">
          {error}
        </p>
      ) : (
        <p id={`${id}-hint`} className="mt-1 text-[0.75rem] text-ink-3">
          {hint}
        </p>
      )}
    </div>
  )
}

type Notice = { kind: "ok" | "error"; text: string } | null

export function RulesScreen({ tick }: { tick: number }) {
  const canWrite = useCanWrite()
  const [local, setLocal] = useState(0)
  const refresh = useCallback(() => setLocal((n) => n + 1), [])
  const rules = useJSON<Rule[]>("/api/rules", tick + local)
  const nodes = useJSON<RuleNode[]>("/api/nodes", tick)
  const items = useJSON<RuleItem[]>("/api/items", tick)
  // #/rules/<id> opens a rule's editor; #/rules/<id>/test also runs its test.
  const [deep] = useState(() => {
    const m = /^#\/rules\/(\d+)(\/test)?\/?$/.exec(location.hash)
    return m ? { id: Number(m[1]), test: !!m[2] } : null
  })
  // #/rules?new=1&key=<key> opens a new rule with the item key filled.
  const [newKey, setNewKey] = useState(() => newRuleKeyFromHash(location.hash))
  const [editing, setEditing] = useState<number | "new" | null>(deep?.id ?? (newKey !== null ? "new" : null))
  useEffect(() => {
    const want = typeof editing === "number" ? `#/rules/${editing}` : "#/rules"
    // Once the new rule's editor is closed, a reload must not open it again.
    const stale = editing === null && newRuleKeyFromHash(location.hash) !== null
    if (stale || !location.hash.startsWith(want)) history.replaceState(null, "", want)
  }, [editing])
  const [notice, setNotice] = useState<Notice>(null)
  const [busy, setBusy] = useState<number | null>(null)
  const [muteError, setMuteError] = useState<string | null>(null)

  const list = useMemo(() => sorted(Array.isArray(rules.data) ? rules.data : []), [rules.data])
  const nodeList = useMemo(() => (Array.isArray(nodes.data) ? nodes.data : []), [nodes.data])
  const itemList = useMemo(() => (Array.isArray(items.data) ? items.data : []), [items.data])
  const current = typeof editing === "number" ? (list.find((r) => r.id === editing) ?? null) : null
  const on = list.filter((r) => r.enabled).length

  // setMute mutes a rule until a time, or unmutes it with null. It resolves
  // false with the server's message in the notice when the change is refused.
  async function setMute(r: Rule, until: Date | null): Promise<boolean> {
    setMuteError(null)
    const res = await call("PATCH", `/api/rules/${r.id}`, { mutedUntil: until ? rfc3339(until) : null })
    if (res.ok) setNotice({ kind: "ok", text: until ? `${r.name} is muted.` : `${r.name} is unmuted.` })
    else {
      setNotice({ kind: "error", text: `${r.name} was not changed: ${errorText(res)}` })
      setMuteError(`The mute was not saved: ${errorText(res)}`)
    }
    refresh()
    return res.ok
  }

  async function toggle(r: Rule, enabled: boolean) {
    setBusy(r.id)
    const res = await call("PATCH", `/api/rules/${r.id}`, { enabled })
    setBusy(null)
    if (res.ok) setNotice({ kind: "ok", text: `${r.name} is ${enabled ? "on" : "off"}.` })
    else setNotice({ kind: "error", text: `${r.name} was not changed: ${errorText(res)}` })
    refresh()
  }

  return (
    <main className="mx-auto max-w-[90rem] px-4 py-6 sm:px-6 lg:py-8">
      <h1 className="sr-only">Rules</h1>
      <div className={cn("grid gap-x-8 gap-y-6", editing !== null && "lg:grid-cols-[minmax(0,1.45fr)_minmax(0,1fr)]")}>
        <section aria-labelledby="rules-h" className={cn("min-w-0", editing !== null && "lg:col-start-1 lg:row-start-1")}>
          <div className="mb-3 flex flex-wrap items-baseline gap-x-4 gap-y-2">
            <h2 id="rules-h" className="text-xl font-bold tracking-[-0.01em]">
              Rules
            </h2>
            {rules.data && list.length > 0 && (
              <p className="text-sm text-ink-2">
                <span className="tabular font-semibold text-ink">{list.length}</span> {list.length === 1 ? "rule" : "rules"},{" "}
                <span className="tabular font-semibold text-ink">{on}</span> on
              </p>
            )}
            {canWrite && (
              <Button
                variant="outline"
                size="sm"
                className="ml-auto"
                onClick={() => {
                  setNotice(null)
                  setNewKey(null)
                  setEditing("new")
                }}
              >
                <Plus aria-hidden /> New rule
              </Button>
            )}
          </div>

          <p
            role={notice?.kind === "error" ? "alert" : "status"}
            className={cn("mb-3 text-sm", notice ? (notice.kind === "error" ? "font-semibold text-blaze" : "text-ink-2") : "sr-only")}
          >
            {notice?.text}
          </p>

          {rules.signedOut ? (
            <SignInAgain />
          ) : rules.error ? (
            <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
              <p className="font-semibold text-blaze">Could not load rules</p>
              <p className="mt-1 text-ink-2">{rules.error}. If the rule engine is off, start Panopticon with a database; this page retries every 30 s.</p>
            </div>
          ) : (
            <div className="border border-rule-strong bg-surface">
              <Table>
                <TableHeader>
                  <TableRow className="hover:bg-transparent">
                    <TableHead>Rule</TableHead>
                    <TableHead className="hidden sm:table-cell">Raises when</TableHead>
                    <TableHead className="hidden sm:table-cell">Clears when</TableHead>
                    <TableHead className="hidden md:table-cell">Severity</TableHead>
                    <TableHead className="hidden text-right md:table-cell">Matches</TableHead>
                    <TableHead className="w-12 text-right">
                      <span className="sr-only">Mute</span>
                    </TableHead>
                    <TableHead className="text-right">On</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {!rules.data &&
                    [0, 1, 2, 3].map((i) => (
                      <TableRow key={i} aria-hidden className="hover:bg-transparent">
                        <TableCell className="h-12">
                          <span className="skeleton w-40" />
                        </TableCell>
                        <TableCell className="hidden sm:table-cell"><span className="skeleton w-16" /></TableCell>
                        <TableCell className="hidden sm:table-cell"><span className="skeleton w-16" /></TableCell>
                        <TableCell className="hidden md:table-cell"><span className="skeleton w-12" /></TableCell>
                        <TableCell className="hidden md:table-cell"><span className="skeleton ml-auto w-6" /></TableCell>
                        <TableCell><span className="skeleton ml-auto w-6" /></TableCell>
                        <TableCell><span className="skeleton ml-auto w-8" /></TableCell>
                      </TableRow>
                    ))}
                  {rules.data && list.length === 0 && (
                    <TableRow className="hover:bg-transparent">
                      <TableCell colSpan={7} className="py-8">
                        <p className="font-semibold">No rules yet</p>
                        <p className="mt-1 text-sm text-ink-2">
                          Without a rule nothing can raise an issue. A rule picks items by node and key, raises at one level and clears at another.
                        </p>
                      </TableCell>
                    </TableRow>
                  )}
                  {list.map((r) => (
                    <RuleRow
                      key={r.id}
                      r={r}
                      selected={editing === r.id}
                      matches={matchCount(r, nodeList, itemList)}
                      matchesKnown={!!nodes.data && !!items.data}
                      busy={busy === r.id}
                      canWrite={canWrite}
                      onEdit={() => {
                        setNotice(null)
                        setEditing(r.id)
                      }}
                      onToggle={(v) => toggle(r, v)}
                      onMute={(until) => setMute(r, until)}
                      muteError={muteError}
                    />
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
        </section>

        {editing !== null && (canWrite ? editing === "new" || current : current) && (
          <RuleEditor
            key={editing === "new" ? "new" : current!.id}
            rule={current}
            initialKey={newKey ?? ""}
            autoTest={!!deep?.test && current?.id === deep.id}
            nodes={nodeList}
            items={itemList}
            onClose={() => setEditing(null)}
            onMute={(until) => (current ? setMute(current, until) : Promise.resolve(false))}
            muteError={muteError}
            onNotice={setNotice}
            onSaved={(r) => {
              setEditing(r.id)
              refresh()
            }}
            onDeleted={() => {
              setEditing(null)
              refresh()
            }}
          />
        )}
      </div>
    </main>
  )
}

function activeMuted(r: Rule) {
  return activeUntil(r.mutedUntil, new Date()) !== null
}

function matchCount(r: Rule, nodes: RuleNode[], items: RuleItem[]): number {
  return r.type === "availability" ? matchNodes(r.selector, nodes).length : matchItems(r.selector, nodes, items).length
}

// Opener opens the editor of a rule; for a viewer it is the rule read only.
function Opener({ onClick, label, selected, children }: { onClick: () => void; label: string; selected: boolean; children: ReactNode }) {
  return (
    <button type="button" onClick={onClick} aria-label={label} aria-pressed={selected} className="block w-full min-w-0 py-0.5 text-left hover:underline">
      {children}
    </button>
  )
}

function RuleRow({
  r,
  selected,
  matches,
  matchesKnown,
  busy,
  canWrite,
  onEdit,
  onToggle,
  onMute,
  muteError,
}: {
  r: Rule
  selected: boolean
  matches: number
  matchesKnown: boolean
  busy: boolean
  canWrite: boolean
  onEdit: () => void
  onToggle: (v: boolean) => void
  onMute: (until: Date | null) => Promise<boolean>
  muteError: string | null
}) {
  const w = selectorWords(r)
  const unit = r.type === "availability" ? (matches === 1 ? "host" : "hosts") : matches === 1 ? "item" : "items"
  const sev = (
    <span className={cn("font-semibold", r.severity === "critical" ? "text-blaze" : "text-ochre")}>{r.severity}</span>
  )
  const For = ({ cond, d, word }: { cond?: string; d: string; word?: string }) => (
    <>
      {word ? <span className="text-ink-2">{word}</span> : <span className="font-mono font-semibold">{level(cond)}</span>}
      <span className="text-[0.75rem] text-ink-3"> for </span>
      <span className="font-mono text-[0.75rem] text-ink-2">{dur(d)}</span>
    </>
  )
  const avail = r.type === "availability"
  const raise = avail ? <For word="down" d={r.raiseFor} /> : <For cond={r.raise} d={r.raiseFor} />
  const clear = avail ? <For word="up" d={r.clearFor} /> : <For cond={r.clear} d={r.clearFor} />
  return (
    <TableRow className={cn("min-h-12", selected && "bg-sunk", !r.enabled && "text-ink-3")}>
      <TableCell className={cn("border-l-[3px]", selected ? "border-ink" : "border-transparent")}>
        <Opener onClick={onEdit} label={`${canWrite ? "Edit" : "Open"} rule ${r.name}`} selected={selected}>
          <span className={cn("block font-semibold", !r.enabled && "font-normal")}>{r.name}</span>
          <span className="block break-words text-[0.8125rem] text-ink-2">
            {avail ? "Reachability" : <span className="font-mono text-[0.75rem]">{w.what}</span>}
            {" on "}
            {w.node ? <span className="font-mono text-[0.75rem]">{w.node}</span> : "every node"}
            {w.kinds.length > 0 && (
              <>
                {" of kind "}
                <span className="font-mono text-[0.75rem]">{w.kinds.join(" or ")}</span>
              </>
            )}
            {w.tags.length > 0 && (
              <>
                {w.tags.length === 1 ? " tagged " : " tagged all of "}
                <span className="font-mono text-[0.75rem]">{w.tags.join(", ")}</span>
              </>
            )}
          </span>
        </Opener>
        {overrideCount(r) && <span className="mt-0.5 block text-[0.75rem] text-ink-2">{overrideCount(r)}</span>}
        {activeMuted(r) && (
          <span className="mt-0.5 block text-[0.75rem] text-ink-2">
            Muted until <span className="tabular font-mono">{untilText(new Date(r.mutedUntil!), new Date())}</span>
          </span>
        )}
        <span className="mt-0.5 block text-[0.8125rem] sm:hidden">
          {raise}
          <span className="text-ink-3">, </span>
          {clear}
        </span>
        <span className="mt-0.5 block text-[0.75rem] md:hidden">
          {sev}
          {matchesKnown && (
            <span className="ml-2 text-ink-2">
              <span className="font-mono tabular">{matches}</span> {unit}
            </span>
          )}
        </span>
      </TableCell>
      <TableCell className="hidden whitespace-nowrap sm:table-cell">{raise}</TableCell>
      <TableCell className="hidden whitespace-nowrap sm:table-cell">{clear}</TableCell>
      <TableCell className="hidden text-[0.8125rem] md:table-cell">{sev}</TableCell>
      <TableCell className="hidden whitespace-nowrap text-right md:table-cell">
        {matchesKnown ? (
          <>
            <span className={cn("font-mono tabular font-semibold", matches === 0 && "text-ink-3")}>{matches}</span>{" "}
            <span className="text-[0.75rem] text-ink-2">{unit}</span>
          </>
        ) : (
          <span className="text-ink-3">–</span>
        )}
      </TableCell>
      <TableCell className="w-12 text-right">
        {canWrite && (
          <MuteUntil
            until={r.mutedUntil}
            subject={`rule ${r.name}`}
            iconOnly
            error={muteError}
            onMute={(at) => onMute(at)}
            onUnmute={() => onMute(null)}
          />
        )}
      </TableCell>
      <TableCell className="text-right">
        {canWrite ? (
          <Switch checked={r.enabled} disabled={busy} onCheckedChange={onToggle} aria-label={`Enable ${r.name}`} />
        ) : (
          <span className="text-[0.8125rem] font-semibold">{r.enabled ? "on" : "off"}</span>
        )}
      </TableCell>
    </TableRow>
  )
}

const OV_FIELDS = [
  ["raise", "Raise when"],
  ["raiseFor", "Raise for"],
  ["clear", "Clear when"],
  ["clearFor", "Clear for"],
  ["worse", "Worse when"],
  ["worseFor", "Worse for"],
] as const
type OvField = (typeof OV_FIELDS)[number][0]

function overrideUrl(rule: Rule, o: Override): string {
  return `/api/rules/${rule.id}/overrides/${encodeURIComponent(o.node)}`
}

// OverrideList: the per-node limits of a rule. Edit opens the node's issue
// page when an open issue of this rule is there, else a small form that
// saves the whole override through PUT; Remove deletes it after a confirm.
function OverrideList({
  rule,
  onNotice,
  onSaved,
  sectionH,
  canWrite,
}: {
  rule: Rule
  onNotice: (n: Notice) => void
  onSaved: (r: Rule) => void
  sectionH: string
  canWrite: boolean
}) {
  const issues = useJSON<Issue[]>("/api/issues", 0)
  const [editing, setEditing] = useState<string | null>(null)
  const [removing, setRemoving] = useState<string | null>(null)
  const [vals, setVals] = useState<Record<OvField, string>>({ raise: "", raiseFor: "", clear: "", clearFor: "", worse: "", worseFor: "" })
  const [err, setErr] = useState("")
  const [busy, setBusy] = useState(false)
  const idOf = (o: Override) => `${o.node}\u0000${o.key ?? ""}`
  const avail = rule.type === "availability"

  function issueFor(o: Override): Issue | undefined {
    return (issues.data ?? []).find(
      (i) =>
        String(i.ruleId) === String(rule.id) &&
        i.node?.toLowerCase() === o.node.toLowerCase() &&
        (!o.key || i.itemKey === o.key) &&
        (i.state === undefined || i.state === "open" || i.state === "snoozed"),
    )
  }

  function startEdit(o: Override) {
    setVals({ raise: o.raise ?? "", raiseFor: o.raiseFor ?? "", clear: o.clear ?? "", clearFor: o.clearFor ?? "", worse: o.worse ?? "", worseFor: o.worseFor ?? "" })
    setErr("")
    setRemoving(null)
    setEditing(idOf(o))
  }

  async function saveEdit(o: Override) {
    const body: Record<string, string> = {}
    if (o.key) body.key = o.key
    for (const [f] of OV_FIELDS) if (vals[f].trim()) body[f] = vals[f].trim()
    if (Object.keys(body).length === (o.key ? 1 : 0)) {
      setErr("Set at least one limit, or remove the override.")
      return
    }
    setBusy(true)
    setErr("")
    const res = await call("PUT", overrideUrl(rule, o), body)
    setBusy(false)
    if (res.ok) {
      onNotice({ kind: "ok", text: `${o.node}'s own limits saved.` })
      setEditing(null)
      onSaved(res.body as Rule)
    } else {
      setErr(errorText(res))
      onNotice({ kind: "error", text: `Not saved: ${errorText(res)}` })
    }
  }

  async function remove(o: Override) {
    setBusy(true)
    const q = o.key ? `?key=${encodeURIComponent(o.key)}` : ""
    const res = await call("DELETE", overrideUrl(rule, o) + q)
    setBusy(false)
    setRemoving(null)
    if (res.ok) {
      onNotice({ kind: "ok", text: `${o.node}'s own limits removed.` })
      onSaved(res.body as Rule)
    } else onNotice({ kind: "error", text: `Not removed: ${errorText(res)}` })
  }

  return (
    <fieldset>
      <legend className={sectionH}>Per-node limits</legend>
      <ul className="divide-y divide-rule border border-rule">
        {(rule.overrides ?? []).map((o) => {
          const id = idOf(o)
          const issue = issueFor(o)
          const label = `${o.node}${o.key ? ` ${o.key}` : ""}`
          return (
            <li key={id} className="px-3 py-2.5">
              <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
                <span className="font-mono text-[0.8125rem] font-semibold">{o.node}</span>
                {o.key && <span className="font-mono text-[0.75rem] text-ink-2">{o.key}</span>}
                {!o.selected && <span className="text-[0.75rem] font-semibold text-ochre">node not selected</span>}
              </div>
              <p className="mt-0.5 text-[0.8125rem]">{overrideWords(o, rule)}</p>
              <p className="text-[0.75rem] text-ink-3">
                {o.setBy ? `set by ${o.setBy}` : "set"} {o.setAt ? (ago(o.setAt) === "now" ? "now" : `${ago(o.setAt)} ago`) : ""}
              </p>
              {editing === id ? (
                <form
                  noValidate
                  className="mt-2 grid gap-2 sm:grid-cols-2"
                  onSubmit={(ev) => {
                    ev.preventDefault()
                    saveEdit(o)
                  }}
                >
                  {OV_FIELDS.filter(([f]) => !avail || f === "raiseFor" || f === "clearFor").map(([f, text]) => (
                    <Field key={f} id={`ov-${f}`} label={text} hint={rule[f] ? `rule: ${rule[f]}` : undefined}>
                      {(a) => (
                        <Input {...a} value={vals[f]} onChange={(ev) => setVals((v) => ({ ...v, [f]: ev.target.value }))} placeholder="as the rule" autoComplete="off" spellCheck={false} />
                      )}
                    </Field>
                  ))}
                  {err && (
                    <p role="alert" className="text-[0.8125rem] font-semibold text-blaze sm:col-span-2">
                      {err}
                    </p>
                  )}
                  <div className="flex gap-2 sm:col-span-2">
                    <Button type="submit" size="sm" disabled={busy}>
                      Save limits
                    </Button>
                    <Button type="button" variant="outline" size="sm" onClick={() => setEditing(null)}>
                      Cancel
                    </Button>
                  </div>
                </form>
              ) : removing === id ? (
                <div role="alertdialog" aria-label={`Remove ${label}'s own limits`} className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-2">
                  <p className="min-w-0 flex-1 text-sm">
                    <span className="font-semibold">Remove {label}'s own limits?</span> <span className="text-ink-2">It follows the rule again.</span>
                  </p>
                  <Button type="button" size="sm" disabled={busy} onClick={() => remove(o)} autoFocus>
                    <Trash2 aria-hidden /> Remove
                  </Button>
                  <Button type="button" variant="outline" size="sm" onClick={() => setRemoving(null)}>
                    Keep it
                  </Button>
                </div>
              ) : !canWrite ? null : (
                <div className="mt-2 flex gap-2">
                  {issue ? (
                    <Button asChild variant="outline" size="sm">
                      <a href={`#/issues/${issue.local ?? `L${issue.id}`}`}>Edit on the issue</a>
                    </Button>
                  ) : (
                    <Button type="button" variant="outline" size="sm" onClick={() => startEdit(o)}>
                      Edit
                    </Button>
                  )}
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    aria-label={`Remove ${label}'s own limits`}
                    onClick={() => {
                      setEditing(null)
                      setRemoving(id)
                    }}
                  >
                    Remove
                  </Button>
                </div>
              )}
            </li>
          )
        })}
      </ul>
    </fieldset>
  )
}

export function RuleEditor({
  rule,
  initialKey = "",
  autoTest,
  nodes,
  items,
  onClose,
  onMute,
  muteError,
  onNotice,
  onSaved,
  onDeleted,
}: {
  rule: Rule | null
  // initialKey fills the item key of a new rule.
  initialKey?: string
  autoTest: boolean
  nodes: RuleNode[]
  items: RuleItem[]
  onClose: () => void
  onMute: (until: Date | null) => Promise<boolean>
  muteError: string | null
  onNotice: (n: Notice) => void
  onSaved: (r: Rule) => void
  onDeleted: () => void
}) {
  // A viewer reads the whole rule as text and nothing saves.
  const ro = !useCanWrite()
  const [d, setD] = useState<Draft>(rule ? toDraft(rule) : { ...BLANK, key: initialKey })
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [general, setGeneral] = useState("")
  const [saving, setSaving] = useState(false)
  const [confirming, setConfirming] = useState(false)
  const head = useRef<HTMLHeadingElement>(null)
  const set = <K extends keyof Draft>(k: K, v: Draft[K]) => setD((x) => ({ ...x, [k]: v }))
  const avail = d.type === "availability"
  const isNew = rule === null

  useEffect(() => {
    head.current?.focus()
  }, [])

  const draftSel = { node: d.node || "*", key: d.key, kinds: d.kinds, tags: d.tags }
  const matched = useMemo(() => (avail ? [] : matchItems(draftSel, nodes, items)), [avail, d.node, d.key, d.kinds, d.tags, nodes, items])
  const matchedNodes = useMemo(() => matchNodes(draftSel, nodes), [d.node, d.kinds, d.tags, nodes])
  const kinds = useMemo(() => kindChoices(nodes, d.kinds), [nodes, d.kinds])
  const tags = useMemo(() => tagChoices(nodes, d.tags), [nodes, d.tags])

  async function save(e: React.FormEvent) {
    e.preventDefault()
    setSaving(true)
    setErrors({})
    setGeneral("")
    const res = isNew ? await call("POST", "/api/rules", toBody(d)) : await call("PATCH", `/api/rules/${rule.id}`, toBody(d))
    setSaving(false)
    if (res.ok) {
      const saved = res.body as Rule
      onNotice({ kind: "ok", text: `${saved.name} saved${isNew ? " and created" : ""}.` })
      setD(toDraft(saved))
      onSaved(saved)
      return
    }
    const msg = errorText(res)
    const f = fieldOfError(msg)
    if (f) {
      setErrors({ [f]: msg })
      const id = FIELD_ID[f]
      if (id) window.setTimeout(() => document.getElementById(id)?.focus(), 0)
    } else setGeneral(msg)
    onNotice({ kind: "error", text: `Not saved: ${msg}` })
  }

  async function remove() {
    if (!rule) return
    setSaving(true)
    const res = await call("DELETE", `/api/rules/${rule.id}`)
    setSaving(false)
    if (res.ok) {
      onNotice({ kind: "ok", text: `${rule.name} deleted.` })
      onDeleted()
    } else {
      setConfirming(false)
      setGeneral(errorText(res))
      onNotice({ kind: "error", text: `Not deleted: ${errorText(res)}` })
    }
  }

  const sectionH = "mb-2 text-[0.75rem] font-semibold uppercase tracking-[0.04em] text-ink-2"
  const e = errors

  return (
    <section
      aria-labelledby="editor-h"
      className="order-first min-w-0 lg:order-none lg:col-start-2 lg:row-start-1"
      onKeyDown={(ev) => {
        if (ev.key === "Escape") onClose()
      }}
    >
      <form onSubmit={save} noValidate className="border border-rule-strong bg-surface">
        <header className="flex items-start gap-3 border-b border-rule px-4 py-3">
          <div className="min-w-0 flex-1">
            <h2 id="editor-h" ref={head} tabIndex={-1} className="text-[0.9375rem] font-bold leading-snug outline-none">
              {isNew ? "New rule" : rule.name}
            </h2>
            {!isNew && <p className="font-mono text-[0.75rem] text-ink-3">rule {rule.id}</p>}
          </div>
          <Button type="button" variant="ghost" size="icon" className="-my-1.5 -mr-2 size-8" onClick={onClose} aria-label="Close editor">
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

          <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_9rem]">
            <Field id="f-name" label="Name" error={e.name}>
              {(a) => <Input {...a} mono={false} value={d.name} onChange={(ev) => set("name", ev.target.value)} autoComplete="off" />}
            </Field>
            <Field id="f-type" label="Type" error={e.type}>
              {(a) => (
                <Select {...a} value={d.type} onChange={(ev) => set("type", ev.target.value as RuleType)}>
                  <option value="threshold">Threshold</option>
                  <option value="availability">Availability</option>
                </Select>
              )}
            </Field>
          </div>

          <fieldset>
            <legend className={sectionH}>Watches</legend>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field id="f-node" label="Node" hint="Glob: * matches any run, slashes included" error={e["selector.node"]}>
                {(a) => (
                  <Picker
                    id={a.id}
                    mode="node"
                    patterns
                    value={d.node ? { node: d.node } : null}
                    onChange={(v) => set("node", v?.node ?? "")}
                    placeholder="*"
                    describedBy={a["aria-describedby"]}
                    invalid={a["aria-invalid"]}
                  />
                )}
              </Field>
              {!avail && (
                <Field id="f-key" label="Item key" hint="For example fs_usage/*" error={e["selector.key"]}>
                  {(a) => (
                    <Picker
                      id={a.id}
                      mode="key"
                      patterns
                      thisNode={d.node && !d.node.includes("*") ? d.node : undefined}
                      value={d.key ? { node: "", key: d.key } : null}
                      onChange={(v) => set("key", v?.key ?? "")}
                      placeholder="fs_usage/*"
                      describedBy={a["aria-describedby"]}
                      invalid={a["aria-invalid"]}
                    />
                  )}
                </Field>
              )}
            </div>
            <ChipPicker
              id="f-kind"
              label="Node kinds"
              hint={avail ? "Any of these. None picked means host" : "Any of these. None picked means every kind"}
              error={e["selector.kinds"]}
              choices={kinds}
              chosen={d.kinds}
              onToggle={(k) => set("kinds", toggle(d.kinds, k))}
            />
            <ChipPicker
              id="f-tag"
              label="Node tags"
              hint={tags.length ? "All of these. None picked means any node" : "No node has a tag yet"}
              error={e["selector.tags"]}
              choices={tags}
              chosen={d.tags}
              onToggle={(t) => set("tags", toggle(d.tags, t))}
            />
            <p className="mt-2 text-[0.8125rem] text-ink-2">
              {avail ? (
                <>
                  Matches <span className="tabular font-semibold text-ink">{matchedNodes.length}</span> {matchedNodes.length === 1 ? "node" : "nodes"} now.
                </>
              ) : (
                <>
                  Matches <span className="tabular font-semibold text-ink">{matched.length}</span> {matched.length === 1 ? "item" : "items"} on{" "}
                  <span className="tabular font-semibold text-ink">{new Set(matched.map((i) => i.node)).size}</span> {new Set(matched.map((i) => i.node)).size === 1 ? "node" : "nodes"} now.
                </>
              )}
            </p>
          </fieldset>

          <fieldset>
            <legend className={sectionH}>{avail ? "Timing" : "Levels"}</legend>
            <div className="grid grid-cols-[minmax(0,1fr)_6.5rem] gap-x-3 gap-y-3">
              {!avail && (
                <Field id="f-raise" label="Raise when" error={e.raise}>
                  {(a) => <Input {...a} value={d.raise} onChange={(ev) => set("raise", ev.target.value)} placeholder="[VALUE] > 90" autoComplete="off" spellCheck={false} />}
                </Field>
              )}
              <Field id="f-raisefor" label={avail ? "Raise after down for" : "For"} error={e.raiseFor} className={avail ? "col-span-2" : ""}>
                {(a) => <Input {...a} value={d.raiseFor} onChange={(ev) => set("raiseFor", ev.target.value)} placeholder="5m" autoComplete="off" spellCheck={false} />}
              </Field>
              {!avail && (
                <Field id="f-clear" label="Clear when" error={e.clear}>
                  {(a) => <Input {...a} value={d.clear} onChange={(ev) => set("clear", ev.target.value)} placeholder="[VALUE] < 85" autoComplete="off" spellCheck={false} />}
                </Field>
              )}
              <Field id="f-clearfor" label={avail ? "Clear after up for" : "For"} error={e.clearFor} className={avail ? "col-span-2" : ""}>
                {(a) => <Input {...a} value={d.clearFor} onChange={(ev) => set("clearFor", ev.target.value)} placeholder="5m" autoComplete="off" spellCheck={false} />}
              </Field>
              {!avail && (
                <>
                  <Field id="f-worse" label="Worse when (optional)" error={e.worse}>
                    {(a) => <Input {...a} value={d.worse} onChange={(ev) => set("worse", ev.target.value)} placeholder="[VALUE] > 95" autoComplete="off" spellCheck={false} />}
                  </Field>
                  <Field id="f-worsefor" label="For" error={e.worseFor}>
                    {(a) => <Input {...a} value={d.worseFor} onChange={(ev) => set("worseFor", ev.target.value)} placeholder="as raise" autoComplete="off" spellCheck={false} />}
                  </Field>
                </>
              )}
            </div>
            <p className="mt-2 text-[0.75rem] text-ink-3">Durations are written 30s, 5m or 1h30m. Conditions read [VALUE] &gt; 90; operators &gt; &gt;= &lt; &lt;= == !=</p>
          </fieldset>

          {!ro && (
          <RuleTest
            ruleId={isNew ? null : rule.id}
            autoRun={autoTest}
            body={toBody(d)}
            availability={avail}
            raise={d.raise}
            clear={d.clear}
            worse={d.worse}
            severity={d.severity}
          />
          )}

          <Hysteresis
            type={d.type}
            raise={d.raise}
            clear={d.clear}
            worse={d.worse}
            severity={d.severity}
            items={matched}
            raiseFor={d.raiseFor}
            clearFor={d.clearFor}
          />

          <fieldset>
            <legend className={sectionH}>Handling</legend>
            <div className="grid grid-cols-2 gap-3">
              <Field id="f-sev" label="Severity" error={e.severity}>
                {(a) => (
                  <Select {...a} value={d.severity} onChange={(ev) => set("severity", ev.target.value as Severity)}>
                    <option value="warning">Warning</option>
                    <option value="critical">Critical</option>
                  </Select>
                )}
              </Field>
              <Field id="f-stale" label="Stale after (optional)" hint="Ignore values older than this" error={e.staleAfter}>
                {(a) => <Input {...a} value={d.staleAfter} onChange={(ev) => set("staleAfter", ev.target.value)} placeholder="global" autoComplete="off" spellCheck={false} />}
              </Field>
            </div>
            <div className="mt-3">
              <Field id="f-gate" label="Gate" hint={GATE_MODES.find((m) => m.value === d.gate)?.hint ?? ""} error={e.gate}>
                {(a) => (
                  <Select {...a} value={d.gate} onChange={(ev) => set("gate", ev.target.value as GateMode)}>
                    {GATE_MODES.map((m) => (
                      <option key={m.value} value={m.value}>
                        {m.label}
                      </option>
                    ))}
                  </Select>
                )}
              </Field>
            </div>
            <div className="mt-3 flex items-center gap-2">
              <Switch id="f-enabled" checked={d.enabled} onCheckedChange={(v) => set("enabled", v)} aria-labelledby="f-enabled-l" className="-ml-1.5" />
              <span id="f-enabled-l" className="text-sm font-semibold">
                Enabled
              </span>
              <span className="text-[0.8125rem] text-ink-2">{d.enabled ? "Can raise issues" : "Kept, but raises nothing"}</span>
            </div>
          </fieldset>

          {!isNew && rule && !ro && (
            <fieldset>
              <legend className={sectionH}>Mute</legend>
              <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                <MuteUntil
                  until={rule.mutedUntil}
                  subject={`rule ${rule.name}`}
                  error={muteError}
                  onMute={(at) => onMute(at)}
                  onUnmute={() => onMute(null)}
                />
                <p className="min-w-0 flex-1 basis-56 text-[0.8125rem] text-ink-2">
                  The rule keeps evaluating and recording issues. Telegram and webhook channels get none of its events until the mute ends, then one message lists what is still open.
                  {rule.mutedBy && activeMuted(rule) && <> Muted by {rule.mutedBy}.</>}
                </p>
              </div>
            </fieldset>
          )}
        </div>
        </fieldset>
        </ReadOnlyProvider>

        <footer className="border-t border-rule px-4 py-3">
          {ro ? (
            <Button type="button" variant="outline" size="sm" onClick={onClose}>
              Close
            </Button>
          ) : confirming ? (
            <div role="alertdialog" aria-labelledby="del-h" className="flex flex-wrap items-center gap-x-4 gap-y-2">
              <p id="del-h" className="min-w-0 flex-1 text-sm">
                <span className="font-semibold">Delete {rule?.name}?</span> <span className="text-ink-2">This cannot be undone.</span>
              </p>
              <Button type="button" size="sm" onClick={remove} disabled={saving} autoFocus>
                <Trash2 aria-hidden /> Delete rule
              </Button>
              <Button type="button" variant="outline" size="sm" onClick={() => setConfirming(false)}>
                Keep it
              </Button>
            </div>
          ) : (
            <div className="flex flex-wrap items-center gap-2">
              <Button type="submit" size="sm" disabled={saving}>
                {saving ? "Saving" : isNew ? "Create rule" : "Save changes"}
              </Button>
              <Button type="button" variant="outline" size="sm" onClick={onClose}>
                {isNew ? "Cancel" : "Close"}
              </Button>
              {!isNew && (
                <Button type="button" variant="outline" size="sm" className="ml-auto" onClick={() => setConfirming(true)}>
                  <Trash2 aria-hidden /> Delete
                </Button>
              )}
            </div>
          )}
        </footer>
      </form>
      {!isNew && rule && (rule.overrides?.length ?? 0) > 0 && (
        <div className="border border-t-0 border-rule-strong bg-surface px-4 py-4">
          <OverrideList rule={rule} onNotice={onNotice} onSaved={onSaved} sectionH={sectionH} canWrite={!ro} />
        </div>
      )}
    </section>
  )
}
