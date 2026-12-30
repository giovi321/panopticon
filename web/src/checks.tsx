import { useEffect, useMemo, useState, useSyncExternalStore, type MouseEvent, type ReactNode } from "react"
import { MoreHorizontal, Plus } from "lucide-react"
import { CheckDetail, PauseForm, submitPause } from "@/check-detail"
import { CheckEditorPane, MapCheckView } from "@/check-editor"
import { RefusedChecks } from "@/check-refused"
import { BeatStrip } from "@/components/beat-strip"
import { AttentionStrip } from "@/components/outline/attention-strip"
import { BulkBar } from "@/components/outline/bulk-bar"
import { FilterBar } from "@/components/outline/filter-bar"
import { FolderDialogs, useFolderEditing } from "@/components/outline/folder-editing"
import { OutlineTable, type OutlineCtx } from "@/components/outline/outline-table"
import { SavedViews } from "@/components/outline/saved-views"
import { useFilterHash, useOutlineOpen, useScreenFolders, useScreenPrefs, viewEntries } from "@/components/outline/use-outline"
import { SignInAgain } from "@/components/sign-in-again"
import { ThinkingOrb } from "@/components/thinking-orb"
import { Button } from "@/components/ui/button"
import { Dialog } from "@/components/ui/dialog"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { TableCell, TableHead, TableRow } from "@/components/ui/table"
import { SignedOut, liveMonitor } from "@/lib/data"
import type { FolderActions, FolderStoreState } from "@/lib/folders"
import {
  attention,
  buildOutline,
  EMPTY_FILTER,
  filterActive,
  filterQuery,
  folderPath,
  knownFilter,
  parseFilterHash,
  toneOf,
  worstTone,
  type FilterState,
  type SavedView,
} from "@/lib/outline"
import { useCanWrite } from "@/lib/role"
import { checkHref, checkRefFromHash, dayText, fetchChecks, resumeCheck, uptimeText, type CheckRow } from "@/lib/checks"
import { checkModel, checkTime } from "@/lib/checks-outline"
import { cn } from "@/lib/utils"

const POLL_MS = 10000

// The lozenge of each state; up is the plain one, paused the flat grey "off".
const LOZENGE: Record<CheckRow["state"], string> = { up: "up", down: "down", unknown: "unknown", paused: "off" }

// useChecks reads the list now and every 10 s while the tab is visible. As in
// useJSON, a fetch that does not reach the server keeps the rows on screen:
// the header says so.
// A new version reads the list at once.
function useChecks(version: number): { rows: CheckRow[] | null; error: string | null; signedOut: boolean } {
  const [state, setState] = useState<{ rows: CheckRow[] | null; error: string | null; signedOut: boolean }>({
    rows: null,
    error: null,
    signedOut: false,
  })
  useEffect(() => {
    let live = true
    let busy = false
    const load = () => {
      if (busy || document.visibilityState !== "visible") return
      busy = true
      fetchChecks(fetch)
        .then((rows) => {
          if (!live) return
          liveMonitor.fetched()
          setState({ rows, error: null, signedOut: false })
        })
        .catch((e: Error) => {
          if (!live) return
          if (e instanceof SignedOut) setState((s) => ({ ...s, signedOut: true }))
          else setState((s) => (e instanceof TypeError && s.rows ? s : { ...s, error: e.message }))
        })
        .finally(() => {
          busy = false
        })
    }
    load()
    const every = window.setInterval(load, POLL_MS)
    document.addEventListener("visibilitychange", load)
    return () => {
      live = false
      window.clearInterval(every)
      document.removeEventListener("visibilitychange", load)
    }
  }, [version])
  return state
}

type RowPause = {
  pausing: string | null // the ref whose pause form is open
  busy: boolean
  busyRef: string | null // the ref with a write in flight
  error: { ref: string; message: string } | null
}

// createRowPauseStore pauses and resumes from the list, with the calls of the
// detail. onChanged runs after each, also after an error: the server can hold
// the pause and still answer with one.
export function createRowPauseStore(f: typeof fetch, onChanged: () => void) {
  let state: RowPause = { pausing: null, busy: false, busyRef: null, error: null }
  const listeners = new Set<() => void>()
  const set = (part: Partial<RowPause>) => {
    state = { ...state, ...part }
    listeners.forEach((l) => l())
  }
  async function act(ref: string, what: string, run: () => Promise<void>) {
    if (state.busy) return
    set({ busy: true, busyRef: ref, error: null })
    try {
      await run()
      set({ pausing: null })
    } catch (e) {
      set({ error: { ref, message: `${what}: ${e instanceof SignedOut ? "you are signed out" : (e as Error).message}` } })
    }
    set({ busy: false, busyRef: null })
    onChanged()
  }
  return {
    get: () => state,
    subscribe: (l: () => void) => {
      listeners.add(l)
      return () => {
        listeners.delete(l)
      }
    },
    open: (ref: string) => set({ pausing: ref, error: null }),
    close: () => set({ pausing: null }),
    pause(until: string, note: string) {
      const ref = state.pausing
      return ref === null ? Promise.resolve() : act(ref, "Not paused", () => submitPause(f, ref, until, note))
    },
    resume: (ref: string) => act(ref, "Not resumed", () => resumeCheck(f, ref)),
  }
}

export function RowMenu({ r, busy, onPause, onResume, onMove }: { r: CheckRow; busy: boolean; onPause: () => void; onResume: () => void; onMove?: () => void }) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        aria-label={`Actions for ${r.id} on ${r.nodeName}`}
        className="grid size-8 shrink-0 place-items-center rounded-sm text-ink-2 hover:bg-sunk hover:text-ink max-sm:size-10"
      >
        <MoreHorizontal className="size-4" aria-hidden />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {r.paused ? (
          <DropdownMenuItem disabled={busy} onSelect={onResume}>
            Resume
          </DropdownMenuItem>
        ) : (
          <DropdownMenuItem disabled={busy} onSelect={onPause}>
            Pause
          </DropdownMenuItem>
        )}
        {onMove && <DropdownMenuItem onSelect={onMove}>Move to folder</DropdownMenuItem>}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export function ChecksScreen() {
  const [version, setVersion] = useState(0)
  const { rows, error, signedOut } = useChecks(version)
  const [selected, setSelected] = useState(() => checkRefFromHash(location.hash))
  // The open editor: ref is null for a new check. stored marks a config row
  // that does not run, whatever check the map has under the same ref.
  const [editing, setEditing] = useState<{ ref: string | null; stored?: boolean } | null>(null)
  const { store: folderStore, folders } = useScreenFolders("checks", rows)
  const { store: prefsStore, prefs } = useScreenPrefs("checks")
  const { filters, onFilters } = useFilterHash(checkModel, folders.data, () => {
    setEditing(null)
    setSelected(checkRefFromHash(location.hash))
  })
  const canWrite = useCanWrite()

  const close = () => setEditing(null)
  const saved = (ref: string, unmoved?: boolean) => {
    // The editor stays to say why the check is not in its folder.
    if (unmoved) {
      setVersion((v) => v + 1)
      return
    }
    close()
    setVersion((v) => v + 1)
    const cut = ref.lastIndexOf("/")
    location.hash = checkHref({ node: ref.slice(0, cut), id: ref.slice(cut + 1) }, filterQuery(filters))
  }
  const deleted = () => {
    close()
    setSelected(null)
    setVersion((v) => v + 1)
    location.hash = "#/checks"
  }
  // A new check starts in the folder the list is narrowed to, when it is one.
  const narrowed = knownFilter(filters, folders.data).folder
  const placed = editing?.ref == null ? narrowed : folders.data?.items[editing.ref]
  const current = folders.data?.folders.some((f) => f.id === placed) ? (placed as number) : null
  const fromMap = editing?.stored ? undefined : rows?.find((r) => r.ref === editing?.ref && r.origin === "map")
  return (
    <ChecksView
      notices={<RefusedChecks version={version} onEdit={(ref) => setEditing({ ref, stored: true })} onRemoved={() => setVersion((v) => v + 1)} />}
      editor={
        editing &&
        (fromMap ? <MapCheckView check={fromMap} onCancel={close} /> : <CheckEditorPane key={editing.ref ?? ""} refId={editing.ref} folders={{ store: folderStore, state: folders, current }} onSaved={saved} onCancel={close} onDeleted={deleted} />)
      }
      onEdit={() => setEditing({ ref: selected })}
      rows={rows}
      error={error}
      signedOut={signedOut}
      selected={selected}
      filters={filters}
      onFilters={onFilters}
      folders={folders}
      folderActions={canWrite ? folderStore : undefined}
      views={{
        list: prefs.views,
        saving: prefs.saving,
        error: prefs.error,
        onSave: (name) => void prefsStore.save(name, filterQuery(filters)),
        onRemove: (name) => void prefsStore.remove(name),
      }}
      savedOpen={prefs.savedOpen}
      onOpenChange={prefsStore.setOpen}
      notice={prefs.openError}
      onChanged={() => setVersion((v) => v + 1)}
      onNew={() => setEditing({ ref: null })}
    />
  )
}

export type ChecksViewProps = {
  rows: CheckRow[] | null
  error?: string | null
  signedOut?: boolean
  selected: string | null
  filters: FilterState
  onFilters: (s: FilterState) => void
  folders: FolderStoreState
  folderActions?: FolderActions // undefined for a viewer
  views: {
    list: SavedView[]
    saving: boolean
    error: string | null
    onSave: (name: string) => void
    onRemove: (name: string) => void
  }
  savedOpen: Record<string, boolean> | null
  onOpenChange: (open: Record<string, boolean>) => void
  notice?: string | null // why the open folders were not saved
  onNew: () => void
  onChanged?: () => void
  // The editor takes the place of the detail while it is open.
  editor?: ReactNode
  onEdit?: () => void
  // Shown above the list, also when the list cannot be read.
  notices?: ReactNode
}

// The columns after the name. Each drops out as the list gets narrower, on a
// phone and beside the detail alike.
const COLUMNS = [
  { label: "Type", show: "hidden @2xl:table-cell" },
  { label: "Target", show: "hidden @4xl:table-cell" },
  { label: "Last results", show: "hidden @xl:table-cell" },
  { label: "Uptime 24 h", show: "hidden text-right @3xl:table-cell" },
  { label: "Uptime 30 d", show: "hidden text-right @2xl:table-cell" },
  { label: "Latency", show: "hidden text-right @5xl:table-cell" },
] as const

export function ChecksView({
  rows,
  error,
  signedOut,
  selected,
  filters,
  onFilters,
  folders,
  folderActions,
  views,
  savedOpen,
  onOpenChange,
  notice,
  onNew,
  onChanged,
  editor,
  onEdit,
  notices,
}: ChecksViewProps) {
  const canWrite = useCanWrite()
  const all = useMemo(() => rows ?? [], [rows])
  const data = folders.data
  const known = knownFilter(filters, data)
  const filtered = filterActive(known)
  const query = filterQuery(filters)
  const outline = buildOutline(checkModel, all, data, filters)
  const strip = attention(checkModel, all, data, filters)
  const count = (state: CheckRow["state"]) => all.filter((r) => r.state === state).length

  const [rowPause] = useState(() => createRowPauseStore((input, init) => fetch(input, init), () => onChanged?.()))
  const paused = useSyncExternalStore(rowPause.subscribe, rowPause.get, rowPause.get)
  const pausing = canWrite ? all.find((r) => r.ref === paused.pausing && !r.paused) : undefined

  const { open, setOpen } = useOutlineOpen(checkModel, all, data, filters, outline, savedOpen, onOpenChange)
  const editing = useFolderEditing({
    model: checkModel,
    items: all,
    filters,
    folders,
    actions: folderActions,
    setOpen,
    nameOf: (r) => `${r.id} on ${r.nodeName}`,
  })
  const { moveItems, chosen } = editing

  const link = (r: CheckRow) => (
    <a
      href={checkHref(r, query)}
      draggable={false}
      aria-current={r.ref === selected ? "true" : undefined}
      className="flex min-w-0 items-center gap-2"
    >
      <span className="flex w-3 shrink-0 justify-center" title={r.state}>
        <span className="lozenge" data-state={LOZENGE[r.state]} aria-hidden />
        <span className="sr-only">{r.state}</span>
      </span>
      <span className={cn("min-w-0 break-all font-mono text-[0.875rem]", r.state === "down" ? "font-bold text-blaze" : "font-semibold")}>{r.id}</span>
      <span className="min-w-0 break-all font-mono text-[0.8125rem] text-ink-2">{r.nodeName}</span>
    </a>
  )

  const renderItem = (r: CheckRow, ctx: OutlineCtx) => {
    const latency = r.state !== "paused" && r.last?.latencyMs !== undefined ? `${Math.round(r.last.latencyMs)} ms` : "-"
    const figure = "tabular whitespace-nowrap font-mono text-[0.8125rem] text-ink-2"
    // A click anywhere on the row opens the check; its controls keep their own.
    const openRow = (e: MouseEvent) => {
      const at = e.target as Element
      if (e.currentTarget.contains(at) && !at.closest("a, button, input")) location.hash = checkHref(r, query)
    }
    return (
      <TableRow onClick={openRow} className={cn("cursor-pointer", r.state === "down" && "bg-blaze-wash", r.ref === selected && "bg-sunk")}>
        <TableCell className="h-10 py-1" style={{ paddingLeft: ctx.indent }}>
          <div className="flex flex-wrap items-center gap-x-2">
            {link(r)}
            {r.expectFailure && <span className="whitespace-nowrap border border-rule-strong px-1 text-[0.6875rem] text-ink-2">must not answer</span>}
            {r.state === "paused" && <span className="text-xs text-ink-2">{r.paused?.until ? `paused until ${dayText(r.paused.until)}` : "paused"}</span>}
            {paused.error?.ref === r.ref && paused.pausing !== r.ref && (
              <p role="alert" className="w-full text-[0.8125rem] font-semibold text-blaze">
                {paused.error.message}
              </p>
            )}
          </div>
        </TableCell>
        <TableCell className={cn("h-10 py-1 font-mono text-[0.75rem] text-ink-3", COLUMNS[0].show)}>{r.type}</TableCell>
        <TableCell className={cn("h-10 max-w-[18rem] truncate py-1 font-mono text-[0.8125rem] text-ink-2", COLUMNS[1].show)} title={r.target}>
          {r.target}
        </TableCell>
        <TableCell className={cn("h-10 py-1", COLUMNS[2].show)}>
          <span className="@6xl:hidden">
            <BeatStrip beats={r.beats} max={30} />
          </span>
          <span className="hidden @6xl:block">
            <BeatStrip beats={r.beats} max={60} />
          </span>
        </TableCell>
        <TableCell className={cn("h-10 py-1", figure, COLUMNS[3].show)}>{uptimeText(r.uptime["24h"])}</TableCell>
        <TableCell className={cn("h-10 py-1", figure, COLUMNS[4].show)}>{uptimeText(r.uptime["30d"])}</TableCell>
        <TableCell className={cn("h-10 py-1", figure, COLUMNS[5].show)}>{latency}</TableCell>
        {canWrite && (
          <TableCell className="h-10 w-12 py-0 text-right">
            <RowMenu
              r={r}
              busy={paused.busy}
              onPause={() => rowPause.open(r.ref)}
              onResume={() => rowPause.resume(r.ref)}
              onMove={moveItems && (() => moveItems([r.ref]))}
            />
          </TableCell>
        )}
      </TableRow>
    )
  }

  const head = (
    <>
      <TableHead>Name</TableHead>
      {COLUMNS.map((c) => (
        <TableHead key={c.label} className={cn("whitespace-nowrap", c.show)}>
          {c.label}
        </TableHead>
      ))}
      {canWrite && (
        <TableHead className="w-12">
          <span className="sr-only">Actions</span>
        </TableHead>
      )}
    </>
  )

  const alerts = [editing.error, notice].filter(Boolean)

  return (
    <>
      <h1 className="sr-only">Checks</h1>
      <main className="mx-auto max-w-[90rem] px-4 py-6 sm:px-6 lg:py-8">
        <div className="mb-3 flex flex-wrap items-center gap-x-4 gap-y-2">
          <h2 className="text-xl font-bold tracking-[-0.01em]">Checks</h2>
          {rows && rows.length > 0 && (
            <p className="text-sm text-ink-2" aria-live="polite">
              <span className="tabular font-semibold text-ink">{rows.length}</span> {rows.length === 1 ? "check" : "checks"},{" "}
              <span className={cn("tabular font-semibold", count("down") > 0 ? "text-blaze" : "text-ink")}>{count("down")}</span> down,{" "}
              <span className="tabular font-semibold text-ink">{count("unknown")}</span> unknown,{" "}
              <span className="tabular font-semibold text-ink">{count("paused")}</span> paused
            </p>
          )}
          {canWrite && (
            <div className="flex flex-wrap items-center gap-2 sm:ml-auto">
              {editing.newFolder}
              <Button type="button" variant="outline" size="sm" onClick={onNew}>
                <Plus aria-hidden /> New check
              </Button>
            </div>
          )}
        </div>

        {!signedOut && notices}

        {signedOut ? (
          <SignInAgain />
        ) : error && !editor ? (
          <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
            <p className="font-semibold text-blaze">Could not load checks</p>
            <p className="mt-1 text-ink-2">{error}. This page retries every 10 s.</p>
          </div>
        ) : (
          <>
            {all.length > 0 && (
              <div className="mb-3 space-y-2">
                <FilterBar model={checkModel} items={all} folders={data?.folders ?? []} state={filters} onChange={onFilters} placeholder="Search name, target, node or folder" />
                {!data && folders.loadError && <p className="text-sm text-ink-2">Folders could not be loaded. This page retries every 10 s.</p>}
                <SavedViews
                  views={viewEntries(checkModel, all, data, filters.tree, views.list)}
                  current={query}
                  saving={views.saving}
                  error={views.error}
                  onPick={(q) => onFilters(parseFilterHash(checkModel, `?${q}`))}
                  onSave={views.onSave}
                  onRemove={views.onRemove}
                />
              </div>
            )}
            {alerts.map((a) => (
              <p key={a} role="alert" className="mb-3 text-sm font-semibold text-blaze">
                {a}
              </p>
            ))}
            <div className={cn("grid items-start gap-4", (selected || editor) && "lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]")}>
              <div className="@container min-w-0 space-y-3">
                {!rows ? (
                  <div aria-busy="true" className="space-y-4 border border-rule-strong bg-surface p-4">
                    <span className="skeleton w-48" />
                    <span className="skeleton w-64" />
                    <span className="skeleton w-40" />
                  </div>
                ) : rows.length === 0 ? (
                  <div className="border border-rule-strong bg-surface px-4 py-8">
                    <p className="font-semibold">No checks yet</p>
                    <p className="mt-1 text-sm text-ink-2">Probe checks from the settings and the map appear here</p>
                  </div>
                ) : (
                  <>
                    <AttentionStrip
                      rows={strip}
                      tone={worstTone(checkModel, strip)}
                      rowTone={(r) => toneOf(checkModel, r)}
                      refOf={checkModel.ref}
                      renderItem={link}
                      pathOf={(r) => folderPath(data?.folders ?? [], data?.items[r.ref])}
                      timeOf={(r) => checkTime(r, new Date())}
                    />
                    {chosen.size > 0 && <BulkBar count={chosen.size} onMove={() => moveItems?.([...chosen])} onClear={editing.clearChosen} />}
                    <OutlineTable
                      model={checkModel}
                      outline={outline}
                      open={open}
                      onToggle={(key) => setOpen(key, !open.has(key))}
                      head={head}
                      columns={COLUMNS.length + (canWrite ? 2 : 1)}
                      renderItem={renderItem}
                      folderMenu={editing.folderMenu}
                      busyKey={editing.busyKey ?? paused.busyRef}
                      selection={editing.selection}
                      drag={editing.drag}
                      emptyText="No check matches these filters"
                      filtered={filtered}
                      onClearFilters={() => onFilters({ ...EMPTY_FILTER, tree: filters.tree })}
                    />
                  </>
                )}
              </div>
              {(selected || editor) && (
                <section aria-label={selected ? `Check ${selected}` : "New check"} className="order-first min-w-0 border border-rule-strong bg-surface p-4 lg:order-none">
                  {editor || <CheckDetail key={selected} refId={selected!} onChanged={onChanged} onEdit={onEdit} />}
                </section>
              )}
            </div>
          </>
        )}

        <FolderDialogs editing={editing} />
        {pausing && (
          <Dialog open onClose={rowPause.close} title={`Pause ${pausing.id} on ${pausing.nodeName}`}>
            <div className="w-[26rem] max-w-full space-y-2 px-4 py-3">
              <PauseForm id={`row-pause-${pausing.ref}`} node={pausing.node} busy={paused.busy} onPause={rowPause.pause} onCancel={rowPause.close} />
              {paused.busy && <ThinkingOrb state="thinking" size={16} label="Pausing" />}
              {paused.error?.ref === pausing.ref && (
                <p role="alert" className="text-sm font-semibold text-blaze">
                  {paused.error.message}
                </p>
              )}
            </div>
          </Dialog>
        )}
      </main>
    </>
  )
}
