import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode, type Ref } from "react"
import { MoreHorizontal, Plus, Trash2, X } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Field, Input, Select } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { TableCell, TableHead, TableRow } from "@/components/ui/table"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { AttentionStrip } from "@/components/outline/attention-strip"
import { BulkBar } from "@/components/outline/bulk-bar"
import { FilterBar } from "@/components/outline/filter-bar"
import { FolderDialogs, useFolderEditing } from "@/components/outline/folder-editing"
import { FolderPicker } from "@/components/outline/folder-picker"
import { OutlineTable, type OutlineCtx } from "@/components/outline/outline-table"
import { SavedViews } from "@/components/outline/saved-views"
import { ScreenHeader } from "@/components/outline/screen-header"
import { useFilterHash, useOutlineOpen, useScreenFolders, useScreenPrefs, viewEntries } from "@/components/outline/use-outline"
import { ThinkingOrb } from "@/components/thinking-orb"
import type { Folder, FolderActions, FolderStoreState } from "@/lib/folders"
import {
  attention,
  buildOutline,
  EMPTY_FILTER,
  filterActive,
  filterQuery,
  folderChanged,
  folderPath,
  placedIn,
  startFolder,
  knownFilter,
  parseFilterHash,
  toneOf,
  worstTone,
  type FilterState,
  type SavedView,
} from "@/lib/outline"
import { openIssuesByRule, ruleModel, ruleTime } from "@/lib/rules-outline"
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
  sortRules,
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

// What the editor of a saved rule still has to say and retry: the rule is not
// in the folder that was chosen.
type Unmoved = { message: string; chosen: number | null }

// saveThenPlace saves a rule and then, when its folder was changed, places it
// by the id the save answers.
export async function saveThenPlace(
  save: () => Promise<{ ok: boolean; id?: number }>,
  place: (ref: string) => Promise<boolean>,
  changed: boolean,
): Promise<"saved" | "saved-not-placed" | "failed"> {
  const res = await save()
  if (!res.ok) return "failed"
  if (!changed || res.id === undefined) return "saved"
  return (await place(String(res.id))) ? "saved" : "saved-not-placed"
}

// The filters are read from the address with the chips, pickers and groupings
// only, which no rule or issue changes. One object, so that the hooks of the
// screen do not run again on every render.
const HASH_MODEL = ruleModel([], new Date(0))

// #/rules/<id> opens a rule's editor; #/rules/<id>/test also runs its test. The
// filter query may follow either.
function deepRule(hash: string): { id: number; test: boolean } | null {
  const m = /^#\/rules\/(\d+)(\/test)?\/?(\?.*)?$/.exec(hash)
  return m ? { id: Number(m[1]), test: !!m[2] } : null
}

export function RulesScreen({ tick }: { tick: number }) {
  const canWrite = useCanWrite()
  const [local, setLocal] = useState(0)
  const refresh = useCallback(() => setLocal((n) => n + 1), [])
  const rules = useJSON<Rule[]>("/api/rules", tick + local)
  const issues = useJSON<Issue[]>("/api/issues?informational=exclude", tick + local)
  const nodes = useJSON<RuleNode[]>("/api/nodes", tick)
  const items = useJSON<RuleItem[]>("/api/items", tick)
  const [deep, setDeep] = useState(() => deepRule(location.hash))
  // #/rules?new=1&key=<key> opens a new rule with the item key filled.
  const [newKey, setNewKey] = useState(() => newRuleKeyFromHash(location.hash))
  const [editing, setEditing] = useState<number | "new" | null>(deep?.id ?? (newKey !== null ? "new" : null))
  const { store: folderStore, folders } = useScreenFolders("rules", tick + local)
  const { store: prefsStore, prefs } = useScreenPrefs("rules")
  const { filters, onFilters } = useFilterHash(HASH_MODEL, folders.data, () => {
    const to = deepRule(location.hash)
    const key = newRuleKeyFromHash(location.hash)
    setDeep(to)
    setNewKey(key)
    setEditing(to?.id ?? (key !== null ? "new" : null))
  })
  // The address names the open rule and keeps the filter query.
  useEffect(() => {
    const want = typeof editing === "number" ? `#/rules/${editing}` : "#/rules"
    const path = location.hash.split("?")[0]
    if (path === want || (typeof editing === "number" && path.startsWith(`${want}/`))) return
    const q = filterQuery(filters)
    history.replaceState(null, "", want + (q && `?${q}`))
  }, [editing])
  const [notice, setNotice] = useState<Notice>(null)
  const [busy, setBusy] = useState<number | null>(null) // the rule being switched
  const [muting, setMuting] = useState<number | null>(null)
  const [muteError, setMuteError] = useState<string | null>(null)

  const list = useMemo(() => sortRules(Array.isArray(rules.data) ? rules.data : []), [rules.data])
  const issueList = useMemo(() => (Array.isArray(issues.data) ? issues.data : []), [issues.data])
  const nodeList = useMemo(() => (Array.isArray(nodes.data) ? nodes.data : []), [nodes.data])
  const itemList = useMemo(() => (Array.isArray(items.data) ? items.data : []), [items.data])
  const current = typeof editing === "number" ? (list.find((r) => r.id === editing) ?? null) : null
  // The editor of a new rule is mounted again once the rule is created, so what
  // it could not move is kept here until another editor opens.
  const [unmoved, setUnmoved] = useState<(Unmoved & { id: number }) | null>(null)
  useEffect(() => {
    if (unmoved && editing !== unmoved.id) setUnmoved(null)
  }, [editing])
  const editorFolder = editing === "new" ? startFolder(filters, folders.data) : placedIn(folders.data, String(editing))

  // setMute mutes a rule until a time, or unmutes it with null. It resolves
  // false with the server's message in the notice when the change is refused.
  async function setMute(r: Rule, until: Date | null): Promise<boolean> {
    setMuteError(null)
    setMuting(r.id)
    const res = await call("PATCH", `/api/rules/${r.id}`, { mutedUntil: until ? rfc3339(until) : null })
    setMuting(null)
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
    <RulesView
      // Without the issues no rule can be marked firing, so the list waits for them.
      rules={rules.data && (issues.loaded || issues.error) ? list : null}
      issues={issueList}
      issuesError={issues.error}
      issuesRead={!!issues.data}
      nodes={nodeList}
      items={itemList}
      matchesKnown={!!nodes.data && !!items.data}
      error={rules.error}
      signedOut={rules.signedOut}
      selected={typeof editing === "number" ? editing : null}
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
      message={notice}
      busy={busy}
      muting={muting}
      muteError={muteError}
      onOpen={(id) => {
        setNotice(null)
        setEditing(id)
      }}
      onNew={() => {
        setNotice(null)
        setNewKey(null)
        setEditing("new")
      }}
      onToggle={toggle}
      onMute={setMute}
      editor={
        editing !== null &&
        (canWrite ? editing === "new" || current : current) && (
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
            folders={folders.data?.folders}
            folder={editorFolder}
            unmoved={unmoved && unmoved.id === editing ? unmoved : undefined}
            onPlace={(ref, id) => folderStore.place([ref], id)}
            takeError={() => {
              const words = folderStore.get().error
              folderStore.clearError()
              return words
            }}
            onNotice={setNotice}
            onSaved={(r, left) => {
              setUnmoved(left ? { ...left, id: r.id } : null)
              setEditing(r.id)
              refresh()
            }}
            onDeleted={() => {
              setEditing(null)
              refresh()
            }}
          />
        )
      }
    />
  )
}

export type RulesViewProps = {
  rules: Rule[] | null
  issues: Issue[]
  issuesError?: string | null
  issuesRead?: boolean // the issues shown are those of an earlier read
  nodes: RuleNode[]
  items: RuleItem[]
  matchesKnown: boolean
  error?: string | null
  signedOut?: boolean
  selected: number | null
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
  message?: Notice // what became of the last write to a rule
  busy: number | null // the rule whose switch is in flight
  muting?: number | null // the rule whose mute is in flight
  muteError: string | null
  onOpen: (id: number) => void
  onNew: () => void
  onToggle: (r: Rule, enabled: boolean) => void
  onMute: (r: Rule, until: Date | null) => Promise<boolean>
  // Beside the list while a rule is open.
  editor?: ReactNode
}

export function RulesView({
  rules,
  issues,
  issuesError,
  issuesRead,
  nodes,
  items,
  matchesKnown,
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
  message,
  busy,
  muting,
  muteError,
  onOpen,
  onNew,
  onToggle,
  onMute,
  editor,
}: RulesViewProps) {
  const canWrite = useCanWrite()
  const all = useMemo(() => rules ?? [], [rules])
  // The time of the model moves with what was read, not with every render.
  const { model, now, byRule } = useMemo(() => {
    const now = new Date()
    return { model: ruleModel(issues, now), now, byRule: openIssuesByRule(issues) }
  }, [issues, rules])
  const data = folders.data
  const known = knownFilter(filters, data)
  const filtered = filterActive(known)
  const query = filterQuery(filters)
  const outline = buildOutline(model, all, data, filters)
  const strip = attention(model, all, data, filters)

  const { open, setOpen } = useOutlineOpen(model, all, data, filters, outline, savedOpen, onOpenChange)
  const editing = useFolderEditing({ model, items: all, filters, folders, actions: folderActions, setOpen, nameOf: (r) => r.name })
  const { moveItems, chosen } = editing

  // The strip shows a rule by its lozenge, its name and what it watches.
  const stripKey = (r: Rule) => {
    const w = selectorWords(r)
    return r.type === "availability" ? (w.node ?? "every node") : w.what
  }
  const compact = (r: Rule) => {
    return (
      <button
        type="button"
        onClick={() => onOpen(r.id)}
        aria-label={`${canWrite ? "Edit" : "Open"} rule ${r.name}`}
        aria-pressed={selected === r.id}
        className="flex min-w-0 max-w-full items-center gap-2 text-left hover:underline"
      >
        <Mark state={model.state(r)} enabled={r.enabled} />
        <span title={r.name} className={cn("min-w-0 break-words max-sm:truncate", byRule.has(r.id) ? "font-bold text-blaze" : "font-semibold")}>{r.name}</span>
        <span className="min-w-0 break-all font-mono text-[0.8125rem] text-ink-2 max-sm:hidden">{stripKey(r)}</span>
      </button>
    )
  }

  const head = (
    <>
      <TableHead>Rule</TableHead>
      <TableHead className="hidden sm:table-cell">Raises when</TableHead>
      <TableHead className="hidden sm:table-cell">Clears when</TableHead>
      <TableHead className="hidden md:table-cell">Severity</TableHead>
      <TableHead className="hidden text-right md:table-cell">Matches</TableHead>
      <TableHead className="text-right">On</TableHead>
      {canWrite && (
        <TableHead className="w-12">
          <span className="sr-only">Actions</span>
        </TableHead>
      )}
    </>
  )

  const alerts = [editing.error, notice, issuesError &&
    (issuesRead
      ? `Open issues could not be read; firing shows the last good read: ${issuesError}`
      : `Open issues could not be loaded, so no rule shows as firing: ${issuesError}`)].filter(Boolean)

  return (
    <>
      <h1 className="sr-only">Rules</h1>
      <main className="mx-auto max-w-[90rem] px-4 py-6 sm:px-6 lg:py-8">
        <ScreenHeader
          title="Rules"
          counts={
            rules &&
            rules.length > 0 && (
              <>
                <span className="tabular font-semibold text-ink">{rules.length}</span> {rules.length === 1 ? "rule" : "rules"},{" "}
                <span className="tabular font-semibold text-ink">{rules.filter((r) => r.enabled).length}</span> on,{" "}
                <span className={cn("tabular font-semibold", rules.some((r) => byRule.has(r.id)) ? "text-blaze" : "text-ink")}>
                  {rules.filter((r) => byRule.has(r.id)).length}
                </span>{" "}
                firing, <span className="tabular font-semibold text-ink">{rules.filter((r) => activeUntil(r.mutedUntil, now) !== null).length}</span> muted
              </>
            )
          }
          actions={
            canWrite && (
              <>
                {editing.newFolder}
                <Button type="button" variant="outline" size="sm" onClick={onNew}>
                  <Plus aria-hidden /> New rule
                </Button>
              </>
            )
          }
        />

        <p
          role={message?.kind === "error" ? "alert" : "status"}
          className={cn("mb-3 text-sm", message ? (message.kind === "error" ? "font-semibold text-blaze" : "text-ink-2") : "sr-only")}
        >
          {message?.text}
        </p>

        {signedOut ? (
          <SignInAgain />
        ) : (
          <>
            {!error && all.length > 0 && (
              <div className="mb-3 space-y-2">
                <FilterBar model={model} items={all} folders={data?.folders ?? []} state={filters} onChange={onFilters} placeholder="Search name, node, item key or folder" />
                {!data && folders.loadError && <p className="text-sm text-ink-2">Folders could not be loaded. This page retries every 30 s.</p>}
                <SavedViews
                  views={viewEntries(model, all, data, filters.tree, views.list)}
                  current={query}
                  saving={views.saving}
                  error={views.error}
                  onPick={(q) => onFilters(parseFilterHash(model, `?${q}`))}
                  onSave={views.onSave}
                  onRemove={views.onRemove}
                />
              </div>
            )}
            {alerts.map((a) => (
              <p key={String(a)} role="alert" className="mb-3 text-sm font-semibold text-blaze">
                {a}
              </p>
            ))}
            <div className={cn("grid items-start gap-x-8 gap-y-6", editor && "lg:grid-cols-[minmax(0,1.45fr)_minmax(0,1fr)]")}>
              <div className={cn("min-w-0 space-y-3", editor && "lg:col-start-1 lg:row-start-1")}>
                {error ? (
                  <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
                    <p className="font-semibold text-blaze">Could not load rules</p>
                    <p className="mt-1 text-ink-2">{error}. If the rule engine is off, start Panopticon with a database; this page retries every 30 s.</p>
                  </div>
                ) : !rules ? (
                  <div aria-busy="true" className="space-y-4 border border-rule-strong bg-surface p-4">
                    <span className="skeleton w-48" />
                    <span className="skeleton w-64" />
                    <span className="skeleton w-40" />
                  </div>
                ) : rules.length === 0 ? (
                  <div className="border border-rule-strong bg-surface px-4 py-8">
                    <p className="font-semibold">No rules yet</p>
                    <p className="mt-1 text-sm text-ink-2">
                      Without a rule nothing can raise an issue. A rule picks items by node and key, raises at one level and clears at another.
                    </p>
                  </div>
                ) : (
                  <>
                    <AttentionStrip
                      rows={strip}
                      tone={worstTone(model, strip)}
                      rowTone={(r) => toneOf(model, r)}
                      refOf={model.ref}
                      renderItem={compact}
                      keyOf={stripKey}
                      pathOf={(r) => folderPath(data?.folders ?? [], data?.items[model.ref(r)])}
                      timeOf={(r) => ruleTime(r, byRule.get(r.id) ?? [], now)}
                    />
                    {chosen.size > 0 && <BulkBar count={chosen.size} onMove={() => moveItems?.([...chosen])} onClear={editing.clearChosen} />}
                    <OutlineTable
                      model={model}
                      outline={outline}
                      open={open}
                      onToggle={(key) => setOpen(key, !open.has(key))}
                      head={head}
                      columns={canWrite ? 7 : 6}
                      // Called, not mounted: the table adds its cells to the TableRow.
                      renderItem={(r, ctx) =>
                        RuleRow({
                          r,
                          ctx,
                          state: model.state(r),
                          selected: selected === r.id,
                          matches: matchCount(r, nodes, items),
                          matchesKnown,
                          busy: busy === r.id,
                          muting: muting === r.id,
                          canWrite,
                          onEdit: () => onOpen(r.id),
                          onToggle: (v) => onToggle(r, v),
                          onMute: (until) => onMute(r, until),
                          onMove: moveItems && (() => moveItems([model.ref(r)])),
                          muteError,
                        })
                      }
                      folderMenu={editing.folderMenu}
                      busyKey={editing.busyKey}
                      selection={editing.selection}
                      drag={editing.drag}
                      emptyText="No rule matches these filters"
                      filtered={filtered}
                      onClearFilters={() => onFilters({ ...EMPTY_FILTER, tree: filters.tree })}
                    />
                  </>
                )}
              </div>
              {editor}
            </div>
          </>
        )}

        <FolderDialogs editing={editing} />
      </main>
    </>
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

// The lozenge of each state: blaze for firing, ochre for muted, flat grey for
// off; the rest is the plain one.
const LOZENGE: Record<string, string> = { firing: "down", muted: "warning", overridden: "up", off: "off", quiet: "up" }
// What a screen reader hears, in the words of the chips and rollups.
const STATE_WORD: Record<string, string> = { firing: "firing", muted: "muted", overridden: "has overrides", off: "off", quiet: "on" }

function Mark({ state, enabled }: { state: string; enabled: boolean }) {
  return (
    <span className="flex w-3 shrink-0 justify-center">
      <span className="lozenge" data-state={!enabled && state === "overridden" ? "off" : LOZENGE[state]} aria-hidden />
      <span className="sr-only">{STATE_WORD[state]}</span>
    </span>
  )
}

export function RuleRowMenu({
  name,
  onMove,
  onMute,
  muted,
  triggerRef,
}: {
  name: string
  onMove?: () => void
  // Mute is in this menu on a phone, where the row has no room for its button.
  onMute?: () => void
  muted?: boolean
  triggerRef?: Ref<HTMLButtonElement>
}) {
  // Mute opens once the menu has closed: an open menu would pull the focus back.
  const toMute = useRef(false)
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        ref={triggerRef}
        aria-label={`Actions for rule ${name}`}
        className={cn("grid size-8 shrink-0 place-items-center rounded-sm text-ink-2 hover:bg-sunk hover:text-ink max-sm:size-10", !onMove && "sm:hidden")}
      >
        <MoreHorizontal className="size-4" aria-hidden />
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align="end"
        onCloseAutoFocus={(e) => {
          if (!toMute.current) return
          toMute.current = false
          e.preventDefault()
          onMute?.()
        }}
      >
        {onMute && (
          <DropdownMenuItem
            className="sm:hidden"
            onSelect={() => {
              toMute.current = true
            }}
          >
            {muted ? "Change or end mute" : "Mute until..."}
          </DropdownMenuItem>
        )}
        {onMove && <DropdownMenuItem onSelect={onMove}>Move to folder</DropdownMenuItem>}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

// The last cell of a writer's row: Mute and the row menu. On a phone only the
// menu shows, and it opens Mute.
function RuleActions({
  r,
  muting,
  muteError,
  onMute,
  onMove,
}: {
  r: Rule
  muting: boolean
  muteError: string | null
  onMute: (until: Date | null) => Promise<boolean>
  onMove?: () => void
}) {
  const [open, setOpen] = useState(false)
  const menu = useRef<HTMLButtonElement>(null)
  return (
    <div className="flex items-center justify-end gap-1 whitespace-nowrap">
      {muting && <ThinkingOrb state="thinking" size={16} label="Saving" />}
      <MuteUntil
        until={r.mutedUntil}
        subject={`rule ${r.name}`}
        iconOnly
        className="max-sm:hidden"
        opened={open}
        onOpenedChange={setOpen}
        returnFocus={menu}
        busy={muting}
        error={muteError}
        onMute={(at) => onMute(at)}
        onUnmute={() => onMute(null)}
      />
      <RuleRowMenu name={r.name} onMove={onMove} onMute={() => setOpen(true)} muted={activeMuted(r)} triggerRef={menu} />
    </div>
  )
}

function RuleRow({
  r,
  ctx,
  state,
  selected,
  matches,
  matchesKnown,
  busy,
  muting,
  canWrite,
  onEdit,
  onToggle,
  onMute,
  onMove,
  muteError,
}: {
  r: Rule
  ctx: OutlineCtx
  state: string
  selected: boolean
  matches: number
  matchesKnown: boolean
  busy: boolean
  muting: boolean
  canWrite: boolean
  onEdit: () => void
  onToggle: (v: boolean) => void
  onMute: (until: Date | null) => Promise<boolean>
  onMove?: () => void
  muteError: string | null
}) {
  const w = selectorWords(r)
  const firing = state === "firing"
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
  const muted = activeUntil(r.mutedUntil, new Date())
  return (
    <TableRow className={cn("min-h-12", firing && "bg-blaze-wash", selected && "bg-sunk", !r.enabled && "text-ink-3")}>
      <TableCell className={cn("border-l-[3px]", selected ? "border-ink" : "border-transparent")} style={{ paddingLeft: ctx.indent }}>
        <div className="flex items-start gap-2">
          <span className="mt-1.5 flex">
            <Mark state={state} enabled={r.enabled} />
          </span>
          <div className="min-w-0 flex-1">
            <Opener onClick={onEdit} label={`${canWrite ? "Edit" : "Open"} rule ${r.name}`} selected={selected}>
              <span className={cn("block font-semibold", !r.enabled && "font-normal", firing && "font-bold text-blaze")}>{r.name}</span>
              <span className="block text-[0.8125rem] text-ink-2 [overflow-wrap:anywhere] max-sm:line-clamp-1">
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
            {muted && (
              <span className="mt-0.5 block text-[0.75rem] text-ink-2">
                Muted until <span className="tabular font-mono">{untilText(muted, new Date())}</span>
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
          </div>
        </div>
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
      <TableCell className="whitespace-nowrap text-right">
        {busy && <ThinkingOrb state="thinking" size={16} className="mr-2 align-middle" label="Saving" />}
        {canWrite ? (
          <Switch checked={r.enabled} disabled={busy} onCheckedChange={onToggle} aria-label={`Enable ${r.name}`} />
        ) : (
          <span className="text-[0.8125rem] font-semibold">{r.enabled ? "on" : "off"}</span>
        )}
      </TableCell>
      {canWrite && (
        <TableCell className="w-12 max-sm:pl-0">
          <RuleActions r={r} muting={muting} muteError={muteError} onMute={onMute} onMove={onMove} />
        </TableCell>
      )}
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
                    {busy && <ThinkingOrb state="thinking" size={16} label="Saving" />}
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
                  {busy && <ThinkingOrb state="thinking" size={16} label="Removing" />}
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
  folders,
  folder = null,
  onPlace,
  takeError,
  unmoved,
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
  onSaved: (r: Rule, unmoved?: Unmoved) => void
  onDeleted: () => void
  folders?: Folder[] // no Folder field without them
  folder?: number | null // where the rule is, or where a new one starts
  onPlace?: (ref: string, id: number | null) => Promise<boolean>
  takeError?: () => string | null // why onPlace failed, said once
  unmoved?: Unmoved
}) {
  // A viewer reads the whole rule as text and nothing saves.
  const ro = !useCanWrite()
  const [d, setD] = useState<Draft>(rule ? toDraft(rule) : { ...BLANK, key: initialKey })
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [general, setGeneral] = useState(unmoved?.message ?? "")
  // undefined until a folder is picked, so the field follows the stored one.
  const [picked, setPicked] = useState<number | null | undefined>(unmoved?.chosen)
  // A new rule keeps the folder it started with, once the folders are read.
  const start = useRef<number | null | undefined>(undefined)
  if (rule === null && folders && start.current === undefined) start.current = folder
  const shown = rule === null ? (start.current ?? null) : folder
  const chosen = picked === undefined ? shown : picked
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
    // Rule ids are new and deleting a rule removes its placement, so a new
    // rule is in no folder.
    const changed = !!folders && !!onPlace && folderChanged(chosen, isNew ? null : folder)
    let res!: Result
    const outcome = await saveThenPlace(
      async () => {
        res = isNew ? await call("POST", "/api/rules", toBody(d)) : await call("PATCH", `/api/rules/${rule.id}`, toBody(d))
        return { ok: res.ok, id: res.ok ? (res.body as Rule).id : undefined }
      },
      (ref) => onPlace!(ref, chosen),
      changed,
    )
    setSaving(false)
    if (outcome !== "failed") {
      const saved = res.body as Rule
      onNotice({ kind: "ok", text: `${saved.name} saved${isNew ? " and created" : ""}.` })
      setD(toDraft(saved))
      if (outcome === "saved") {
        setPicked(undefined)
        onSaved(saved)
        return
      }
      const message = `Saved, but not moved to the folder: ${takeError?.() ?? "another folder change is running"}`
      setPicked(chosen)
      setGeneral(message)
      onSaved(saved, { message, chosen })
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

          {folders && (
            <div className="text-sm sm:max-w-[50%]">
              {ro ? (
                <>
                  <p className="mb-1 text-[0.75rem] font-semibold text-ink-2">Folder</p>
                  <p className="break-words">{folderPath(folders, chosen).join(" \u203a ") || "Not in a folder"}</p>
                </>
              ) : (
                <>
                  <label htmlFor="rule-folder" className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
                    Folder
                  </label>
                  <FolderPicker id="rule-folder" folders={folders} value={chosen} onChange={setPicked} disabled={saving} />
                </>
              )}
            </div>
          )}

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
              {saving && <ThinkingOrb state="thinking" size={16} label="Deleting" />}
            </div>
          ) : (
            <div className="flex flex-wrap items-center gap-2">
              <Button type="submit" size="sm" disabled={saving}>
                {saving ? "Saving" : isNew ? "Create rule" : "Save changes"}
              </Button>
              <Button type="button" variant="outline" size="sm" onClick={onClose}>
                {isNew ? "Cancel" : "Close"}
              </Button>
              {saving && <ThinkingOrb state="thinking" size={16} label="Saving" />}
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
