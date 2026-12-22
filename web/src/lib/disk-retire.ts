// "Disk removed": an admin marks a disk taken out of its host, optionally
// with the disk that replaced it (POST /api/disks/{component}/retire). The
// server retires the disk's items at once, resolves its issues with a note
// and keeps the retirement (GET /api/disks/retired).

import { call } from "@/lib/ai"
import { deviceOf, diskLabel, type Disk } from "@/lib/disks"
import { bytes } from "@/lib/storage"

export { deviceOf, diskLabel }

// A disk this one replaced, as /api/disks gives it.
export type ReplacedDisk = { component: string; serial: string; device: string; retiredAt: string }

// One row of GET /api/disks/retired.
export type RetiredDisk = {
  id: number
  node: string
  component: string
  serial: string
  device: string
  model?: string
  retiredAt: string
  retiredBy: string
  replacedBy?: string
  replacedBySerial?: string
  replacedByDevice?: string
  note?: string
  returnedAt?: string
  label: string
}

export type RetireChoice = { id: string; text: string }

// replacementChoices are the host's other disks, for the "Replaced by"
// picker: serial first, then model and size.
export function replacementChoices(disks: Disk[], host: string, component: string): RetireChoice[] {
  return disks
    .filter((d) => d.host === host && d.id !== component)
    .map((d) => ({
      id: d.id,
      text: [d.label || diskLabel(d.serial, deviceOf(d.name)), d.model, bytes(d.capacityBytes ?? undefined)].filter(Boolean).join(" · "),
    }))
}

// dateOf writes the day of a time: 2026-12-20.
export function dateOf(iso: string | undefined): string {
  if (!iso) return ""
  const t = new Date(iso)
  if (Number.isNaN(t.getTime())) return ""
  return t.toISOString().slice(0, 10)
}

// replacesText is the line on a disk that replaced another.
export function replacesText(r: ReplacedDisk): string {
  const when = dateOf(r.retiredAt)
  return `Replaces ${r.serial || r.component}${when ? ` (retired ${when})` : ""}`
}

// replacedByText is the line on a retired disk; empty when none was named.
export function replacedByText(r: Pick<RetiredDisk, "replacedBy" | "replacedBySerial" | "replacedByDevice">): string {
  if (!r.replacedBy) return ""
  return `Replaced by ${diskLabel(r.replacedBySerial || r.replacedBy, r.replacedByDevice)}`
}

// retireConfirmText says what "Disk removed" does, before it is done. A disk
// that is not silent still reports, so the action would be undone at once.
export function retireConfirmText(label: string, replacement?: RetireChoice, silent = true): string {
  const by = replacement ? `, replaced by ${replacement.text.split(" · ")[0]}` : ""
  const still = silent ? "" : " This disk still reports: its next report undoes this and brings it back."
  return `Mark ${label} removed${by}? Its items leave Panopticon now and its open issues resolve with a note. If it reports again it comes back as a new disk.${still}`
}

export type RetireAnswer = { ok: true } | { ok: false; message: string }

// retireDisk sends the action for the disk of a host; the host tells two
// hosts reporting the same serial apart. Empty fields are left out.
export async function retireDisk(f: typeof fetch, host: string, component: string, replacedBy: string, note: string): Promise<RetireAnswer> {
  const body: Record<string, string> = {}
  if (host) body.host = host
  if (replacedBy) body.replacedBy = replacedBy
  if (note.trim()) body.note = note.trim()
  const r = await call(f, "POST", `/api/disks/${encodeURIComponent(component)}/retire`, body)
  return r.ok ? { ok: true } : { ok: false, message: r.message }
}
