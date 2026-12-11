import { span } from "@/lib/issues"

// About is GET /api/about: the build and storage of this server.
export type About = {
  version: string
  commit: string
  buildDate: string
  mode: "live" | "demo"
  startedAt?: string
  uptimeSeconds: number
  databaseBytes?: number
  walBytes?: number
  databaseError?: string
  snapshots: boolean
  lastSnapshotAt?: string
  lastSnapshotError?: string
  nextSnapshotAt?: string
}

// versionLabel is the build's version as the menu shows it: the release
// ("v0.1.0"), a build after a release with the commits since it and the
// commit ("v0.1.0+3 · sha-1a2b3c4", from git describe "v0.1.0-3-g1a2b3c4"),
// or anything else as it is ("sha-4e3a13d", "dev").
export function versionLabel(v: string): string {
  const m = /^(v\d+\.\d+\.\d+)-(\d+)-g([0-9a-f]{7,})$/.exec(v)
  return m ? `${m[1]}+${m[2]} · sha-${m[3].slice(0, 7)}` : v
}

export const REPO_URL = "https://github.com/giovi321/panopticon"

// isFullSHA is true for a 40-character hex commit, the only kind that links.
export function isFullSHA(c: string) {
  return /^[0-9a-f]{40}$/.test(c)
}

// commitURL is the commit on GitHub, or null when the commit is not known.
export function commitURL(c: string): string | null {
  return isFullSHA(c) ? `${REPO_URL}/commit/${c}` : null
}

// bytes is a size in binary units with one decimal: "48.2 MiB".
export function bytes(n: number): string {
  const units = ["B", "KiB", "MiB", "GiB", "TiB"]
  let v = n
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return i === 0 ? `${n} B` : `${v.toFixed(1)} ${units[i]}`
}

// uptime is the running time: seconds under a minute, then trail style.
export function uptime(secs: number): string {
  const s = Math.max(0, Math.floor(secs))
  return s < 60 ? `${s} s` : span(s)
}

const DATE_TIME = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit" })
const DAY_TIME = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" })

// when is an RFC3339 time as a local date and time, or null when the value
// is not a time ("unknown").
export function when(iso: string | undefined, withYear = true): string | null {
  if (!iso) return null
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return null
  return (withYear ? DATE_TIME : DAY_TIME).format(d)
}
