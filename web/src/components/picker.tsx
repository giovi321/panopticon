import { Fragment, useEffect, useLayoutEffect, useId, useMemo, useRef, useState, type KeyboardEvent,
  type MutableRefObject, type ReactNode } from "react"
import { Activity, ChevronDown, Cpu, HardDrive, MemoryStick, Package, Search, Thermometer } from "lucide-react"
import { Dialog } from "@/components/ui/dialog"
import { KindIcon } from "@/components/kind-icon"
import { useJSON } from "@/lib/data"
import type { Issue } from "@/lib/issues"
import {
  describeValue,
  flatRows,
  itemIcon,
  loadRecent,
  markOf,
  moveActive,
  pushRecent,
  results,
  saveRecent,
  type Chip,
  type ItemRow,
  type Mark,
  type NodeRow,
  type PickCatalog,
  type PickItem,
  type PickMode,
  type PickNode,
  type PickValue,
  type Range,
  type Row,
} from "@/lib/picker"
import { cn } from "@/lib/utils"
import { ReadValue, useReadOnly } from "@/components/read-only"

// One searchable picker for nodes and items (design: "The picker"). Closed it
// is a button that looks like an input; open it is a panel under the trigger,
// and a full-screen dialog below the sm breakpoint.

type ApiNode = { id: string; name: string; kind: string; parent?: string; availability?: string }
type ApiItem = { id: string; node: string; key: string; name: string; unit?: string; kind: "number" | "bool" | "text"; value: string; num?: number }

// usePickCatalog: the nodes and items of the live state, with the mark of
// each item taken from the open issues (GET /api/issues), so the picker and
// the issue list never disagree.
export function usePickCatalog(tick: number): { catalog: PickCatalog; loading: boolean; error: string | null } {
  const nodes = useJSON<ApiNode[]>("/api/nodes", tick)
  const items = useJSON<ApiItem[]>("/api/items", tick)
  const issues = useJSON<Issue[]>("/api/issues", tick)
  const catalog = useMemo<PickCatalog>(() => {
    const list = items.data ?? []
    const open = (issues.data ?? []).filter((i) => !i.informational)
    const count = new Map<string, number>()
    for (const i of list) count.set(i.node, (count.get(i.node) ?? 0) + 1)
    return {
      nodes: (nodes.data ?? []).map((n) => ({
        id: n.id,
        name: n.name,
        kind: n.kind,
        parent: n.parent || undefined,
        availability: n.availability || undefined,
        itemCount: count.get(n.id) ?? 0,
      })),
      items: list.map((i) => ({
        node: i.node,
        key: i.key,
        name: i.name,
        unit: i.unit,
        kind: i.kind,
        value: i.value,
        num: i.num,
        mark: markOf(open, i.node, i.key),
      })),
    }
  }, [nodes.data, items.data, issues.data])
  return { catalog, loading: !nodes.data || !items.data, error: nodes.error ?? items.error }
}

const ITEM_ICON = { cpu: Cpu, memory: MemoryStick, disk: HardDrive, temp: Thermometer, package: Package, activity: Activity }

function ItemGlyph({ k, className }: { k: string; className?: string }) {
  const I = ITEM_ICON[itemIcon(k)]
  return <I className={className} strokeWidth={1.75} aria-hidden />
}

export function useMedia(query: string): boolean {
  const [on, setOn] = useState(() => (typeof window !== "undefined" && window.matchMedia ? window.matchMedia(query).matches : false))
  useEffect(() => {
    if (!window.matchMedia) return
    const m = window.matchMedia(query)
    const f = () => setOn(m.matches)
    f()
    m.addEventListener("change", f)
    return () => m.removeEventListener("change", f)
  }, [query])
  return on
}

// Marked draws text with the matched ranges underlined.
function Marked({ text, ranges }: { text: string; ranges: Range[] }) {
  if (ranges.length === 0) return <>{text}</>
  const out: ReactNode[] = []
  let at = 0
  ranges.forEach(([a, b], i) => {
    if (a > at) out.push(text.slice(at, a))
    out.push(
      <u key={i} className="decoration-ink underline-offset-2">
        {text.slice(a, b)}
      </u>,
    )
    at = b
  })
  if (at < text.length) out.push(text.slice(at))
  return <>{out}</>
}

function valueText(i: PickItem): string {
  return i.unit ? `${i.value}${i.unit === "%" ? "" : " "}${i.unit}` : i.value
}

function nodeMetaText(n: PickNode, parentName?: string): string {
  const on = parentName ? `${n.kind} on ${parentName}` : n.kind
  return `${on} · ${n.itemCount} ${n.itemCount === 1 ? "item" : "items"}`
}

function markClass(mark: Mark | undefined, quiet?: boolean): string {
  if (mark === "critical") return "font-bold text-blaze"
  if (mark === "warning") return "font-bold text-ochre"
  return quiet ? "text-ink-2" : "text-ink"
}

// PickerRow: one option. icon, name, meta (Mono, ink 2) and an optional
// right-aligned value; lead goes before the icon (a tick box in a list that
// takes several).
export function PickerRow(props: {
  icon: ReactNode
  name: ReactNode
  meta: ReactNode
  // note: a second, non-Mono line under the meta (a state or a reason).
  note?: ReactNode
  value?: ReactNode
  mark?: Mark
  quiet?: boolean
  lead?: ReactNode
  active?: boolean
  // selected overrides aria-selected, which defaults to active (a list that
  // takes several picks marks the ticked rows, not the one under the cursor).
  selected?: boolean
  // disabled: shown dimmed, no hover fill, a pick does nothing.
  disabled?: boolean
  // plain: a row of a plain list (no listbox, no option role, no pick); the
  // controls inside it, such as a tick box, do the work.
  plain?: boolean
  selectedFill?: boolean
  id?: string
  onPick?: () => void
  onHover?: () => void
}) {
  const { icon, name, meta, note, value, mark, quiet, lead, active = false, selected, disabled, plain, selectedFill, id, onPick, onHover } = props
  const body = (
    <>
      {lead}
      <span className="grid size-7 shrink-0 place-content-center border border-rule text-ink-2">{icon}</span>
      <span className="min-w-0 flex-1">
        <span className="block truncate text-[0.875rem] font-semibold leading-tight">{name}</span>
        <span className="block truncate font-mono text-xs text-ink-2">{meta}</span>
        {note && <span className="block text-xs text-ink-3">{note}</span>}
      </span>
      {value !== undefined && (
        <span className={cn("tabular max-w-[40%] shrink-0 truncate text-right font-mono text-[0.8125rem]", markClass(mark, quiet))}>{value}</span>
      )}
    </>
  )
  if (plain) {
    return (
      <li id={id} className={cn("flex min-h-12 items-center gap-2.5 px-3 py-1.5", selectedFill && "bg-sunk/70", disabled && "opacity-60")}>
        {body}
      </li>
    )
  }
  return (
    <li
      id={id}
      role="option"
      aria-selected={selected ?? active}
      aria-disabled={disabled || undefined}
      // Keep the focus in the search field when a row is clicked.
      onMouseDown={(e) => e.preventDefault()}
      onClick={disabled ? undefined : onPick}
      onMouseMove={disabled ? undefined : onHover}
      className={cn(
        "flex min-h-12 items-center gap-2.5 px-3 py-1.5",
        disabled ? "cursor-default opacity-60" : cn("cursor-pointer", active ? "bg-sunk" : "hover:bg-sunk"),
      )}
    >
      {body}
    </li>
  )
}

export type PickRow = Row | { type: "none"; label: string }

// PickerHead: a group head inside a listbox (Items, Nodes, a provider).
export function PickerHead({ label, n }: { label: ReactNode; n?: number }) {
  return (
    <li role="presentation" className="px-3 pb-1 pt-2 text-xs font-bold text-ink-2">
      {label}
      {n !== undefined && (
        <>
          {" "}
          <span className="tabular font-mono font-normal">{n}</span>
        </>
      )}
    </li>
  )
}

// PickerListbox: the scrolling listbox element (plain: a plain list, for rows
// that hold their own controls). It keeps the option with the
// id `activeId` in view; children are PickerHead and PickerRow elements.
export function PickerListbox({ id, label = "Choices", activeId, plain, children }: { id: string; label?: string; activeId?: string; plain?: boolean; children: ReactNode }) {
  useEffect(() => {
    if (activeId) document.getElementById(activeId)?.scrollIntoView({ block: "nearest" })
  }, [activeId])
  return (
    <ul id={id} role={plain ? undefined : "listbox"} aria-label={label} className="min-h-0 flex-1 overflow-y-auto py-1">
      {children}
    </ul>
  )
}

// PickerList: the listbox of rows with the Items and Nodes group heads.
// Option ids are `<id>-opt-<index>`; the listbox is `<id>-list`.
export function PickerList(props: {
  id: string
  rows: PickRow[]
  active: number
  onActive: (i: number) => void
  onPick: (r: PickRow) => void
  groups: { items: number; nodes: number }
}) {
  const { id, rows, active, onActive, onPick, groups } = props
  const nodeStart = rows.findIndex((r) => r.type === "node")
  const itemStart = rows.findIndex((r) => r.type === "item")
  return (
    <PickerListbox id={`${id}-list`} activeId={`${id}-opt-${active}`}>
      {rows.map((r, i) => {
        const rid = `${id}-opt-${i}`
        const common = { id: rid, active: i === active, onPick: () => onPick(r), onHover: () => onActive(i) }
        let el: ReactNode
        if (r.type === "none") {
          el = <PickerRow {...common} icon={<Activity className="size-4" aria-hidden />} name={r.label} meta="No choice" />
        } else if (r.type === "pattern" || r.type === "free") {
          el = (
            <PickerRow
              {...common}
              icon={<Search className="size-4" aria-hidden />}
              name={
                <>
                  {r.type === "pattern" ? "Use pattern " : "Use "}
                  <span className="font-mono">{r.text}</span>
                </>
              }
              meta={r.type === "pattern" ? "Matches by pattern" : "Keeps the text as typed"}
            />
          )
        } else if (r.type === "item") {
          el = <ItemOption row={r} {...common} />
        } else if (r.type === "node") {
          el = <NodeOption row={r} {...common} />
        }
        return (
          <Fragment key={rid}>
            {i === itemStart && <PickerHead label="Items" n={groups.items} />}
            {i === nodeStart && <PickerHead label="Nodes" n={groups.nodes} />}
            {el}
          </Fragment>
        )
      })}
    </PickerListbox>
  )
}

function ItemOption({ row, id, active, onPick, onHover }: { row: ItemRow; id: string; active: boolean; onPick: () => void; onHover?: () => void }) {
  return (
    <PickerRow
      id={id}
      active={active}
      onPick={onPick}
      onHover={onHover}
      icon={<ItemGlyph k={row.item.key} className="size-4" />}
      name={<Marked text={row.item.name} ranges={row.marks.name} />}
      meta={<Marked text={row.nodeCount === undefined ? `${row.nodeName} · ${row.item.key}` : row.item.key} ranges={row.marks.meta} />}
      value={row.nodeCount === undefined ? valueText(row.item) : `${row.nodeCount} ${row.nodeCount === 1 ? "node" : "nodes"}`}
      mark={row.nodeCount === undefined ? row.item.mark : undefined}
      quiet={row.nodeCount === undefined && row.item.kind !== "number"}
    />
  )
}

function NodeOption({ row, id, active, onPick, onHover }: { row: NodeRow; id: string; active: boolean; onPick: () => void; onHover?: () => void }) {
  return (
    <PickerRow
      id={id}
      active={active}
      onPick={onPick}
      onHover={onHover}
      icon={<KindIcon kind={row.node.kind} className="size-4" />}
      name={<Marked text={row.node.name} ranges={row.marks.name} />}
      meta={<Marked text={nodeMetaText(row.node, row.parentName)} ranges={row.marks.meta} />}
      value={row.node.availability ?? ""}
      quiet
    />
  )
}

type Common = {
  id: string
  mode: PickMode
  catalog: PickCatalog
  only?: string[]
  numbersOnly?: boolean
  thisNode?: string
  none?: string
  patterns?: boolean
  freeText?: boolean
}

function PickerPanel(props: Common & { initialQ: string; pending: MutableRefObject<string>; loading: boolean; error: string | null; onPicked: (v: PickValue | null) => void; onClose: () => void; phone: boolean }) {
  const { id, mode, catalog, only, numbersOnly, thisNode, none, patterns, freeText, initialQ, pending, loading, error, onPicked, onClose, phone } = props
  const [q, setQ] = useState(initialQ)
  const [chip, setChip] = useState<Chip>("all")
  const [narrowed, setNarrowed] = useState<string | undefined>(undefined)
  const [active, setActive] = useState(0)
  const [recent, setRecent] = useState<PickValue[]>(() => loadRecent())
  const input = useRef<HTMLInputElement>(null)
  const ctx = narrowed ?? thisNode

  // Keys typed at the trigger before the search has focus wait in `pending`.
  const flush = () => {
    if (pending.current) {
      const add = pending.current
      pending.current = ""
      setQ((v) => v + add)
    }
  }
  // On a page the search takes focus before the next key; the phone's dialog
  // opens in its own effect, so focus waits a tick there.
  useLayoutEffect(() => {
    if (phone) return
    input.current?.focus()
    flush()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  useEffect(() => {
    if (!phone) return
    const t = window.setTimeout(() => {
      input.current?.focus()
      flush()
    }, 0)
    return () => window.clearTimeout(t)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const res = useMemo(
    () =>
      results(catalog, {
        q,
        mode,
        chip,
        thisNode: ctx,
        recent,
        lastNode: recent.find((v) => v.node !== "")?.node,
        only,
        numbersOnly,
        patterns,
        freeText,
      }),
    [catalog, q, mode, chip, ctx, recent, only, numbersOnly, patterns, freeText],
  )
  const rows: PickRow[] = useMemo(() => {
    const flat = flatRows(res)
    const head = flat[0] && (flat[0].type === "pattern" || flat[0].type === "free") ? 1 : 0
    const noneRow: PickRow[] = none !== undefined && q.trim() === "" ? [{ type: "none", label: none }] : []
    return [...flat.slice(0, head), ...noneRow, ...flat.slice(head)]
  }, [res, none, q])

  useEffect(() => setActive(0), [q, chip, ctx])

  function pick(r: PickRow) {
    if (loading) return
    if (r.type === "none") return onPicked(null)
    let v: PickValue
    if (r.type === "pattern" || r.type === "free") v = mode === "key" ? { node: "", key: r.text } : { node: r.text }
    else if (r.type === "item") v = mode === "key" ? { node: "", key: r.item.key } : { node: r.item.node, key: r.item.key }
    else if (r.type === "node") {
      if (mode === "item") {
        // A node row in item mode narrows the list to that node.
        setNarrowed(r.node.id)
        setChip("this")
        setQ("")
        input.current?.focus()
        return
      }
      v = { node: r.node.id }
    } else return
    if (r.type !== "pattern" && r.type !== "free") {
      const next = pushRecent(recent, v)
      setRecent(next)
      saveRecent(next)
    }
    onPicked(v)
  }

  function key(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault()
      setActive((a) => moveActive(a, e.key === "ArrowDown" ? 1 : -1, rows.length))
    } else if (e.key === "Enter") {
      e.preventDefault()
      const r = rows[active]
      if (r && !loading) pick(r)
    } else if (e.key === "Escape") {
      e.preventDefault()
      e.stopPropagation()
      onClose()
    }
  }

  const ctxName = ctx === undefined ? "" : (catalog.nodes.find((n) => n.id === ctx)?.name ?? ctx)
  const showChips = mode !== "node"
  const chips: { c: Chip; label: string }[] = [
    { c: "all", label: "All" },
    ...(numbersOnly ? [] : [{ c: "numbers" as Chip, label: "Numbers" }]),
    ...(ctx !== undefined ? [{ c: "this" as Chip, label: `This node: ${ctxName}` }] : []),
  ]
  const text = q.trim()
  return (
    <div className={cn("flex min-h-0 flex-col bg-surface", phone ? "h-full" : "max-h-[26rem]")}>
      <div className="flex h-10 shrink-0 items-center gap-2 border-b border-rule px-2.5">
        <Search aria-hidden className="size-4 shrink-0 text-ink-3" />
        <label htmlFor={`${id}-q`} className="sr-only">
          Search
        </label>
        <input
          ref={input}
          id={`${id}-q`}
          role="combobox"
          aria-expanded="true"
          aria-controls={`${id}-list`}
          aria-activedescendant={rows.length ? `${id}-opt-${active}` : undefined}
          aria-autocomplete="list"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          onKeyDown={key}
          placeholder={mode === "node" ? "Search nodes" : mode === "key" ? "Search keys" : "Search nodes and items"}
          autoComplete="off"
          spellCheck={false}
          className="h-full min-w-0 flex-1 bg-transparent text-[0.9375rem] text-ink placeholder:text-ink-3 focus-visible:outline-none"
        />
        <kbd className="border border-rule-strong px-1 font-mono text-[0.6875rem] text-ink-3">Esc</kbd>
      </div>
      {showChips && (
        <div role="group" aria-label="Show" className="flex shrink-0 flex-wrap gap-1.5 border-b border-rule px-2.5 py-2">
          {chips.map((c) => (
            <button
              key={c.c}
              type="button"
              aria-pressed={chip === c.c}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => setChip(c.c)}
              className={cn(
                "max-w-full truncate rounded-sm border px-2 py-0.5 text-xs font-semibold",
                chip === c.c ? "border-ink bg-ink text-ground" : "border-rule-strong text-ink-2 hover:bg-sunk",
              )}
            >
              {c.label}
            </button>
          ))}
        </div>
      )}
      {loading ? (
        error ? (
          <p className="flex-1 px-3 py-6 text-sm text-blaze">Could not load the list: {error}</p>
        ) : (
          <p className="flex-1 px-3 py-6 text-sm text-ink-2">Loading</p>
        )
      ) : rows.length === 0 ? (
        <p className="flex-1 px-3 py-6 text-sm text-ink-2">{text === "" ? "Nothing to pick yet" : `Nothing matches "${text}"`}</p>
      ) : (
        <PickerList id={id} rows={rows} active={active} onActive={setActive} onPick={pick} groups={{ items: res.items.length, nodes: res.nodes.length }} />
      )}
      <div className="flex shrink-0 justify-between gap-3 border-t border-rule px-3 py-1.5 text-xs text-ink-3">
        <span>
          <span className="font-mono">↑↓</span> move · <span className="font-mono">Enter</span> pick
        </span>
        {!loading && (
          <span className="tabular font-mono">
            {res.shown} of {res.total}
          </span>
        )}
      </div>
    </div>
  )
}

export function Picker(props: {
  id: string
  mode: PickMode
  value: PickValue | null
  onChange: (v: PickValue | null) => void
  catalog?: PickCatalog
  nodes?: PickNode[]
  only?: string[]
  numbersOnly?: boolean
  thisNode?: string
  none?: string
  patterns?: boolean
  freeText?: boolean
  placeholder?: string
  describedBy?: string
  invalid?: boolean
  disabled?: boolean
  // loading: the catalog, or the list a card passes as `nodes`, has not
  // arrived yet. The trigger shows the stored id without a state word.
  loading?: boolean
  // error: why the catalog could not load; shown in place of "Loading".
  error?: string | null
}) {
  const ro = useReadOnly()
  if (ro) return <ReadValue id={props.id} value={props.value ? [props.value.node, props.value.key].filter(Boolean).join(" / ") : props.none ?? ""} />
  return props.catalog ? <PickerInner {...props} catalog={props.catalog} /> : <FetchedPicker {...props} />
}

function FetchedPicker(props: Parameters<typeof Picker>[0]) {
  const { catalog, loading, error } = usePickCatalog(0)
  return <PickerInner {...props} catalog={catalog} loading={props.loading || loading} error={props.error ?? error} />
}

function PickerInner(props: Parameters<typeof Picker>[0] & { catalog: PickCatalog }) {
  const { id, mode, value, onChange, nodes, none, placeholder, describedBy, invalid, disabled, loading = false, error = null } = props
  const catalog = useMemo(() => {
    if (!nodes) return props.catalog
    // Nodes a card supplies take their item count from the live catalog.
    const count = new Map(props.catalog.nodes.map((n) => [n.id, n.itemCount]))
    return { ...props.catalog, nodes: nodes.map((n) => ({ ...n, itemCount: count.get(n.id) ?? n.itemCount })) }
  }, [props.catalog, nodes])
  const [open, setOpen] = useState(false)
  const [initialQ, setInitialQ] = useState("")
  const pending = useRef("")
  const wrap = useRef<HTMLDivElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)
  const phone = useMedia("(max-width: 639px)")
  const base = useId().replace(/:/g, "")

  const close = (refocus = true) => {
    setOpen(false)
    if (refocus) window.setTimeout(() => trigger.current?.focus(), 0)
  }
  const show = (q: string) => {
    pending.current = ""
    setInitialQ(q)
    setOpen(true)
  }

  useEffect(() => {
    if (!open || phone) return
    const f = (e: PointerEvent) => {
      if (wrap.current && !wrap.current.contains(e.target as Node)) setOpen(false)
    }
    document.addEventListener("pointerdown", f)
    return () => document.removeEventListener("pointerdown", f)
  }, [open, phone])

  const described = value ? describeValue(catalog, value, mode) : null
  // Until the lists arrive a stored id is shown as it is, not as missing.
  const d = described && loading ? { ...described, value: "", mark: undefined, missing: false } : described
  const emptyLabel = none ?? placeholder ?? (mode === "node" ? "Pick a node" : mode === "key" ? "Pick an item key" : "Pick an item")
  const icon = !d ? null : mode === "node" || value?.key === undefined ? (
    <KindIcon kind={catalog.nodes.find((n) => n.id === value?.node)?.kind ?? "host"} className="size-4 shrink-0 text-ink-2" />
  ) : (
    <ItemGlyph k={value.key} className="size-4 shrink-0 text-ink-2" />
  )

  const panel = (
    <PickerPanel
      id={base}
      mode={mode}
      catalog={catalog}
      only={props.only}
      numbersOnly={props.numbersOnly}
      thisNode={props.thisNode}
      none={none}
      patterns={props.patterns}
      freeText={props.freeText}
      initialQ={initialQ}
      pending={pending}
      loading={loading}
      error={error}
      phone={phone}
      onPicked={(v) => {
        onChange(v)
        close()
      }}
      onClose={() => close()}
    />
  )

  return (
    <div
      ref={wrap}
      className="relative min-w-0"
      onBlur={(e) => {
        // Tab out of the search closes the panel; rows and chips keep focus
        // on mouse down, so a click in the panel does not get here.
        if (!open || phone) return
        const to = e.relatedTarget as Node | null
        if (to && !e.currentTarget.contains(to)) setOpen(false)
      }}
    >
      <button
        ref={trigger}
        id={id}
        type="button"
        disabled={disabled}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-describedby={describedBy}
        aria-invalid={invalid ? true : undefined}
        onClick={() => (open ? close(false) : show(""))}
        onKeyDown={(e) => {
          if (e.ctrlKey || e.metaKey || e.altKey) return
          if (e.key.length === 1 && e.key !== " ") {
            e.preventDefault()
            if (open) pending.current += e.key
            else show(e.key)
          } else if (e.key === "ArrowDown") {
            e.preventDefault()
            show("")
          }
        }}
        className="flex min-h-11 w-full items-center gap-2.5 rounded-sm border border-rule-strong bg-surface px-2.5 py-1 text-left text-[0.875rem] hover:border-ink disabled:opacity-50 aria-[invalid=true]:border-blaze"
      >
        {icon}
        <span className="min-w-0 flex-1">
          {d ? (
            <>
              <span className={cn("block truncate font-semibold leading-tight", d.pattern && "font-mono")}>{d.name}</span>
              <span className="block truncate font-mono text-xs text-ink-2">{d.meta}</span>
            </>
          ) : (
            <span className={cn("block truncate", none ? "font-semibold" : "text-ink-3")}>{emptyLabel}</span>
          )}
        </span>
        {d && (
          <span className={cn("tabular shrink-0 text-right font-mono text-[0.8125rem]", d.missing ? "text-ink-2" : markClass(d.mark, true))}>
            {d.value}
          </span>
        )}
        <ChevronDown aria-hidden className="size-4 shrink-0 text-ink-2" />
      </button>
      {open && !phone && (
        <div className="absolute inset-x-0 top-full z-50 mt-1 min-w-[18rem] border border-rule-strong bg-surface" role="dialog" aria-label="Pick">
          {panel}
        </div>
      )}
      {phone && (
        <Dialog
          open={open}
          onClose={() => close()}
          title={mode === "node" ? "Pick a node" : mode === "key" ? "Pick an item key" : "Pick an item"}
          className="h-dvh! max-h-dvh! w-screen! max-w-none! border-0!"
        >
          <div className="flex h-full min-h-0 flex-col">{panel}</div>
        </Dialog>
      )}
    </div>
  )
}

// pickNodes turns a list a card already has (fleet hosts, map nodes, storage
// hosts) into picker nodes. The item count comes from the catalog when it
// knows the node, else from `items`.
export function pickNodes(
  list: { id: string; name: string; kind?: string; parent?: string; state?: string; items?: number }[],
  catalog?: PickCatalog,
): PickNode[] {
  const count = new Map((catalog?.nodes ?? []).map((n) => [n.id, n.itemCount]))
  return list.map((n) => ({
    id: n.id,
    name: n.name,
    kind: n.kind || "host",
    parent: n.parent || undefined,
    availability: n.state || undefined,
    itemCount: count.get(n.id) ?? n.items ?? 0,
  }))
}
