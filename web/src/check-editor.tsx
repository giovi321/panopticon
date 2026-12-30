import { useRef, useState, useSyncExternalStore, type FormEvent } from "react"
import { removeRow } from "@/check-refused"
import { ConfirmPanel } from "@/components/confirm-panel"
import { FieldControl } from "@/components/list-editor"
import { FolderPicker } from "@/components/outline/folder-picker"
import { ReadOnlyProvider } from "@/components/read-only"
import { SignInAgain } from "@/components/sign-in-again"
import { ThinkingOrb } from "@/components/thinking-orb"
import { Button } from "@/components/ui/button"
import { dayText, testCheck, type CheckRow, type TestOutcome } from "@/lib/checks"
import type { ConfigDoc, ListItem, Raw } from "@/lib/config"
import { SignedOut, useJSON } from "@/lib/data"
import type { Folder, FolderStoreState, createFolderStore } from "@/lib/folders"
import { LIST_SPECS, applies, checkRow, rowOf, saveList, storedItems, valuesOf, type ListSave } from "@/lib/lists"
import { folderChanged, folderPath, placedIn } from "@/lib/outline"
import { useCanWrite } from "@/lib/role"

const spec = LIST_SPECS["probes.checks"]

export type EditorFolder = {
  folders: Folder[]
  start: number | null // where a new check starts
  placementOf: (ref: string) => number | null // the stored placement, as it is now
  place: (refs: string[], id: number | null) => Promise<boolean>
  takeError: () => string | null // why place failed, said once
}

export type EditorState = {
  values: Record<string, Raw>
  folder: number | null | undefined // undefined until picked: the field follows the stored one
  unmoved: string | null // why a saved check was not moved
  savedNew: boolean // a new check is stored and the editor is still open
  fieldError: { field: string; message: string } | null
  testing: boolean
  outcome: TestOutcome | null // of the draft as it is now
  testError: string | null // the test did not run
  saving: boolean
  result: Exclude<ListSave, { kind: "saved" }> | null // why the last save failed
  signedOut: boolean
  confirming: boolean // the delete confirmation is open
  deleting: boolean
  deleteFailure: Exclude<ListSave, { kind: "saved" }> | null
}

// createEditorStore holds the draft of one check and does its requests with f.
// initial is the row being edited, null for a new check; rows is the whole
// probes.checks list as GET /api/config answers it. The draft starts from the
// config row, never from GET /api/checks, which masks passwords in targets.
// onSaved gets unmoved when the check is saved but not in the chosen folder.
// folder answers the folders as they are now: they can load after the editor
// opened.
export function createEditorStore(f: typeof fetch, initial: ListItem | null, rows: ListItem[], onSaved: (ref: string, unmoved?: boolean) => void, onDeleted: () => void = () => {}, folder: () => EditorFolder | null = () => null) {
  // The row as it is stored and the list that holds it. Both move on when a
  // save leaves the editor open.
  let stored = initial
  let list = rows
  let base = initial?.config ?? {}
  let start = valuesOf(spec, base)
  let state: EditorState = { values: start, folder: initial ? undefined : (folder()?.start ?? null), unmoved: null, savedNew: false, fieldError: null, testing: false, outcome: null, testError: null, saving: false, result: null, signedOut: false, confirming: false, deleting: false, deleteFailure: null }
  const listeners = new Set<() => void>()
  const set = (part: Partial<EditorState>) => {
    state = { ...state, ...part }
    listeners.forEach((l) => l())
  }
  // A test answer counts only while the draft it tested is unchanged.
  let asked = 0

  // draft is the row to send; a row nobody changed goes back as stored.
  const draft = () => (stored && JSON.stringify(state.values) === JSON.stringify(start) ? base : rowOf(spec, base, state.values))

  function invalid(): boolean {
    const bad = checkRow(spec, state.values)
    set({ fieldError: bad })
    return bad !== null
  }

  return {
    get: () => state,
    subscribe: (l: () => void) => {
      listeners.add(l)
      return () => {
        listeners.delete(l)
      }
    },
    change(name: string, value: Raw) {
      asked++
      set({ values: { ...state.values, [name]: value }, fieldError: null, testing: false, outcome: null, testError: null })
    },
    changeFolder: (id: number | null) => set({ folder: id }),
    async test() {
      if (state.testing || invalid()) return
      const mine = ++asked
      set({ testing: true, outcome: null, testError: null })
      try {
        const outcome = await testCheck(f, draft())
        if (mine === asked) set({ testing: false, outcome })
      } catch (e) {
        if (mine !== asked) return
        if (e instanceof SignedOut) set({ testing: false, signedOut: true })
        else set({ testing: false, testError: (e as Error).message })
      }
    },
    async save() {
      if (state.saving || state.deleting || invalid()) return
      const ref = spec.idOf(state.values)
      if (!stored && list.some((r) => r.id === ref)) {
        set({ fieldError: { field: "id", message: `a check ${ref} already exists` } })
        return
      }
      const row = draft()
      const values = state.values
      // What the field shows: the picked folder, else where the check is now.
      const folders = folder()
      const picked = state.folder
      const chosen = picked !== undefined ? picked : stored ? (folders?.placementOf(stored.id) ?? null) : null
      const send = storedItems(list).map((i) => (i.id === stored?.id ? row : (i.config ?? {})))
      if (!stored) send.push(row)
      set({ saving: true, result: null, unmoved: null })
      const res = await saveList(f, "probes", spec.path, send)
      if (res.kind !== "saved") {
        const field = res.kind === "invalid" && res.item === ref && spec.fields.some((x) => x.name === res.field) ? res.field : undefined
        set({ saving: false, result: res, fieldError: field ? { field, message: res.message } : null })
        return
      }
      // A new or renamed ref can hold the placement a deleted check left.
      if (folders && folderChanged(chosen, folders.placementOf(ref)) && !(await folders.place([ref], chosen))) {
        const next: ListItem = { id: ref, source: "db", hidden: false, config: row }
        list = stored ? list.map((r) => (r === stored ? next : r)) : [...list, next]
        stored = next
        base = row
        start = values
        set({ saving: false, savedNew: !initial, folder: chosen, unmoved: folders.takeError() ?? "another folder change is running" })
        onSaved(ref, true)
        return
      }
      set({ saving: false })
      onSaved(ref)
    },
    askDelete: () => set({ confirming: true, deleteFailure: null }),
    cancelDelete: () => set({ confirming: false }),
    // remove takes the stored row out of the list.
    async remove() {
      if (!stored || stored.source !== "db" || state.saving || state.deleting) return
      set({ deleting: true, deleteFailure: null })
      const res = await removeRow(f, stored.id)
      if (res.kind === "saved") {
        set({ deleting: false, confirming: false })
        onDeleted()
        return
      }
      set({ deleting: false, confirming: false, deleteFailure: res })
    },
  }
}

export type EditorViewProps = {
  state: EditorState
  initial: ListItem | null
  onChange: (name: string, value: Raw) => void
  onTest: () => void
  onSave: () => void
  onCancel: () => void
  onAskDelete?: () => void
  onCancelDelete?: () => void
  onDelete?: () => void
  folders?: Folder[] | null // no Folder field without them
  placed?: number | null // the stored placement of the open check
  onFolder?: (id: number | null) => void
}

const heading = "min-w-0 flex-1 break-words font-mono text-[0.9375rem] font-bold"

export function CheckEditorView({ state, initial, onChange, onTest, onSave, onCancel, onAskDelete, onCancelDelete = () => {}, onDelete = () => {}, folders, placed = null, onFolder = () => {} }: EditorViewProps) {
  const canWrite = useCanWrite()
  const readOnly = initial?.source === "env"
  const { result, outcome, deleteFailure } = state
  const deletable = canWrite && initial?.source === "db"
  const chosen = state.folder === undefined ? placed : state.folder
  const fields = spec.fields.filter((f) => applies(f, state.values))
  const grid = (list: typeof fields) => (
    <div className="grid gap-x-6 gap-y-3 sm:grid-cols-2">
      {list.map((f) => (
        <FieldControl
          key={f.name}
          f={f}
          value={state.values[f.name] ?? ""}
          error={state.fieldError?.field === f.name ? state.fieldError.message : undefined}
          disabled={!readOnly && f.idPart && (initial !== null || state.savedNew)}
          onChange={(v) => onChange(f.name, v)}
        />
      ))}
    </div>
  )
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!readOnly) onSave()
  }
  return (
    <form onSubmit={submit} noValidate aria-label={initial ? `Check ${initial.id}` : "New check"} className="space-y-4">
      <div className="flex items-start gap-3">
        <h3 className={heading}>{initial ? initial.id : "New check"}</h3>
        <Button type="button" variant="ghost" size="sm" onClick={onCancel}>
          {readOnly ? "Close" : "Cancel"}
        </Button>
      </div>
      {state.signedOut && <SignInAgain />}
      {readOnly && <p className="text-[0.8125rem] text-ink-2">Set in the environment (probes.checks). Change it there</p>}
      <ReadOnlyProvider value={readOnly}>{grid(fields.filter((f) => f.idPart))}</ReadOnlyProvider>
      {folders && (
        <div className="text-sm sm:max-w-[50%]">
          {canWrite && !readOnly ? (
            <>
              <label htmlFor="check-folder" className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
                Folder
              </label>
              <FolderPicker id="check-folder" folders={folders} value={chosen} onChange={onFolder} disabled={state.saving} />
            </>
          ) : (
            <>
              <p className="mb-1 text-[0.75rem] font-semibold text-ink-2">Folder</p>
              <p className="break-words">{folderPath(folders, chosen).join(" \u203a ") || "Not in a folder"}</p>
            </>
          )}
        </div>
      )}
      <ReadOnlyProvider value={readOnly}>{grid(fields.filter((f) => !f.idPart))}</ReadOnlyProvider>
      {state.unmoved && (
        <p role="alert" className="text-sm font-semibold text-blaze">
          Saved, but not moved to the folder: {state.unmoved}
        </p>
      )}
      {result && (
        <div role="alert" className="border border-blaze bg-blaze-wash p-3 text-sm">
          <p className="font-semibold text-blaze">Not saved</p>
          <p className="mt-1 text-ink-2">{result.message}</p>
          {result.kind === "conflict" && result.keys.length > 0 && (
            <ul className="mt-1 break-all font-mono text-[0.8125rem]">
              {result.keys.map((k) => (
                <li key={k}>{k}</li>
              ))}
            </ul>
          )}
        </div>
      )}
      {!readOnly && (
        <div className="flex flex-wrap items-center gap-2">
          <Button type="submit" size="sm" disabled={state.saving}>
            {state.saving ? "Saving" : "Save check"}
          </Button>
          <Button type="button" variant="outline" size="sm" disabled={state.testing} onClick={onTest}>
            {state.testing ? "Testing" : "Test"}
          </Button>
          {state.saving && <ThinkingOrb state="thinking" size={16} label="Saving" />}
        </div>
      )}
      {deleteFailure && (
        <div role="alert" className="border border-blaze bg-blaze-wash p-3 text-sm">
          <p className="font-semibold text-blaze">Not deleted</p>
          <p className="mt-1 text-ink-2">{deleteFailure.message}</p>
          {deleteFailure.kind === "conflict" && deleteFailure.keys.length > 0 && (
            <ul className="mt-1 break-all font-mono text-[0.8125rem]">
              {deleteFailure.keys.map((k) => (
                <li key={k}>{k}</li>
              ))}
            </ul>
          )}
        </div>
      )}
      {state.testError && (
        <p role="alert" className="text-sm font-semibold text-blaze">
          Not tested: {state.testError}
        </p>
      )}
      {outcome && <Outcome o={outcome} />}
      {deletable &&
        (state.confirming ? (
          <ConfirmPanel label={`Confirm deleting ${initial.id}`} confirm="Delete check" disabled={state.deleting} className="border-t border-rule pt-3 text-[0.8125rem]" onConfirm={onDelete} onCancel={onCancelDelete}>
            <p>Delete the check {initial.id}? This cannot be undone</p>
          </ConfirmPanel>
        ) : (
          <div className="border-t border-rule pt-3">
            <Button type="button" variant="ghost" size="sm" onClick={onAskDelete}>
              Delete
            </Button>
          </div>
        ))}
    </form>
  )
}

const RAW: Record<NonNullable<TestOutcome["raw"]>["class"], string> = { no_answer: "no answer", answered: "answered", cannot_tell: "cannot tell" }

// rawLine words the run of an inverted check beside its verdict. What answered
// is in the verdict's error, "answered: HTTP 200"; else the run's own error
// says what happened.
function rawLine(o: TestOutcome, raw: NonNullable<TestOutcome["raw"]>): string {
  const what = raw.class === "answered" ? (o.err?.startsWith("answered: ") ? o.err.slice("answered: ".length) : "") : (raw.err ?? "")
  const healthy = o.ok ? "yes" : raw.class === "answered" ? "no, expected no answer" : "no, the run does not show whether the target answers"
  return `Raw: ${RAW[raw.class]}${what ? ` (${what})` : ""}. Healthy: ${healthy}`
}

// Outcome is what one test run answered.
function Outcome({ o }: { o: TestOutcome }) {
  const d = o.detail
  const expires = d?.notAfter ? `${dayText(d.notAfter)} ${new Date(d.notAfter).getFullYear()}` : ""
  return (
    <div role="status" className="space-y-1 border border-rule-strong p-3 text-[0.8125rem]">
      <p className={o.ok ? "font-semibold" : "break-words font-semibold text-blaze"}>{o.ok ? "The test passed" : `The test failed: ${o.err ?? "no reason given"}`}</p>
      <p className="tabular font-mono">{Math.round(o.latencyMs)} ms</p>
      {o.certDays !== undefined && <p>Certificate expires in {Math.floor(o.certDays)} days</p>}
      {d?.status !== undefined && <p>HTTP status {d.status}</p>}
      {d?.jsonValue !== undefined && <p className="break-all">JSON value: {d.jsonValue || "empty string"}</p>}
      {d?.answers && d.answers.length > 0 && (
        <div>
          <p>Answers</p>
          <ul className="break-all font-mono">
            {d.answers.map((a, i) => (
              <li key={i}>{a}</li>
            ))}
          </ul>
        </div>
      )}
      {o.raw && <p className="break-words">{rawLine(o, o.raw)}</p>}
      {d?.subject && <p className="break-all">Subject: {d.subject}</p>}
      {d?.issuer && <p className="break-all">Issuer: {d.issuer}</p>}
      {expires && <p>Expires: {expires}</p>}
      {d?.body && <pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all border border-rule bg-sunk p-2 font-mono text-[0.75rem]">{d.body}</pre>}
      {!o.ok && <p className="pt-1 text-ink-2">The last test failed. You can still save this check</p>}
    </div>
  )
}

type Saved = (ref: string, unmoved?: boolean) => void

// CheckEditor edits one row of the probes.checks list. initial, rows and the
// folder a new check starts in are read once: a reload of the page's data does
// not touch the draft. The folders offered are the current ones, and an
// untouched Folder field follows the stored placement.
export function CheckEditor({ initial, rows, folder, onSaved, onCancel, onDeleted }: { initial: ListItem | null; rows: ListItem[]; folder?: EditorFolder | null; onSaved: Saved; onCancel: () => void; onDeleted?: () => void }) {
  const latest = useRef<EditorFolder | null>(null)
  latest.current = folder ?? null
  const [store] = useState(() => createEditorStore((input, init) => fetch(input, init), initial, rows, onSaved, onDeleted, () => latest.current))
  const state = useSyncExternalStore(store.subscribe, store.get, store.get)
  return <CheckEditorView state={state} initial={initial} folders={folder?.folders} placed={initial && folder ? folder.placementOf(initial.id) : null} onFolder={store.changeFolder} onChange={store.change} onTest={store.test} onSave={store.save} onCancel={onCancel} onAskDelete={store.askDelete} onCancelDelete={store.cancelDelete} onDelete={store.remove} />
}

// The checks folders of the screen and where a new check starts.
export type PaneFolders = {
  store: Pick<ReturnType<typeof createFolderStore>, "get" | "place" | "clearError">
  state: FolderStoreState
  start: number | null
}

// CheckEditorPane loads the config list and opens the editor on the check
// refId, or on a new one for null.
export function CheckEditorPane({ refId, folders, onSaved, onCancel, onDeleted }: { refId: string | null; folders?: PaneFolders; onSaved: Saved; onCancel: () => void; onDeleted?: () => void }) {
  const config = useJSON<ConfigDoc>("/api/config", 0)
  const rows = config.data?.lists[spec.path] ?? []
  // A row of the environment hides a stored one of the same id.
  const initial = refId === null ? null : (rows.find((r) => r.id === refId && r.source === "env") ?? rows.find((r) => r.id === refId))
  // The draft starts with the check's folder, so the editor waits for the
  // folders. When they cannot be read it opens without the field.
  const data = folders?.state.data
  const waiting = folders !== undefined && !data && !folders.state.loadError
  if (config.data && initial !== undefined && !waiting) {
    const folder: EditorFolder | null =
      folders && data
        ? {
            folders: data.folders,
            start: folders.start,
            placementOf: (ref) => placedIn(folders.store.get().data, ref),
            place: folders.store.place,
            takeError: () => {
              const words = folders.store.get().error
              folders.store.clearError()
              return words
            },
          }
        : null
    return <CheckEditor initial={initial} rows={rows} folder={folder} onSaved={onSaved} onCancel={onCancel} onDeleted={onDeleted} />
  }
  return (
    <div className="space-y-3">
      <div className="flex items-start gap-3">
        <h3 className={heading}>{refId ?? "New check"}</h3>
        <Button type="button" variant="ghost" size="sm" onClick={onCancel}>
          Close
        </Button>
      </div>
      {config.signedOut ? (
        <SignInAgain />
      ) : config.error ? (
        <p role="alert" className="text-sm font-semibold text-blaze">
          Could not load the settings. {config.error}
        </p>
      ) : config.data && initial === undefined ? (
        <p className="text-sm text-ink-2">This check is no longer in the list</p>
      ) : (
        <span aria-busy="true" className="skeleton w-48" />
      )}
    </div>
  )
}

const link = "font-semibold underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink"

// MapCheckView is a check made from the map: there is no row to edit.
export function MapCheckView({ check, onCancel }: { check: CheckRow; onCancel: () => void }) {
  return (
    <div className="space-y-4">
      <div className="flex items-start gap-3">
        <h3 className={heading}>{check.ref}</h3>
        <Button type="button" variant="ghost" size="sm" onClick={onCancel}>
          Close
        </Button>
      </div>
      <p className="text-[0.8125rem] text-ink-2">Made from the map, so it cannot be edited here</p>
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5 text-[0.8125rem]">
        <dt className="text-ink-2">Type</dt>
        <dd className="font-mono">{check.type}</dd>
        <dt className="text-ink-2">Target</dt>
        <dd className="break-all font-mono">{check.target}</dd>
      </dl>
      <ul className="space-y-1 text-[0.8125rem]">
        <li>
          <a href={`#/map/node/${encodeURIComponent(check.node)}`} className={link}>
            Open {check.nodeName} on the map
          </a>
        </li>
        <li>
          <a href="#/settings/probes" className={link}>
            Map checks are set in Settings {">"} Probes
          </a>
        </li>
      </ul>
    </div>
  )
}
