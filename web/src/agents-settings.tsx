import { SignInAgain } from "@/components/sign-in-again"
import { useJSON } from "@/lib/data"
import { when } from "@/lib/about"

// Agents (#/settings/agents): the configuration each host's agent published,
// read-only. The agent owns it: it is changed in the agent's config file on
// that host, not here.

// The payload is the agent's own JSON, passed through unchecked: every field
// is read through str and arr, and a value of the wrong type reads as absent.
export type AgentRow = {
  node: string
  version?: string
  publishesConfig: boolean
  receivedAt?: string
  config?: unknown
}

type Dict = Record<string, unknown>

const dict = (v: unknown): Dict => (v !== null && typeof v === "object" && !Array.isArray(v) ? (v as Dict) : {})
export const str = (v: unknown): string | undefined => (typeof v === "string" && v !== "" ? v : undefined)
export const arr = (v: unknown): unknown[] => (Array.isArray(v) ? v : [])
const flag = (v: unknown): boolean => v === true

export const OLD_AGENT_LINE = "Agent 1.6.0 or later publishes its config"
export const FILE_CHANGED_LINE = "Config file changed since the agent started; restart the agent to apply"

// ownerLine says where the published config is changed.
export function ownerLine(configPath: string | undefined): string {
  return `Set in the agent's config file on this host (${configPath ?? "path not reported"}). Change it there and restart the agent`
}

// OwnerLine is ownerLine with the path in Mono, since it is something to copy.
function OwnerLine({ configPath }: { configPath: string | undefined }) {
  return (
    <>
      Set in the agent&apos;s config file on this host ({configPath ? <span className="font-mono text-[0.75rem]">{configPath}</span> : "path not reported"}). Change it there and restart the agent
    </>
  )
}

// sinkText is one sink in a line: its type and where it goes.
export function sinkText(sink: unknown): string {
  const s = dict(sink)
  const port = typeof s.port === "number" ? `:${s.port}` : ""
  const host = str(s.host)
  const where = str(s.url) ?? (host ? `${host}${port}` : "")
  return [str(s.type), where].filter(Boolean).join(" ")
}

function smartText(smart: unknown): string {
  const t = dict(smart)
  if (!flag(t.enabled)) return "off"
  const s = dict(t.schedule)
  const every = str(s.every)
  return [str(t.type), every && `every ${every}`, str(s.day), str(s.window)].filter(Boolean).join(", ")
}

function Fact({ label, value, children }: { label: string; value?: string; children?: React.ReactNode }) {
  return (
    <div className="min-w-0">
      <dt className="text-[0.75rem] font-semibold text-ink-2">{label}</dt>
      <dd className="break-words">{children ?? (value ? <span className="font-mono text-[0.8125rem] tabular">{value}</span> : <span className="text-[0.8125rem] text-ink-3">not reported</span>)}</dd>
    </div>
  )
}

function Lines({ items }: { items: string[] }) {
  return items.length ? (
    <>
      {items.map((t, i) => (
        <span key={i} className="block font-mono text-[0.8125rem] tabular">
          {t}
        </span>
      ))}
    </>
  ) : (
    <span className="text-[0.8125rem] text-ink-3">none</span>
  )
}

export const WAITING_LINE = "Waiting for the agent's config"

export function AgentRowView({ row }: { row: AgentRow }) {
  const cfg = row.config === undefined ? undefined : dict(row.config)
  const c = dict(cfg?.config)
  const sinks = arr(c.sinks).map(sinkText).filter(Boolean)
  const rsnap = arr(dict(c.rsnapshot).configs).map((r) => str(dict(r).name) ?? str(dict(r).path) ?? "").filter(Boolean)
  const meta = [str(row.version), row.receivedAt && `received ${when(row.receivedAt, false) ?? row.receivedAt}`].filter(Boolean).join(", ")
  return (
    <li className="border-b border-rule px-4 py-3 last:border-b-0">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <p className="font-mono text-[0.9375rem] font-semibold">{row.node}</p>
        <p className="font-mono text-[0.75rem] text-ink-3 tabular">{meta}</p>
      </div>
      {!cfg ? (
        <p className="mt-1.5 text-[0.8125rem] text-ink-2">{row.publishesConfig ? WAITING_LINE : OLD_AGENT_LINE}</p>
      ) : (
        <>
          <p className="mt-1.5 text-[0.8125rem] text-ink-2"><OwnerLine configPath={str(cfg.config_path)} /></p>
          {flag(cfg.file_changed) && (
            <p role="status" className="mt-1 text-[0.8125rem] font-semibold text-ochre">
              {FILE_CHANGED_LINE}
            </p>
          )}
          <dl className="mt-3 grid grid-cols-1 gap-x-6 gap-y-2.5 sm:grid-cols-2">
            <Fact label="Loaded" value={when(str(cfg.loaded_at), false) ?? undefined} />
            <Fact label="Parent" value={str(c.parent)} />
            <Fact label="Sinks">
              <Lines items={sinks} />
            </Fact>
            <Fact label="SMART tests" value={c.smart_tests === undefined ? undefined : smartText(c.smart_tests)} />
            <Fact label="Rsnapshot">
              <Lines items={rsnap} />
            </Fact>
            <Fact label="State directory" value={str(c.state_dir)} />
          </dl>
        </>
      )}
    </li>
  )
}

export function AgentsSection({ tick }: { tick: number }) {
  const rows = useJSON<AgentRow[]>("/api/agents/configs", tick)
  return (
    <section aria-labelledby="agents-h" className="min-w-0 max-w-[60rem]">
      <div className="mb-4">
        <h2 id="agents-h" className="text-xl font-bold tracking-[-0.01em]">
          Agents
        </h2>
        <p className="mt-0.5 text-sm text-ink-2">The configuration each host's agent published. It is read-only here.</p>
      </div>
      {rows.signedOut ? (
        <SignInAgain />
      ) : rows.error ? (
        <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
          <p className="font-semibold text-blaze">Could not load the agents</p>
          <p className="mt-1 text-ink-2">{rows.error}. This page retries every 30 s.</p>
        </div>
      ) : !rows.data ? (
        <span aria-hidden className="skeleton h-40!" />
      ) : rows.data.length === 0 ? (
        <div className="border border-rule-strong bg-surface p-4">
          <p className="text-[0.9375rem] font-semibold">No agent has reported</p>
          <p className="mt-0.5 text-sm text-ink-2">An agent of version 1.6.0 or later lists itself here once it publishes its config.</p>
        </div>
      ) : (
        <ul className="border border-rule-strong bg-surface">
          {rows.data.map((r) => (
            <AgentRowView key={r.node} row={r} />
          ))}
        </ul>
      )}
    </section>
  )
}
