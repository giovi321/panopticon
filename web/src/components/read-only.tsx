import { createContext, useContext, type ReactNode } from "react"
import { cn } from "@/lib/utils"

// Read-only editors: a viewer sees the values of a rule, a window or a map
// panel as plain text, not as disabled controls. Inside a provider whose
// value is true, Input, Select, Switch and the pickers render their value as
// text, and a field with no value reads "not set".

const ReadOnlyContext = createContext(false)

export function ReadOnlyProvider({ value, children }: { value: boolean; children: ReactNode }) {
  return <ReadOnlyContext.Provider value={value}>{children}</ReadOnlyContext.Provider>
}

export function useReadOnly(): boolean {
  return useContext(ReadOnlyContext)
}

// ReadValue is one value as text: ink at full contrast, "not set" in ink 3.
export function ReadValue({ value, mono = true, id, className }: { value: ReactNode; mono?: boolean; id?: string; className?: string }) {
  const empty = value === undefined || value === null || value === ""
  return (
    <span id={id} className={cn("block min-h-6 break-words text-[0.875rem]", empty ? "text-ink-3" : cn("text-ink", mono && "font-mono tabular"), className)}>
      {empty ? "not set" : value}
    </span>
  )
}

// ReadOnlyNote is the one line that says why nothing here can be changed.
export function ReadOnlyNote({ className }: { className?: string }) {
  return <p className={cn("text-[0.8125rem] text-ink-2", className)}>Read only: your account is a viewer</p>
}
