import { useEffect, useRef, type ReactNode } from "react"
import { Button } from "@/components/ui/button"

// useFocusBack gives the ref of the button that opens a confirmation. When the
// confirmation closes, focus returns to that button, so a keyboard user does
// not land at the top of the page.
export function useFocusBack<T extends HTMLElement>(open: boolean) {
  const trigger = useRef<T>(null)
  const was = useRef(open)
  useEffect(() => {
    if (was.current && !open) trigger.current?.focus()
    was.current = open
  }, [open])
  return trigger
}

// ConfirmPanel is the second step of a destructive action: a group that names
// what will happen, the action, and Cancel, which has focus because it is the
// safe default.
export function ConfirmPanel({
  label,
  confirm,
  onConfirm,
  onCancel,
  disabled,
  className,
  children,
}: {
  label: string
  confirm: string
  onConfirm: () => void
  onCancel: () => void
  disabled?: boolean
  className?: string
  children: ReactNode
}) {
  return (
    <div role="group" aria-label={label} className={className}>
      {children}
      <div className="mt-2 flex flex-wrap gap-2">
        <Button type="button" size="sm" disabled={disabled} onClick={onConfirm}>
          {confirm}
        </Button>
        <Button type="button" size="sm" variant="ghost" autoFocus onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </div>
  )
}
