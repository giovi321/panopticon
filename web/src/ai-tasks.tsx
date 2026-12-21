import { useEffect, useRef, useState } from "react"
import { ArrowDown, ArrowUp, X } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Select } from "@/components/ui/input"
import { SignInAgain } from "@/components/sign-in-again"
import { LoadFailure } from "@/components/load-failure"
import { ConfigSection } from "@/settings-config"
import { useJSON } from "@/lib/data"
import type { ConfigDoc } from "@/lib/config"
import { BURST_INTRO, BURST_KEYS, FLOOD_INTRO, FLOOD_KEYS, GATE_INTRO, GATE_KEYS, LIMIT_ALIASES, SMART_LIMITS_INTRO, SMART_REVIEW_KEYS, TASKS, TYPE_LABEL, aliasNotes, call, candidates, isType, move, movedText, reorderFocus, typeOf, type TargetType, type TargetView, type TaskView } from "@/lib/ai"

// Settings > AI tasks: for each task, the ordered list of targets it tries.

const TASKS_INTRO = "Each task tries its targets in order. Targets are set up under AI targets."

const NO_LIST = {
  triage: "No list is saved. Panopticon tries the targets of the old triage block, then the other enabled targets in the order of ai.targets.",
  "smart-review": "No list is saved. This task has no target until you add one.",
  "notify-gate": "No list is saved. This task has no target until you add one.",
} as Record<string, string>

type PanelProps = {
  task: (typeof TASKS)[number]
  view: TaskView
  targets: TargetView[]
  onSaved: () => void
}

// TaskPanel is one task's list. Order matters: the first target that answers
// wins, the next is tried when one fails, is busy, refuses or is at its cap.
export function TaskPanel({ task, view, targets, onSaved }: PanelProps) {
  const [list, setList] = useState<string[]>(view.targets)
  const [pick, setPick] = useState("")
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [done, setDone] = useState(false)
  const [moved, setMoved] = useState("")
  const [focus, setFocus] = useState<{ id: string; arrow: "up" | "down" } | null>(null)
  const listRef = useRef<HTMLOListElement>(null)
  // A button that reached the end of the list is disabled; the other arrow
  // takes the focus so keyboard use goes on.
  useEffect(() => {
    if (!focus) return
    listRef.current?.querySelector<HTMLElement>(`[data-move="${focus.arrow}"][data-id="${CSS.escape(focus.id)}"]`)?.focus()
    setFocus(null)
  }, [focus])
  const dirty = JSON.stringify(list) !== JSON.stringify(view.targets)
  const options = candidates(targets, view.accepts, list)
  const change = (l: string[]) => {
    setList(l)
    setDone(false)
    setError(null)
  }
  const reorder = (id: string, i: number, dir: -1 | 1) => {
    change(move(list, i, dir))
    const j = i + dir
    setMoved(movedText(id, j, list.length))
    const arrow = reorderFocus(dir, j, list.length)
    if (arrow) setFocus({ id, arrow })
  }
  const save = async () => {
    setSaving(true)
    const r = await call(fetch, "PUT", `/api/ai/tasks/${encodeURIComponent(task.id)}`, { targets: list })
    setSaving(false)
    if (!r.ok) return setError(r.message)
    setDone(true)
    onSaved()
  }
  const h = `task-${task.id}-h`
  return (
    <section aria-labelledby={h} className="min-w-0">
      <h3 id={h} className="text-base font-bold">
        {task.label}
      </h3>
      <p className="mt-0.5 max-w-[46rem] text-sm text-ink-2">{task.intro}</p>
      <div className="mt-3 border border-rule-strong bg-surface">
        {list.length === 0 ? (
          <p className="px-4 py-3 text-sm text-ink-2">{view.saved ? "The saved list is empty: this task has no target." : NO_LIST[task.id]}</p>
        ) : (
          <ol ref={listRef}>
            {list.map((id, i) => {
              const type = typeOf(targets, id)
              return (
                <li key={id} className="flex items-center gap-2 border-b border-rule px-3 py-2 last:border-b-0">
                  <span className="w-5 shrink-0 text-right font-mono text-[0.75rem] text-ink-3 tabular">{i + 1}</span>
                  <span className="min-w-0 flex-1">
                    <span className="break-all font-mono text-[0.8125rem] font-semibold">{id}</span>
                    <span className="ml-2 text-[0.75rem] text-ink-2">{isType(type) ? TYPE_LABEL[type] : "not in use"}</span>
                  </span>
                  <Button type="button" variant="ghost" size="icon" className="size-10 sm:size-8" aria-label={`Move ${id} up`} data-move="up" data-id={id} disabled={i === 0} onClick={() => reorder(id, i, -1)}>
                    <ArrowUp aria-hidden />
                  </Button>
                  <Button type="button" variant="ghost" size="icon" className="size-10 sm:size-8" aria-label={`Move ${id} down`} data-move="down" data-id={id} disabled={i === list.length - 1} onClick={() => reorder(id, i, 1)}>
                    <ArrowDown aria-hidden />
                  </Button>
                  <Button type="button" variant="ghost" size="icon" className="size-10 sm:size-8" aria-label={`Remove ${id} from ${task.label}`} onClick={() => change(list.filter((x) => x !== id))}>
                    <X aria-hidden />
                  </Button>
                </li>
              )
            })}
          </ol>
        )}
        <div className="flex flex-wrap items-center gap-2 border-t border-rule px-3 py-2.5">
          <label htmlFor={`add-${task.id}`} className="text-[0.8125rem] font-semibold text-ink-2">
            Add a target
          </label>
          <Select id={`add-${task.id}`} value={pick} onChange={(e) => setPick(e.target.value)} className="max-w-[18rem]" disabled={options.length === 0}>
            <option value="">{options.length === 0 ? "none left to add" : "choose"}</option>
            {options.map((o) => (
              <option key={o.id} value={o.id}>
                {o.id} ({isType(String(o.config.type)) ? TYPE_LABEL[String(o.config.type) as TargetType] : String(o.config.type)})
              </option>
            ))}
          </Select>
          <Button
            type="button"
            size="sm"
            variant="outline"
            disabled={pick === ""}
            onClick={() => {
              change([...list, pick])
              setPick("")
            }}
          >
            Add
          </Button>
        </div>
      </div>
      <p role="status" aria-live="polite" className="sr-only">
        {moved}
      </p>
      {(task.id === "smart-review" || task.id === "notify-gate") && <p className="mt-1.5 text-[0.75rem] text-ink-3">A webhook or an MQTT topic cannot be added: they do not answer in the call.</p>}
      {error && (
        <div role="alert" className="mt-3 border border-blaze bg-blaze-wash p-3 text-sm">
          <p className="font-semibold text-blaze">Not saved</p>
          <p className="mt-1 text-ink-2">{error}</p>
        </div>
      )}
      <div className="mt-3 flex flex-wrap items-center gap-2">
        <Button type="button" size="sm" disabled={!dirty || saving} onClick={save}>
          {saving ? "Saving" : `Save ${task.label.toLowerCase()} list`}
        </Button>
        {dirty && (
          <Button type="button" size="sm" variant="ghost" onClick={() => change(view.targets)}>
            Discard
          </Button>
        )}
        {done && !dirty && (
          <span role="status" className="text-sm text-ink-2">
            Saved. It applies without a restart.
          </span>
        )}
      </div>
    </section>
  )
}

export function AliasNotes({ tick }: { tick: number }) {
  const c = useJSON<ConfigDoc>("/api/config", tick)
  const notes = c.data ? aliasNotes(c.data.values) : {}
  const keys = Object.keys(notes)
  if (keys.length === 0) return null
  return (
    <ul className="mt-3 space-y-1 text-[0.8125rem] text-ink-2">
      {LIMIT_ALIASES.filter((a) => notes[a.now]).map((a) => (
        <li key={a.now}>
          <span className="font-mono text-[0.75rem]">{a.now}</span>: {notes[a.now]}
        </li>
      ))}
    </ul>
  )
}

export function TasksPage({ targets, tasks, tick, onSaved }: { targets: TargetView[]; tasks: TaskView[]; tick: number; onSaved: () => void }) {
  return (
    <section aria-labelledby="ai-tasks-h" className="min-w-0 max-w-[60rem] space-y-8">
      <div>
        <h2 id="ai-tasks-h" className="text-xl font-bold tracking-[-0.01em]">
          AI tasks
        </h2>
        <p className="mt-0.5 text-sm text-ink-2">{TASKS_INTRO}</p>
      </div>
      {TASKS.map((t) => {
        const v = tasks.find((x) => x.task === t.id)
        if (!v) return null
        return (
          <div key={t.id} className="space-y-4">
            <TaskPanel task={t} view={v} targets={targets} onSaved={onSaved} />
            {t.id === "triage" && (
              <div className="pt-4">
                <ConfigSection section="ai-tasks" title="Triage limits" intro="How often a run may start for one issue, and how much context it gets." tick={tick} embedded hide={[...LIMIT_ALIASES.map((a) => a.old), ...SMART_REVIEW_KEYS, ...GATE_KEYS, ...BURST_KEYS, ...FLOOD_KEYS]} />
                <AliasNotes tick={tick} />
              </div>
            )}
            {t.id === "smart-review" && (
              <div className="pt-4">
                <ConfigSection section="ai-tasks" title="SMART review limits" intro={SMART_LIMITS_INTRO} tick={tick} embedded only={SMART_REVIEW_KEYS} />
              </div>
            )}
            {t.id === "notify-gate" && (
              <div className="pt-4">
                <ConfigSection section="ai-tasks" title="Notification gate" intro={GATE_INTRO} tick={tick} embedded only={GATE_KEYS} />
                <div className="pt-4">
                  <ConfigSection section="ai-tasks" title="Burst cap" intro={BURST_INTRO} tick={tick} embedded only={BURST_KEYS} />
                </div>
                <div className="pt-4">
                  <ConfigSection section="ai-tasks" title="Flood guard" intro={FLOOD_INTRO} tick={tick} embedded only={FLOOD_KEYS} />
                </div>
                <p className="mt-2 text-[0.8125rem]">
                  <a href="#/gate" className="underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
                    Gate decisions
                  </a>
                </p>
              </div>
            )}
          </div>
        )
      })}
    </section>
  )
}

export function AiTasksSection({ tick }: { tick: number }) {
  const [version, setVersion] = useState(0)
  const n = tick + version * 1000003
  const targets = useJSON<{ targets: TargetView[] }>("/api/ai/targets", n)
  const triage = useJSON<TaskView>("/api/ai/tasks/triage", n)
  const review = useJSON<TaskView>("/api/ai/tasks/smart-review", n)
  const gate = useJSON<TaskView>("/api/ai/tasks/notify-gate", n)
  if (targets.signedOut || triage.signedOut || review.signedOut || gate.signedOut) return <SignInAgain />
  const failure = targets.error ?? triage.error ?? review.error ?? gate.error
  if (failure) return <LoadFailure id="ai-tasks-h" title="AI tasks" intro={TASKS_INTRO} what="the AI tasks" message={failure} />
  if (!targets.data || !triage.data || !review.data || !gate.data) return <span aria-hidden className="skeleton h-40!" />
  return <TasksPage targets={targets.data.targets} tasks={[triage.data, review.data, gate.data]} tick={tick} onSaved={() => setVersion((v) => v + 1)} />
}
