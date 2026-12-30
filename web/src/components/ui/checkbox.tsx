import * as React from "react"
import { cn } from "@/lib/utils"
import { useReadOnly } from "@/components/read-only"

// Checkbox: the native square, ink when checked, for ticking rows.
export function Checkbox({
  checked,
  onCheckedChange,
  className,
  ...props
}: Omit<React.InputHTMLAttributes<HTMLInputElement>, "type" | "onChange" | "checked"> & {
  checked: boolean
  onCheckedChange: (v: boolean) => void
}) {
  if (useReadOnly()) return <span id={props.id} className="block min-h-6 text-[0.875rem] text-ink">{checked ? "on" : "off"}</span>
  return (
    <input
      type="checkbox"
      checked={checked}
      onChange={(e) => onCheckedChange(e.target.checked)}
      className={cn("size-4 shrink-0 rounded-[2px] accent-ink disabled:opacity-50", className)}
      {...props}
    />
  )
}
