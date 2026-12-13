import * as React from "react"
import { cn } from "@/lib/utils"
import { useReadOnly } from "@/components/read-only"

// Switch: a square track and knob, ink when on. Not yellow, not a signal
// colour: on and off are not states of the estate.
export function Switch({
  checked,
  onCheckedChange,
  className,
  ...props
}: Omit<React.ButtonHTMLAttributes<HTMLButtonElement>, "onChange"> & {
  checked: boolean
  onCheckedChange: (v: boolean) => void
}) {
  if (useReadOnly()) return <span id={props.id} className="block min-h-6 text-[0.875rem] text-ink">{checked ? "on" : "off"}</span>
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      onClick={() => onCheckedChange(!checked)}
      className={cn("group inline-flex h-8 w-11 items-center justify-center disabled:opacity-50", className)}
      {...props}
    >
      <span
        aria-hidden
        className={cn(
          "relative block h-5 w-9 rounded-sm border transition-colors duration-150",
          checked ? "border-ink bg-ink" : "border-rule-strong bg-surface group-hover:border-ink",
        )}
      >
        <span
          className={cn(
            "absolute top-0.5 size-3.5 rounded-[1px] transition-[left] duration-150",
            checked ? "left-[1.1rem] bg-surface" : "left-0.5 bg-ink-3",
          )}
        />
      </span>
    </button>
  )
}
