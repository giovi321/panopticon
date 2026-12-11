// Types and helpers for the containers on the Status screen, after
// docs/API.md "GET /api/containers".

export type ContainerState = "up" | "down" | "stale" | "unknown" | "off"

export type Container = {
  id: string
  name: string
  state: ContainerState
  docker: string
  health: "healthy" | "unhealthy" | ""
  restarting: boolean
  image: string
  update: boolean | null
  restartCount: number | null
  exitCode: number | null
  restartPolicy?: string
  started?: string
  detail: string
  goneSince?: string
  issues: number
  foldedInto: number | null
}

export type Stack = {
  id: string
  name: string
  state: ContainerState
  stack: "up" | "degraded" | "down" | "stopped" | ""
  total: number
  running: number
  unhealthy: number
  detail: string
  goneSince?: string
  issues: number
  foldedInto: number | null
  containers: Container[]
}

export type ContainerHost = {
  id: string
  name: string
  state: ContainerState
  stacks: Stack[]
  containers: Container[]
}

export type ContainersData = { hosts: ContainerHost[] }

// The host table's Containers column (GET /api/hosts).
export type ContainerCounts = { total: number; running: number; unhealthy: number; restarting: number; updates: number }

// A group on the Status screen: a compose stack, or the containers of a host
// without a compose project.
export type Group = {
  key: string
  stack: Stack | null
  host: ContainerHost
  containers: Container[]
  trouble: number
}

// shown is the lozenge a container row shows: warning for restarting or
// unhealthy, otherwise its state.
export function shown(c: Container): ContainerState | "warning" {
  if (c.state !== "up") return c.state
  return c.restarting || c.health === "unhealthy" ? "warning" : "up"
}

// inTrouble: the container needs a look: down, stale, restarting,
// unhealthy, or with open issues. Stopped one-shot jobs and gone
// containers do not count.
export function inTrouble(c: Container): boolean {
  return c.issues > 0 || c.state === "down" || c.state === "stale" || shown(c) === "warning"
}

const ATTN: Record<ContainerState | "warning", number> = { down: 0, stale: 1, warning: 2, unknown: 3, off: 3, up: 4 }

export function byAttention(a: Container, b: Container): number {
  const r = ATTN[shown(a)] - ATTN[shown(b)]
  return r !== 0 ? r : a.name.localeCompare(b.name)
}

// groups lists the stacks and loose containers of every host, the groups
// with trouble first, then by host and name.
export function groups(data: ContainersData | null): Group[] {
  const out: Group[] = []
  for (const h of data?.hosts ?? []) {
    for (const s of h.stacks) {
      const cs = [...s.containers].sort(byAttention)
      out.push({ key: s.id, stack: s, host: h, containers: cs, trouble: cs.filter(inTrouble).length + (s.issues > 0 || s.state === "down" ? 1 : 0) })
    }
    if (h.containers.length) {
      const cs = [...h.containers].sort(byAttention)
      out.push({ key: `${h.id}/loose`, stack: null, host: h, containers: cs, trouble: cs.filter(inTrouble).length })
    }
  }
  return out.sort((a, b) => {
    if ((a.trouble > 0) !== (b.trouble > 0)) return a.trouble > 0 ? -1 : 1
    const h = a.host.name.localeCompare(b.host.name)
    if (h !== 0) return h
    if (!a.stack !== !b.stack) return a.stack ? -1 : 1
    return (a.stack?.name ?? "").localeCompare(b.stack?.name ?? "")
  })
}

// summary is the head line of a group: "4 containers, all running",
// "3 of 4 running, 1 restarting", "1 stopped", or "state unknown, host
// down" when the host stopped reporting.
export function summary(g: Group): string {
  const n = g.containers.length
  const word = n === 1 ? "container" : "containers"
  if (g.host.state !== "up" && g.containers.every((c) => c.state === "unknown"))
    return g.host.state === "unknown" ? `${n} ${word}, state unknown` : `${n} ${word}, state unknown, host ${g.host.state}`
  const live = g.containers.filter((c) => !c.goneSince)
  const running = live.filter((c) => c.docker === "running").length
  const restarting = live.filter((c) => c.restarting).length
  const unhealthy = live.filter((c) => c.health === "unhealthy").length
  const down = live.filter((c) => c.state === "down").length
  const stopped = live.filter((c) => c.state === "unknown" && c.docker !== "running" && !c.restarting).length
  if (running === n && !restarting && !unhealthy) return n === 1 ? "1 container, running" : `${n} ${word}, all running`
  if (!restarting && !unhealthy && !down) {
    const parts = []
    if (running) parts.push(`${running} running`)
    if (stopped) parts.push(`${stopped} stopped`)
    if (n - running - stopped > 0) parts.push(`${n - running - stopped} gone`)
    return parts.join(", ")
  }
  const parts = [`${running} of ${n} running`]
  if (down) parts.push(`${down} down`)
  if (restarting) parts.push(`${restarting} restarting`)
  if (unhealthy) parts.push(`${unhealthy} unhealthy`)
  return parts.join(", ")
}

// upFor writes the time since a start as a trail sign: "40 s", "12 min",
// "3 h", "11 d". Empty without a start.
export function upFor(started: string | undefined, now: number): string {
  if (!started) return ""
  const t = new Date(started).getTime()
  if (Number.isNaN(t)) return ""
  const secs = Math.max(0, Math.round((now - t) / 1000))
  if (secs < 60) return `${secs} s`
  const mins = Math.round(secs / 60)
  if (mins < 60) return `${mins} min`
  const hours = Math.floor(mins / 60)
  if (hours < 48) return `${hours} h`
  return `${Math.round(hours / 24)} d`
}

// countsTrouble: the host column's mark: restarting and unhealthy add up.
export function countsTrouble(c: ContainerCounts): number {
  return c.restarting + c.unhealthy
}
