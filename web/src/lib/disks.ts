// GET /api/disks: one row per physical disk, worst health score first. The
// score and its reasons are computed on the server (internal/disks).

export type DiskReason = { label: string; points: number }

export type DiskSelfTest = {
  status: string
  type?: string
  ageHours: number | null
  powerOnHours: number | null
}

// One thing a disk holds: the array or pool it is part of, the encryption and
// LVM layers above it, and the mounts at the top (see disks.Chain).
export type ChainUsage = {
  mount?: string
  usedPct: number
  totalBytes?: number
  freeBytes?: number
}

export type DiskChain = {
  array?: string
  level?: string
  component?: string
  layers?: string[]
  mounts: string[]
  // The chain's one usage figure: the pool's capacity for a pool, else its
  // largest mounted filesystem. Absent when nothing has a figure.
  usage?: ChainUsage
  mountUsage?: ChainUsage[]
  stateLevel?: "ok" | "warning" | "critical"
  passed?: string
}

// A virtual disk (QEMU, virtio, VMware, cloud disks seen from inside a
// guest) as GET /api/disks lists it: identity and size only, with no score,
// temperature, verdict or test. The classifier is IsVirtualDisk in
// internal/disks/virtual.go; isVirtualModel in lib/storage.ts is its twin.
export type VirtualDisk = {
  id: string
  host: string
  hostName: string
  hostState: string
  name: string
  model: string
  serial: string
  ssd: boolean
  capacityBytes: number | null
  holds?: string
  chains?: DiskChain[]
  seen?: string
  label?: string
  silent?: boolean
  virtual: true
}

// A row of GET /api/disks: a physical disk or a virtual one.
export type AnyDisk = Disk | VirtualDisk

export const physicalDisks = (list: AnyDisk[]): Disk[] => list.filter((d): d is Disk => !d.virtual)
export const virtualDisks = (list: AnyDisk[]): VirtualDisk[] => list.filter((d): d is VirtualDisk => d.virtual === true)

export type Disk = {
  // Absent on a physical disk.
  virtual?: false
  id: string
  host: string
  hostName: string
  hostState: string
  name: string
  model: string
  serial: string
  rotation: string
  ssd: boolean
  score: number
  reasons: DiskReason[]
  failed: boolean | null
  temperature: number | null
  powerOnHours: number | null
  wearPercent: number | null
  spare: number | null
  capacityBytes: number | null
  holds?: string
  chains?: DiskChain[]
  selfTest: DiskSelfTest | null
  seen?: string
  scoreItem: string
  // The latest SMART review's verdict word, from the agent's scheduled tests
  // (internal/smartreview); absent for a disk never reviewed.
  verdict?: string
  verdict_at?: string
  last_test?: { type?: string; result?: string; at?: string }
  // The host's agent can run self-tests (agent 1.7.0 with smart_tests on).
  smartTests?: boolean
  // The disk named serial first, "SER0001 (sda)", or "SER0001 (was sda)"
  // while it is silent (the host reports, this disk does not).
  label?: string
  silent?: boolean
  // The retired disks this one replaced, newest first.
  replaces?: { component: string; serial: string; device: string; retiredAt: string }[]
}

// The levels of the "Disk health low" rule: warning below 60, critical
// below 30.
export const WARN_BELOW = 60
export const CRIT_BELOW = 30

export type ScoreLevel = "ok" | "warning" | "critical"

// The storage screen, its flat disk list and the storage card use this one map: warning is ochre, critical bold blaze.
export const STORAGE_SCORE_TEXT: Record<ScoreLevel, string> = { ok: "", warning: "text-ochre", critical: "font-bold text-blaze" }
export const LEVEL_TEXT: Record<ScoreLevel, string> = { ok: "text-ink", warning: "font-bold text-ochre", critical: "font-bold text-blaze" }

export function levelOf(score: number): ScoreLevel {
  return score < CRIT_BELOW ? "critical" : score < WARN_BELOW ? "warning" : "ok"
}

// powerOn writes power-on hours as a trail sign: "36 h", "212 d",
// "3 y 40 d". Empty (a dash in the table) without a value.
export function powerOn(hours: number | null | undefined): string {
  if (hours == null || !Number.isFinite(hours) || hours < 0) return ""
  if (hours < 48) return `${Math.round(hours)} h`
  const days = Math.floor(hours / 24)
  if (days < 365) return `${days} d`
  const years = Math.floor(days / 365)
  const rest = days - years * 365
  return rest ? `${years} y ${rest} d` : `${years} y`
}

// testAge writes the age of a self-test in the same units, "now" for a test
// that ran within the hour.
export function testAge(hours: number | null | undefined): string {
  if (hours == null || !Number.isFinite(hours) || hours < 0) return ""
  if (hours < 1) return "now"
  return powerOn(hours)
}

// testWord is the self-test status as the table writes it.
export function testWord(t: DiskSelfTest | null): string {
  if (!t) return ""
  return t.status ? t.status.charAt(0).toUpperCase() + t.status.slice(1) : ""
}

// diskTemp is the temperature that is too warm for the disk's kind: the
// scale of internal/disks, 70 for an SSD, 50 for an HDD.
export function tempLevel(d: Pick<Disk, "temperature" | "ssd">): ScoreLevel {
  if (d.temperature == null) return "ok"
  const [warn, crit] = d.ssd ? [70, 80] : [45, 55]
  return d.temperature >= crit ? "critical" : d.temperature >= warn ? "warning" : "ok"
}

// byHost keeps the disks of one host, or all of them.
export function ofHost(disks: Disk[], host: string): Disk[] {
  return host ? disks.filter((d) => d.host === host) : disks
}

export function reasonText(d: Disk): string {
  return d.reasons.map((r) => (r.points ? `${r.label} (${r.points})` : r.label)).join(", ")
}

// sortDisks puts the disks with a replace now verdict first, before the
// score (worst score first among them); every other disk keeps the order the
// server gave (worst score first).
export function sortDisks(list: Disk[]): Disk[] {
  const now = (d: Disk) => (d.verdict === "replace_now" ? 0 : 1)
  return list
    .map((d, i) => ({ d, i }))
    .sort((a, b) => now(a.d) - now(b.d) || (now(a.d) === 0 ? a.d.score - b.d.score : 0) || a.i - b.i)
    .map((x) => x.d)
}

// diskLabel names a disk serial first, the device in brackets:
// "SER0001 (sda)"; gone gives "SER0001 (was sda)" for a disk removed or
// silent, whose device name may already belong to another disk. Without a
// serial it is the device alone.
export function diskLabel(serial: string | undefined, device: string | undefined, gone = false): string {
  const s = (serial ?? "").trim()
  const d = (device ?? "").trim()
  if (!s) return d
  if (!d || d.toLowerCase() === s.toLowerCase()) return s
  return gone ? `${s} (was ${d})` : `${s} (${d})`
}

// deviceOf is the device in an agent's disk name: "sda" of "Disk sda".
export function deviceOf(name: string | undefined): string {
  return (name ?? "").trim().replace(/^Disk\s+/, "")
}
