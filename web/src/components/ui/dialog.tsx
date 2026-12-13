import { useEffect, useId, useRef, type ReactNode } from "react"
import { X } from "lucide-react"
import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"

// focusBack puts focus on el again, when it is still on the page.
export function focusBack(el: { isConnected?: boolean; focus?: () => void } | null) {
  if (el && el.isConnected && typeof el.focus === "function") el.focus()
}

type ModalLike = { open: boolean; showModal: () => void; close: () => void; querySelector: (selector: string) => { focus: () => void } | null }

// syncModal opens or closes the native dialog to match open. showModal focuses
// the first control, the close button; a control marked data-autofocus takes
// the focus instead (the safe button of a confirmation).
export function syncModal(d: ModalLike, open: boolean) {
  if (open && !d.open) {
    d.showModal()
    d.querySelector("[data-autofocus]")?.focus()
  }
  if (!open && d.open) d.close()
}

// Dialog on the native <dialog> element opened with showModal(): the
// browser traps focus, makes the page behind inert and closes on Escape.
// side "center" is a dialog, "right" a sheet from the right edge; on a
// phone both become a sheet from the bottom.
export function Dialog({
  open,
  onClose,
  title,
  titleIcon,
  side = "center",
  className,
  footer,
  children,
}: {
  open: boolean
  onClose: () => void
  title: string
  titleIcon?: ReactNode
  side?: "center" | "right"
  className?: string
  footer?: ReactNode
  children: ReactNode
}) {
  const ref = useRef<HTMLDialogElement>(null)
  const titleId = useId()
  useEffect(() => {
    const d = ref.current
    if (!open || !d) return
    // Remember what had focus before the dialog took it, and give it back
    // when the dialog closes (Cancel, the action, Escape, or unmount).
    const opener = document.activeElement
    syncModal(d, true)
    return () => {
      if (d.open) d.close()
      focusBack(opener)
    }
  }, [open])
  if (!open) return null
  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      className={cn("panel-dialog", className)}
      data-side={side}
      onCancel={(e) => {
        e.preventDefault()
        onClose()
      }}
      onClick={(e) => {
        // A click on the backdrop lands on the dialog element itself.
        if (e.target === e.currentTarget) onClose()
      }}
    >
      <div className="flex min-h-0 flex-1 flex-col">
        <header className="flex h-12 shrink-0 items-center gap-2 border-b border-rule px-4">
          {titleIcon}
          <h2 id={titleId} className="min-w-0 truncate text-base font-bold">
            {title}
          </h2>
          <Button type="button" variant="ghost" size="icon" className="ml-auto size-8" onClick={onClose} aria-label="Close">
            <X aria-hidden />
          </Button>
        </header>
        <div className="min-h-0 flex-1 overflow-y-auto">{children}</div>
        {footer && <footer className="flex shrink-0 flex-wrap items-center gap-2 border-t border-rule px-4 py-3">{footer}</footer>}
      </div>
    </dialog>
  )
}
