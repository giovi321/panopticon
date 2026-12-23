import { Fragment, useState, type ReactNode } from "react"
import { Button } from "@/components/ui/button"
import { Select } from "@/components/ui/input"
import { CopyButton } from "@/components/copy-button"
import { SignInAgain } from "@/components/sign-in-again"
import { LoadFailure } from "@/components/load-failure"
import { useJSON } from "@/lib/data"
import { cn } from "@/lib/utils"
import { useCanWrite } from "@/lib/role"
import { when } from "@/lib/about"
import { call, capNote, formOf, isType, type TargetView, type TaskView } from "@/lib/ai"
import { physicalDisks, type AnyDisk, type Disk } from "@/lib/disks"

// Settings > SMART diagnostics (#/settings/smart): one row per host that
// reports SMART disks, from GET /api/smart/hosts. A host that runs the agent's
// scheduled tests shows its schedule and runs; any other says why and what to
// do. The agent owns the schedule: it is changed in the agent's config file.

const INTRO = "The scheduled SMART self-tests of each host's agent, and the reviews of their results."
export const AGENT_MIN = "1.7.0"
export const UPDATE_LINE = `Update the agent to ${AGENT_MIN} or later`
export const OFF_LINE = "Turn on the panopticon section in the agent's config file first. Without it the agent publishes no manifest, so this host shows here only because it reports SMART disks."

type Sched = { enabled?: boolean; type?: string; every?: string; day?: unknown; window?: string; disks?: string; arrays?: string[] }
type RunDisk = { component: string; device?: string; state: string; progress?: number; reason?: string; result?: string }

export type SmartHost = {
  node: string
  name?: string
  agentVersion?: string
  feature: boolean
  schedule?: Sched
  lastRun?: { runId?: string; startedAt?: string; endedAt?: string; counts?: Record<string, number> }
  nextRun?: string
  run?: { enabled?: boolean; runId?: string; runState?: string; disks?: RunDisk[] }
  lastError?: string
  groups: { name: string; firstCycleDone: boolean }[]
  diskCount: number
  setup: { reason?: string; version?: string; snippet?: string; configPath?: string }
}

export type ReviewLine = { text: string; note?: string }

// The steps of "Check it works".
export const CHECK_STEPS = [
  "Run server-status smart-tests plan on the host and expect every disk listed with its group",
  "After a restart the host shows here with its schedule",
  '"Run now" with a short test on one disk gives a result within minutes',
]

// olderThanMin is whether an agent version ("v1.6.0") is below AGENT_MIN.
export function olderThanMin(version: string | undefined): boolean {
  const m = /^v?(\d+)\.(\d+)\.(\d+)/.exec(version ?? "")
  if (!m) return false
  const have = m.slice(1, 4).map(Number)
  const min = AGENT_MIN.split(".").map(Number)
  for (let i = 0; i < 3; i++) if (have[i] !== min[i]) return have[i] < min[i]
  return false
}

export function leftOutLine(n: number): string {
  if (n <= 0) return ""
  return n === 1 ? "1 host without SMART disks is not listed" : `${n} hosts without SMART disks are not listed`
}

// reviewTargetLine says which target the SMART reviews use. A target whose
// cost is unknown counts runs only, so the share of the daily cap that
// reviews may spend cannot be enforced on it; the AI targets page says the
// same of the cap itself.
export function reviewTargetLine(task: TaskView | null, targets: TargetView[]): ReviewLine {
  const id = task?.targets[0]
  if (!id) return { text: "No target for SMART reviews" }
  const t = targets.find((x) => x.id === id)
  const type = String(t?.config.type ?? "")
  const unmetered = t && isType(type) ? capNote(type, formOf(t.config)) : null
  return {
    text: `SMART reviews use the target ${id}`,
    note: unmetered ? "The share of the daily cap that reviews may spend cannot be enforced on this target: Panopticon counts runs only" : undefined,
  }
}

const mono = "font-mono text-[0.8125rem] tabular"

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="min-w-0">
      <dt className="text-[0.75rem] font-semibold text-ink-2">{label}</dt>
      <dd className="break-words">{children}</dd>
    </div>
  )
}

const none = <span className="text-[0.8125rem] text-ink-3">none</span>

function scheduleText(s: Sched | undefined): string {
  if (!s) return ""
  if (s.enabled === false) return "off"
  const day = s.day === undefined || s.day === "" ? "" : `day ${String(s.day)}`
  const disks = s.disks === "arrays" ? `arrays${s.arrays?.length ? ` ${s.arrays.join(", ")}` : ""}` : s.disks
  return [s.type, s.every, day, s.window, disks].filter(Boolean).join(", ")
}

function countsOf(c: Record<string, number> | undefined): [string, number][] {
  return Object.entries(c ?? {}).filter(([, n]) => n > 0)
}

const at = (iso: string | undefined) => (iso ? (when(iso, false) ?? iso) : "")

const COMMAND = "server-status smart-tests plan"

// withCommand sets the command of a step in Mono.
function withCommand(step: string): ReactNode {
  const [before, after] = step.split(COMMAND)
  if (after === undefined) return step
  return (
    <>
      {before}
      <code className="font-mono text-[0.75rem] text-ink">{COMMAND}</code>
      {after}
    </>
  )
}

function CheckItWorks() {
  return (
    <div className="mt-3 border-t border-rule pt-3">
      <h3 className="text-[0.8125rem] font-bold">Check it works</h3>
      <ol className="mt-1 list-decimal space-y-0.5 pl-5 text-[0.8125rem] text-ink-2">
        {CHECK_STEPS.map((s) => (
          <li key={s}>{withCommand(s)}</li>
        ))}
      </ol>
    </div>
  )
}

function NotRunning({ row }: { row: SmartHost }) {
  const s = row.setup
  // An agent that cannot run tests says update whatever the config holds.
  const reason = s.reason || (olderThanMin(row.agentVersion) ? "update" : "")
  if (reason === "update") {
    return (
      <div className="mt-1.5 space-y-1 text-[0.8125rem]">
        <p className="font-semibold">{UPDATE_LINE}</p>
        <p className="text-ink-2">
          Run <code className="font-mono text-[0.75rem] text-ink">server-status update</code> on the host. Current version: <span className={mono}>{s.version ?? row.agentVersion ?? "not reported"}</span>
        </p>
      </div>
    )
  }
  if (reason === "snippet") {
    return (
      <div className="mt-1.5 space-y-2 text-[0.8125rem]">
        <p className="text-ink-2">
          Add this to the agent&apos;s config file on this host ({s.configPath ? <span className="font-mono text-[0.75rem]">{s.configPath}</span> : "path not reported"}), then restart the agent.
        </p>
        <pre className="overflow-x-auto border border-rule bg-sunk p-2.5 font-mono text-[0.75rem] leading-5">{s.snippet}</pre>
        <CopyButton text={s.snippet ?? ""} label="Copy snippet" />
      </div>
    )
  }
  if (reason === "panopticon_off") return <p className="mt-1.5 text-[0.8125rem] text-ink-2">{OFF_LINE}</p>
  return <p className="mt-1.5 text-[0.8125rem] text-ink-2">This host does not run scheduled SMART tests.</p>
}

function RunNow({ row, disks }: { row: SmartHost; disks: Disk[] }) {
  const [type, setType] = useState("")
  const [disk, setDisk] = useState("")
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState<{ ok: boolean; text: string } | null>(null)
  const id = `run-${row.node}`
  const canWrite = useCanWrite()
  const go = async () => {
    setBusy(true)
    setNote(null)
    const body: Record<string, unknown> = {}
    if (type) body.type = type
    if (disk) body.disks = [disk]
    const r = await call(fetch, "POST", `/api/smart/hosts/${encodeURIComponent(row.node)}/run`, body)
    setBusy(false)
    setNote(r.ok ? { ok: true, text: "Requested. The run shows here as the agent reports it" } : { ok: false, text: r.message })
  }
  // The run is for administrators.
  if (!canWrite) return null
  return (
    <div className="mt-3 flex flex-wrap items-center gap-2">
      <label htmlFor={`${id}-type`} className="sr-only">
        Test type
      </label>
      <Select id={`${id}-type`} value={type} onChange={(e) => setType(e.target.value)} className="w-auto">
        <option value="">As scheduled</option>
        <option value="short">Short test</option>
        <option value="long">Long test</option>
      </Select>
      <label htmlFor={`${id}-disk`} className="sr-only">
        Disk
      </label>
      <Select id={`${id}-disk`} value={disk} onChange={(e) => setDisk(e.target.value)} className="w-auto max-w-[14rem]">
        <option value="">Every disk of the schedule</option>
        {disks.map((d) => (
          <option key={d.id} value={d.id}>
            {d.name}
          </option>
        ))}
      </Select>
      <Button type="button" size="sm" variant="outline" disabled={busy} onClick={go}>
        Run now
      </Button>
      {note && (
        <span role={note.ok ? "status" : "alert"} className={note.ok ? "text-[0.8125rem] text-ink-2" : "text-[0.8125rem] font-semibold text-blaze"}>
          {note.text}
        </span>
      )}
    </div>
  )
}

function RunView({ run }: { run: NonNullable<SmartHost["run"]> }) {
  const list = run.disks ?? []
  return (
    <ul className="space-y-0.5">
      {list.map((d) => (
        <li key={d.component} className={mono}>
          {d.device ?? d.component} {d.state}
          {d.state === "testing" && d.progress !== undefined ? ` ${d.progress} %` : ""}
          {d.result ? ` ${d.result}` : ""}
          {d.reason ? ` (${d.reason})` : ""}
        </li>
      ))}
    </ul>
  )
}

export function SmartHostView({ row, disks = [] }: { row: SmartHost; disks?: Disk[] }) {
  // The feature in the manifest decides, not the config: a config with a
  // smart_tests block on an agent that cannot run it is not a set-up host.
  const runs = row.feature
  const counts = countsOf(row.lastRun?.counts)
  const inProgress = row.run?.runState === "running" && (row.run.disks?.length ?? 0) > 0
  return (
    <li className="border-b border-rule px-4 py-3 last:border-b-0">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <p className="font-mono text-[0.9375rem] font-semibold">{row.name || row.node}</p>
        <p className="font-mono text-[0.75rem] text-ink-3 tabular">
          {[row.agentVersion, `${row.diskCount} ${row.diskCount === 1 ? "disk" : "disks"}`].filter(Boolean).join(", ")}
        </p>
      </div>
      {runs ? (
        <>
          <dl className="mt-3 grid grid-cols-1 gap-x-6 gap-y-2.5 sm:grid-cols-2">
            <Fact label="Schedule">{scheduleText(row.schedule) ? <span className={mono}>{scheduleText(row.schedule)}</span> : none}</Fact>
            <Fact label="Next run">{row.nextRun ? <span className={mono}>{at(row.nextRun)}</span> : none}</Fact>
            <Fact label="Last run">
              {row.lastRun?.startedAt ? (
                <span className="text-[0.8125rem]">
                  <span className={mono}>{at(row.lastRun.startedAt)}</span>
                  {row.lastRun.endedAt && (
                    <>
                      {" to "}
                      <span className={mono}>{at(row.lastRun.endedAt)}</span>
                    </>
                  )}
                  {counts.length > 0 && ": "}
                  {counts.map(([k, n], i) => (
                    <Fragment key={k}>
                      {i > 0 && ", "}
                      <span className={cn(mono, k === "failed" && "font-bold text-blaze")}>{`${k} ${n}`}</span>
                    </Fragment>
                  ))}
                </span>
              ) : (
                none
              )}
            </Fact>
            <Fact label="Run in progress">{inProgress ? <RunView run={row.run!} /> : none}</Fact>
            <Fact label="Runner error">{row.lastError ? <span className="text-[0.8125rem] font-semibold text-ochre">{row.lastError}</span> : none}</Fact>
            <Fact label="Groups">
              {row.groups.length ? (
                <ul className="space-y-0.5">
                  {row.groups.map((g) => (
                    <li key={g.name} className={mono}>
                      {g.name}: first full cycle {g.firstCycleDone ? "done" : "not yet"}
                    </li>
                  ))}
                </ul>
              ) : (
                none
              )}
            </Fact>
          </dl>
          <RunNow row={row} disks={disks} />
        </>
      ) : (
        <>
          <NotRunning row={row} />
          <CheckItWorks />
        </>
      )}
    </li>
  )
}

export function SmartHostsPage({ hosts, leftOut, review, disks = [] }: { hosts: SmartHost[]; leftOut: number; review: ReviewLine; disks?: Disk[] }) {
  return (
    <section aria-labelledby="smart-h" className="min-w-0 max-w-[60rem]">
      <div className="mb-4">
        <h2 id="smart-h" className="text-xl font-bold tracking-[-0.01em]">
          SMART diagnostics
        </h2>
        <p className="mt-0.5 text-sm text-ink-2">{INTRO}</p>
        <p className="mt-1.5 text-[0.8125rem] text-ink-2">
          {review.text}.{" "}
          <a href="#/settings/ai-tasks" className="underline underline-offset-2">
            AI tasks
          </a>
        </p>
        {review.note && <p className="mt-0.5 text-[0.8125rem] text-ochre">{review.note}</p>}
      </div>
      {hosts.length === 0 ? (
        <div className="border border-rule-strong bg-surface p-4">
          <p className="text-[0.9375rem] font-semibold">No host reports SMART disks</p>
          <p className="mt-0.5 text-sm text-ink-2">A host lists itself here once its agent reports a disk.</p>
        </div>
      ) : (
        <ul className="border border-rule-strong bg-surface">
          {hosts.map((h) => (
            <SmartHostView key={h.node} row={h} disks={disks.filter((d) => d.host === h.node)} />
          ))}
        </ul>
      )}
      {leftOut > 0 && <p className="mt-2 text-[0.8125rem] text-ink-3">{leftOutLine(leftOut)}</p>}
    </section>
  )
}

export function SmartSection({ tick }: { tick: number }) {
  const hosts = useJSON<{ hosts: SmartHost[]; leftOut: number }>("/api/smart/hosts", tick)
  const disks = useJSON<AnyDisk[]>("/api/disks", tick)
  const targets = useJSON<{ targets: TargetView[] }>("/api/ai/targets", tick)
  const task = useJSON<TaskView>("/api/ai/tasks/smart-review", tick)
  if (hosts.signedOut) return <SignInAgain />
  if (hosts.error) return <LoadFailure id="smart-h" title="SMART diagnostics" intro={INTRO} what="the SMART hosts" message={hosts.error} />
  if (!hosts.data) return <span aria-hidden className="skeleton h-40!" />
  // The review line is a courtesy: when the AI pages cannot be read it says so
  // as "no target" only if the task answered; otherwise it stays quiet.
  const review = task.data ? reviewTargetLine(task.data, targets.data?.targets ?? []) : task.error ? { text: "The SMART review target could not be read" } : { text: "Reading the SMART review target" }
  return <SmartHostsPage hosts={hosts.data.hosts ?? []} leftOut={hosts.data.leftOut} review={review} disks={physicalDisks(disks.data ?? [])} />
}
