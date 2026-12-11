import { useState, type FormEvent } from "react"
import { ArrowLeft, ArrowRight, Pencil, Plus, Trash2 } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Dialog } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { HOME_ID, createPage, deletePage, moveTarget, updatePage, type DashboardPage } from "@/lib/dashboard-pages"
import type { Dashboard } from "@/lib/dashboard"

type Common = {
  pages: DashboardPage[]
  page: DashboardPage
  cards: number
  draftChanged: boolean
  onPages: (next: DashboardPage[]) => void
  onCreated: (d: Dashboard) => void
  onDeleted: () => void
  announce: (s: string) => void
}

const ICON = "size-10"

// NameDialog asks for one page name, 1 to 60 characters. A server refusal
// shows under the field.
function NameDialog({
  title,
  action,
  initial,
  onSubmit,
  onClose,
}: {
  title: string
  action: string
  initial: string
  onSubmit: (name: string) => Promise<void>
  onClose: () => void
}) {
  const [name, setName] = useState(initial)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const trimmed = name.trim()
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (!trimmed || busy) return
    setBusy(true)
    setError(null)
    try {
      await onSubmit(trimmed)
    } catch (err) {
      setError((err as Error).message)
      setBusy(false)
    }
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={title}
      footer={
        <div className="ml-auto flex gap-2">
          <Button type="button" variant="outline" size="sm" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" form="page-name-form" size="sm" disabled={busy || !trimmed}>
            {action}
          </Button>
        </div>
      }
    >
      <form id="page-name-form" onSubmit={submit} className="p-4 whitespace-normal">
        <label htmlFor="page-name" className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
          Page name
        </label>
        <Input
          id="page-name"
          mono={false}
          maxLength={60}
          value={name}
          autoFocus
          aria-invalid={error ? true : undefined}
          aria-describedby={error ? "page-name-error" : undefined}
          onChange={(e) => setName(e.target.value)}
        />
        {error && (
          <p id="page-name-error" role="alert" className="mt-1 text-sm font-semibold text-blaze">
            {error}
          </p>
        )}
      </form>
    </Dialog>
  )
}

// AddPage is the trailing "Add page" button and its dialog. A new page is
// created at once; the screen decides where to go next.
export function AddPage({ draftChanged, onPages, onCreated, announce, pages }: Pick<Common, "draftChanged" | "onPages" | "onCreated" | "announce" | "pages">) {
  const [open, setOpen] = useState(false)
  return (
    <>
      <Button type="button" variant="ghost" size="sm" className="text-ink-2 hover:text-ink" onClick={() => setOpen(true)}>
        <Plus aria-hidden />
        Add page
      </Button>
      {open && (
        <NameDialog
          title="Add page"
          action="Add page"
          initial=""
          onClose={() => setOpen(false)}
          onSubmit={async (name) => {
            const d = await createPage(name)
            const at = pages.reduce((m, p) => Math.max(m, p.position), -1) + 1
            onPages([...pages, { id: d.id, name: d.name, position: at, isDefault: false }])
            setOpen(false)
            if (draftChanged) announce(`Page "${name}" added. Save or cancel this page's changes to open it.`)
            onCreated(d)
          }}
        />
      )}
    </>
  )
}

// PageActions are the icon buttons after the active tab in edit mode:
// rename, move left, move right, delete. They act at once, not with Done.
export function PageActions({ pages, page, cards, onPages, onDeleted, announce }: Common) {
  const [dialog, setDialog] = useState<"rename" | "delete" | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const left = moveTarget(pages, page.id, -1)
  const right = moveTarget(pages, page.id, 1)
  const isHome = page.id === HOME_ID

  const move = async (to: number | null, dir: "left" | "right") => {
    if (to === null || busy) return
    setBusy(true)
    try {
      onPages(await updatePage(page.id, { position: to }))
      announce(`${page.name} moved ${dir}`)
    } catch (e) {
      announce(`Not moved: ${(e as Error).message}`)
    } finally {
      setBusy(false)
    }
  }
  const remove = async () => {
    setBusy(true)
    setError(null)
    try {
      onPages(await deletePage(page.id))
      setDialog(null)
      announce(`Page "${page.name}" deleted`)
      onDeleted()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  const closeDelete = () => {
    setDialog(null)
    setError(null)
  }

  return (
    <span role="group" aria-label={`Actions for ${page.name}`} className="ml-1 inline-flex items-center">
      <Button type="button" variant="ghost" size="icon" className={ICON} aria-label={`Rename ${page.name}`} title="Rename" onClick={() => setDialog("rename")}>
        <Pencil aria-hidden />
      </Button>
      <Button type="button" variant="ghost" size="icon" className={ICON} aria-label={`Move ${page.name} left`} title="Move left" disabled={left === null || busy} onClick={() => move(left, "left")}>
        <ArrowLeft aria-hidden />
      </Button>
      <Button type="button" variant="ghost" size="icon" className={ICON} aria-label={`Move ${page.name} right`} title="Move right" disabled={right === null || busy} onClick={() => move(right, "right")}>
        <ArrowRight aria-hidden />
      </Button>
      <Button
        type="button"
        variant="ghost"
        size="icon"
        className={`${ICON} text-blaze hover:text-blaze`}
        aria-label={`Delete ${page.name}`}
        title={isHome ? "Home cannot be deleted" : "Delete"}
        disabled={isHome}
        onClick={() => setDialog("delete")}
      >
        <Trash2 aria-hidden />
      </Button>
      {dialog === "rename" && (
        <NameDialog
          title="Rename page"
          action="Rename"
          initial={page.name}
          onClose={() => setDialog(null)}
          onSubmit={async (name) => {
            onPages(await updatePage(page.id, { name }))
            setDialog(null)
            announce(`Page renamed to ${name}`)
          }}
        />
      )}
      <Dialog
        open={dialog === "delete"}
        onClose={closeDelete}
        title={`Delete "${page.name}"?`}
        footer={
          <div className="ml-auto flex gap-2">
            <Button type="button" variant="outline" size="sm" onClick={closeDelete}>
              Keep the page
            </Button>
            <Button type="button" size="sm" className="bg-blaze text-surface hover:bg-blaze/88" disabled={busy} onClick={remove} autoFocus>
              Delete page
            </Button>
          </div>
        }
      >
        <div className="p-4 text-sm whitespace-normal text-ink-2">
          <p>
            The page, its {cards} {cards === 1 ? "card" : "cards"} and its layout history are removed. This cannot be undone.
          </p>
          {error && (
            <p role="alert" className="mt-2 font-semibold text-blaze">
              {error}
            </p>
          )}
        </div>
      </Dialog>
    </span>
  )
}
