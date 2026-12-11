import { SignInAgain } from "@/components/sign-in-again"
import { Picker, pickNodes, usePickCatalog } from "@/components/picker"
import { useJSON } from "@/lib/data"
import { cn } from "@/lib/utils"
import { STORAGE_SCORE_TEXT, levelOf } from "@/lib/disks"
import { deviceCount, hostSentence, knownNode, notReportedText, storageHash, type StorageHost, type StorageSummary } from "@/lib/storage"
import { customTitle, type CardType } from "@/dashboard/registry"
import { useFoldCount } from "@/dashboard/fold"
import { StackBlock } from "@/storage-rows"

type StorageSettings = { title?: string; host: string }

// Storage card: one host's stacks in the Storage screen's rows (compact: no
// partition strip), or without a host one summary row per machine. The data
// and every level come from GET /api/storage[/<node>]; the client maps
// levels to colours and decides nothing else.
export const storageCard: CardType<StorageSettings> = {
  type: "storage",
  label: "Storage",
  description: "One host's disk layout as stacks with health, usage and mount points, or a summary row per machine",
  group: "Fleet",
  size: { initial: { w: 7, h: 8 }, min: { w: 4, h: 3 }, maxH: 40 },
  sizing: "content",
  read: (raw) => ({
    title: customTitle(raw),
    host: typeof raw.host === "string" ? raw.host.trim().slice(0, 200) : "",
  }),
  title: (s) => s.title ?? (s.host ? `Storage, ${s.host}` : "Storage"),
  summary: (s) => (s.host ? s.host : "every host"),
  Thumb: () => (
    <svg viewBox="0 0 72 48" aria-hidden className="thumb">
      <path d="M6 8h60M6 20h60M6 32h60" />
      <path d="M10 14h14M18 26h16M18 38h12" />
      <path d="M54 12v4M54 24v4" className="thumb-accent" />
    </svg>
  ),
  View: ({ settings, data, headingId }) =>
    settings.host ? (
      <HostView settings={settings} tick={data.tick} headingId={headingId} />
    ) : (
      <SummaryView settings={settings} tick={data.tick} headingId={headingId} />
    ),
  Editor: ({ idPrefix, settings, onChange }) => (
    <div className="space-y-4">
      <HostSelect idPrefix={idPrefix} value={settings.host} onChange={(host) => onChange({ ...settings, host })} />
    </div>
  ),
}

function HostSelect({ idPrefix, value, onChange }: { idPrefix: string; value: string; onChange: (host: string) => void }) {
  const list = useJSON<StorageSummary[]>("/api/storage", 0)
  const nodes = list.data ?? []
  const { catalog, loading: catalogLoading, error: catalogError } = usePickCatalog(0)
  return (
    <div>
      <label htmlFor={`${idPrefix}-host`} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
        Host
      </label>
      <Picker
        id={`${idPrefix}-host`}
        mode="node"
        none="All hosts (summary)"
        loading={!list.data || catalogLoading}
        error={catalogError}
        catalog={catalog}
        value={value ? { node: value } : null}
        nodes={pickNodes(nodes.map((n) => ({ id: n.node, name: n.name, kind: n.kind, parent: n.parent, state: n.state })), catalog)}
        onChange={(v) => onChange(v?.node ?? "")}
      />
    </div>
  )
}

function Heading({ id, title, children }: { id: string; title: string; children?: React.ReactNode }) {
  return (
    <div className="card-head mb-3 flex flex-wrap items-baseline gap-x-4 gap-y-1">
      <h2 id={id} className="text-xl font-bold tracking-[-0.01em]">
        {title}
      </h2>
      {children}
    </div>
  )
}

function HostView({ settings, tick, headingId }: { settings: StorageSettings; tick: number; headingId: string }) {
  const data = useJSON<StorageHost>(`/api/storage/${encodeURIComponent(settings.host)}`, tick)
  const known = useJSON<StorageSummary[]>("/api/storage", tick)
  const unknown = !knownNode(known.data, settings.host)
  const host = unknown ? null : data.data
  useFoldCount(host ? deviceCount(host) : undefined, { one: "device", many: "devices" })
  if (data.signedOut) return <SignInAgain />
  const title = settings.title ?? `Storage, ${host?.name ?? settings.host}`
  return (
    <section aria-labelledby={headingId} className="min-w-0">
      <Heading id={headingId} title={title}>
        {host?.reported && <p className="text-sm text-ink-2">{hostSentence(host)}</p>}
      </Heading>
      {unknown ? (
        <p className="border border-rule-strong bg-surface px-3 py-2 text-sm text-ink-2">{settings.host} is not a known host</p>
      ) : data.error && !(known.data === null && !known.error) ? (
        <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
          <p className="font-semibold text-blaze">Could not load storage</p>
          <p className="mt-1 text-ink-2">{data.error}. This page retries every 30 s.</p>
        </div>
      ) : !host ? (
        <div className="border border-rule-strong bg-surface p-3" aria-hidden>
          <span className="skeleton w-40" />
        </div>
      ) : !host.reported ? (
        <p className="border border-rule-strong bg-surface px-3 py-2 text-sm text-ink-2">{notReportedText(host)}</p>
      ) : host.stacks.length === 0 ? (
        <p className="border border-rule-strong bg-surface px-3 py-2 text-sm text-ink-2">No block devices reported</p>
      ) : (
        <div className="border border-rule-strong bg-surface">
          <table className="w-full table-fixed border-collapse text-sm">
            <colgroup>
              <col />
              <col className="w-28" />
            </colgroup>
            {host.stacks.map((s) => (
              <StackBlock key={s.id} host={host} stack={s} marked={null} compact />
            ))}
          </table>
        </div>
      )}
    </section>
  )
}

function SummaryView({ settings, tick, headingId }: { settings: StorageSettings; tick: number; headingId: string }) {
  const data = useJSON<StorageSummary[]>("/api/storage", tick)
  const list = data.data
  useFoldCount(list ? list.length : undefined, { one: "machine", many: "machines" })
  if (data.signedOut) return <SignInAgain />
  return (
    <section aria-labelledby={headingId} className="min-w-0">
      <Heading id={headingId} title={settings.title ?? "Storage"} />
      {data.error ? (
        <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
          <p className="font-semibold text-blaze">Could not load storage</p>
          <p className="mt-1 text-ink-2">{data.error}. This page retries every 30 s.</p>
        </div>
      ) : !list ? (
        <div className="border border-rule-strong bg-surface p-3" aria-hidden>
          <span className="skeleton w-40" />
        </div>
      ) : list.length === 0 ? (
        <p className="border border-rule-strong bg-surface px-3 py-2 text-sm text-ink-2">No machine reports storage</p>
      ) : (
        <ul className="border border-rule-strong bg-surface">
          {list.map((h) => (
            <li key={h.node} className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5 border-b border-rule px-3 py-2 last:border-b-0">
              <span className="lozenge self-center" data-state={h.state} aria-hidden />
              <a href={storageHash(h.node)} className="font-mono text-[0.8125rem] font-bold underline-offset-2 hover:underline">
                {h.name}
              </a>
              <span className="ml-auto flex shrink-0 items-baseline gap-x-3">
                {h.attention > 0 && <span className="whitespace-nowrap text-[0.8125rem] font-bold text-ochre">{h.attention} {h.attention === 1 ? "stack needs" : "stacks need"} attention</span>}
                {h.reported && h.worstScore !== undefined && (
                  <span className={cn("tabular font-mono text-[0.9375rem]", STORAGE_SCORE_TEXT[levelOf(h.worstScore)])}>
                    {h.worstScore}
                    {levelOf(h.worstScore) !== "ok" && <span className="sr-only"> ({levelOf(h.worstScore)})</span>}
                  </span>
                )}
              </span>
              <span className="basis-full pl-[1.375rem] text-[0.8125rem] text-ink-2">
                {h.reported ? hostSentence(h) : "does not report its layout"}
              </span>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
