import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { Check, Pencil, Plus } from "lucide-react"
import { Button } from "@/components/ui/button"
import { useJSON } from "@/lib/data"
import {
  COLUMNS,
  boardSelector,
  byReading,
  cardSelector,
  firstFree,
  duplicateCard,
  newCardId,
  saveDashboard,
  sameLayout,
  scopeCSS,
  settle,
  type Card,
  type Dashboard,
  type Layout,
} from "@/lib/dashboard"
import type { Host } from "@/lib/hosts"
import type { Issue } from "@/lib/issues"
import type { Tower } from "@/lib/stacklight"
import "@/dashboard/cards"
import { DashboardDataContext, normalizeCard, titleOf, type CardType, type DashboardData } from "@/dashboard/registry"
import { EditGrid } from "@/dashboard/edit-grid"
import { ViewGrid } from "@/dashboard/view-grid"
import { PageTabs } from "@/dashboard/page-tabs"
import { HOME_ID, pageHref, pickPage, type DashboardPage } from "@/lib/dashboard-pages"
import { AddPage, PageActions } from "@/dashboard/page-actions"
import { useCanWrite } from "@/lib/role"
import { PhoneList } from "@/dashboard/phone-list"
import { CardPicker } from "@/dashboard/picker"
import { CardSettingsDialog } from "@/dashboard/card-settings"

// The layout shown when the server has none to give (an older server, or
// the request failed): the same as internal/dashboard Default().
const FALLBACK: Dashboard = {
  id: "home",
  name: "Home",
  isDefault: true,
  advanced: false,
  layout: {
    version: 1,
    css: "",
    cards: [
      { id: "issues", type: "issues", x: 7, y: 0, w: 5, h: 8, settings: {}, css: "" },
      { id: "fleet", type: "hosts", x: 0, y: 0, w: 7, h: 8, settings: {}, css: "" },
    ],
  },
}

// fallbackFor is the layout shown when a page cannot be loaded: Home's default
// for Home, no cards for any other page.
function fallbackFor(id: string): Dashboard {
  if (id === HOME_ID) return FALLBACK
  return { id, name: id, isDefault: true, advanced: false, layout: { version: 1, css: "", cards: [] } }
}

function useWide(): boolean {
  const q = "(min-width: 1024px)"
  const [wide, setWide] = useState(() => window.matchMedia(q).matches)
  useEffect(() => {
    const m = window.matchMedia(q)
    const on = () => setWide(m.matches)
    m.addEventListener("change", on)
    return () => m.removeEventListener("change", on)
  }, [])
  return wide
}

// useDashboard loads the dashboard page with this id, again whenever the id
// changes; reload after a save or a reset elsewhere. A null id loads nothing.
function useDashboard(id: string | null) {
  const [board, setBoard] = useState<Dashboard | null>(null)
  const [error, setError] = useState<string | null>(null)
  useEffect(() => {
    setBoard(null)
    setError(null)
    if (id === null) return
    let live = true
    fetch(`/api/dashboards/${encodeURIComponent(id)}`, { headers: { Accept: "application/json" } })
      .then((r) => (r.ok ? r.json() : Promise.reject(new Error(`the dashboard answered ${r.status}`))))
      .then((d: Dashboard) => {
        if (!live) return
        setBoard(d)
        setError(null)
      })
      .catch((e: Error) => {
        if (!live) return
        setBoard((b) => b ?? fallbackFor(id))
        setError(e.message)
      })
    return () => {
      live = false
    }
  }, [id])
  return { board, setBoard, error }
}

// DashboardStyles applies the saved CSS, each card's scoped to the card and
// the dashboard's to the dashboard, only while advanced mode is on.
function DashboardStyles({ board, layout }: { board: Dashboard; layout: Layout }) {
  if (!board.advanced) return null
  const css = scopeCSS(layout.css, boardSelector(board.id)) + layout.cards.map((c) => scopeCSS(c.css, cardSelector(c.id))).join("")
  return css ? <style>{css}</style> : null
}

export function StatusScreen({ tick, page }: { tick: number; page: string | null }) {
  const canWrite = useCanWrite()
  const hosts = useJSON<Host[]>("/api/hosts", tick)
  const issues = useJSON<Issue[]>("/api/issues", tick)
  const rules = useJSON<{ enabled: boolean }[]>("/api/rules", tick)
  const light = useJSON<{ estate: Tower; nodes?: Record<string, Tower> }>("/api/stacklight", tick)
  const data: DashboardData = useMemo(() => ({ tick, hosts, issues, rules, light }), [tick, hosts, issues, rules, light])
  const [reloadPages, setReloadPages] = useState(0)
  const fetched = useJSON<DashboardPage[]>("/api/dashboards", tick + reloadPages * 1e6)
  // A page action sets the list from the server's answer at once; the refetch
  // it triggers replaces it.
  const [local, setLocal] = useState<DashboardPage[] | null>(null)
  useEffect(() => setLocal(null), [fetched.data])
  const pages = { ...fetched, data: local ?? fetched.data }
  const onPages = (next: DashboardPage[]) => {
    setLocal(next)
    setReloadPages((n) => n + 1)
  }
  const pick = pickPage(pages.data, page)
  // A failed page list still shows the home dashboard.
  const activeId = pages.error && pages.data === null ? HOME_ID : pick.id
  const { board, setBoard, error: loadError } = useDashboard(activeId)
  const wide = useWide()
  const nodeNames = useJSON<{ id: string; name: string }[]>("/api/nodes", tick)
  const [draft, setDraft] = useState<Layout | null>(null)
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState<string | null>(null)
  const [picking, setPicking] = useState(false)
  const [editing, setEditing] = useState<string | null>(null)
  const [said, setSaid] = useState("")
  const [expanded, setExpanded] = useState<ReadonlySet<string>>(new Set())
  const toggle = useCallback((id: string) => setExpanded((s) => { const n = new Set(s); if (n.has(id)) n.delete(id); else n.add(id); return n }), [])
  const expand = useCallback((id: string) => setExpanded((s) => (s.has(id) ? s : new Set(s).add(id))), [])

  const [openEditOn, setOpenEditOn] = useState<string | null>(null)

  const activeRef = useRef(activeId)
  activeRef.current = activeId
  useEffect(() => {
    setDraft(null)
    setExpanded(new Set())
    setEditing(null)
    setPicking(false)
  }, [activeId])

  // On the default landing, pin the resolved page in the address (replace, no
  // history entry, nothing stored), so a move of the first page keeps this one.
  useEffect(() => {
    if (page === null && pages.data && pages.data.length > 0 && pick.id) location.replace(pageHref(pick.id))
  }, [page, pages.data, pick.id])

  const layout = draft ?? board?.layout ?? null
  const cards = layout?.cards ?? []

  const setCards = (next: Card[]) => setDraft((d) => (d ? { ...d, cards: next } : d))
  const startEdit = () => {
    if (!board) return
    setDraft(structuredClone(board.layout))
    setSaveError(null)
    setSaid(`Editing "${board.name}". Nothing is saved until Done.`)
  }
  // After Add page from an unchanged draft: open edit mode on the new page
  // once it has loaded.
  useEffect(() => {
    if (openEditOn && board && board.id === openEditOn && !draft) {
      setOpenEditOn(null)
      startEdit()
    }
  })
  const draftChanged = !!draft && !!board && !sameLayout(draft, board.layout)
  const onCreated = (d: Dashboard) => {
    if (draftChanged) return
    setDraft(null)
    setOpenEditOn(d.id)
    location.hash = pageHref(d.id)
  }
  const onDeleted = () => {
    setDraft(null)
    location.hash = "#/status"
  }
  const cancel = () => {
    setDraft(null)
    setSaveError(null)
    setSaid("Changes discarded")
  }
  const done = async () => {
    if (!board || !draft) return
    if (sameLayout(draft, board.layout)) {
      setDraft(null)
      return
    }
    setSaving(true)
    setSaveError(null)
    try {
      const saved = await saveDashboard(board.id, draft)
      if (saved.id !== activeRef.current) return
      setBoard(saved)
      setDraft(null)
      setSaid("Dashboard saved")
    } catch (e) {
      setSaveError((e as Error).message)
    } finally {
      setSaving(false)
    }
  }
  const remove = (id: string) => {
    const c = cards.find((k) => k.id === id)
    setCards(wide ? settle(cards.filter((k) => k.id !== id)) : cards.filter((k) => k.id !== id))
    setEditing(null)
    if (c) setSaid(`${titleOf(c)} removed`)
  }
  // duplicate copies a card below itself and opens the copy's settings. From
  // the dialog, `applied` carries its unsaved values, which land first.
  const duplicate = (id: string, applied?: Card) => {
    const applied0 = applied ? applyCard(cards, applied) : cards
    const base = applied0.map((k) => (k.id === id ? normalizeCard(k) : k))
    const src = base.find((k) => k.id === id)
    if (!src) return
    const title = titleOf(src, (nid) => nodeNames.data?.find((n) => n.id === nid)?.name ?? nid)
    const out = duplicateCard(base, id, title)
    if (!out.id) return
    setCards(out.cards)
    setEditing(out.id)
    setSaid(`${title} duplicated`)
  }
  const add = (t: CardType) => {
    const id = newCardId(cards, t.type)
    const size = { w: Math.min(t.size.initial.w, COLUMNS), h: t.size.initial.h }
    const card: Card = { id, type: t.type, ...firstFree(cards, size), ...size, settings: {}, css: "" }
    setCards([...cards, card].sort(byReading))
    setPicking(false)
    setEditing(id)
    setSaid(`${t.label} added`)
  }
  // applyCard puts the dialog's values on the card: a wider card that no
  // longer fits its column moves left, and the others make room.
  const applyCard = (all: Card[], c: Card): Card[] => {
    const fixed = { ...c, x: Math.min(c.x, COLUMNS - c.w) }
    const others = all.filter((k) => k.id !== c.id)
    const collide = others.some((k) => k.x < fixed.x + fixed.w && fixed.x < k.x + k.w && k.y < fixed.y + fixed.h && fixed.y < k.y + k.h)
    const next = all.map((k) => (k.id === c.id ? fixed : k))
    return collide || fixed.h !== all.find((k) => k.id === c.id)?.h ? settle(next, c.id) : next
  }
  const saveCard = (c: Card) => {
    setCards(applyCard(cards, c))
    setEditing(null)
  }

  const editCard = editing ? cards.find((c) => c.id === editing) : undefined
  const boardId = board?.id ?? activeId ?? HOME_ID

  return (
    <DashboardDataContext.Provider value={data}>
      <h1 className="sr-only">Status</h1>
      {draft && board && (
        <div className="border-b border-rule-strong bg-surface">
          <div className="mx-auto flex max-w-[90rem] flex-wrap items-center gap-x-4 gap-y-2 px-4 py-2.5 sm:px-6">
            <p className="min-w-0 flex-1 text-sm">
              <b className="font-bold text-ink">Editing "{pages.data?.find((p) => p.id === board.id)?.name ?? board.name}"</b>
              <span className="ml-3 hidden text-ink-2 lg:inline">Drag a card by its grip, resize it from the corner. Nothing is saved until Done.</span>
            </p>
            {wide && (
              <Button type="button" variant="outline" size="sm" onClick={() => setPicking(true)}>
                <Plus aria-hidden />
                Add card
              </Button>
            )}
            <Button type="button" variant="outline" size="sm" onClick={cancel} disabled={saving}>
              Cancel
            </Button>
            <Button type="button" size="sm" onClick={done} disabled={saving}>
              <Check aria-hidden />
              {saving ? "Saving" : "Done"}
            </Button>
            {saveError && (
              <p role="alert" className="w-full text-sm font-semibold text-blaze">
                Not saved: {saveError}
              </p>
            )}
          </div>
        </div>
      )}
      <main className="relative mx-auto max-w-[90rem] px-4 py-6 sm:px-6 lg:py-8" data-dashboard={boardId}>
        <p className="sr-only" aria-live="polite">
          {said}
        </p>
        <p id="dash-grip-help" hidden>
          Space lifts the card, the arrow keys move it, Space drops it and Escape puts it back.
        </p>
        <p id="dash-resize-help" hidden>
          The arrow keys make the card wider, narrower, taller or shorter.
        </p>
        {board && layout && <DashboardStyles board={board} layout={layout} />}
        {pages.data && activeId && (
          <PageTabs
            pages={pages.data}
            active={activeId}
            editing={draft !== null}
            actions={
              draft && (
                <PageActions
                  pages={pages.data}
                  page={pages.data.find((p) => p.id === activeId) ?? { id: activeId, name: board?.name ?? activeId, position: 0, isDefault: activeId === HOME_ID }}
                  cards={cards.length}
                  draftChanged={draftChanged}
                  onPages={onPages}
                  onCreated={onCreated}
                  onDeleted={onDeleted}
                  announce={setSaid}
                />
              )
            }
            trailing={
              draft ? (
                <AddPage pages={pages.data} draftChanged={draftChanged} onPages={onPages} onCreated={onCreated} announce={setSaid} />
              ) : (
                board &&
                canWrite &&
                !loadError && (
                  <Button type="button" variant="ghost" size="sm" className="text-ink-2 hover:text-ink" onClick={startEdit}>
                    <Pencil aria-hidden />
                    Edit dashboard
                  </Button>
                )
              )
            }
          />
        )}
        {pick.missing && pages.data && (
          <p className="mb-3 text-sm text-ink-2">
            No page "{pick.missing}"; showing {pages.data.find((p) => p.id === pick.id)?.name ?? pick.id}.
          </p>
        )}
        {loadError && <p className="mb-3 text-xs text-ink-2">Showing the default layout: {loadError}.</p>}
        {!layout ? (
          <div aria-busy="true" className="grid gap-8 lg:grid-cols-[7fr_5fr]">
            <span className="skeleton h-64!" />
            <span className="skeleton h-40!" />
          </div>
        ) : draft && wide ? (
          <EditGrid cards={cards} data={data} onChange={setCards} onSettings={setEditing} onRemove={remove} onDuplicate={duplicate} announce={setSaid} />
        ) : draft ? (
          <PhoneList cards={cards} data={data} onChange={setCards} onSettings={setEditing} onRemove={remove} onAdd={() => setPicking(true)} announce={setSaid} />
        ) : cards.length === 0 ? (
          <div className="border border-dashed border-rule-strong p-6">
            <p className="font-semibold">{boardId === HOME_ID ? "This dashboard has no cards" : "This page has no cards"}</p>
            <p className="mt-1 text-sm text-ink-2">
              {boardId === HOME_ID ? "Edit the dashboard to add some, or reset it in Settings, Dashboard." : "Edit the dashboard to add some."}
            </p>
          </div>
        ) : (
          <ViewGrid cards={cards} data={data} wide={wide} expanded={expanded} onToggle={toggle} onExpand={expand} />
        )}
      </main>
      <CardPicker open={picking} onClose={() => setPicking(false)} onPick={add} />
      {editCard && (
        <CardSettingsDialog
          key={editCard.id}
          card={editCard}
          advanced={!!board?.advanced}
          data={data}
          onSave={saveCard}
          onRemove={() => remove(editCard.id)}
          onDuplicate={(c) => duplicate(editCard.id, c)}
          onClose={() => setEditing(null)}
        />
      )}
    </DashboardDataContext.Provider>
  )
}
