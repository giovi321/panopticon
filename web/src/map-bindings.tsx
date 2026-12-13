// "Bound to" in the map node panel: the source entities the node reads its
// state from, a searchable picker over everything Panopticon knows, the
// suggestions to confirm, and a warning when a bound entity has gone.

import { useCanWrite } from "@/lib/role"
import { Fragment, useEffect, useId, useRef, useState } from "react"
import { Link2, Search, TriangleAlert, X } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { PickerHead, PickerListbox, PickerRow } from "@/components/picker"
import { cn } from "@/lib/utils"
import { call, errorText, type MapNode } from "@/lib/map"
import {
  bindingsURL,
  boundElsewhere,
  entitiesURL,
  flatOptions,
  isNotReported,
  itemValue,
  reasonText,
  refsAfter,
  stateLabel,
  whereText,
  type Binding,
  type Entity,
  type Group,
  type NodeBindings,
  type Suggestion,
} from "@/lib/bindings"

const sectionH = "mb-2 text-[0.75rem] font-semibold uppercase tracking-[0.04em] text-ink-2"

type Notice = { kind: "ok" | "error"; text: string } | null

function StateMark({ e }: { e: Pick<Entity, "state"> }) {
  return <span className="lozenge mt-[0.3rem] shrink-0" data-state={e.state} aria-hidden />
}

function StateWord({ e }: { e: Pick<Entity, "state" | "notReported"> }) {
  const { state } = e
  if (state === "up") return null
  return (
    <span
      className={cn(
        "shrink-0 text-[0.75rem] font-semibold",
        state === "down" && "text-blaze",
        (state === "stale" || isNotReported(e)) && "text-ochre",
        (state === "unknown" || state === "off") && !isNotReported(e) && "text-ink-3",
      )}
    >
      {stateLabel(e)}
    </span>
  )
}

export function BoundTo({
  node,
  onNotice,
  onChanged,
}: {
  node: MapNode
  onNotice: (n: Notice) => void
  onChanged: () => void
}) {
  // A viewer reads the bindings: nothing to bind, unbind or accept.
  const canWrite = useCanWrite()
  const [data, setData] = useState<NodeBindings | null>(null)
  const [loadError, setLoadError] = useState("")
  const [busy, setBusy] = useState<string | null>(null)
  const [picking, setPicking] = useState(false)
  const [error, setError] = useState("")

  // Reload with the map: a binding's state moves with its source.
  const stamp = `${node.state}|${node.bindings ?? 0}|${node.bindingsMissing ?? 0}`
  const [reload, setReload] = useState(0)
  useEffect(() => {
    let live = true
    call("GET", bindingsURL(node.id)).then((res) => {
      if (!live) return
      if (res.ok) {
        setData(res.body as NodeBindings)
        setLoadError("")
      } else setLoadError(errorText(res))
    })
    return () => {
      live = false
    }
  }, [node.id, stamp, reload])

  async function put(refs: string[], key: string, done: string) {
    setBusy(key)
    setError("")
    const res = await call("PUT", bindingsURL(node.id), { refs })
    setBusy(null)
    if (res.ok) {
      setData(res.body as NodeBindings)
      onNotice({ kind: "ok", text: done })
      onChanged()
      return true
    }
    setError(errorText(res))
    onNotice({ kind: "error", text: `Not saved: ${errorText(res)}` })
    return false
  }

  async function post(path: "accept" | "dismiss", s: Suggestion) {
    setBusy(`${path}:${s.ref}`)
    setError("")
    const res = await call("POST", `${bindingsURL(node.id)}/${path}`, { ref: s.ref })
    setBusy(null)
    if (res.ok) {
      setData(res.body as NodeBindings)
      onNotice({ kind: "ok", text: path === "accept" ? `${node.name} bound to ${s.label}.` : `${s.label} will not be suggested for ${node.name} again.` })
      if (path === "accept") onChanged()
    } else {
      setError(errorText(res))
      onNotice({ kind: "error", text: `Not saved: ${errorText(res)}` })
    }
  }

  const list = data?.bindings ?? []
  const sugg = data?.suggestions ?? []
  const missing = list.filter((b) => b.missing)
  const notReported = list.filter((b) => !b.missing && isNotReported(b))

  return (
    <div>
      <h3 className={sectionH}>Bound to</h3>
      {loadError && (
        <p role="alert" className="text-[0.8125rem] font-semibold text-blaze">
          Bindings did not load: {loadError}.{" "}
          <button type="button" className="underline underline-offset-2" onClick={() => setReload((n) => n + 1)}>
            Try again
          </button>
        </p>
      )}
      {!data && !loadError && <p className="text-[0.8125rem] text-ink-3">Loading bindings</p>}
      {data && (
        <>
          {missing.length > 0 && (
            <p role="alert" className="mb-2 flex gap-2 border border-ochre bg-ochre-wash px-3 py-2 text-[0.8125rem] text-ink">
              <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-ochre" />
              <span>
                <span className="font-semibold">
                  {missing.length === 1 ? "A bound entity is gone." : `${missing.length} bound entities are gone.`}
                </span>{" "}
                Its source no longer reports it, so it reads unknown. Unbind it, or bind the node to what replaced it.
              </span>
            </p>
          )}
          {list.length === 0 ? (
            <p className="text-[0.8125rem] text-ink-2">
              {node.unbound
                ? "Not bound to anything a source reports, so it reads unknown. Bind it to the host, unit, probe, container or device it stands for."
                : "Not bound. The node reads its own source."}
            </p>
          ) : (
            <ul className="border-y border-rule">
              {list.map((b) => (
                <BindingRow
                  key={b.ref}
                  b={b}
                  busy={busy === `drop:${b.ref}`}
                  canWrite={canWrite}
                  onUnbind={() => put(refsAfter(list, undefined, b.ref), `drop:${b.ref}`, `${node.name} unbound from ${b.label}.`)}
                />
              ))}
            </ul>
          )}

          {sugg.length > 0 && (
            <div className="mt-3">
              <p className="text-[0.75rem] font-semibold text-ink-2">Suggested</p>
              <ul className="mt-1 border-y border-rule">
                {sugg.map((s) => (
                  <li key={s.ref} className="flex flex-wrap items-start gap-x-2 gap-y-1 border-b border-rule py-2 last:border-b-0">
                    <StateMark e={s} />
                    <div className="min-w-0 flex-1">
                      <p className="flex items-baseline gap-2">
                        <span className="min-w-0 truncate font-mono text-[0.8125rem] font-semibold">{s.label}</span>
                        <StateWord e={s} />
                      </p>
                      <p className="text-[0.75rem] text-ink-2">{whereText(s, s.providerLabel)}</p>
                      <p className="text-[0.75rem] text-ink-3">{reasonText(s)}</p>
                    </div>
                    {canWrite && (
                    <span className="flex shrink-0 gap-1.5">
                      <Button type="button" size="sm" className="h-7 px-2.5" disabled={busy !== null} onClick={() => post("accept", s)}>
                        Bind
                      </Button>
                      <Button type="button" variant="outline" size="sm" className="h-7 px-2.5" disabled={busy !== null} onClick={() => post("dismiss", s)}>
                        Not this
                      </Button>
                    </span>
                    )}
                  </li>
                ))}
              </ul>
            </div>
          )}

          {error && (
            <p role="alert" className="mt-2 text-[0.8125rem] font-semibold text-blaze">
              {error}
            </p>
          )}

          {!canWrite ? null : picking ? (
            <Picker
              self={node.id}
              bound={new Set(list.map((b) => b.ref))}
              busy={busy === "add"}
              onPick={async (e) => {
                if (await put(refsAfter(list, e.ref), "add", `${node.name} bound to ${e.label}.`)) setPicking(false)
              }}
              onClose={() => setPicking(false)}
            />
          ) : (
            <Button type="button" variant="outline" size="sm" className="mt-3" onClick={() => setPicking(true)}>
              <Link2 aria-hidden /> Bind to an entity
            </Button>
          )}
          {notReported.length > 0 && (
            <p role="alert" className="mb-2 flex gap-2 border border-ochre bg-ochre-wash px-3 py-2 text-[0.8125rem] text-ink">
              <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-ochre" />
              <span>
                <span className="font-semibold">
                  {notReported.length === 1 ? "A bound unit is not reported." : `${notReported.length} bound units are not reported.`}
                </span>{" "}
                The agent lists only failed units, so it has never named {notReported.length === 1 ? "it" : "them"}: the unit may not exist, or has never failed. It
                reads unknown, not up.
              </span>
            </p>
          )}
        </>
      )}
    </div>
  )
}

export function BindingRow({ b, busy, canWrite, onUnbind }: { b: Binding; busy: boolean; canWrite: boolean; onUnbind: () => void }) {
  const shown = b.items.slice(0, 3)
  return (
    <li className="flex items-start gap-2 border-b border-rule py-2 last:border-b-0">
      {b.missing || isNotReported(b) ? <TriangleAlert aria-hidden className="mt-0.5 size-3.5 shrink-0 text-ochre" /> : <StateMark e={b} />}
      <div className="min-w-0 flex-1">
        <p className="flex items-baseline gap-2">
          <span className="min-w-0 truncate font-mono text-[0.8125rem] font-semibold">{b.label}</span>
          {b.missing ? <span className="shrink-0 text-[0.75rem] font-semibold text-ochre">gone</span> : <StateWord e={b} />}
        </p>
        <p className="text-[0.75rem] text-ink-2">
          {whereText(b, b.providerLabel)}
          {b.detail && !b.missing && <span className="text-ink-3"> · {b.detail}</span>}
        </p>
        {b.missing && !b.ref.endsWith(`:${b.label}`) && <p className="font-mono text-[0.75rem] text-ink-3">{b.ref}</p>}
        {!b.missing && shown.length > 0 && b.provider !== "item" && b.provider !== "unit" && b.provider !== "probe" && (
          <ul className="mt-1 space-y-0.5" aria-label={`Items of ${b.label}`}>
            {shown.map((it) => (
              <li key={it.id} className="flex gap-2 text-[0.75rem]">
                <span className="min-w-0 truncate text-ink-2">{it.name || it.key}</span>
                <span className="ml-auto shrink-0 font-mono tabular text-ink">{itemValue(it)}</span>
              </li>
            ))}
            {b.items.length > shown.length && <li className="text-[0.75rem] text-ink-3">and {b.items.length - shown.length} more items</li>}
          </ul>
        )}
      </div>
      {canWrite && (
        <Button type="button" variant="ghost" size="icon" className="-mr-1 size-7 shrink-0" disabled={busy} onClick={onUnbind} aria-label={`Unbind ${b.label}`} title="Unbind">
          <X aria-hidden />
        </Button>
      )}
    </li>
  )
}

// Picker: a search box over every entity Panopticon knows, grouped by
// source, with the live state. Arrow keys move through the results, Enter
// binds, Escape closes.
function Picker({
  self,
  bound,
  busy,
  onPick,
  onClose,
}: {
  self: string
  bound: Set<string>
  busy: boolean
  onPick: (e: Entity) => void
  onClose: () => void
}) {
  const ids = useId()
  const [q, setQ] = useState("")
  const [groups, setGroups] = useState<Group[] | null>(null)
  const [err, setErr] = useState("")
  const [active, setActive] = useState(0)
  const input = useRef<HTMLInputElement>(null)

  useEffect(() => {
    input.current?.focus()
  }, [])
  useEffect(() => {
    let live = true
    const t = window.setTimeout(async () => {
      const res = await call("GET", entitiesURL(q))
      if (!live) return
      if (res.ok) {
        setGroups((res.body as { groups: Group[] }).groups)
        setErr("")
        setActive(0)
      } else setErr(errorText(res))
    }, 150)
    return () => {
      live = false
      window.clearTimeout(t)
    }
  }, [q])

  const shown = (groups ?? []).filter((g) => g.entities.length > 0)
  const options = flatOptions(shown).filter((e) => !bound.has(e.ref))
  const optId = (i: number) => `${ids}-o${i}`

  function key(ev: React.KeyboardEvent) {
    if (ev.key === "ArrowDown") {
      ev.preventDefault()
      setActive((a) => Math.min(a + 1, options.length - 1))
    } else if (ev.key === "ArrowUp") {
      ev.preventDefault()
      setActive((a) => Math.max(a - 1, 0))
    } else if (ev.key === "Enter") {
      ev.preventDefault()
      if (options[active] && !busy) onPick(options[active])
    } else if (ev.key === "Escape") {
      ev.preventDefault()
      ev.stopPropagation()
      onClose()
    }
  }

  let n = -1
  return (
    <div className="mt-3 border border-rule-strong bg-surface">
      <div className="flex items-center gap-2 border-b border-rule px-2 py-2">
        <Search aria-hidden className="size-3.5 shrink-0 text-ink-3" />
        <label htmlFor={`${ids}-q`} className="sr-only">
          Search entities
        </label>
        <Input
          ref={input}
          id={`${ids}-q`}
          role="combobox"
          aria-expanded="true"
          aria-controls={`${ids}-list`}
          aria-activedescendant={options.length ? optId(active) : undefined}
          aria-autocomplete="list"
          value={q}
          onChange={(ev) => setQ(ev.target.value)}
          onKeyDown={key}
          placeholder="Host, item, unit, probe, container, device"
          autoComplete="off"
          spellCheck={false}
          className="h-8 border-0 px-0 hover:border-0 focus-visible:outline-none"
        />
        <Button type="button" variant="ghost" size="sm" className="h-7 shrink-0 px-2" onClick={onClose}>
          Cancel
        </Button>
      </div>
      <div className="flex max-h-72 min-h-0 flex-col overflow-hidden">
        {err && <p className="px-3 py-2 text-[0.8125rem] font-semibold text-blaze">{err}</p>}
        {!groups && !err && <p className="px-3 py-2 text-[0.8125rem] text-ink-3">Searching</p>}
        {groups && shown.length === 0 && (
          <p className="px-3 py-2 text-[0.8125rem] text-ink-2">
            Nothing Panopticon knows matches {q.trim() ? <span className="font-mono">{q.trim()}</span> : "yet"}. A systemd unit is listed
            when it fails; type its full name, such as <span className="font-mono">nextcloud.service</span>, to bind it before that.
          </p>
        )}
        <PickerListbox id={`${ids}-list`} label="Entities" activeId={options.length ? optId(active) : undefined}>
          {shown.map((g) => (
            <Fragment key={g.provider}>
              <PickerHead
                label={
                  <>
                    {g.label}
                    {g.more > 0 && <span className="ml-1 font-normal text-ink-3">and {g.more} more, narrow the search</span>}
                  </>
                }
              />
              {g.entities.map((e) => {
                const taken = bound.has(e.ref)
                if (!taken) n++
                const i = n
                const elsewhere = boundElsewhere(e, self)
                const meta = [e.group, e.detail].filter(Boolean).join(" \u00b7 ")
                const note = taken
                  ? "Bound to this node"
                  : elsewhere.length > 0
                    ? `${e.provider === "integration" ? "On " : "Also bound to "}${elsewhere.join(", ")}${e.provider === "integration" ? "; binding moves it here" : ""}`
                    : undefined
                return (
                  <PickerRow
                    key={e.ref}
                    id={taken ? `${ids}-t-${e.ref}` : optId(i)}
                    active={!taken && i === active}
                    selected={!taken && i === active}
                    disabled={taken}
                    onHover={() => !taken && setActive(i)}
                    onPick={() => !taken && !busy && onPick(e)}
                    icon={<span className="lozenge" data-state={e.state} aria-hidden />}
                    name={<span className="font-mono">{e.label}</span>}
                    meta={meta || "\u00a0"}
                    note={note}
                    value={<StateWord e={e} />}
                  />
                )
              })}
            </Fragment>
          ))}
        </PickerListbox>
      </div>
    </div>
  )
}
