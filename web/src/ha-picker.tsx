import { Fragment, useId, useMemo, useState } from "react"
import { Activity, Check, ChevronDown, CircleDot, Lightbulb, Minus, Plus, Search, Thermometer, ToggleLeft, TriangleAlert, X } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Picker, PickerListbox, PickerRow, pickNodes } from "@/components/picker"
import { Input, Select } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import {
  emptyFilters,
  entryOf,
  isSelected,
  itemKey,
  matchText,
  ruleFromFilters,
  ruleLabel,
  sameRule,
  summarize,
  targetOf,
  toggle,
  visible,
  type CatalogAnswer,
  type Filters,
  type HAEntity,
  type Override,
  type Rule,
  type Selection,
  type Suggestion,
} from "@/lib/ha"
import { cn } from "@/lib/utils"

// How many rows the list renders at once; narrowing the filters shows the
// rest. A Home Assistant has a few thousand entities at most.
const SHOWN = 250

function Check2({ on, mixed, disabled, label, onClick }: { on: boolean; mixed?: boolean; disabled?: boolean; label: string; onClick?: () => void }) {
  return (
    <button
      type="button"
      role="checkbox"
      aria-checked={mixed ? "mixed" : on}
      aria-label={label}
      disabled={disabled}
      onClick={onClick}
      className={cn(
        "grid size-[1.125rem] shrink-0 place-items-center rounded-[2px] border focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-40",
        on || mixed ? "border-ink bg-ink text-surface" : "border-rule-strong bg-surface hover:border-ink",
      )}
    >
      {mixed ? <Minus className="size-3" strokeWidth={2.5} /> : on ? <Check className="size-3" strokeWidth={2.5} /> : null}
    </button>
  )
}

const domainIcons: Record<string, typeof Activity> = { light: Lightbulb, switch: ToggleLeft, binary_sensor: CircleDot, climate: Thermometer }
const domainIcon = (d: string) => {
  const I = domainIcons[d] ?? Activity
  return <I className="size-4" aria-hidden />
}

const count = (n: number) => n.toLocaleString("en-US").replace(/,/g, " ")

// HAPicker chooses the entities of a Home Assistant instance: filters left,
// entities right (mockup "Choose what to ingest"). Rows tick entities in or
// out as picks and skips; the filters can be saved as include or exclude
// rules, so entities added later in Home Assistant follow them.
export function HAPicker({
  answer,
  sel,
  onChange,
  defaultNode,
  mapNodes,
}: {
  answer: CatalogAnswer
  sel: Selection
  onChange: (s: Selection) => void
  defaultNode: string
  mapNodes: string[]
}) {
  const cat = answer.data
  const [f, setF] = useState<Filters>(emptyFilters)
  const [open, setOpen] = useState<string | null>(null)
  const [more, setMore] = useState(false)
  const listId = useId()
  const nRules = sel.include.length + sel.exclude.length
  const areas = useMemo(() => new Map(cat.areas.map((a) => [a.id, a.name])), [cat.areas])
  const devices = useMemo(() => new Map(cat.devices.map((d) => [d.id, d])), [cat.devices])
  const sugg = useMemo(() => new Map<string, Suggestion>(answer.nodes.map((s) => [s.ext, s])), [answer.nodes])
  const domains = useMemo(() => {
    const m = new Map<string, number>()
    for (const e of cat.entities) if (!e.agent) m.set(e.domain, (m.get(e.domain) ?? 0) + 1)
    return [...m.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
  }, [cat.entities])
  const classes = useMemo(() => [...new Set(cat.entities.map((e) => e.deviceClass).filter((x): x is string => !!x))].sort(), [cat.entities])
  const shown = useMemo(() => cat.entities.filter((e) => visible(e, f, sel, areas)), [cat.entities, f, sel, areas])
  const sum = summarize(cat, sel, sugg, defaultNode)
  const sel1 = (e: HAEntity) => isSelected(entryOf(e, areas), sel)
  const shownSel = shown.filter((e) => !e.agent && sel1(e)).length
  const rule = ruleFromFilters(f)
  const set = (p: Partial<Filters>) => setF((x) => ({ ...x, ...p }))
  const addRule = (kind: "include" | "exclude") => {
    if (!rule || sel[kind].some((r) => sameRule(r, rule))) return
    onChange({ ...sel, [kind]: [...sel[kind], rule] })
  }
  const dropRule = (kind: "include" | "exclude", i: number) => onChange({ ...sel, [kind]: sel[kind].filter((_, k) => k !== i) })
  const setOverride = (id: string, o: Override) => onChange({ ...sel, map: { ...sel.map, [id]: o } })

  return (
    <div className="grid min-h-0 flex-1 grid-rows-[auto_minmax(0,1fr)] md:grid-cols-[16rem_minmax(0,1fr)] md:grid-rows-1">
      <aside aria-label="Filters" className="grid content-start gap-4 overflow-y-auto border-b border-rule px-4 py-3 max-md:max-h-[55dvh] md:border-r md:border-b-0">
        <label className="relative block">
          <span className="sr-only">Search entities</span>
          <Search aria-hidden className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-ink-3" />
          <Input mono={false} value={f.q} onChange={(e) => set({ q: e.target.value })} placeholder="Name or entity id" className="pr-8 pl-8 text-[0.875rem]" />
          {f.q && (
            <button type="button" aria-label="Clear the search" onClick={() => set({ q: "" })} className="absolute top-1/2 right-1.5 grid size-6 -translate-y-1/2 place-items-center text-ink-3 hover:text-ink">
              <X className="size-3.5" />
            </button>
          )}
        </label>
        <Button variant="outline" size="sm" className="justify-self-start md:hidden" aria-expanded={more} onClick={() => setMore(!more)}>
          <ChevronDown className={cn("transition-transform", more && "rotate-180")} />
          {more ? "Hide filters and rules" : `Filters and rules${nRules ? ` (${nRules} ${nRules === 1 ? "rule" : "rules"})` : ""}`}
        </Button>
        <div className={cn("grid content-start gap-4", !more && "max-md:hidden")}>
        <fieldset className="min-w-0">
          <legend className="mb-1 text-[0.75rem] font-semibold text-ink-2">Domains</legend>
          <div className="flex max-h-56 flex-wrap gap-1.5 overflow-y-auto md:grid md:gap-0">
            {domains.map(([d, n]) => {
              const on = f.domains.includes(d)
              return (
                <label key={d} className={cn("flex h-7 cursor-pointer items-center gap-2 text-[0.8125rem] max-md:border max-md:px-2", on ? "max-md:border-ink" : "max-md:border-rule-strong")}>
                  <Check2 on={on} label={d} onClick={() => set({ domains: on ? f.domains.filter((x) => x !== d) : [...f.domains, d] })} />
                  <span className="font-mono">{d}</span>
                  <span className="tabular ml-auto pl-2 font-mono text-[0.75rem] text-ink-3">{count(n)}</span>
                </label>
              )
            })}
          </div>
        </fieldset>
        <div className="grid grid-cols-2 gap-3 md:grid-cols-1">
          <label className="min-w-0">
            <span className="mb-1 block text-[0.75rem] font-semibold text-ink-2">Area</span>
            <Select value={f.area} onChange={(e) => set({ area: e.target.value })}>
              <option value="">Any area</option>
              {cat.areas.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.name}
                </option>
              ))}
            </Select>
          </label>
          <label className="min-w-0">
            <span className="mb-1 block text-[0.75rem] font-semibold text-ink-2">Device class</span>
            <Select value={f.deviceClass} onChange={(e) => set({ deviceClass: e.target.value })}>
              <option value="">Any class</option>
              {classes.map((c) => (
                <option key={c} value={c}>
                  {c}
                </option>
              ))}
            </Select>
          </label>
        </div>
        <div className="grid gap-0.5 text-[0.8125rem]">
          <label className="flex items-center gap-1">
            <Switch checked={f.selectedOnly} onCheckedChange={(v) => set({ selectedOnly: v })} className="-ml-1.5" aria-label="Selected only" />
            Selected only
          </label>
          <label className="flex items-center gap-1">
            <Switch checked={f.showHidden} onCheckedChange={(v) => set({ showHidden: v })} className="-ml-1.5" aria-label="Show hidden and disabled" />
            Show hidden and disabled
          </label>
        </div>
        <section aria-labelledby="ha-rules-h" className="grid gap-2 border-t border-rule pt-3">
          <h4 id="ha-rules-h" className="text-[0.75rem] font-semibold text-ink-2">
            Rules
          </h4>
          <p className="text-[0.75rem] text-ink-3">Rules keep working: an entity added later in Home Assistant that matches one comes in or stays out on its own.</p>
          <div className="flex flex-wrap gap-1.5">
            <Button size="sm" variant="outline" disabled={!rule} onClick={() => addRule("include")} title={rule ? `Include ${ruleLabel(rule, cat)}` : "Set a filter first"}>
              <Plus />
              Include filters
            </Button>
            <Button size="sm" variant="ghost" disabled={!rule} onClick={() => addRule("exclude")} title={rule ? `Exclude ${ruleLabel(rule, cat)}` : "Set a filter first"}>
              <Minus />
              Exclude
            </Button>
          </div>
          {(["include", "exclude"] as const).map((k) =>
            sel[k].map((r: Rule, i: number) => (
              <p key={`${k}${i}`} className="flex items-start gap-2 border border-rule-strong px-2 py-1 text-[0.8125rem]">
                <span className={cn("shrink-0 font-semibold", k === "exclude" && "text-ink-2")}>{k === "include" ? "In" : "Out"}</span>
                <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">{ruleLabel(r, cat)}</span>
                <button type="button" aria-label={`Remove the rule ${ruleLabel(r, cat)}`} onClick={() => dropRule(k, i)} className="grid size-5 shrink-0 place-items-center text-ink-3 hover:text-ink">
                  <X className="size-3.5" />
                </button>
              </p>
            )),
          )}
          <label className="flex items-start gap-1 text-[0.8125rem]">
            <Switch checked={sel.hidden} onCheckedChange={(v) => onChange({ ...sel, hidden: v })} className="-mt-1 -ml-1.5 shrink-0" aria-label="Rules include hidden and disabled entities" />
            Rules include hidden and disabled entities
          </label>
        </section>
        </div>
      </aside>

      <div className="flex min-h-0 min-w-0 flex-col">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-rule bg-sunk px-4 py-2 text-[0.8125rem]" aria-live="polite">
          <span>
            <span className="tabular font-mono font-bold">{count(shownSel)}</span> selected
            <span className="text-ink-2">
              {" "}
              of <span className="tabular font-mono">{count(shown.length)}</span> shown, <span className="tabular font-mono">{count(cat.entities.length)}</span> in all
            </span>
          </span>
          {(f.q || f.domains.length > 0 || f.area || f.deviceClass || f.selectedOnly) && (
            <Button size="sm" variant="ghost" className="ml-auto" onClick={() => setF(emptyFilters())}>
              Clear filters
            </Button>
          )}
        </div>
        {cat.fallback && (
          <p role="note" className="flex gap-2 border-b border-rule px-4 py-2 text-[0.8125rem] text-ink-2">
            <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-ochre" />
            {cat.fallback}. Devices and areas are missing; entities go on one node.
          </p>
        )}
        {shown.length === 0 && <p className="px-4 py-8 text-sm text-ink-2">No entity matches these filters.</p>}
        <PickerListbox id={`${listId}-entities`} label="Entities" plain>
          {shown.slice(0, SHOWN).map((e) => {
            const on = sel1(e)
            const t = on ? targetOf(e, sel, sugg, defaultNode, devices) : null
            const isOpen = open === e.id
            const area = e.area ? areas.get(e.area) : undefined
            const note = e.agent ? "From the server-status agent, read directly" : e.disabled ? "Disabled in Home Assistant" : e.hidden ? "Hidden in Home Assistant" : ""
            return (
              <Fragment key={e.id}>
                <PickerRow
                  plain
                  selectedFill={on}
                  disabled={e.agent}
                  lead={<Check2 on={on} disabled={e.agent} label={`${on ? "Leave out" : "Bring in"} ${e.name || e.id}`} onClick={() => onChange(toggle(sel, entryOf(e, areas)))} />}
                  icon={domainIcon(e.domain)}
                  name={e.name || e.id}
                  meta={[e.id, area].filter(Boolean).join(" \u00b7 ")}
                  note={note || undefined}
                  value={
                    <>
                      {e.state ?? ""}
                      {e.unit && e.state && !["unavailable", "unknown"].includes(e.state) ? ` ${e.unit}` : ""}
                    </>
                  }
                />
                {t && (
                  <li role="presentation" className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 pb-1.5 pl-[3.25rem]">
                    <button
                      type="button"
                      aria-expanded={isOpen}
                      onClick={() => setOpen(isOpen ? null : e.id)}
                      className="flex h-8 w-full max-w-[16rem] items-center gap-2 rounded-[2px] border border-rule-strong bg-surface px-2 text-left font-mono text-[0.8125rem] hover:border-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                    >
                      <span className="min-w-0 flex-1 truncate">{t.node || "a node of its own"}</span>
                      <ChevronDown aria-hidden className={cn("size-3.5 shrink-0 text-ink-3 transition-transform", isOpen && "rotate-180")} />
                    </button>
                    <span className="min-w-0 truncate font-mono text-[0.75rem] text-ink-2">{itemKey(e, sel)}</span>
                    <span className={cn("w-full text-[0.6875rem]", t.match === "name" || t.match === "address" ? "font-semibold text-ochre" : "text-ink-2")}>{matchText(t)}</span>
                  </li>
                )}
                {t && isOpen && (
                  <li role="presentation" className="border-y border-rule bg-sunk px-4 py-3 md:pl-[4.25rem]">
                    <MapEditor e={e} o={sel.map[e.id] ?? {}} nodes={mapNodes} onChange={(o) => setOverride(e.id, o)} onDone={() => setOpen(null)} />
                  </li>
                )}
              </Fragment>
            )
          })}
        </PickerListbox>
        {shown.length > SHOWN && (
          <p className="px-4 py-3 text-[0.8125rem] text-ink-2">
              Showing the first {SHOWN} of {count(shown.length)}. Narrow the filters to see the rest.
            </p>
        )}
        <p className="border-t border-rule px-4 py-2 text-[0.8125rem] text-ink-2" aria-live="polite">
          <span className="tabular font-mono font-semibold text-ink">{count(sum.entities)}</span> {sum.entities === 1 ? "entity" : "entities"} on{" "}
          <span className="tabular font-mono font-semibold text-ink">{sum.nodes}</span> {sum.nodes === 1 ? "node" : "nodes"} will come in as items
          {sum.over && <span className="font-semibold text-ochre">. More than {count(cat.limit)}: each one is a live item</span>}
        </p>
      </div>
    </div>
  )
}

function MapEditor({ e, o, nodes, onChange, onDone }: { e: HAEntity; o: Override; nodes: string[]; onChange: (o: Override) => void; onDone: () => void }) {
  const id = `map-${e.id.replace(/[^a-z0-9]/gi, "-")}`
  const set = (p: Partial<Override>) => onChange({ ...o, ...p })
  const pickable = useMemo(() => pickNodes(nodes.map((n) => ({ id: n, name: n }))), [nodes])
  return (
    <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
      <div className="min-w-0">
        <label htmlFor={`${id}-node`} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
          Node
        </label>
        <Picker
          id={`${id}-node`}
          mode="node"
          nodes={pickable}
          freeText
          none={e.device ? "From its device" : "Default node"}
          placeholder={e.device ? "from its device" : "default node"}
          value={o.node ? { node: o.node } : null}
          onChange={(v) => set({ node: v?.node ?? "" })}
        />
      </div>
      <label className="min-w-0">
        <span className="mb-1 block text-[0.75rem] font-semibold text-ink-2">Item key after ha/</span>
        <Input value={o.key ?? ""} onChange={(x) => set({ key: x.target.value.trim() })} placeholder={e.id} spellCheck={false} />
      </label>
      <div className="grid grid-cols-2 gap-3">
        <label className="min-w-0">
          <span className="mb-1 block text-[0.75rem] font-semibold text-ink-2">Unit</span>
          <Input value={o.unit ?? ""} onChange={(x) => set({ unit: x.target.value })} placeholder={e.unit || "none"} />
        </label>
        <label className="min-w-0">
          <span className="mb-1 block text-[0.75rem] font-semibold text-ink-2">Kind</span>
          <Select value={o.kind ?? ""} onChange={(x) => set({ kind: x.target.value })}>
            <option value="">{e.kind}, from the state</option>
            <option value="number">number</option>
            <option value="bool">bool</option>
            <option value="text">text</option>
          </Select>
        </label>
      </div>
      <div className="flex items-end justify-between gap-2">
        <label className="flex items-center gap-1 pb-0.5 text-[0.8125rem]">
          <Switch checked={o.availability === true} onCheckedChange={(v) => set({ availability: v })} className="-ml-1.5" aria-label="Use as the node's availability" />
          Node's availability
        </label>
        <Button size="sm" variant="outline" onClick={onDone}>
          Done
        </Button>
      </div>
      <p className="text-[0.75rem] text-ink-3 sm:col-span-2 lg:col-span-4">
        A node set here must exist on the map. As availability, on, home, online and connected mean up, anything else down; the agent and the probes still come first.
      </p>
    </div>
  )
}

// HAReview is the last step: what comes in and where it goes.
export function HAReview({ answer, sel, defaultNode }: { answer: CatalogAnswer; sel: Selection; defaultNode: string }) {
  const cat = answer.data
  const areas = new Map(cat.areas.map((a) => [a.id, a.name]))
  const devices = new Map(cat.devices.map((d) => [d.id, d]))
  const sugg = new Map(answer.nodes.map((s) => [s.ext, s]))
  const sum = summarize(cat, sel, sugg, defaultNode)
  const byNode = new Map<string, { t: ReturnType<typeof targetOf>; n: number }>()
  for (const e of cat.entities) {
    if (!isSelected(entryOf(e, areas), sel)) continue
    const t = targetOf(e, sel, sugg, defaultNode, devices)
    const cur = byNode.get(t.node)
    byNode.set(t.node, { t, n: (cur?.n ?? 0) + 1 })
  }
  const rows = [...byNode.entries()].sort((a, b) => a[0].localeCompare(b[0]))
  return (
    <div className="grid gap-4">
      <p className="text-sm">
        <span className="tabular font-mono font-bold">{count(sum.entities)}</span> {sum.entities === 1 ? "entity comes" : "entities come"} in as items on{" "}
        <span className="tabular font-mono font-bold">{sum.nodes}</span> {sum.nodes === 1 ? "node" : "nodes"}.
        {sum.inbox > 0 && (
          <>
            {" "}
            <span className="font-semibold text-ochre">
              {sum.inbox} {sum.inbox === 1 ? "waits" : "wait"} in the inbox
            </span>{" "}
            for you to confirm: a device that matches a node already on the map is never merged without you.
          </>
        )}
      </p>
      {sum.over && (
        <p role="alert" className="flex gap-2 border border-ochre px-3 py-2 text-sm">
          <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-ochre" />
          More than {count(cat.limit)} entities. Each one is a live item; narrow the rules unless you mean it.
        </p>
      )}
      {rows.length > 0 ? (
        <ul className="border border-rule-strong">
          {rows.map(([node, { t, n }]) => (
            <li key={node} className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 border-b border-rule px-3 py-2 last:border-b-0">
              <span className="min-w-0">
                <span className="block truncate font-mono text-[0.875rem] font-semibold">{node || "a node of its own"}</span>
                <span className={cn("block text-[0.75rem]", t.match === "name" || t.match === "address" ? "font-semibold text-ochre" : "text-ink-2")}>{matchText(t)}</span>
              </span>
              <span className="tabular self-center font-mono text-[0.8125rem] text-ink-2">
                {n} {n === 1 ? "item" : "items"}
              </span>
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-sm text-ink-2">Nothing is chosen yet. Go back to choose entities, or save now and choose them later.</p>
      )}
      <p className="text-[0.8125rem] text-ink-2">
        Rules: {sel.include.length} include, {sel.exclude.length} exclude. Picks: {sel.entities.length}, left out: {sel.skip.length}. Entities of the server-status agent never come in from Home Assistant.
      </p>
    </div>
  )
}
