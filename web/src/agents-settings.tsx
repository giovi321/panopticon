import { SignInAgain } from "@/components/sign-in-again"
import { useJSON } from "@/lib/data"
import { when } from "@/lib/about"

// Agents (#/settings/agents): the configuration each host's agent published,
// read-only. The agent owns it: it is changed in the agent's config file on
// that host, not here.

type Sink = { type: string; host?: string; port?: number; url?: string; base_topic?: string }

export type AgentConfig = {
  config_path?: string
  loaded_at?: string
  file_changed?: boolean
  config?: {
    friendly_name?: string
    parent?: string
    hierarchy?: string
    sinks?: Sink[]
    smart_tests?: { enabled?: boolean; type?: string; schedule?: { every?: string; day?: string; window?: string }; disks?: string }
    rsnapshot?: { configs?: { path: string; name?: string }[] }
    panopticon?: { enabled?: boolean; kind?: string }
    state_dir?: string
  }
  flags?: Record<string, string>
}

export type AgentRow = {
  node: string
  version?: string
  publishesConfig: boolean
  receivedAt?: string
  config?: AgentConfig
}

export const OLD_AGENT_LINE = "Agent 1.6.0 or later publishes its config"
export const FILE_CHANGED_LINE = "config file changed since the agent started; restart the agent to apply"

// ownerLine says where the published config is changed.
export function ownerLine(configPath: string | undefined): string {
  return `Set in the agent's config file on this host (${configPath ?? "path not reported"}). Change it there and restart the agent`
}

// sinkText is one sink in a line: its type and where it goes.
export function sinkText(s: Sink): string {
  const where = s.url ?? (s.host ? `${s.host}${s.port ? `:${s.port}` : ""}` : "")
  return [s.type, where].filter(Boolean).join(" ")
}

function smartText(t: NonNullable<NonNullable<AgentConfig["config"]>["smart_tests"]>): string {
  if (!t.enabled) return "off"
  const s = t.schedule ?? {}
  return [t.type, s.every && `every ${s.every}`, s.day, s.window].filter(Boolean).join(", ")
}

function Fact({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="min-w-0">
      <dt className="text-[0.75rem] font-semibold text-ink-2">{label}</dt>
      <dd className="break-words">{children}</dd>
    </div>
  )
}

export function AgentRowView({ row }: { row: AgentRow }) {
  const cfg = row.config
  const c = cfg?.config
  return (
    <li className="border-b border-rule px-4 py-3 last:border-b-0">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <p className="font-mono text-[0.9375rem] font-semibold">{row.node}</p>
        <p className="font-mono text-[0.75rem] text-ink-3 tabular">{[row.version, row.receivedAt && `received ${when(row.receivedAt, false) ?? row.receivedAt}`].filter(Boolean).join(", ")}</p>
      </div>
      {!cfg ? (
        <p className="mt-1.5 text-[0.8125rem] text-ink-2">{OLD_AGENT_LINE}</p>
      ) : (
        <>
          <p className="mt-1.5 text-[0.8125rem] text-ink-2">{ownerLine(cfg.config_path)}</p>
          {cfg.file_changed && (
            <p role="status" className="mt-1 text-[0.8125rem] font-semibold text-ochre">
              {FILE_CHANGED_LINE}
            </p>
          )}
          <dl className="mt-3 grid grid-cols-1 gap-x-6 gap-y-2.5 font-mono text-[0.8125rem] sm:grid-cols-2">
            <Fact label="Loaded">{when(cfg.loaded_at, false) ?? "unknown"}</Fact>
            <Fact label="Parent">{c?.parent || "none"}</Fact>
            <Fact label="Sinks">{c?.sinks?.length ? c.sinks.map((s) => <span key={sinkText(s)} className="block">{sinkText(s)}</span>) : "none"}</Fact>
            <Fact label="SMART tests">{c?.smart_tests ? smartText(c.smart_tests) : "not reported"}</Fact>
            <Fact label="Rsnapshot">{c?.rsnapshot?.configs?.length ? c.rsnapshot.configs.map((r) => <span key={r.path} className="block">{r.name ?? r.path}</span>) : "none"}</Fact>
            <Fact label="State directory">{c?.state_dir || "not reported"}</Fact>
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
          <p className="mt-1 text-ink-2">{rows.error}.</p>
        </div>
      ) : !rows.data ? (
        <span aria-hidden className="skeleton h-40!" />
      ) : rows.data.length === 0 ? (
        <p className="border border-rule-strong bg-surface p-4 text-sm text-ink-2">No agent has reported yet.</p>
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
