import { cn } from "@/lib/utils"

export type TriageState = "idle" | "thinking" | "answered" | "failed"

export const TRIAGE_LABEL: Record<TriageState, string> = {
  idle: "Not sent to triage",
  thinking: "Triage running",
  answered: "Triage answered",
  failed: "Triage failed",
}

/**
 * Thinking orb: the agent's triage state as a small round sign. An empty ring
 * when idle, an alpine-blue arc sweeping the ring while triage runs, a solid
 * disc once it answers, a no-entry disc when it fails. Styles live in
 * index.css (.orb); the sweep stops under prefers-reduced-motion.
 */
export function ThinkingOrb({
  state,
  size = 20,
  className,
  label,
}: {
  state: TriageState
  size?: number
  className?: string
  label?: string // what the orb waits for, when that is not triage
}) {
  return (
    <span
      role="img"
      aria-label={label ?? TRIAGE_LABEL[state]}
      title={label ?? TRIAGE_LABEL[state]}
      data-state={state}
      className={cn("orb", className)}
      style={{ width: size, height: size }}
    />
  )
}
