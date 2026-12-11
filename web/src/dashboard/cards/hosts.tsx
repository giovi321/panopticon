import { SignInAgain } from "@/components/sign-in-again"
import { StackLight } from "@/components/stack-light"
import { Switch } from "@/components/ui/switch"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { RANK, STATE_WORD, type HostState } from "@/lib/hosts"
import { countsTrouble, type ContainerCounts } from "@/lib/containers"
import { ago } from "@/lib/issues"
import { cn } from "@/lib/utils"
import { Sparkline } from "@/components/sparkline"
import { SPARK_METRICS, readHosts, type HostsSettings, type SparkMetric } from "@/lib/cards"
import { seriesURL, useSeries, type SeriesState } from "@/lib/series"
import { Segmented } from "@/dashboard/pickers"
import { customTitle, type CardType } from "@/dashboard/registry"
import { useFoldCount } from "@/dashboard/fold"

// Host table: the fleet table of the Status screen, troubled hosts first.
// Each percentage can carry a sparkline of the last hour or 24 hours from
// the history (own history first, as the sources are ordered).

// useSparks fetches one series request per metric that is switched on, for
// every host in the table (32 at most per request, the API's cap).
function useSparks(settings: HostsSettings, ids: string[], tick: number): Record<SparkMetric, SeriesState> {
  const points = settings.sparkRange === "1h" ? 60 : 48
  const url = (m: SparkMetric) =>
    settings.sparks.includes(m) && ids.length
      ? seriesURL({ nodes: ids.slice(0, 32), keys: [SPARK_METRICS.find((x) => x.id === m)!.key], range: settings.sparkRange, points })
      : ""
  return {
    cpu: useSeries(url("cpu"), settings.sparkRange, tick),
    mem: useSeries(url("mem"), settings.sparkRange, tick),
    disk: useSeries(url("disk"), settings.sparkRange, tick),
  }
}

function sparkOf(st: SeriesState | undefined, node: string | undefined): (number | null)[] | null {
  const s = st?.data?.series.find((x) => x.node === node)
  return s && s.source !== "none" && s.points.length ? s.points.map((p) => p.v) : null
}

function Meter({ value, limit }: { value: number | null; limit: number }) {
  if (value === null) return <span className="text-ink-3">–</span>
  const over = value >= limit
  return (
    <span className={cn("inline-block text-right", over && "font-bold text-ochre")}>
      {value}
      <span className="meter" data-over={over} aria-hidden>
        <span style={{ width: `${Math.min(100, Math.max(0, value))}%` }} />
      </span>
      {over && <span className="sr-only"> (over {limit})</span>}
    </span>
  )
}

function ContainerTrouble({ c }: { c: ContainerCounts }) {
  const parts: string[] = []
  if (c.restarting) parts.push(`${c.restarting} restarting`)
  if (c.unhealthy) parts.push(`${c.unhealthy} unhealthy`)
  return <>{parts.join(", ")}</>
}

// The Containers column: the count, with an ochre mark when some are
// restarting or unhealthy, and the image updates waiting.
function ContainerCell({ c }: { c?: ContainerCounts }) {
  if (!c) return <span className="text-ink-3">–</span>
  const trouble = countsTrouble(c)
  return (
    <span className="inline-flex items-baseline justify-end gap-2">
      <span className={cn(trouble > 0 && "font-bold text-ochre")} title={`${c.running} of ${c.total} running`}>
        {c.total}
      </span>
      {trouble > 0 && (
        <span className="font-sans text-xs font-semibold text-ochre">
          <ContainerTrouble c={c} />
        </span>
      )}
      {c.updates > 0 && (
        <span className="font-sans text-xs text-ink-2" title={`${c.updates} image ${c.updates === 1 ? "update" : "updates"} available`}>
          {c.updates} {c.updates === 1 ? "update" : "updates"}
        </span>
      )}
    </span>
  )
}

export const hostsCard: CardType<HostsSettings> = {
  type: "hosts",
  label: "Host table",
  description: "Hosts with their state, meters and when they last reported",
  group: "Fleet",
  sizing: "content",
  size: { initial: { w: 7, h: 8 }, min: { w: 4, h: 3 }, maxH: 40 },
  read: (raw) => readHosts(raw, customTitle(raw)),
  title: (s) => s.title ?? "Fleet",
  summary: (_s, data) => {
    const hs = data.hosts.data
    if (!hs) return "hosts"
    const down = hs.filter((h) => h.state === "down").length
    return `${hs.length} hosts${down ? `, ${down} down` : ""}`
  },
  Thumb: () => (
    <svg viewBox="0 0 72 48" aria-hidden className="thumb">
      <path d="M6 9h60M6 18h60M6 27h60M6 36h60" />
      <path d="M44 14l4-3 4 2 4-4 4 3" className="thumb-accent" />
    </svg>
  ),
  View: ({ settings, data, headingId }) => <Fleet settings={settings} hosts={data.hosts} headingId={headingId} tick={data.tick} />,
  Editor: ({ idPrefix, settings, onChange }) => (
    <div className="space-y-4">
      <div className="flex items-center justify-between gap-3 text-sm">
        <label htmlFor={`${idPrefix}-note`}>
          <span className="block font-semibold">Note under the table</span>
          <span className="block text-xs text-ink-2">Says which values are marked and what Seen means</span>
        </label>
        <Switch id={`${idPrefix}-note`} checked={settings.note} onCheckedChange={(note) => onChange({ ...settings, note })} />
      </div>
      <fieldset>
        <legend className="mb-1 text-[0.75rem] font-semibold text-ink-2">Sparklines</legend>
        <p className="mb-2 text-xs text-ink-2">A trend beside the value, from the history. Hidden on a phone.</p>
        <div className="space-y-2">
          {SPARK_METRICS.map((m) => (
            <div key={m.id} className="flex items-center justify-between gap-3 text-sm">
              <label htmlFor={`${idPrefix}-spark-${m.id}`}>
                <span className="font-semibold">{m.label}</span> <span className="font-mono text-xs text-ink-2">{m.key}</span>
              </label>
              <Switch
                id={`${idPrefix}-spark-${m.id}`}
                checked={settings.sparks.includes(m.id)}
                onCheckedChange={(on) =>
                  onChange({ ...settings, sparks: SPARK_METRICS.map((x) => x.id).filter((id) => (id === m.id ? on : settings.sparks.includes(id))) })
                }
              />
            </div>
          ))}
        </div>
        {settings.sparks.length > 0 && (
          <div className="mt-3 flex items-center justify-between gap-3 text-sm">
            <span className="font-semibold">Over the last</span>
            <Segmented label="Sparkline range" value={settings.sparkRange} options={[{ id: "1h" as const, label: "1 h" }, { id: "24h" as const, label: "24 h" }]} onChange={(sparkRange) => onChange({ ...settings, sparkRange })} />
          </div>
        )}
      </fieldset>
    </div>
  ),
}

function Fleet({
  settings,
  hosts,
  headingId,
  tick,
}: {
  settings: HostsSettings
  hosts: Parameters<CardType<HostsSettings>["View"]>[0]["data"]["hosts"]
  headingId: string
  tick: number
}) {
  const list = [...(hosts.data ?? [])].sort((a, b) => RANK[a.state] - RANK[b.state])
  useFoldCount(hosts.data ? list.length : undefined, { one: "host", many: "hosts" })
  const sparks = useSparks(settings, list.map((h) => h.id ?? h.name), tick)
  const span = settings.sparkRange === "1h" ? "1 h" : "24 h"
  const head = (m: SparkMetric, label: string) => (settings.sparks.includes(m) ? <>{label}<span className="hidden sm:inline">,&nbsp;{span}</span></> : label)
  const cell = (m: SparkMetric, node: string | undefined, value: number | null) => {
    const sp = settings.sparks.includes(m) ? sparkOf(sparks[m], node) : null
    return sp ? (
      <span className="inline-flex items-end justify-end gap-2">
        <span className="hidden sm:inline-flex">
          <Sparkline values={sp} limit={90} />
        </span>
        <Meter value={value} limit={90} />
      </span>
    ) : (
      <Meter value={value} limit={90} />
    )
  }
  const count = (s: HostState[]) => list.filter((h) => s.includes(h.state)).length
  const down = count(["down"])
  const stale = count(["stale", "warning"])
  const unknown = count(["unknown"])
  const off = count(["off"])
  const withContainers = list.some((h) => h.containers)

  return (
    <section aria-labelledby={headingId} className="min-w-0">
      <div className="card-head mb-3 flex flex-wrap items-baseline gap-x-4 gap-y-1">
        <h2 id={headingId} className="text-xl font-bold tracking-[-0.01em]">
          {settings.title ?? "Fleet"}
        </h2>
        {hosts.data && list.length > 0 && (
          <p className="text-sm text-ink-2">
            <span className="tabular font-semibold text-ink">{list.length}</span> hosts:{" "}
            <span className="tabular font-semibold text-ink">{count(["up"])}</span> up
            {down > 0 && (
              <>
                , <span className="tabular font-bold text-blaze">{down}</span> down
              </>
            )}
            {stale > 0 && (
              <>
                , <span className="tabular font-bold text-ochre">{stale}</span> stale or warning
              </>
            )}
            {unknown > 0 && (
              <>
                , <span className="tabular font-semibold text-ink">{unknown}</span> unknown
              </>
            )}
            {off > 0 && (
              <>
                , <span className="tabular font-semibold text-ink">{off}</span> off
              </>
            )}
          </p>
        )}
      </div>

      {hosts.signedOut ? (
        <SignInAgain />
      ) : hosts.error ? (
        <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
          <p className="font-semibold text-blaze">Could not load hosts</p>
          <p className="mt-1 text-ink-2">
            {hosts.error}. Check that the Panopticon service is running; this page retries every 30 s.
          </p>
        </div>
      ) : (
        <div className="border border-rule-strong bg-surface">
          <Table>
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead>Host</TableHead>
                <TableHead className="text-right">{head("cpu", "CPU\u00a0%")}</TableHead>
                <TableHead className="text-right">{head("mem", "Mem\u00a0%")}</TableHead>
                <TableHead className="text-right">{head("disk", "Disk\u00a0%")}</TableHead>
                <TableHead className="hidden text-right sm:table-cell">Temp&nbsp;°C</TableHead>
                {withContainers && <TableHead className="hidden text-right sm:table-cell">Containers</TableHead>}
                <TableHead className="hidden text-right sm:table-cell">Seen</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {!hosts.data &&
                [0, 1, 2, 3, 4].map((i) => (
                  <TableRow key={i} aria-hidden className="hover:bg-transparent">
                    <TableCell className="h-10">
                      <span className="skeleton w-32" />
                    </TableCell>
                    {[0, 1, 2, 3, 4].map((j) => (
                      <TableCell key={j} className={cn(j >= 3 && "hidden sm:table-cell")}>
                        <span className="skeleton ml-auto w-6" />
                      </TableCell>
                    ))}
                  </TableRow>
                ))}
              {hosts.data && list.length === 0 && (
                <TableRow className="hover:bg-transparent">
                  <TableCell colSpan={withContainers ? 7 : 6} className="py-8">
                    <p className="font-semibold">No hosts yet</p>
                    <p className="mt-1 text-sm text-ink-2">Hosts appear with their first server-status message over MQTT.</p>
                  </TableCell>
                </TableRow>
              )}
              {list.map((h) => {
                const down = h.state === "down"
                const warn = h.state === "stale" || h.state === "warning"
                return (
                  <TableRow key={h.id ?? h.name} className={cn(down && "bg-blaze-wash hover:bg-blaze-wash")}>
                    <TableCell className="h-10 min-w-0">
                      <span className="flex items-center gap-2.5">
                        {h.light ? <StackLight tower={h.light} size="md" /> : <span className="lozenge" data-state={h.state} aria-hidden />}
                        <span className="min-w-0">
                          <span className={cn("font-mono text-[0.8125rem]", down ? "font-bold text-blaze" : "font-medium")}>{h.name}</span>
                          {h.state !== "up" ? (
                            <span
                              className={cn(
                                "ml-2 text-xs font-semibold",
                                down && "text-blaze",
                                warn && "text-ochre",
                                h.state === "unknown" && "text-ink-2",
                                h.state === "off" && "text-ink-3",
                              )}
                            >
                              {STATE_WORD[h.state]}
                            </span>
                          ) : (
                            <span className="sr-only">, up</span>
                          )}
                          {h.parent && <span className="block text-xs text-ink-3">on {h.parent}</span>}
                          {h.tempC !== null && h.tempC >= 80 && (
                            <span className="block text-xs font-bold text-ochre sm:hidden">{h.tempC} °C</span>
                          )}
                          {h.containers && countsTrouble(h.containers) > 0 && (
                            <span className="block text-xs font-semibold text-ochre sm:hidden">
                              <ContainerTrouble c={h.containers} />
                            </span>
                          )}
                          {ago(h.lastSeen) !== "now" && (
                            <span className={cn("block text-xs sm:hidden", down ? "text-blaze" : "text-ink-2")}>
                              seen {ago(h.lastSeen)} ago
                            </span>
                          )}
                        </span>
                      </span>
                    </TableCell>
                    <TableCell className="tabular text-right font-mono text-[0.8125rem]">{cell("cpu", h.id ?? h.name, h.cpu)}</TableCell>
                    <TableCell className="tabular text-right font-mono text-[0.8125rem]">{cell("mem", h.id ?? h.name, h.mem)}</TableCell>
                    <TableCell className="tabular text-right font-mono text-[0.8125rem]">{cell("disk", h.id ?? h.name, h.disk)}</TableCell>
                    <TableCell className="tabular hidden text-right font-mono text-[0.8125rem] sm:table-cell">
                      {h.tempC === null ? (
                        <span className="text-ink-3">–</span>
                      ) : (
                        <span className={cn(h.tempC >= 80 && "font-bold text-ochre")}>{h.tempC}</span>
                      )}
                    </TableCell>
                    {withContainers && (
                      <TableCell className="tabular hidden whitespace-nowrap text-right font-mono text-[0.8125rem] sm:table-cell">
                        <ContainerCell c={h.containers} />
                      </TableCell>
                    )}
                    <TableCell
                      className={cn(
                        "tabular hidden whitespace-nowrap text-right font-mono text-[0.8125rem] sm:table-cell",
                        down ? "font-bold text-blaze" : "text-ink-2",
                      )}
                    >
                      {ago(h.lastSeen)}
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        </div>
      )}
      {settings.note && <p className="mt-2 text-xs text-ink-3">Values at or above 90 % (80 °C) are marked. Seen is time since the last report.</p>}
    </section>
  )
}
