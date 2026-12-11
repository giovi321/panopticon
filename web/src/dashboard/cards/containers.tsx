import { useState } from "react"
import { Boxes, ChevronDown, ChevronRight } from "lucide-react"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { SignInAgain } from "@/components/sign-in-again"
import { Switch } from "@/components/ui/switch"
import { cn } from "@/lib/utils"
import { useJSON } from "@/lib/data"
import { customTitle, type CardType } from "@/dashboard/registry"
import { groups, shown, summary, upFor, type Container, type ContainersData, type Group } from "@/lib/containers"
import { useFoldCount } from "@/dashboard/fold"

const WORD_CLASS = {
  up: "text-ink-2",
  warning: "font-semibold text-ochre",
  down: "font-semibold text-blaze",
  stale: "font-semibold text-ochre",
  unknown: "text-ink-2",
  off: "text-ink-3",
} as const

function ContainerRow({ c, now }: { c: Container; now: number }) {
  const s = shown(c)
  const quiet = c.state === "unknown"
  const restarts = c.restartCount
  return (
    <TableRow className={cn(s === "down" && "bg-blaze-wash hover:bg-blaze-wash", quiet && "text-ink-2")}>
      <TableCell className="h-9 min-w-0">
        <span className="flex items-center gap-2.5 pl-6">
          <span className="lozenge" data-state={s} aria-hidden />
          <span className="min-w-0">
            <a
              href={`#/map/node/${encodeURIComponent(c.id)}`}
              className={cn(
                "font-mono text-[0.8125rem] underline-offset-2 hover:underline",
                s === "down" ? "font-bold text-blaze" : quiet ? "text-ink-2" : "font-medium",
              )}
            >
              {c.name}
            </a>
            {c.detail ? (
              <span className={cn("ml-2 whitespace-nowrap text-xs", WORD_CLASS[s])}>{c.detail}</span>
            ) : (
              <span className="sr-only">, running</span>
            )}
            {c.update && <span className="ml-2 whitespace-nowrap text-xs text-ink-2">update available</span>}
            {c.issues > 0 && (
              <a href="#/issues" className="ml-2 whitespace-nowrap text-xs font-semibold text-ochre underline-offset-2 hover:underline">
                {c.issues === 1 ? "1 issue" : `${c.issues} issues`}
              </a>
            )}
            <span className="block truncate text-xs text-ink-3 sm:hidden">{c.image}</span>
          </span>
        </span>
      </TableCell>
      <TableCell className="hidden max-w-[16rem] truncate font-mono text-xs text-ink-2 sm:table-cell" title={c.image}>
        {c.image || <span className="text-ink-3">–</span>}
      </TableCell>
      <TableCell className={cn("tabular hidden text-right font-mono text-[0.8125rem] sm:table-cell", restarts && "font-bold text-ochre")}>
        {restarts === null ? <span className="font-normal text-ink-3">–</span> : restarts}
      </TableCell>
      <TableCell className="tabular hidden whitespace-nowrap text-right font-mono text-[0.8125rem] text-ink-2 sm:table-cell">
        {c.docker === "running" && upFor(c.started, now) ? upFor(c.started, now) : <span className="text-ink-3">–</span>}
      </TableCell>
    </TableRow>
  )
}

function GroupRows({ g, open, onToggle, now }: { g: Group; open: boolean; onToggle: () => void; now: number }) {
  const name = g.stack ? g.stack.name : "no compose project"
  const troubled = g.trouble > 0
  return (
    <>
      <TableRow className="bg-sunk hover:bg-sunk">
        <TableCell colSpan={4} className="h-[1.875rem] whitespace-normal p-0">
          <button
            type="button"
            aria-expanded={open}
            onClick={onToggle}
            className="flex w-full min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5 px-2 py-1 text-left text-xs text-ink-2 hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-ink"
          >
            <span className="flex min-w-0 items-center gap-1.5">
              {open ? <ChevronDown className="size-3.5 shrink-0" aria-hidden /> : <ChevronRight className="size-3.5 shrink-0" aria-hidden />}
              <Boxes className="size-3.5 shrink-0" strokeWidth={1.75} aria-hidden />
              <span className={cn("shrink-0", g.stack ? "font-mono font-semibold text-ink" : "text-ink-2")}>{name}</span>
              <span aria-hidden>·</span>
              <span className="shrink-0">on</span>
              <span className="truncate font-mono">{g.host.name}</span>
            </span>
            <span
              className={cn(
                "ml-auto pl-5 tabular",
                troubled && "font-semibold text-ochre",
                g.stack?.state === "down" && "text-blaze",
              )}
            >
              {g.stack?.goneSince ? "gone" : summary(g)}
            </span>
          </button>
        </TableCell>
      </TableRow>
      {open && g.containers.map((c) => <ContainerRow key={c.id} c={c} now={now} />)}
    </>
  )
}

type ContainersSettings = { title?: string; note: boolean }

// Containers card: one row per compose stack under its host, unfolded when
// something in it needs a look, so a healthy estate stays a short list of
// stacks. It fetches GET /api/containers itself, on the dashboard's tick.
export const containersCard: CardType<ContainersSettings> = {
  type: "containers",
  label: "Container table",
  description: "Containers grouped by compose stack under their host",
  group: "Fleet",
  sizing: "content",
  size: { initial: { w: 7, h: 10 }, min: { w: 4, h: 3 }, maxH: 40 },
  read: (raw) => ({ title: customTitle(raw), note: raw.note !== false }),
  title: (s) => s.title ?? "Containers",
  summary: () => "containers by compose stack",
  Thumb: () => (
    <svg viewBox="0 0 72 48" aria-hidden className="thumb">
      <path d="M6 8h60M12 16h54M12 24h54M6 32h60M12 40h54" />
      <path d="M6 14v4M6 38v4" className="thumb-accent" />
    </svg>
  ),
  View: ({ settings, data, headingId }) => <ContainersView settings={settings} tick={data.tick} headingId={headingId} />,
  Editor: ({ idPrefix, settings, onChange }) => (
    <div className="flex items-center justify-between gap-3 text-sm">
      <label htmlFor={`${idPrefix}-note`}>
        <span className="block font-semibold">Note under the table</span>
        <span className="block text-xs text-ink-2">Says which stacks are open and where restarts come from</span>
      </label>
      <Switch id={`${idPrefix}-note`} checked={settings.note} onCheckedChange={(note) => onChange({ ...settings, note })} />
    </div>
  ),
}

function ContainersView({ settings, tick, headingId }: { settings: ContainersSettings; tick: number; headingId: string }) {
  const data = useJSON<ContainersData>("/api/containers", tick)
  return <Containers data={data} title={settings.title ?? "Containers"} note={settings.note} headingId={headingId} />
}

function Containers({
  data,
  title,
  note,
  headingId,
}: {
  data: ReturnType<typeof useJSON<ContainersData>>
  title: string
  note: boolean
  headingId: string
}) {
  const [toggled, setToggled] = useState<Record<string, boolean>>({})
  const list = groups(data.data)
  const now = Date.now()
  const total = list.reduce((s, g) => s + g.containers.length, 0)
  useFoldCount(data.data ? total : undefined, { one: "container", many: "containers" })
  if (data.signedOut) return <SignInAgain />
  const stacks = list.filter((g) => g.stack).length
  const trouble = list.reduce((s, g) => s + g.containers.filter((c) => shown(c) !== "up" && c.state !== "unknown").length, 0)
  return (
    <section aria-labelledby={headingId} className="min-w-0">
      <div className="card-head mb-3 flex flex-wrap items-baseline gap-x-4 gap-y-1">
        <h2 id={headingId} className="text-xl font-bold tracking-[-0.01em]">
          {title}
        </h2>
        {data.data && (
          <p className="text-sm text-ink-2">
            <span className="tabular font-semibold text-ink">{total}</span> in{" "}
            <span className="tabular font-semibold text-ink">{stacks}</span> compose {stacks === 1 ? "stack" : "stacks"}
            {trouble > 0 && (
              <>
                , <span className="tabular font-bold text-ochre">{trouble}</span> need a look
              </>
            )}
          </p>
        )}
      </div>
      {data.error ? (
        <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
          <p className="font-semibold text-blaze">Could not load containers</p>
          <p className="mt-1 text-ink-2">{data.error}. This page retries every 30 s.</p>
        </div>
      ) : (
        <div className="border border-rule-strong bg-surface">
          <Table>
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead>Container</TableHead>
                <TableHead className="hidden sm:table-cell">Image</TableHead>
                <TableHead className="hidden text-right sm:table-cell">Restarts</TableHead>
                <TableHead className="hidden text-right sm:table-cell">Up for</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {!data.data && (
                <TableRow aria-hidden className="hover:bg-transparent">
                  <TableCell colSpan={4} className="h-10">
                    <span className="skeleton w-40" />
                  </TableCell>
                </TableRow>
              )}
              {data.data && list.length === 0 && (
                <TableRow className="hover:bg-transparent">
                  <TableCell colSpan={4} className="whitespace-normal py-8">
                    <p className="font-semibold">No containers</p>
                    <p className="mt-1 text-sm text-ink-2">Containers appear when a host's server-status agent reports Docker.</p>
                  </TableCell>
                </TableRow>
              )}
              {list.map((g) => {
                const open = toggled[g.key] ?? g.trouble > 0
                return (
                  <GroupRows key={g.key} g={g} open={open} now={now} onToggle={() => setToggled((t) => ({ ...t, [g.key]: !open }))} />
                )
              })}
            </TableBody>
          </Table>
        </div>
      )}
      {note && (
        <p className="mt-2 text-xs text-ink-3">
          Stacks with a container that needs a look are open. Restarts and up for come from agents that send the container inventory.
        </p>
      )}
    </section>
  )
}
