import * as React from "react"
import { cn } from "@/lib/utils"

const control =
  "h-9 w-full rounded-sm border border-rule-strong bg-surface px-2.5 text-[0.8125rem] text-ink placeholder:text-ink-3 hover:border-ink disabled:opacity-50 aria-[invalid=true]:border-blaze"

export function Input({ className, mono = true, ...props }: React.ComponentProps<"input"> & { mono?: boolean }) {
  return <input className={cn(control, mono && "font-mono tabular", className)} {...props} />
}

export function Select({ className, ...props }: React.SelectHTMLAttributes<HTMLSelectElement>) {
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
