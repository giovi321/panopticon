// Folder editing on the Checks and Rules screens: create, rename, move, delete
// and place, with the name field, the dialogs, the bulk selection and the notice
// line. A screen passes its model and draws the parts the hook gives back.

import { useRef, useState, type ReactNode, type Ref } from "react"
import { Plus } from "lucide-react"
import { deleteFolderText, FolderMenu } from "@/components/outline/folder-menu"
import { MoveDialog } from "@/components/outline/move-dialog"
import { folderCounts } from "@/components/outline/use-outline"
import { ThinkingOrb } from "@/components/thinking-orb"
import { Button } from "@/components/ui/button"
import { Dialog } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { dragEnabled } from "@/lib/drag"
import type { FolderActions, FolderStoreState } from "@/lib/folders"
import { levelOf, matches, MAX_DEPTH, type FilterState, type Group, type ScreenModel } from "@/lib/outline"
import { useCanWrite } from "@/lib/role"

const orb = (label: string) => <ThinkingOrb state="thinking" size={16} label={label} />

const media = (q: string) => globalThis.matchMedia?.(q).matches ?? false

type Naming = { kind: "create"; parentId: number | null } | { kind: "rename"; id: number }
type Moving = { kind: "items"; refs: string[] } | { kind: "folder"; id: number }

export function useFolderEditing<T>({
  model,
  items,
  filters,
  folders,
  actions: given,
  setOpen,
  nameOf: itemName,
}: {
  model: ScreenModel<T>
  items: T[]
  filters: FilterState
  folders: FolderStoreState
  actions?: FolderActions // ignored for a viewer
  setOpen: (key: string, on: boolean) => void // opens the folder a new one went into
  nameOf: (t: T) => string // as in "Move <name>" and "Select <name>"
}) {
  const canWrite = useCanWrite()
  const actions = canWrite ? given : undefined
  const data = folders.data
  const busy = folders.busy !== null
  const ready = actions && data ? { actions, data } : null
  const byFolder = filters.tree === "folder"

  // Bulk selection, of the items the filters keep.
  const selectable = Boolean(ready && byFolder)
  const [ticked, setTicked] = useState<ReadonlySet<string>>(new Set())
  const chosen = new Set(
    selectable ? items.filter((t) => ticked.has(model.ref(t)) && matches(model, t, filters, data)).map(model.ref) : [],
  )
  const clearChosen = () => setTicked(new Set())
  const nameOf = (ref: string) => {
    const t = items.find((x) => model.ref(x) === ref)
    return t ? itemName(t) : ref
  }

  // The move and delete dialogs. sent keeps an older write's error out of them.
  const [moving, setMoving] = useState<Moving | null>(null)
  const [deleting, setDeleting] = useState<number | null>(null)
  const [sent, setSent] = useState(false)
  const openMove = (what: Moving) => {
    setSent(false)
    setMoving(what)
  }
  const moveTo = (target: number | null) => {
    if (!actions || !moving) return
    setSent(true)
    const done = moving.kind === "items" ? actions.place(moving.refs, target) : actions.move(moving.id, target)
    void done.then((ok) => {
      if (!ok) return
      setMoving(null)
      if (moving.kind === "items") clearChosen()
    })
  }
  const create = (parentId: number | null, name: string) => {
    if (!actions) return
    setSent(true)
    void actions.create(parentId, name)
  }
  const remove = (id: number) => {
    if (!actions) return
    setSent(true)
    void actions.remove(id).then((ok) => ok && setDeleting(null))
  }

  // Leaving a dialog or the name field drops the error of a failed write.
  const closeMove = () => {
    setMoving(null)
    actions?.clearError()
  }
  const closeDelete = () => {
    setDeleting(null)
    actions?.clearError()
  }
  // An open dialog says its own error, so the notice line leaves it out.
  const inDialog = sent && ready !== null && (moving !== null || ready.data.folders.some((f) => f.id === deleting))

  // The name field of a new or renamed folder.
  const [naming, setNaming] = useState<Naming | null>(null)
  const nameInput = useRef<HTMLInputElement>(null)
  const focusName = useRef(false)
  // The field takes the focus the closing menu would give back to its button.
  const keepFocus = (e: Event) => {
    if (!focusName.current) return
    focusName.current = false
    e.preventDefault()
    nameInput.current?.focus()
  }
  const startNaming = (n: Naming) => {
    focusName.current = true
    setNaming(n)
  }
  const submitName = (name: string) => {
    if (!actions || !naming) return
    if (naming.kind === "rename") {
      void actions.rename(naming.id, name).then((ok) => ok && setNaming(null))
      return
    }
    const parent = naming.parentId
    void actions.create(parent, name).then((made) => {
      if (!made) return
      setNaming(null)
      if (parent !== null) setOpen(`f${parent}`, true)
    })
  }
  const nameField = (initial: string, label: string) => (
    <NameField
      key={naming?.kind === "rename" ? `r${naming.id}` : `c${naming?.parentId}`}
      initial={initial}
      label={label}
      busy={folders.busy?.kind === "create"}
      inputRef={nameInput}
      onSubmit={submitName}
      onCancel={() => {
        setNaming(null)
        actions?.clearError()
      }}
    />
  )

  const folderMenu = (g: Group<T>): ReactNode => {
    const id = g.folder!.id
    return (
      <>
        <FolderMenu
          name={g.label}
          canNest={levelOf(data!.folders, id) < MAX_DEPTH}
          onRename={() => startNaming({ kind: "rename", id })}
          onNewInside={() => startNaming({ kind: "create", parentId: id })}
          onMove={() => openMove({ kind: "folder", id })}
          onDelete={() => {
            setSent(false)
            setDeleting(id)
          }}
          onCloseAutoFocus={keepFocus}
        />
        {naming?.kind === "rename" && naming.id === id && nameField(g.label, "Folder name")}
        {naming?.kind === "create" && naming.parentId === id && nameField("", `New folder inside ${g.label}`)}
      </>
    )
  }

  // The top-level New folder button, or the field in its place.
  const newFolder: ReactNode =
    naming?.kind === "create" && naming.parentId === null ? (
      nameField("", "New folder name")
    ) : (
      <Button type="button" variant="outline" size="sm" disabled={!ready || busy} onClick={() => startNaming({ kind: "create", parentId: null })}>
        <Plus aria-hidden /> New folder
      </Button>
    )

  return {
    // Parts of the outline table. Each is undefined where it does not apply.
    folderMenu: ready && byFolder ? folderMenu : undefined,
    selection: selectable
      ? {
          selected: chosen,
          onSelect: (ref: string, on: boolean) => {
            const next = new Set(chosen)
            if (on) next.add(ref)
            else next.delete(ref)
            setTicked(next)
          },
          labelOf: nameOf,
        }
      : undefined,
    drag:
      // A draggable row would take the mouse from text selection in the name field.
      ready && naming === null && dragEnabled(canWrite, filters.tree, media)
        ? {
            folders: ready.data.folders,
            onDropItems: (refs: string[], to: number | null) => void ready.actions.place(refs, to).then((ok) => ok && clearChosen()),
            onDropFolder: (id: number, to: number | null) => void ready.actions.move(id, to),
          }
        : undefined,
    busyKey: folders.busy?.target ?? null,
    newFolder,
    // The ticked items, for the bulk bar.
    chosen,
    clearChosen,
    // Opens the move dialog on these items; undefined for a viewer and without folders.
    moveItems: ready ? (refs: string[]) => openMove({ kind: "items", refs }) : undefined,
    // The notice line.
    error: inDialog ? null : folders.error,
    // What FolderDialogs draws.
    dialogs: ready && {
      screen: model.screen,
      data: ready.data,
      counts: folderCounts(model, items, data),
      nameOf,
      moving,
      deleting,
      busy,
      deletingNow: folders.busy?.kind === "delete",
      error: sent ? folders.error : null,
      moveTo,
      create,
      remove,
      closeMove,
      closeDelete,
    },
  }
}

export type FolderEditing<T> = ReturnType<typeof useFolderEditing<T>>

// FolderDialogs is the move dialog and the delete confirmation.
export function FolderDialogs<T>({ editing }: { editing: FolderEditing<T> }) {
  const d = editing.dialogs
  if (!d) return null
  const { moving, data } = d
  const doomed = data.folders.find((f) => f.id === d.deleting)
  const folderName = (id: number) => data.folders.find((f) => f.id === id)?.name ?? ""
  return (
    <>
      <MoveDialog
        open={moving !== null}
        title={
          moving?.kind === "folder"
            ? `Move ${folderName(moving.id)}`
            : moving?.refs.length === 1
              ? `Move ${d.nameOf(moving.refs[0])}`
              : `Move ${moving?.refs.length} ${d.screen}`
        }
        folders={data.folders}
        counts={d.counts}
        moving={moving ?? { kind: "items", refs: [] }}
        busy={d.busy}
        error={d.error}
        onMove={d.moveTo}
        onCreate={d.create}
        onClose={d.closeMove}
      />
      {doomed && (
        <Dialog
          open
          onClose={d.closeDelete}
          title="Delete folder"
          footer={
            <>
              <Button type="button" size="sm" disabled={d.busy} onClick={() => d.remove(doomed.id)}>
                Delete
              </Button>
              <Button type="button" variant="ghost" size="sm" data-autofocus onClick={d.closeDelete}>
                Cancel
              </Button>
              {d.deletingNow && orb("Deleting")}
              {d.error && (
                <p role="alert" className="w-full text-[0.8125rem] font-semibold text-blaze">
                  {d.error}
                </p>
              )}
            </>
          }
        >
          <p className="w-[26rem] max-w-full px-4 py-3 text-sm">{deleteFolderText(doomed, data.folders)}</p>
        </Dialog>
      )}
    </>
  )
}

// NameField names a new folder or renames one. Escape and Cancel leave it.
function NameField({
  initial,
  label,
  busy,
  inputRef,
  onSubmit,
  onCancel,
}: {
  initial: string
  label: string
  busy: boolean
  inputRef: Ref<HTMLInputElement>
  onSubmit: (name: string) => void
  onCancel: () => void
}) {
  const [name, setName] = useState(initial)
  return (
    <form
      className="flex flex-wrap items-center gap-2 font-normal"
      onSubmit={(e) => {
        e.preventDefault()
        if (name.trim() && !busy) onSubmit(name.trim())
      }}
    >
      <Input
        ref={inputRef}
        autoFocus
        mono={false}
        className="h-7 w-48"
        aria-label={label}
        placeholder={label}
        maxLength={80}
        value={name}
        onChange={(e) => setName(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape") onCancel()
        }}
      />
      <Button type="submit" size="sm" className="h-7" disabled={busy || !name.trim()}>
        Save
      </Button>
      <Button type="button" variant="ghost" size="sm" className="h-7" onClick={onCancel}>
        Cancel
      </Button>
      {busy && orb("Creating")}
    </form>
  )
}
