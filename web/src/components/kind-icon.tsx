import { Box, Boxes, Cog, Cpu, Layers, Mountain, Network, Server } from "lucide-react"
import type { Kind } from "@/lib/map"

// The map's icon for a node kind, shared with the picker.
export const KIND_ICON: Record<Kind, typeof Server> = {
  site: Mountain,
  host: Server,
  vm: Layers,
  lxc: Box,
  container: Box,
  stack: Boxes,
  service: Cog,
  device: Cpu,
  network: Network,
}

export function KindIcon({ kind, className }: { kind: string; className?: string }) {
  const I = KIND_ICON[kind as Kind] ?? Server
  return <I className={className} strokeWidth={1.75} aria-hidden />
}
