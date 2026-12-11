import type { ContainerCounts } from "@/lib/containers"
import type { Tower } from "@/lib/stacklight"

export type HostState = "up" | "down" | "stale" | "unknown" | "warning" | "off"

export type Host = {
  id?: string
  name: string
  state: HostState
  parent?: string
  cpu: number | null
  mem: number | null
  disk: number | null
  tempC: number | null
  items?: number
  lastSeen?: string
  // light is the host's stack light, sent when host rows show the tower.
  light?: Tower
  // containers sums the host's Docker items; absent without Docker.
  containers?: ContainerCounts
}

// Order of attention: what is broken first, healthy last.
export const RANK: Record<HostState, number> = { down: 0, stale: 1, warning: 1, unknown: 2, off: 3, up: 4 }

export const STATE_WORD: Record<HostState, string> = {
  up: "up",
  down: "down",
  stale: "stale",
  warning: "warning",
  unknown: "unknown",
  off: "off",
}
