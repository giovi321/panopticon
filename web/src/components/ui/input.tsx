import * as React from "react"
import { cn } from "@/lib/utils"
import { ReadValue, useReadOnly } from "@/components/read-only"

const control =
  "h-9 w-full rounded-sm border border-rule-strong bg-surface px-2.5 text-[0.8125rem] text-ink placeholder:text-ink-3 hover:border-ink disabled:opacity-50 aria-[invalid=true]:border-blaze"

// readText is the value a viewer reads: as stored, a date-time with a space in
// place of its T, a password as a fixed mask and never its value.
export function readText(props: React.ComponentProps<"input">): string {
  const v = String(props.value ?? props.defaultValue ?? "")
  if (props.type === "password") return v === "" ? "" : "\u2022\u2022\u2022\u2022\u2022\u2022\u2022\u2022"
  return props.type === "datetime-local" ? v.replace("T", " ") : v
}

export function Input({ className, mono = true, ...props }: React.ComponentProps<"input"> & { mono?: boolean }) {
  const ro = useReadOnly()
  if (ro) return <ReadValue id={props.id} mono={mono} value={readText(props)} />
  return <input className={cn(control, mono && "font-mono tabular", className)} {...props} />
}

function optionLabel(children: React.ReactNode, value: unknown): React.ReactNode {
  let found: React.ReactNode = ""
  const walk = (c: React.ReactNode) => {
    React.Children.forEach(c, (ch) => {
      if (!React.isValidElement(ch)) return
      const p = ch.props as { value?: unknown; children?: React.ReactNode }
      if (ch.type === "option") {
        if (String(p.value ?? p.children) === String(value ?? "")) found = p.children
      } else walk(p.children)
    })
  }
  walk(children)
  return found
}

export function Select({ className, ...props }: React.SelectHTMLAttributes<HTMLSelectElement>) {
  const ro = useReadOnly()
  if (ro) return <ReadValue id={props.id} mono={false} value={optionLabel(props.children, props.value)} />
  return <select className={cn(control, "text-[0.875rem]", className)} {...props} />
}

// Field: a label above a control, a hint line and the server's message for
// this field. The control is passed the ids it needs for aria-describedby.
export function Field({
  id,
  label,
  hint,
  error,
  className,
  children,
}: {
  id: string
  label: string
  hint?: string
  error?: string
  className?: string
  children: (a: { id: string; "aria-describedby"?: string; "aria-invalid"?: boolean }) => React.ReactNode
}) {
  const desc = [error ? `${id}-err` : "", hint ? `${id}-hint` : ""].filter(Boolean).join(" ") || undefined
  return (
    <div className={cn("min-w-0", className)}>
      <label htmlFor={id} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
        {label}
      </label>
      {children({ id, "aria-describedby": desc, "aria-invalid": error ? true : undefined })}
      {hint && !error && (
        <p id={`${id}-hint`} className="mt-1 text-[0.75rem] text-ink-3">
          {hint}
        </p>
      )}
      {error && (
        <p id={`${id}-err`} className="mt-1 text-[0.8125rem] font-semibold text-blaze">
          {error}
        </p>
      )}
    </div>
  )
}
