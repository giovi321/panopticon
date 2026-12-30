import * as React from "react"
import { Check } from "lucide-react"
import { cn } from "@/lib/utils"
import { useReadOnly } from "@/components/read-only"

// Checkbox: a drawn square, ink with a check when ticked, for ticking rows.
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
    <span className="relative inline-flex size-4 shrink-0 align-middle">
      <input
        type="checkbox"
        checked={checked}
        onChange={(e) => onCheckedChange(e.target.checked)}
        className={cn(
          "peer size-4 appearance-none rounded-[2px] border border-rule-strong bg-transparent checked:border-ink checked:bg-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:opacity-50",
          className,
        )}
        {...props}
      />
      {checked && <Check aria-hidden strokeWidth={3} className="pointer-events-none absolute inset-0.5 size-3 text-ground peer-disabled:opacity-50" />}
    </span>
  )
}
