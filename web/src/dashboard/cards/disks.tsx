import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { SignInAgain } from "@/components/sign-in-again"
import { Picker, pickNodes } from "@/components/picker"
import { Switch } from "@/components/ui/switch"
import { cn } from "@/lib/utils"
import { useJSON } from "@/lib/data"
import { customTitle, type CardType } from "@/dashboard/registry"
import {
  LEVEL_TEXT,
  levelOf,
  ofHost,
  powerOn,
  reasonText,
  sortDisks,
  tempLevel,
  testAge,
  testWord,
  physicalDisks,
  type AnyDisk,
  type Disk,
  type ScoreLevel,
} from "@/lib/disks"
import { useFoldCount } from "@/dashboard/fold"
import { storageHash } from "@/lib/storage"
import { DiskVerdict, verdictText } from "@/smart-drive"

const LEVEL_FILL: Record<ScoreLevel, string> = { ok: "bg-ink-3", warning: "bg-ochre", critical: "bg-blaze" }
const LEVEL_WORD: Record<ScoreLevel, string> = { ok: "", warning: "warning", critical: "critical" }

const Dash = () => <span className="text-ink-3">–</span>

// Lozenge state of the host the disk sits in: the disk's own value is only
// as fresh as the host.
function hostMark(s: string): "up" | "down" | "stale" | "unknown" {
  return s === "down" || s === "stale" ? s : s === "up" ? "up" : "unknown"
}

function Score({ d }: { d: Disk }) {
  const level = levelOf(d.score)
  const quiet = d.hostState !== "up"
  return (
    <span className={cn("inline-block text-right", LEVEL_TEXT[level], quiet && level === "ok" && "text-ink-2")}>
      <span className="tabular font-mono text-[0.9375rem]">{d.score}</span>
      <span className="meter" aria-hidden>
        <span className={LEVEL_FILL[level]} style={{ width: `${d.score}%` }} />
      </span>
      {LEVEL_WORD[level] && <span className="sr-only"> ({LEVEL_WORD[level]})</span>}
    </span>
  )
}

function SelfTest({ d }: { d: Disk }) {
  const t = d.selfTest
  if (!t || !t.status) return <Dash />
  const word = testWord(t)
  const age = testAge(t.ageHours)
  const failed = t.status === "failed"
  const old = t.status !== "in progress" && (t.status === "none" || (t.ageHours !== null && t.ageHours > 720))
  return (
    <span className={cn("whitespace-nowrap", failed && "font-bold text-blaze", !failed && old && "font-semibold text-ochre")}>
      {t.status === "none" ? "Never run" : word}
      {age && t.status !== "none" && <span className={cn("ml-1.5 text-xs", failed || old ? "" : "text-ink-2")}>{age}</span>}
    </span>
  )
}

function DiskRow({ d, showHost, showHolds }: { d: Disk; showHost: boolean; showHolds: boolean }) {
  const level = levelOf(d.score)
  const wear = d.ssd && d.wearPercent !== null ? d.wearPercent : null
  const temp = tempLevel(d)
  const why = reasonText(d)
  const facts = [d.temperature !== null ? `${d.temperature} °C` : "", powerOn(d.powerOnHours)].filter(Boolean).join(" · ")
  return (
    <TableRow className={cn(level === "critical" && "bg-blaze-wash hover:bg-blaze-wash")}>
      <TableCell className="h-11 min-w-[12rem] whitespace-normal">
        <span className="flex items-center gap-2.5">
          <span className="lozenge" data-state={hostMark(d.hostState)} aria-hidden />
          <span className="min-w-0">
            <a
              href={storageHash(d.host, d.id)}
              className={cn(
                "block truncate font-mono text-[0.8125rem] underline-offset-2 hover:underline",
                level === "critical" ? "font-bold text-blaze" : "font-medium",
              )}
              title={d.serial ? `Serial ${d.serial}` : undefined}
            >
              {d.name}
            </a>
            <span className="block truncate text-xs text-ink-2">
              <span className="sm:hidden">
                {showHost && (d.hostName || d.host) && (
                  <>
                    <a href={`#/map/node/${encodeURIComponent(d.host)}`} className="underline-offset-2 hover:underline">
                      {d.hostName || d.host}
                    </a>
                    {d.model && " · "}
                  </>
                )}
                {d.model}
              </span>
              <span className="hidden sm:inline">{d.model}</span>
            </span>
            <span className="block truncate text-xs text-ink-2 sm:hidden">{facts}</span>
            {showHolds && d.holds && (
              <span className="block max-w-[16rem] truncate font-mono text-xs text-ink-2 sm:hidden" title={d.holds}>
                {d.holds}
              </span>
            )}
            {why && <span className={cn("mt-0.5 block whitespace-normal text-xs", level === "ok" ? "text-ink-2" : "text-ochre")}>{why}</span>}
            {verdictText(d.verdict) && (
              <span className="mt-0.5 block sm:hidden">
                <DiskVerdict d={d} />
              </span>
            )}
          </span>
        </span>
      </TableCell>
      {showHolds && (
        <TableCell className="hidden max-w-[16rem] font-mono text-xs text-ink-2 sm:table-cell">
          <span className="block truncate" title={d.holds || undefined}>
            {d.holds || <Dash />}
          </span>
        </TableCell>
      )}
      {showHost && (
        <TableCell className="hidden whitespace-nowrap font-mono text-xs text-ink-2 sm:table-cell">
          <a href={`#/map/node/${encodeURIComponent(d.host)}`} className="underline-offset-2 hover:underline">
            {d.hostName}
          </a>
        </TableCell>
      )}
      <TableCell className="text-right">
        <Score d={d} />
      </TableCell>
      <TableCell className="hidden whitespace-nowrap sm:table-cell">
        <DiskVerdict d={d} />
      </TableCell>
      <TableCell className={cn("tabular hidden whitespace-nowrap text-right font-mono text-[0.8125rem] sm:table-cell", temp === "warning" && "font-bold text-ochre", temp === "critical" && "font-bold text-blaze")}>
        {d.temperature === null ? <Dash /> : `${d.temperature} °C`}
      </TableCell>
      <TableCell className="tabular hidden whitespace-nowrap text-right font-mono text-[0.8125rem] text-ink-2 sm:table-cell">
        {powerOn(d.powerOnHours) || <Dash />}
      </TableCell>
      <TableCell className={cn("tabular hidden whitespace-nowrap text-right font-mono text-[0.8125rem] md:table-cell", wear !== null && wear >= 80 && "font-bold text-ochre")}>
        {wear === null ? <Dash /> : `${wear} %`}
      </TableCell>
      <TableCell className="hidden text-[0.8125rem] md:table-cell">
        <SelfTest d={d} />
      </TableCell>
    </TableRow>
  )
}

type DisksSettings = { title?: string; host: string; note: boolean; holds: boolean }

// Disks card: one row per physical disk, worst health score first, from
// GET /api/disks on the dashboard's tick; a disk with a replace now SMART
// verdict comes first, before the score. The score and its reasons are the
// server's (internal/disks); the same score is the item
// <component>/disk_health_score that the "Disk health low" rule watches.
export const disksCard: CardType<DisksSettings> = {
  type: "disks",
  label: "Disks",
  description: "Physical disks with health score, temperature, power-on time, wear and self-test",
  group: "Fleet",
  size: { initial: { w: 7, h: 8 }, min: { w: 4, h: 3 }, maxH: 40 },
  sizing: "content",
  read: (raw) => ({
    title: customTitle(raw),
    host: typeof raw.host === "string" ? raw.host.trim().slice(0, 200) : "",
    note: raw.note !== false,
    holds: raw.holds !== false,
  }),
  title: (s) => s.title ?? (s.host ? `Disks, ${s.host}` : "Disks"),
  summary: (s) => (s.host ? s.host : "every host"),
  Thumb: () => (
    <svg viewBox="0 0 72 48" aria-hidden className="thumb">
      <path d="M6 8h60M6 18h60M6 28h60M6 38h60" />
      <path d="M54 12v4M54 22v4M54 32v4" className="thumb-accent" />
      <path d="M10 13h18M10 23h14M10 33h20" />
    </svg>
  ),
  View: ({ settings, data, headingId }) => <DisksView settings={settings} tick={data.tick} headingId={headingId} />,
  Editor: ({ idPrefix, settings, onChange, data }) => (
    <div className="space-y-4">
      <div>
        <label htmlFor={`${idPrefix}-host`} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
          Host
        </label>
        <Picker
          id={`${idPrefix}-host`}
          mode="node"
          none="Every host"
          loading={!data.hosts.data}
          value={settings.host ? { node: settings.host } : null}
          nodes={pickNodes((data.hosts.data ?? []).map((h) => ({ ...h, id: h.id ?? h.name })))}
          onChange={(v) => onChange({ ...settings, host: v?.node ?? "" })}
        />
      </div>
      <div className="flex items-center justify-between gap-3 text-sm">
        <label htmlFor={`${idPrefix}-holds`}>
          <span className="block font-semibold">What each disk holds</span>
          <span className="block text-xs text-ink-2">Its array, pool or mount point, from the storage layout</span>
        </label>
        <Switch id={`${idPrefix}-holds`} checked={settings.holds} onCheckedChange={(holds) => onChange({ ...settings, holds })} />
      </div>
      <div className="flex items-center justify-between gap-3 text-sm">
        <label htmlFor={`${idPrefix}-note`}>
          <span className="block font-semibold">Note under the table</span>
          <span className="block text-xs text-ink-2">Says how the score is built and when the rule raises</span>
        </label>
        <Switch id={`${idPrefix}-note`} checked={settings.note} onCheckedChange={(note) => onChange({ ...settings, note })} />
      </div>
    </div>
  ),
}

function DisksView({ settings, tick, headingId }: { settings: DisksSettings; tick: number; headingId: string }) {
  const data = useJSON<AnyDisk[]>("/api/disks", tick)
  const list = data.data ? sortDisks(ofHost(physicalDisks(data.data), settings.host)) : []
  useFoldCount(data.data ? list.length : undefined, { one: "disk", many: "disks" })
  if (data.signedOut) return <SignInAgain />
  const trouble = list.filter((d) => levelOf(d.score) !== "ok").length
  const showHost = !settings.host
  const cols = (showHost ? 8 : 7) + (settings.holds ? 1 : 0)
  return (
    <section aria-labelledby={headingId} className="min-w-0">
      <div className="card-head mb-3 flex flex-wrap items-baseline gap-x-4 gap-y-1">
        <h2 id={headingId} className="text-xl font-bold tracking-[-0.01em]">
          {settings.title ?? (settings.host ? `Disks, ${settings.host}` : "Disks")}
        </h2>
        {data.data && (
          <p className="text-sm text-ink-2">
            <span className="tabular font-semibold text-ink">{list.length}</span> {list.length === 1 ? "disk" : "disks"}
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
          <p className="font-semibold text-blaze">Could not load disks</p>
          <p className="mt-1 text-ink-2">{data.error}. This page retries every 30 s.</p>
        </div>
      ) : (
        <div className="border border-rule-strong bg-surface">
          <Table>
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead>Disk</TableHead>
                {settings.holds && <TableHead className="hidden sm:table-cell">Holds</TableHead>}
                {showHost && <TableHead className="hidden sm:table-cell">Host</TableHead>}
                <TableHead className="text-right">Health</TableHead>
                <TableHead className="hidden sm:table-cell">SMART verdict</TableHead>
                <TableHead className="hidden text-right sm:table-cell">Temp</TableHead>
                <TableHead className="hidden text-right sm:table-cell">Power on</TableHead>
                <TableHead className="hidden text-right md:table-cell">Wear</TableHead>
                <TableHead className="hidden md:table-cell">Self-test</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {!data.data && (
                <TableRow aria-hidden className="hover:bg-transparent">
                  <TableCell colSpan={cols} className="h-10">
                    <span className="skeleton w-40" />
                  </TableCell>
                </TableRow>
              )}
              {data.data && list.length === 0 && (
                <TableRow className="hover:bg-transparent">
                  <TableCell colSpan={cols} className="whitespace-normal py-8">
                    <p className="font-semibold">No disks</p>
                    <p className="mt-1 text-sm text-ink-2">Disks appear when a host's server-status agent reports SMART data (smartctl).</p>
                  </TableCell>
                </TableRow>
              )}
              {list.map((d) => (
                <DiskRow key={`${d.host}/${d.id}`} d={d} showHost={showHost} showHolds={settings.holds} />
              ))}
            </TableBody>
          </Table>
        </div>
      )}
      {settings.note && (
        <p className="mt-2 text-xs text-ink-3">
          Health is 100 minus what SMART counters and the temperature cost; a failed SMART status or self-test caps it. The rule "Disk health
          low" warns below 60 and turns critical below 30. A dash means the agent does not report it.
        </p>
      )}
    </section>
  )
}
