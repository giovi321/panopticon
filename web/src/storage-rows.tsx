import { Fragment, useContext, useEffect, useState, type CSSProperties, type ReactNode } from "react"
import { ChevronRight } from "lucide-react"
import { cn } from "@/lib/utils"
import { STORAGE_SCORE_TEXT, deviceOf, diskLabel, levelOf, tempLevel, type Disk, type VirtualDisk } from "@/lib/disks"
import type { RetiredDisk } from "@/lib/disk-retire"
import { RetiredDrives } from "@/disk-retire"
import { SmartDriveBlock, VerdictChip, VerdictsContext, verdictText } from "@/smart-drive"
import { DriveChips } from "@/storage-columns"
import {
  asOfText,
  bytes,
  emptyText,
  foldsWithMark,
  hostSentence,
  lastFullText,
  membersLine,
  notReportedText,
  driveMatches,
  freeText,
  usedText,
  type PhysicalColumn,
  diskMatchesQuery,
  needle,
  rowMatchesQuery,
  storageHash,
  typeWord,
  type Level,
  type PhysicalDrive,
  type PhysicalView,
  type StorageHost,
  type StorageLink,
  type StorageRow,
  type StorageStack,
} from "@/lib/storage"

// Rows are quiet when healthy: state words in ink 2, scores plain. Warning
// and critical come from the one storage map.
const STATE_TEXT: Record<Level, string> = { ...STORAGE_SCORE_TEXT, ok: "text-ink-2" }
const LEVEL_FILL: Record<Level, string> = { ok: "bg-ink-3", warning: "bg-ochre", critical: "bg-blaze" }
const LEVEL_WORD: Record<Level, string> = { ok: "", warning: "warning", critical: "critical" }

const Dash = () => <span className="text-ink-3">–</span>

// The partition strip under a disk label: split by partition size within
// that disk only, hairline separators, ink 3.
export function PartStrip({ row }: { row: StorageRow }) {
  const parts = row.parts ?? []
  const total = parts.reduce((n, p) => n + p.size, 0)
  if (parts.length === 0 || total <= 0) return null
  return (
    <span className="part-strip" aria-hidden>
      {parts.map((p) => (
        <span key={p.id} style={{ flexGrow: p.size }} title={`${p.id} ${bytes(p.size)}`} />
      ))}
    </span>
  )
}

function Links({ links, plain }: { links: StorageLink[]; plain?: boolean }) {
  return (
    <>
      {links.map((l, i) =>
        l.node ? (
          <a key={i} href={storageHash(l.node)} className="font-mono text-[0.8125rem] underline underline-offset-2 [overflow-wrap:anywhere]">
            {plain ? "" : "> "}
            {l.text}
          </a>
        ) : (
          <span key={i} className="font-mono text-[0.8125rem] [overflow-wrap:anywhere]">
            {plain ? "" : "> "}
            {l.text}
          </span>
        ),
      )}
    </>
  )
}

// The tag on a disk row whose disk is virtual.
function VirtualTag() {
  return <span className="ml-2 rounded-sm border border-rule px-1 font-sans text-[0.6875rem] font-normal text-ink-2">virtual</span>
}

function Used({ row }: { row: StorageRow }) {
  if (row.errors) return <span className="tabular font-mono text-[0.8125rem] text-ochre">{row.errors}</span>
  if (row.usedPct === undefined) return <Dash />
  const over = row.usedLevel === "warning" || row.usedLevel === "critical"
  return (
    <span className={cn("inline-block text-right", over && "font-bold text-ochre")}>
      <span className="tabular font-mono text-[0.8125rem]">{Math.round(row.usedPct)} %</span>
      <span className="meter" aria-hidden data-over={over ? "true" : undefined}>
        <span style={{ width: `${Math.min(100, Math.max(0, row.usedPct))}%` }} />
      </span>
    </span>
  )
}

export function Health({ row }: { row: StorageRow }) {
  const verdict = useContext(VerdictsContext).get(row.type === "disk" && !row.virtual ? (row.component ?? "") : "")
  const sl = row.scoreLevel ?? "ok"
  const tl = row.stateLevel ?? "ok"
  if (row.score === undefined && !row.state) return <Dash />
  return (
    <span className="inline-flex flex-wrap items-baseline justify-end gap-x-2">
      {row.score !== undefined && (
        <span className="inline-flex items-baseline gap-x-2">
          {verdictText(verdict) && <VerdictChip verdict={verdict} />}
          <span className={cn("inline-block text-right", STORAGE_SCORE_TEXT[sl])}>
            <span className="tabular font-mono text-[0.9375rem]">{row.score}</span>
            <span className="meter" aria-hidden>
              <span className={LEVEL_FILL[sl]} style={{ width: `${Math.min(100, Math.max(0, row.score))}%` }} />
            </span>
            {LEVEL_WORD[sl] && <span className="sr-only"> ({LEVEL_WORD[sl]})</span>}
          </span>
        </span>
      )}
      {row.state && (
        <span className={cn("font-mono text-[0.8125rem]", STATE_TEXT[tl])}>
          {row.state}
          {LEVEL_WORD[tl] && <span className="sr-only"> ({LEVEL_WORD[tl]})</span>}
          {row.role && <span className="ml-1.5 font-sans font-normal text-ink-2">{row.role}</span>}
        </span>
      )}
      {!row.state && row.role && <span className="text-[0.8125rem] text-ink-2">{row.role}</span>}
    </span>
  )
}

// The facts the desktop columns hold, in one Mono line for a phone.
function phoneFacts(row: StorageRow, withoutSize?: boolean): ReactNode {
  const bits: ReactNode[] = [typeWord(row.type)]
  if (row.size !== undefined && !withoutSize) bits.push(bytes(row.size))
  if (row.errors) bits.push(<span key="e" className="text-ochre">{row.errors}</span>)
  else if (row.usedPct !== undefined) bits.push(<span key="u" className={row.usedLevel === "warning" || row.usedLevel === "critical" ? "font-bold text-ochre" : undefined}>{Math.round(row.usedPct)} %</span>)
  return bits.flatMap((b, i) => (i === 0 ? [b] : [" · ", b]))
}

const indentStyle = (depth: number): CSSProperties => ({ "--d": depth }) as CSSProperties
const INDENT = "pl-[calc(var(--d)*12px)] sm:pl-[calc(var(--d)*20px)]"

function Chevron({ open }: { open: boolean }) {
  return <ChevronRight aria-hidden className={cn("size-3.5 shrink-0 text-ink-2 transition-transform", open && "rotate-90")} />
}

// A row for a dashboard card: two columns (device, health) whatever the
// width, with size, usage and mount point on a Mono line under the device
// name. The card's width, not the viewport's, is what is narrow, so nothing
// here uses a breakpoint. No partition strip.
function CompactLine({
  row,
  header,
  marked,
  current,
  markedNote,
  toggle,
}: {
  row: StorageRow
  header?: boolean
  marked: boolean
  current?: boolean
  markedNote?: string
  toggle?: { open: boolean; onClick: () => void }
}) {
  const link = row.links?.[0]
  const edge = marked ? "border-l-[3px] border-ink" : ""
  const mount = row.mount ? (
    <span className="[overflow-wrap:anywhere]" title={row.mount}>
      {row.mount}
      {row.readOnly ? " ro" : ""}
    </span>
  ) : null
  const showDisk = row.type === "part" && row.disk
  return (
    <tr
      data-marked={marked ? "true" : undefined}
      aria-current={current ? "true" : undefined}
      data-row-type={row.type}
      className={cn("border-b border-rule", header && "font-bold", marked && "bg-sunk")}
      onClick={toggle?.onClick}
    >
      <td className={cn("min-w-0 py-1.5 pl-3 pr-2.5 align-middle", edge)}>
        <div className="pl-[calc(var(--d)*12px)]" style={indentStyle(row.depth)}>
          <div className="flex items-baseline gap-1.5">
            {toggle && (
              <button
                type="button"
                aria-expanded={toggle.open}
                aria-label={`${row.label}, ${toggle.open ? "fold" : "show members"}`}
                onClick={(e) => {
                  e.stopPropagation()
                  toggle.onClick()
                }}
                className="-ml-1 self-center p-1"
              >
                <Chevron open={toggle.open} />
              </button>
            )}
            <span className="min-w-0 break-all font-mono text-[0.8125rem] [overflow-wrap:anywhere]" title={row.label}>
              {row.label}
              {current && <span className="sr-only">{markedNote}</span>}
              {showDisk && <span className="ml-2 font-sans font-normal text-ink-2">{row.disk}</span>}
              {row.virtual && <VirtualTag />}
              {row.ref && <span className="font-sans font-normal text-ink-2"> → </span>}
              {row.ref && link && <Links links={row.links ?? []} plain />}
              {row.ref && !link && row.disk && <span className="font-normal text-ink-2">{row.disk}</span>}
            </span>
          </div>
          {!row.ref && (
            <span className="block font-mono text-xs font-normal text-ink-2">
              {phoneFacts(row)}
              {mount && <> · {mount}</>}
            </span>
          )}
          {!row.ref && row.links?.length ? (
            <span className="mt-0.5 flex flex-col font-normal">
              <Links links={row.links} />
            </span>
          ) : null}
        </div>
      </td>
      <td className="w-px whitespace-nowrap px-2.5 pr-3 text-right align-middle font-normal">{!row.ref && <Health row={row} />}</td>
    </tr>
  )
}

// One row of a stack. A header row is bold; a ref row is one line.
export function RowLine({
  row,
  header,
  marked,
  current,
  markedNote = " (marked)",
  toggle,
  compact,
}: {
  row: StorageRow
  header?: boolean
  marked: boolean
  // The row is the hash or issue mark, not a filter match: aria-current and the screen-reader suffix.
  current?: boolean
  // Screen-reader suffix for the marked row's label.
  markedNote?: string
  toggle?: { open: boolean; onClick: () => void }
  compact?: boolean
}) {
  const link = row.links?.[0]
  const mark = marked ? "bg-sunk" : ""
  const edge = marked ? "border-l-[3px] border-ink" : ""
  if (compact) return <CompactLine row={row} header={header} marked={marked} current={current} markedNote={markedNote} toggle={toggle} />
  if (row.ref) {
    return (
      <tr
        data-marked={marked ? "true" : undefined}
        aria-current={current ? "true" : undefined}
        className={cn("border-b border-rule", mark)}
      >
        <td colSpan={2} className={cn("h-10 px-3 py-1.5", edge)}>
          <span className={INDENT} style={indentStyle(row.depth)} />
          <span className="break-all font-mono text-[0.8125rem] [overflow-wrap:anywhere]" title={row.label}>
            {row.label}
            {current && <span className="sr-only">{markedNote}</span>}
          </span>
          <span className="text-ink-2"> → </span>
          {row.links?.length ? <Links links={row.links} plain /> : null}
          {!link && row.disk && <span className="font-mono text-[0.8125rem] text-ink-2">{row.disk}</span>}
        </td>
        <td colSpan={2} className="hidden sm:table-cell lg:hidden" />
        <td colSpan={4} className="hidden lg:table-cell" />
      </tr>
    )
  }
  const showDisk = row.type === "part" && row.disk
  return (
    <tr
      data-marked={marked ? "true" : undefined}
      aria-current={current ? "true" : undefined}
      data-row-type={row.type}
      className={cn("border-b border-rule hover:bg-sunk/70", header && "font-bold", mark)}
      onClick={toggle?.onClick}
    >
      <td className={cn("min-h-10 min-w-0 py-1.5 pl-3 pr-2.5 align-middle sm:h-10", edge)}>
        <div className={INDENT} style={indentStyle(row.depth)}>
          <div className="flex items-baseline gap-1.5">
            {toggle && (
              <button
                type="button"
                aria-expanded={toggle.open}
                aria-label={`${row.label}, ${toggle.open ? "fold" : "show members"}`}
                onClick={(e) => {
                  e.stopPropagation()
                  toggle.onClick()
                }}
                className="-ml-1 self-center p-1"
              >
                <Chevron open={toggle.open} />
              </button>
            )}
            <span className="min-w-0 break-all font-mono text-[0.8125rem] [overflow-wrap:anywhere]" title={row.label}>
              {row.label}
              {current && <span className="sr-only">{markedNote}</span>}
              {showDisk && <span className="ml-2 font-sans font-normal text-ink-2">{row.disk}</span>}
              {row.virtual && <VirtualTag />}
            </span>
          </div>
          <span className="block font-mono text-xs font-normal text-ink-2 sm:hidden">{phoneFacts(row)}</span>
          <span className="hidden font-mono text-xs font-normal text-ink-2 sm:block lg:hidden">{phoneFacts(row, true)}</span>
          {row.mount && (
            <span className="block break-all font-mono text-xs font-normal [overflow-wrap:anywhere] sm:hidden" title={row.mount}>
              {row.mount}
              {row.readOnly && <span className="text-ink-2"> ro</span>}
            </span>
          )}
          {row.links?.length ? (
            <span className="mt-0.5 flex flex-col font-normal sm:hidden">
              <Links links={row.links} />
            </span>
          ) : null}
          {row.type === "disk" && <PartStrip row={row} />}
        </div>
      </td>
      <td className="hidden whitespace-nowrap px-2.5 text-[0.8125rem] font-normal text-ink-2 lg:table-cell">{typeWord(row.type)}</td>
      <td className="tabular hidden whitespace-nowrap px-2.5 text-right font-mono text-[0.8125rem] font-normal sm:table-cell">
        {row.size !== undefined ? bytes(row.size) : <Dash />}
      </td>
      <td className="hidden px-2.5 text-right font-normal lg:table-cell">
        <Used row={row} />
      </td>
      <td className="px-2.5 text-right font-normal">
        <Health row={row} />
      </td>
      <td className="hidden min-w-0 px-2.5 pr-3 font-normal sm:table-cell">
        <span className="flex flex-wrap items-baseline gap-x-3">
          {row.mount && (
            <span className="break-all font-mono text-[0.8125rem] [overflow-wrap:anywhere]" title={row.mount}>
              {row.mount}
              {row.readOnly && <span className="text-ink-2"> ro</span>}
            </span>
          )}
          {row.links?.length ? <Links links={row.links} /> : null}
          {!row.mount && !row.links?.length && <Dash />}
        </span>
      </td>
    </tr>
  )
}

// A stack: its header row and its member rows. A healthy stack of a busy
// host folds to the header and one line of members.
export function StackBlock({
  host,
  stack,
  marked,
  query = "",
  compact,
  markedRow = null,
  markedNote,
}: {
  host: StorageHost
  stack: StorageStack
  marked: string | null
  query?: string
  compact?: boolean
  // A row id to mark (the issue page); a stack holding it never folds.
  markedRow?: string | null
  markedNote?: string
}) {
  const foldable = foldsWithMark(host, stack, marked, query, markedRow) && stack.rows.length > 1 && !stack.rows[0]?.ref
  const [open, setOpen] = useState(false)
  const folded = foldable && !open
  const [head, ...rest] = stack.rows
  if (!head) return null
  const isMarked = (r: StorageRow) =>
    (marked !== null && r.component === marked) || (markedRow !== null && r.id === markedRow) || rowMatchesQuery(r, query)
  const isCurrent = (r: StorageRow) => (marked !== null && r.component === marked) || (markedRow !== null && r.id === markedRow)
  const toggle = foldable ? { open, onClick: () => setOpen((o) => !o) } : undefined
  return (
    <tbody data-stack={stack.id} data-compact={compact ? "true" : undefined} className="border-t border-rule-strong first:border-t-0">
      <RowLine row={head} header marked={isMarked(head)} current={isCurrent(head)} markedNote={markedNote} toggle={toggle} compact={compact} />
      {folded ? (
        <tr className="cursor-pointer border-b border-rule hover:bg-sunk/70" onClick={() => setOpen(true)}>
          <td colSpan={2} className="px-3 pb-2 pt-0 text-[0.8125rem] text-ink-2">
            {/* Aligned with the header's label, which sits after its chevron (1.5rem). */}
            <span
              className={cn(
                "block font-mono [overflow-wrap:anywhere]",
                compact ? "pl-[calc(var(--d)*12px+1.5rem)]" : "pl-[calc(var(--d)*12px+1.5rem)] sm:pl-[calc(var(--d)*20px+1.5rem)]",
              )}
              style={indentStyle(head.depth)}
            >
              {membersLine(stack)}
            </span>
          </td>
          {!compact && <td colSpan={2} className="hidden sm:table-cell lg:hidden" />}
          {!compact && <td colSpan={4} className="hidden lg:table-cell" />}
        </tr>
      ) : (
        rest.map((r) => <RowLine key={r.id} row={r} marked={isMarked(r)} current={isCurrent(r)} markedNote={markedNote} compact={compact} />)
      )}
    </tbody>
  )
}

// The disclosure of a drive's SMART block: a chevron button before the name.
function SmartToggle({ name, open, onClick }: { name: string; open: boolean; onClick: () => void }) {
  return (
    <button type="button" aria-expanded={open} aria-label={`${name}, SMART tests`} onClick={onClick} className="-ml-1 mr-0.5 inline-block p-1 align-middle">
      <Chevron open={open} />
    </button>
  )
}

// The set of drives whose SMART block is open. A drive the URL names opens on
// its own, and again when the URL changes to another.
function useOpenDrives(openComponent: string | null | undefined): [Set<string>, (c: string) => void] {
  const [open, setOpen] = useState<Set<string>>(() => new Set(openComponent ? [openComponent] : []))
  useEffect(() => {
    if (openComponent) setOpen((o) => (o.has(openComponent) ? o : new Set(o).add(openComponent)))
  }, [openComponent])
  const toggle = (c: string) =>
    setOpen((o) => {
      const n = new Set(o)
      if (n.has(c)) n.delete(c)
      else n.add(c)
      return n
    })
  return [open, toggle]
}

// flatLabel names a disk of the flat list serial first, "SER0001 (sda)".
const flatLabel = (d: Disk) => d.label || diskLabel(d.serial, deviceOf(d.name), d.silent === true) || d.name

export function FlatDisks({ host, query, openComponent, tick = 0 }: { host: StorageHost; query?: string; openComponent?: string | null; tick?: number }) {
  const [openDrives, toggleDrive] = useOpenDrives(openComponent)
  const disks = host.disks ?? []
  if (disks.length === 0) return null
  return (
    <table className="mt-2 w-full text-sm">
      <thead>
        <tr className="text-left text-[0.75rem] font-semibold text-ink-2">
          <th className="py-1 pr-2 font-semibold">Disk</th>
          <th className="hidden py-1 pr-2 font-semibold sm:table-cell">Model</th>
          <th className="hidden py-1 pr-2 font-semibold sm:table-cell">Serial</th>
          <th className="py-1 text-right font-semibold">Health</th>
        </tr>
      </thead>
      <tbody>
        {disks.map((d) => {
          const hit = diskMatchesQuery(d, query ?? "")
          const level = levelOf(d.score)
          const isOpen = openDrives.has(d.id)
          return (
            <Fragment key={d.id}>
            <tr data-marked={hit ? "true" : undefined} className={cn("border-t border-rule", hit && "bg-sunk")}>
              <td className={cn("py-1.5 pr-2 align-top", hit && "border-l-[3px] border-ink")}>
                <SmartToggle name={flatLabel(d)} open={isOpen} onClick={() => toggleDrive(d.id)} />
                <span className="break-all font-mono text-[0.8125rem]">{flatLabel(d)}</span>
                <span className="block break-all text-xs text-ink-2 sm:hidden">{[d.model, d.serial].filter(Boolean).join(" · ")}</span>
              </td>
              <td className="hidden pr-2 align-top text-[0.8125rem] text-ink-2 sm:table-cell">{d.model}</td>
              <td className="hidden break-all pr-2 align-top font-mono text-[0.8125rem] text-ink-2 sm:table-cell">{d.serial}</td>
              <td className={cn("tabular text-right align-top font-mono text-[0.9375rem]", STORAGE_SCORE_TEXT[level])}>
                {d.score}
                {LEVEL_WORD[level] && <span className="sr-only"> ({LEVEL_WORD[level]})</span>}
                {verdictText(d.verdict) && (
                  <span className="block font-sans">
                    <VerdictChip verdict={d.verdict} />
                  </span>
                )}
              </td>
            </tr>
            {isOpen && (
              <tr>
                <td colSpan={4} className="p-0 font-sans text-ink">
                  <SmartDriveBlock node={host.node} component={d.id} tick={tick} />
                </td>
              </tr>
            )}
            </Fragment>
          )
        })}
      </tbody>
    </table>
  )
}

// The disks of a guest that are virtual (QEMU, virtio, cloud disks): listed
// apart under their guest, with no score, temperature, verdict or SMART
// tests, because nothing about them is physical. What sits on them is in the
// stacks above.
// The virtual disks no stack row shows. A reported layout lists a virtual
// disk as a tagged disk row, so the group only holds the ones it lacks.
export function unlistedVirtual(host: StorageHost): VirtualDisk[] {
  const shown = new Set(host.stacks.flatMap((s) => s.rows).filter((r) => r.type === "disk" && r.component).map((r) => r.component))
  return (host.virtualDisks ?? []).filter((d) => !shown.has(d.id))
}

export function VirtualDisks({ disks }: { disks: VirtualDisk[] }) {
  if (disks.length === 0) return null
  return (
    <div className="border-t border-rule px-3 py-2" data-testid="virtual-disks">
      <h3 className="text-[0.75rem] font-semibold text-ink-2">Virtual disks</h3>
      <table className="mt-1 w-full text-sm">
        <thead className="sr-only">
          <tr>
            <th>Disk</th>
            <th>Model</th>
            <th>Size</th>
          </tr>
        </thead>
        <tbody>
          {disks.map((d) => (
            <tr key={d.id} className="border-t border-rule first:border-t-0">
              <td className="py-1 pr-2 align-top">
                <span className="break-all font-mono text-[0.8125rem]">{d.label || diskLabel(d.serial, deviceOf(d.name), d.silent === true) || d.name}</span>
                {d.holds && <span className="block text-xs text-ink-2">{d.holds}</span>}
              </td>
              <td className="hidden pr-2 align-top text-[0.8125rem] text-ink-2 sm:table-cell">{d.model}</td>
              <td className="tabular text-right align-top font-mono text-[0.8125rem] text-ink-2">{bytes(d.capacityBytes ?? undefined)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

// A host's sheet: lozenge, name, sentence and as-of time in the header; the
// stacks in the host table's frame under it.
export function HostSheet({
  host,
  open,
  onToggle,
  marked,
  query,
  indent,
  now,
  parentName,
  tick = 0,
}: {
  host: StorageHost
  open: boolean
  onToggle: () => void
  marked: string | null
  query?: string
  indent: boolean
  now: Date
  parentName?: string
  tick?: number
}) {
  const asOf = asOfText(host.asOf, now)
  const quiet = host.state === "stale" || host.state === "down"
  const empty = emptyText(host)
  const headingId = `storage-h-${host.node}`
  const partial = !host.complete && host.reported
  return (
    <section aria-labelledby={headingId} className={cn("relative", indent && "ml-4 sm:ml-6")}>
      {partial && <span aria-hidden className="storage-hatch" />}
      <details
        id={`storage-${host.node}`}
        open={open}
        onToggle={(e) => {
          if ((e.currentTarget as HTMLDetailsElement).open !== open) onToggle()
        }}
        className="storage-sheet scroll-mt-20 border border-rule-strong bg-surface"
      >
        <summary
          onClick={(e) => {
            // While a query is set every sheet stays open.
            if (needle(query ?? "") !== "") e.preventDefault()
          }}
          className="flex cursor-pointer list-none flex-wrap items-baseline gap-x-3 gap-y-0.5 px-3 py-2.5 [&::-webkit-details-marker]:hidden">
          <ChevronRight aria-hidden className={cn("size-4 shrink-0 self-center text-ink-2 transition-transform", open && "rotate-90")} />
          <span className="lozenge self-center" data-state={host.state} aria-hidden />
          <h2 id={headingId} className="font-mono text-[0.9375rem] font-bold">
            {host.name}
          </h2>
          {host.parent && <span className="text-sm text-ink-2">on {parentName ?? host.parent}</span>}
          {host.reported && <span className="text-[0.8125rem] text-ink-2">{hostSentence(host)}</span>}
          {asOf && <span className={cn("font-mono text-xs", quiet ? "text-ochre" : "text-ink-2")}>{asOf}</span>}
        </summary>
        <div className="border-t border-rule">
          {host.reported && host.note && <p className="px-3 py-2 text-sm text-ink-2">{host.note}</p>}
          {partial && (
            <p className="px-3 py-2 text-sm text-ink-2">
              {host.error && <span>{host.error.trim().replace(/\.+$/, "")}</span>}
              {host.error && host.lastCompleteAt && <span>. </span>}
              {host.lastCompleteAt && <span>{lastFullText(host.lastCompleteAt)}</span>}
            </p>
          )}
          {!host.reported ? (
            <div className="px-3 py-2 text-sm text-ink-2">
              <p>{notReportedText(host)}</p>
              <FlatDisks host={host} query={query} openComponent={marked} tick={tick} />
            </div>
          ) : empty ? (
            <p className="px-3 py-2 text-sm text-ink-2">{empty}</p>
          ) : (
            <table className="w-full table-fixed border-collapse text-sm">
              <colgroup>
                <col />
                <col className="hidden w-28 lg:table-column" />
                <col className="hidden w-24 sm:table-column" />
                <col className="hidden w-24 lg:table-column" />
                <col className="w-24 sm:w-36" />
                <col className="hidden sm:table-column sm:w-[30%] xl:w-[26rem]" />
              </colgroup>
              <thead>
                <tr className="border-b border-rule-strong text-left text-[0.75rem] font-semibold text-ink-2">
                  <th className="h-8 pb-1.5 pl-3 pr-2.5 text-left align-bottom font-semibold">Device</th>
                  <th className="hidden px-2.5 pb-1.5 text-left align-bottom font-semibold lg:table-cell">Type</th>
                  <th className="hidden px-2.5 pb-1.5 text-right align-bottom font-semibold sm:table-cell">Size</th>
                  <th className="hidden px-2.5 pb-1.5 text-right align-bottom font-semibold lg:table-cell">Used</th>
                  <th className="px-2.5 pb-1.5 text-right align-bottom font-semibold">Health</th>
                  <th className="hidden px-2.5 pb-1.5 pr-3 text-left align-bottom font-semibold sm:table-cell">Mounted at</th>
                </tr>
              </thead>
              {host.stacks.map((s) => (
                <StackBlock key={s.id} host={host} stack={s} marked={marked} query={query} />
              ))}
            </table>
          )}
          <VirtualDisks disks={unlistedVirtual(host)} />
        </div>
      </details>
    </section>
  )
}

// The usage of a drive's filesystems, one line per chain. With the Drive
// column on, the lines sit at the height of that column's chain chips (an
// invisible name line first, then a chip-high line per chain), so each figure
// lines up with its array and mount. A chain with no figure shows a dash; a
// drive with no figure at all shows one dash.
function ChainFigures({ drive, kind, aligned }: { drive: PhysicalDrive; kind: "used" | "free"; aligned: boolean }) {
  if (!drive.chains.some((c) => c.usage)) return <Dash />
  return (
    <>
      {aligned && (
        <>
          <span aria-hidden className="invisible block font-mono text-[0.8125rem] font-bold">0</span>
          {drive.passedFrom && <span aria-hidden className="invisible block text-xs">0</span>}
        </>
      )}
      <ul className={cn(aligned && "mt-1", "space-y-1")}>
        {drive.chains.map((c, i) => {
          const u = c.usage
          const over = !!u && u.usedPct >= 90
          let figure: ReactNode = <Dash />
          if (u && kind === "used") {
            figure = (
              <span className={cn("inline-block text-right", over && "font-bold text-ochre")}>
                <span className="tabular block font-mono text-[0.8125rem] leading-4">{usedText(c)}</span>
                <span className="meter !mt-0.5" aria-hidden data-over={over ? "true" : undefined}>
                  <span style={{ width: `${Math.min(100, Math.max(0, u.usedPct))}%` }} />
                </span>
              </span>
            )
          } else if (u && freeText(c)) {
            figure = <span className="tabular font-mono text-[0.8125rem] leading-4">{freeText(c)}</span>
          }
          return (
            <li key={i} className="flex h-5 items-center justify-end">
              {figure}
            </li>
          )
        })}
      </ul>
    </>
  )
}

function driveTemp(d: PhysicalDrive) {
  if (d.temperature === null) return <Dash />
  return <span className={cn("tabular font-mono text-[0.8125rem]", STORAGE_SCORE_TEXT[tempLevel(d)])}>{Math.round(d.temperature)} °C</span>
}

// The flat list of one machine's physical drives, for the "Physical drives
// only" switch. The columns come from the owner's choice (lib/storage.ts,
// PHYSICAL_COLUMNS); the drive column carries the array and mount chips.
// Machines without a physical drive are not listed at all.
export function PhysicalSheet({
  host,
  view,
  columns,
  open,
  onToggle,
  onOpenStack,
  query,
  indent,
  now,
  parentName,
  openComponent,
  retired = [],
  tick = 0,
}: {
  host: StorageHost
  view: PhysicalView
  columns: PhysicalColumn[]
  open: boolean
  onToggle: () => void
  onOpenStack: (node: string, component: string) => void
  query?: string
  indent: boolean
  now: Date
  parentName?: string
  openComponent?: string | null
  retired?: RetiredDisk[]
  tick?: number
}) {
  const quiet = host.state === "stale" || host.state === "down"
  const asOf = asOfText(host.asOf, now)
  const headingId = `storage-h-${host.node}`
  const n = view.drives.length
  const [openDrives, toggleDrive] = useOpenDrives(openComponent)
  const cell = (c: PhysicalColumn, d: PhysicalDrive) => {
    switch (c.id) {
      case "drive":
      case "driveplain":
        return (
          <>
            <span className="break-all font-mono text-[0.8125rem] font-bold">{d.label || d.kname}</span>
            {d.passedFrom && <span className="block text-xs text-ink-2">passed through from {d.passedFrom}</span>}
            {c.id === "drive" && <DriveChips chains={d.chains} onOpenStack={(comp) => onOpenStack(host.node, comp)} />}
          </>
        )
      case "health":
        return d.score === undefined ? (
          <Dash />
        ) : (
          <span className="inline-flex items-baseline justify-end gap-x-2">
            <VerdictChip verdict={d.verdict} />
            <span className={cn("inline-block text-right", STORAGE_SCORE_TEXT[d.level])}>
              <span className="tabular font-mono text-[0.9375rem]">{d.score}</span>
              <span className="meter" aria-hidden>
                <span className={LEVEL_FILL[d.level]} style={{ width: `${Math.min(100, Math.max(0, d.score))}%` }} />
              </span>
              {LEVEL_WORD[d.level] && <span className="sr-only"> ({LEVEL_WORD[d.level]})</span>}
            </span>
          </span>
        )
      case "temp":
        return driveTemp(d)
      case "used":
      case "free":
        return <ChainFigures drive={d} kind={c.id} aligned={columns.some((x) => x.id === "drive")} />
      default: {
        const t = c.text(d)
        return t || <Dash />
      }
    }
  }
  const cellClass = (c: PhysicalColumn) => {
    switch (c.id) {
      case "model":
        return "break-words text-[0.8125rem] text-ink-2"
      case "health":
        return ""
      case "drive":
      case "driveplain":
        return ""
      case "array":
      case "layer":
      case "holds":
      case "mount":
      case "serial":
        return "break-all font-mono text-[0.8125rem]"
      default:
        return "tabular whitespace-nowrap font-mono text-[0.8125rem]"
    }
  }
  return (
    <section aria-labelledby={headingId} className={cn(indent && "ml-4 sm:ml-6")}>
      <details
        id={`storage-${host.node}`}
        open={open}
        onToggle={(e) => {
          if ((e.currentTarget as HTMLDetailsElement).open !== open) onToggle()
        }}
        className="storage-sheet scroll-mt-20 border border-rule-strong bg-surface"
      >
        <summary
          onClick={(e) => {
            if (needle(query ?? "") !== "") e.preventDefault()
          }}
          className="flex cursor-pointer list-none flex-wrap items-baseline gap-x-3 gap-y-0.5 px-3 py-2.5 [&::-webkit-details-marker]:hidden"
        >
          <ChevronRight aria-hidden className={cn("size-4 shrink-0 self-center text-ink-2 transition-transform", open && "rotate-90")} />
          <span className="lozenge self-center" data-state={host.state} aria-hidden />
          <h2 id={headingId} className="font-mono text-[0.9375rem] font-bold">
            {host.name}
          </h2>
          {host.parent && <span className="text-sm text-ink-2">on {parentName ?? host.parent}</span>}
          <span className="text-[0.8125rem] text-ink-2">{n === 1 ? "1 physical drive" : `${n} physical drives`}</span>
          {asOf && <span className={cn("font-mono text-xs", quiet ? "text-ochre" : "text-ink-2")}>{asOf}</span>}
        </summary>
        <div className="border-t border-rule">
          <table className="w-full table-fixed border-collapse text-sm">
            <colgroup>
              {columns.map((c) => (
                <col key={c.id} style={c.width ? { width: c.width } : undefined} />
              ))}
            </colgroup>
            <thead>
              <tr className="border-b border-rule-strong text-left text-[0.75rem] font-semibold text-ink-2">
                {columns.map((c, i) => (
                  <th
                    key={c.id}
                    className={cn("px-2.5 pb-1.5 align-bottom font-semibold", i === 0 && "h-8 pl-3", i === columns.length - 1 && "pr-3", c.align === "right" ? "text-right" : "text-left")}
                  >
                    {c.id === "driveplain" ? "Drive" : c.label}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {view.drives.map((d) => {
                const hit = driveMatches(d, query ?? "")
                const isOpen = !!d.component && openDrives.has(d.component)
                return (
                  <Fragment key={d.key}>
                  <tr data-marked={hit ? "true" : undefined} className={cn("border-b border-rule last:border-b-0", hit && "bg-sunk")}>
                    {columns.map((c, i) => (
                      <td
                        key={c.id}
                        className={cn(
                          "min-w-0 px-2.5 py-1.5 align-top",
                          i === 0 && "pl-3",
                          i === 0 && hit && "border-l-[3px] border-ink pl-[calc(0.75rem-3px)]",
                          i === columns.length - 1 && "pr-3",
                          c.align === "right" && "text-right",
                          cellClass(c),
                        )}
                      >
                        {i === 0 && d.component && <SmartToggle name={d.label || d.kname} open={isOpen} onClick={() => toggleDrive(d.component!)} />}
                        {cell(c, d)}
                      </td>
                    ))}
                  </tr>
                  {isOpen && (
                    <tr className="border-b border-rule last:border-b-0">
                      <td colSpan={columns.length} className="p-0">
                        <SmartDriveBlock node={host.node} component={d.component!} tick={tick} />
                      </td>
                    </tr>
                  )}
                  </Fragment>
                )
              })}
            </tbody>
          </table>
          <RetiredDrives list={retired} />
        </div>
      </details>
    </section>
  )
}
