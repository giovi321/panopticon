// The Storage screen's types (GET /api/storage?detail=1) and the pure
// decisions behind it. The server sets every level; nothing here recomputes
// one.

import { diskLabel, levelOf, type AnyDisk, type Disk, type DiskChain, type ScoreLevel, type VirtualDisk } from "@/lib/disks"

export type Level = "ok" | "warning" | "critical"
export type StoragePart = { id: string; size: number }
export type StorageLink = { node?: string; text: string }
export type StorageRow = {
  id: string
  label: string
  type: string
  depth: number
  disk?: string
  component?: string
  size?: number
  parts?: StoragePart[]
  usedPct?: number
  usedLevel?: Level
  errors?: string
  score?: number
  scoreLevel?: Level
  state?: string
  stateLevel?: Level
  role?: string
  mount?: string
  readOnly?: boolean
  links?: StorageLink[]
  ref?: boolean
  // A disk row whose disk is virtual (QEMU, virtio, cloud disk): not monitored.
  virtual?: boolean
}
export type StorageStack = {
  id: string
  kind: string
  attention: boolean
  components: string[]
  mounts: string[]
  rows: StorageRow[]
  // A bare disk stack whose disk is virtual.
  virtual?: boolean
}
export type StorageSummary = {
  node: string
  name: string
  kind: string
  state: string
  parent?: string
  reported: boolean
  asOf?: string
  complete: boolean
  error?: string
  // Physical disks only; the virtual ones are in virtualDiskCount.
  diskCount: number
  virtualDiskCount?: number
  stackCount: number
  mountCount: number
  worstScore?: number
  attention: number
}
export type StorageHost = StorageSummary & {
  lastCompleteAt?: string
  note?: string
  stacks: StorageStack[]
  guests: { node: string; name: string; vmid: number; reported: boolean }[]
  servedTo: { node: string; name: string; target: string; fstype: string; path: string }[]
  disks?: Disk[]
  // The host's virtual disks: no score, temperature, verdict or test.
  virtualDisks?: VirtualDisk[]
}

// A healthy stack folds when its host has more than this many stacks.
export const FOLD_ABOVE_STACKS = 3

const TYPE_WORDS: Record<string, string> = {
  zpool: "zfs pool",
  part: "partition",
}

export function typeWord(t: string): string {
  return TYPE_WORDS[t] ?? t
}

const UNITS = ["B", "KB", "MB", "GB", "TB", "PB"]

// Decimal units, one decimal under 10 and none from 10 up.
export function bytes(n: number | undefined): string {
  if (n === undefined || n === null || !Number.isFinite(n)) return ""
  let v = Math.max(0, n)
  let u = 0
  while (v >= 1000 && u < UNITS.length - 1) {
    v /= 1000
    u++
  }
  if (u === 0) return `${Math.round(v)} B`
  let s = v < 10 ? v.toFixed(1) : String(Math.round(v))
  if (Number(s) >= 1000 && u < UNITS.length - 1) {
    u++
    s = (Number(s) / 1000).toFixed(1)
  } else if (v < 10 && Number(s) >= 10) {
    s = String(Math.round(v))
  }
  return `${s} ${UNITS[u]}`
}

export function folds(host: StorageHost, stack: StorageStack): boolean {
  return host.stacks.length > FOLD_ABOVE_STACKS && !stack.attention
}

// A stack holding the row a link points at never folds.
// While a query is set nothing folds.
// markedRow is a row id (the issue page's mark); marked is a component.
export function foldsWithMark(
  host: StorageHost,
  stack: StorageStack,
  marked: string | null,
  query = "",
  markedRow: string | null = null,
): boolean {
  if (needle(query) !== "") return false
  if (marked !== null && stack.rows.some((r) => r.component === marked)) return false
  if (markedRow !== null && stack.rows.some((r) => r.id === markedRow)) return false
  return folds(host, stack)
}

// The one line a folded stack shows: its vdev groups and members with their
// scores, without the header and without datasets.
export function membersLine(stack: StorageStack): string {
  const parts: string[] = []
  for (const r of stack.rows.slice(1)) {
    if (r.score !== undefined) parts.push(`${r.label} ${r.score}`)
    else if (r.type === "vdev") parts.push(r.label)
  }
  return parts.join(" · ")
}

// The normalised form of a query; "" when there is nothing to look for.
export function needle(q: string): string {
  return q.trim().toLowerCase()
}

function has(s: string | undefined, q: string): boolean {
  return !!s && s.toLowerCase().includes(q)
}

function rowMatches(r: StorageRow, q: string): boolean {
  return has(r.label, q) || has(r.disk, q) || has(r.mount, q) || has(r.component, q) || (r.type === "mount" && !!r.links?.some((l) => has(l.text, q)))
}

// True when the row itself matches the query (the rows to mark). An empty
// query matches nothing.
export function rowMatchesQuery(r: StorageRow, q: string): boolean {
  const n = needle(q)
  return n !== "" && rowMatches(r, n)
}

function diskMatches(d: { name?: string; serial?: string; model?: string }, n: string): boolean {
  return has(d.name, n) || has(d.serial, n) || has(d.model, n)
}

// True when a disk of a host that does not report matches the query.
export function diskMatchesQuery(d: { name?: string; serial?: string; model?: string }, q: string): boolean {
  const n = needle(q)
  return n !== "" && diskMatches(d, n)
}

// The host cut down to the stacks that match; the whole host when its name
// matches; null when nothing does. A guest keeps its parent.
export function matches(host: StorageHost, q: string): StorageHost | null {
  const n = needle(q)
  if (n === "") return host
  if (has(host.name, n)) return host
  const stacks = host.stacks.filter((s) => s.rows.some((r) => rowMatches(r, n)))
  if (stacks.length === 0) {
    if (!host.reported && host.disks?.some((d) => diskMatches(d, n))) return host
    return null
  }
  return { ...host, stacks }
}

export function filterHosts(hosts: StorageHost[], q: string): StorageHost[] {
  if (needle(q) === "") return hosts
  const out: StorageHost[] = []
  for (const h of hosts) {
    const m = matches(h, q)
    if (m) out.push(m)
  }
  return out
}

function count(n: number, one: string, many: string): string {
  return `${n} ${n === 1 ? one : many}`
}

// "2 disks", "1 virtual disk" or both; "0 disks" when the host has none.
function diskParts(h: StorageSummary): string[] {
  const virt = h.virtualDiskCount ?? 0
  const out: string[] = []
  if (h.diskCount > 0 || virt === 0) out.push(count(h.diskCount, "disk", "disks"))
  if (virt > 0) out.push(count(virt, "virtual disk", "virtual disks"))
  return out
}

export function hostSentence(h: StorageSummary): string {
  return [
    ...diskParts(h),
    count(h.stackCount, "stack", "stacks"),
    count(h.mountCount, "mount", "mounts"),
  ].join(" · ")
}

export function notReportedText(h: StorageHost): string {
  return `${h.name}'s agent does not report its storage layout; it needs server-status v1.5 or later`
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]

function two(n: number): string {
  return String(n).padStart(2, "0")
}

function clock(d: Date): string {
  return `${two(d.getHours())}:${two(d.getMinutes())}`
}

function dayClock(d: Date): string {
  return `${d.getDate()} ${MONTHS[d.getMonth()]}, ${clock(d)}`
}

function sameDay(a: Date, b: Date): boolean {
  return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate()
}

export function asOfText(iso: string | undefined, now: Date): string {
  if (!iso) return ""
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ""
  return `as of ${sameDay(d, now) ? clock(d) : dayClock(d)}`
}

export function lastFullText(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ""
  return `Showing the last full report from ${dayClock(d)}`
}

export function emptyText(h: StorageHost): string {
  return h.reported && h.stacks.length === 0 ? "No block devices reported" : ""
}

export function storageHash(node: string, component?: string): string {
  let h = `#/storage/${encodeURIComponent(node)}`
  if (component) h += `/${encodeURIComponent(component)}`
  return h
}

function decode(s: string | undefined): string | null {
  if (!s) return null
  try {
    return decodeURIComponent(s)
  } catch {
    return s
  }
}

// smartHash is the link to a drive's SMART block on the Storage screen: the
// drive's row opens in the physical drives list.
export function smartHash(node: string, component: string): string {
  return `${storageHash(node, component)}/smart`
}

export function hashWantsSmart(hash: string): boolean {
  return /^#\/storage\/[^/]+\/[^/]+\/smart\/?$/.test(hash)
}

export function parseStorageHash(hash: string): { node: string | null; component: string | null } {
  const m = /^#\/storage(?:\/([^/]*))?(?:\/([^/]*))?(?:\/smart)?\/?$/.exec(hash)
  if (!m) return { node: null, component: null }
  return { node: decode(m[1]), component: decode(m[2]) }
}

// deviceCount is what the storage card's fold counts: the rows of a
// reported host, not the one-line references to disks shown elsewhere.
export function deviceCount(h: StorageHost): number | undefined {
  if (!h.reported) return undefined
  return h.stacks.reduce((n, s) => n + s.rows.filter((r) => !r.ref).length, 0)
}

// knownNode is false only when the node list has loaded and lacks the node;
// a card set to a removed or renamed host says so instead of raising an error.
export function knownNode(list: { node: string }[] | null, node: string): boolean {
  return list === null || list.some((n) => n.node === node)
}

// The agent's InstanceSlug of a mount point (internal/disklayout mountSlug).
export function mountSlug(target: string): string {
  // Lower case per character with the simple mapping, as Go does: where
  // JavaScript's full mapping gives several characters (U+0130 gives "i" and
  // a combining dot) only the first is kept.
  const s = Array.from(target, (c) => Array.from(c.toLowerCase())[0])
    .join("")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
  return s === "" ? "root" : s
}

// The map panel's one line; null when the node does not report a layout.
export function storageLineText(s: StorageSummary): string | null {
  if (!s.reported || (s.diskCount === 0 && !s.virtualDiskCount)) return null
  let t = `Storage: ${[...diskParts(s), count(s.stackCount, "stack", "stacks")].join(", ")}`
  if (s.worstScore !== undefined && s.worstScore !== null) t += `, worst disk ${s.worstScore}`
  return t
}

// The stack an issue item belongs to and the row id to mark in it; null
// when the item is not a storage item or no stack holds it.
export function stackForItem(host: StorageHost, itemKey: string): { stack: StorageStack; marked: string } | null {
  if (!host.reported) return null
  const comp = itemKey.split("/", 1)[0]
  if (comp.startsWith("fs_")) {
    const slug = itemKey.slice(itemKey.indexOf("/") + 1)
    if (itemKey.indexOf("/") < 0 || slug === "") return null
    // The server names a filesystem by its mount slug; when two different
    // mount points share one, "/" owns it and otherwise nobody does.
    const targets = new Map<string, { stack: StorageStack; marked: string }>()
    for (const stack of host.stacks) {
      if (!stack.mounts.includes(slug)) continue
      for (const r of stack.rows) {
        if (!r.mount || mountSlug(r.mount) !== slug) continue
        if (!targets.has(r.mount)) targets.set(r.mount, { stack, marked: r.id })
      }
    }
    if (targets.size === 0) return null
    if (targets.size === 1) return [...targets.values()][0]
    return targets.get("/") ?? null
  }
  if (comp.startsWith("disk-")) {
    // A disk with partitions under two heads sits in two stacks; the leaf
    // says which one the issue is about.
    const leaf = itemKey.slice(itemKey.indexOf("/") + 1)
    const want = leaf === "zfs_device_errors" ? "zpool" : leaf === "md_member_faulty" ? "md" : ""
    const holding = host.stacks.filter((st) => st.components.includes(comp))
    const stack = holding.find((st) => st.kind === want) ?? holding[0]
    if (!stack) return null
    const r = stack.rows.find((x) => x.component === comp)
    // Defensive: the server lists a component only for a row that carries it.
    return { stack, marked: r ? r.id : stack.rows[0].id }
  }
  if (comp.startsWith("raid-") || comp.startsWith("pool-")) {
    const stack = host.stacks.find((s) => s.components.includes(comp))
    if (!stack || stack.rows.length === 0) return null
    return { stack, marked: stack.rows[0].id }
  }
  return null
}

// Physical drives: the flat list behind the "Physical drives only" switch.
//
// The rule, in order, over the disk rows of a host's stacks (a "ref" row is
// the hypervisor's one-line pointer to a disk passed through to a guest and
// is skipped, so the disk shows once, under the guest):
//  1. a disk with a "passed through from <host>" link is physical;
//  2. a model of a hypervisor or cloud block device (QEMU, VBOX, VMware,
//     virtio, Msft Virtual, PersistentDisk, Elastic Block Store) is virtual;
//  3. a vd* or xvd* name with no serial is virtual;
//  4. on a guest (a node kind other than "host"), a disk with no SMART items,
//     that is a disk row without a disk-* component, is virtual;
//  5. everything else is physical.
// Only "disk" rows count, so partitions, arrays, pools, filesystems, mounts,
// zvols and logical volumes never come in. A disk that /api/disks reports for
// the host but the layout lacks is judged by the same rules. A disk is found by its component
// (disk-<serial slug>) and listed once however many stacks hold it. The
// agent's transport (tran) is not in the storage payload rows and is not
// reliable for this: virtio reports none, emulated AHCI reports sata.
// Keep this list identical to virtualModel in internal/disks/virtual.go, the
// classifier the server uses: it marks a disk "virtual": true in /api/disks.
const VIRTUAL_MODEL = /^(qemu|vbox|vmware|virtualbox|virtio|msft virtual|virtual disk|red hat virtio|xen\b|google persistentdisk|persistentdisk|amazon elastic block)/i

export function isVirtualModel(model: string | undefined | null): boolean {
  return !!model && VIRTUAL_MODEL.test(model.trim())
}

export type PhysicalDrive = {
  key: string
  kname: string
  // label names the drive serial first: "SER0001 (sda)", or
  // "SER0001 (was sda)" for a silent drive; the device alone without a
  // serial. gone marks the silent drive.
  label: string
  gone: boolean
  model: string
  serial: string
  size?: number
  score?: number
  level: ScoreLevel
  temperature: number | null
  ssd: boolean
  holds: string
  chains: DiskChain[]
  partitions: number
  passedFrom?: string
  verdict?: string
  component?: string
}
export type PhysicalView = { drives: PhysicalDrive[]; virtual: number }

const PASSED_FROM = /^passed through from (.+)$/i

function knameOf(disk: AnyDisk | undefined, rows: StorageRow[]): string {
  const strip = (s: string | undefined) => (s ? s.replace(/^Disk\s+/, "") : "")
  return rows.find((r) => r.type === "disk")?.label || strip(rows.find((r) => r.disk)?.disk) || strip(disk?.name) || rows[0]?.label || ""
}

export function physicalView(host: StorageHost, disks: AnyDisk[]): PhysicalView {
  const mine = new Map<string, AnyDisk>()
  for (const d of host.disks ?? []) mine.set(d.id, d)
  for (const d of host.virtualDisks ?? []) mine.set(d.id, d)
  for (const d of disks) if (d.host === host.node) mine.set(d.id, d)
  const guest = host.kind !== "" && host.kind !== "host"

  // Candidates in first-seen order: key, component, the rows that name them.
  const cands = new Map<string, { comp: string; rows: StorageRow[] }>()
  const refs = new Set<string>()
  const all = host.stacks.flatMap((s) => s.rows)
  for (const r of all) if (r.type === "disk" && r.ref && r.component) refs.add(r.component)
  for (const r of all) {
    if (r.ref) continue
    const comp = r.component ?? ""
    if (comp && refs.has(comp)) continue
    if (r.type !== "disk" && !comp) continue
    const key = comp ? `c:${comp}` : `r:${r.id}`
    const c = cands.get(key) ?? { comp, rows: [] }
    c.rows.push(r)
    cands.set(key, c)
  }
  // A disk /api/disks reports for the host but the layout lacks is a
  // candidate too, so the physical view never hides real hardware.
  for (const d of mine.values()) if (!cands.has(`c:${d.id}`) && !refs.has(d.id)) cands.set(`c:${d.id}`, { comp: d.id, rows: [] })

  const drives: PhysicalDrive[] = []
  let virtual = 0
  for (const [key, c] of cands) {
    const d = c.comp ? mine.get(c.comp) : undefined
    const diskRow = c.rows.find((r) => r.type === "disk")
    const kname = knameOf(d, c.rows)
    const model = d?.model ?? ""
    const serial = d?.serial ?? ""
    const passedFrom = diskRow?.links?.map((l) => PASSED_FROM.exec(l.text)?.[1]).find(Boolean)
    const isVirtual =
      !passedFrom && (d?.virtual === true || diskRow?.virtual === true || isVirtualModel(model) || (/^x?vd[a-z]+$/.test(kname) && serial === "") || (guest && !c.comp))
    if (isVirtual) {
      virtual++
      continue
    }
    const rowScore = c.rows.find((r) => r.score !== undefined)?.score
    const score = d ? (d.virtual ? undefined : d.score) : rowScore
    const gone = d?.silent === true
    drives.push({
      key,
      kname,
      label: d?.label || diskLabel(serial, kname, gone),
      gone,
      model,
      serial,
      size: diskRow?.size ?? d?.capacityBytes ?? undefined,
      score,
      level: score === undefined ? "ok" : levelOf(score),
      temperature: (d && !d.virtual ? d.temperature : null) ?? null,
      ssd: d?.ssd ?? false,
      holds: d?.holds ?? "",
      chains: d?.chains ?? [],
      partitions: diskRow?.parts?.length ?? 0,
      passedFrom,
      verdict: d && !d.virtual ? d.verdict : undefined,
      component: c.comp || undefined,
    })
  }
  // Members of one array sit together: by the first chain's array in natural
  // order, drives in no array after them, each group in first-seen order.
  const rank = (d: PhysicalDrive) => d.chains.find((c) => c.array)?.array
  drives.sort((a, b) => {
    const ra = rank(a)
    const rb = rank(b)
    if (ra === rb) return 0
    if (ra === undefined) return 1
    if (rb === undefined) return -1
    return ra.localeCompare(rb, undefined, { numeric: true })
  })
  return { drives, virtual }
}

// The sentence for a Storage screen with the switch on and no machine to
// list: machines with no physical drive are hidden, not collapsed.
export const NO_PHYSICAL_TEXT = "No physical drives reported"

export function driveMatches(d: PhysicalDrive, q: string): boolean {
  const n = needle(q)
  return (
    n !== "" &&
    (has(d.kname, n) || has(d.model, n) || has(d.serial, n) || has(d.holds, n) || d.chains.some((c) => c.layers?.some((l) => has(l, n))))
  )
}

// Every host with its drives; with a query only the hosts whose name or a
// drive matches, a host whose name matches whole. A host with no physical
// drive is never listed.
export function filterPhysical(hosts: StorageHost[], disks: AnyDisk[], q: string): { host: StorageHost; view: PhysicalView }[] {
  const n = needle(q)
  const out: { host: StorageHost; view: PhysicalView }[] = []
  for (const h of hosts) {
    const view = physicalView(h, disks)
    if (view.drives.length === 0) continue
    if (n === "" || has(h.name, n)) {
      out.push({ host: h, view })
      continue
    }
    const drives = view.drives.filter((d) => driveMatches(d, n))
    if (drives.length > 0) out.push({ host: h, view: { ...view, drives } })
  }
  return out
}

const PHYSICAL_KEY = "panopticon.storage.physical-only"

// The switch's state, remembered per browser like the folded sections;
// off when storage is unavailable or holds anything else.
export function readPhysicalOnly(): boolean {
  try {
    return localStorage.getItem(PHYSICAL_KEY) === "1"
  } catch {
    return false
  }
}

export function writePhysicalOnly(on: boolean): void {
  try {
    if (on) localStorage.setItem(PHYSICAL_KEY, "1")
    else localStorage.removeItem(PHYSICAL_KEY)
  } catch {
    // Not remembered; the switch still works for this visit.
  }
}

// ---- Columns of the physical drives table ----

export type ColumnId = "drive" | "driveplain" | "model" | "serial" | "size" | "used" | "free" | "health" | "temp" | "array" | "mount" | "layer" | "holds" | "parts"
export type PhysicalColumn = {
  id: ColumnId
  label: string
  align: "left" | "right"
  // Width hint for the fixed-layout table: a CSS width, or "" for the column
  // that takes what is left.
  width: string
  // The column's value as plain text; the screen draws chips, the meter and
  // the temperature colour on top of it.
  text: (d: PhysicalDrive) => string
}

const mountText = (c: DiskChain) => (c.mounts.length > 2 ? `${c.mounts.length} mounts` : c.mounts.join(" "))
const arrayText = (c: DiskChain) => [c.array, c.level].filter(Boolean).join(" ")

export function driveChipsText(d: PhysicalDrive): string {
  return d.chains.map((c) => [arrayText(c), ...(c.layers ?? []), mountText(c) || "not mounted"].filter(Boolean).join(" ")).join(", ")
}

export const usedText = (c: DiskChain) => (c.usage ? `${Math.round(c.usage.usedPct)} %` : "")
export const freeText = (c: DiskChain) => (c.usage?.freeBytes !== undefined ? bytes(c.usage.freeBytes) : "")
// One figure per chain, in chain order; empty when no chain has one.
const chainFigures = (d: PhysicalDrive, f: (c: DiskChain) => string) => d.chains.map(f).filter(Boolean).join(", ")

export const PHYSICAL_COLUMNS: PhysicalColumn[] = [
  { id: "drive", label: "Drive", align: "left", width: "", text: (d) => `${d.label} ${driveChipsText(d)}`.trim() },
  { id: "driveplain", label: "Drive (name only)", align: "left", width: "", text: (d) => d.label },
  { id: "model", label: "Model", align: "left", width: "16%", text: (d) => d.model },
  { id: "serial", label: "Serial", align: "left", width: "14%", text: (d) => d.serial },
  { id: "size", label: "Size", align: "right", width: "5.5rem", text: (d) => (d.size !== undefined ? bytes(d.size) : "") },
  { id: "used", label: "% used", align: "right", width: "5.5rem", text: (d) => chainFigures(d, usedText) },
  { id: "free", label: "Free", align: "right", width: "5.5rem", text: (d) => chainFigures(d, freeText) },
  { id: "health", label: "Health", align: "right", width: "7rem", text: (d) => (d.score === undefined ? "" : String(d.score)) },
  { id: "temp", label: "Temp", align: "right", width: "5rem", text: (d) => (d.temperature === null ? "" : `${Math.round(d.temperature)} °C`) },
  { id: "array", label: "Array", align: "left", width: "12%", text: (d) => d.chains.map(arrayText).filter(Boolean).join(", ") },
  { id: "mount", label: "Mount point", align: "left", width: "16%", text: (d) => d.chains.map(mountText).filter(Boolean).join(", ") },
  { id: "layer", label: "Encryption or LVM", align: "left", width: "12%", text: (d) => d.chains.flatMap((c) => c.layers ?? []).join(", ") },
  { id: "holds", label: "Holds", align: "left", width: "20%", text: (d) => d.holds },
  { id: "parts", label: "Partitions", align: "right", width: "6rem", text: (d) => (d.partitions > 0 ? String(d.partitions) : "") },
]

// The interface (SATA, NVMe, USB) is not offered: the agent's transport is in
// the storage payload only, and /api/disks does not carry it.

export type ColumnLayout = "desktop" | "narrow"
export type ColumnPrefs = { desktop: ColumnId[]; narrow: ColumnId[] }

// The desktop default before the "% used" and "Free" columns existed. A saved
// choice equal to it is the owner never having changed the columns, so it
// moves to the new default; any other saved list is left alone.
const OLD_DESKTOP_DEFAULT: ColumnId[] = ["drive", "model", "serial", "size", "health", "temp"]

export const DEFAULT_COLUMNS: ColumnPrefs = {
  desktop: ["drive", "model", "serial", "size", "used", "free", "health", "temp"],
  narrow: ["drive", "health", "temp"],
}

const COLUMN_IDS = new Set<string>(PHYSICAL_COLUMNS.map((c) => c.id))

export function isColumnId(v: unknown): v is ColumnId {
  return typeof v === "string" && COLUMN_IDS.has(v)
}

// Reads a saved choice: unknown ids and repeats are dropped, a layout with
// nothing left (or missing) gets its default.
export function readColumnPrefs(raw: unknown): ColumnPrefs {
  const o = (raw && typeof raw === "object" ? raw : {}) as Record<string, unknown>
  const one = (v: unknown, def: ColumnId[]): ColumnId[] => {
    if (!Array.isArray(v)) return [...def]
    const ids = v.filter(isColumnId).filter((id, i, a) => a.indexOf(id) === i)
    return ids.length > 0 ? ids : [...def]
  }
  let desktop = one(o.desktop, DEFAULT_COLUMNS.desktop)
  if (desktop.length === OLD_DESKTOP_DEFAULT.length && desktop.every((id, i) => id === OLD_DESKTOP_DEFAULT[i])) desktop = [...DEFAULT_COLUMNS.desktop]
  return { desktop, narrow: one(o.narrow, DEFAULT_COLUMNS.narrow) }
}

export function columnsOf(ids: ColumnId[]): PhysicalColumn[] {
  return ids.map((id) => PHYSICAL_COLUMNS.find((c) => c.id === id)).filter((c): c is PhysicalColumn => !!c)
}

// Every column for the chooser: the chosen ones in their order, then the rest
// in catalogue order.
export function chooserOrder(ids: ColumnId[]): { id: ColumnId; on: boolean }[] {
  return [
    ...ids.map((id) => ({ id, on: true })),
    ...PHYSICAL_COLUMNS.filter((c) => !ids.includes(c.id)).map((c) => ({ id: c.id, on: false })),
  ]
}

// Turns a column on (at the end) or off. The last column cannot be turned off.
export function toggleColumn(ids: ColumnId[], id: ColumnId, on: boolean): ColumnId[] {
  if (on) return ids.includes(id) ? ids : [...ids, id]
  return ids.length <= 1 ? ids : ids.filter((x) => x !== id)
}

// Moves the chosen column at index from to index to (drag, or the up and down
// buttons).
export function moveColumn(ids: ColumnId[], from: number, to: number): ColumnId[] {
  if (from === to || from < 0 || to < 0 || from >= ids.length || to >= ids.length) return ids
  const out = [...ids]
  const [x] = out.splice(from, 1)
  out.splice(to, 0, x)
  return out
}

export const COLUMN_PREF_KEY = "storage.physical.columns"
