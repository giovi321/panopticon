// Options for the settings pickers, and the search over them.

export type PickOption = { value: string; label: string; meta?: string; note?: string; disabled?: boolean }

// filterOptions keeps the options whose label, value or meta holds every word
// of the query; "berlin" finds Europe/Berlin, "+1" the zones one hour ahead.
export function filterOptions(options: PickOption[], query: string): PickOption[] {
  const ws = query.toLowerCase().replace(/_/g, " ").split(/\s+/).filter(Boolean)
  if (ws.length === 0) return options
  return options.filter((o) => {
    const t = `${o.label} ${o.value} ${o.meta ?? ""}`.toLowerCase().replace(/_/g, " ")
    return ws.every((w) => t.includes(w))
  })
}

// utcOffset is a zone's offset now, as "UTC+1", "UTC-3:30" or "UTC".
export function utcOffset(zone: string, at = new Date()): string {
  try {
    const part = new Intl.DateTimeFormat("en-GB", { timeZone: zone, timeZoneName: "shortOffset" })
      .formatToParts(at)
      .find((x) => x.type === "timeZoneName")?.value
    if (!part) return ""
    const u = part.replace("GMT", "UTC")
    return u === "UTC+0" || u === "UTC-0" ? "UTC" : u
  } catch {
    return ""
  }
}

// timeZoneOptions is every IANA zone the browser knows, with its offset now.
// A current value the browser does not list stays pickable.
export function timeZoneOptions(current: string, at = new Date()): PickOption[] {
  const intl = Intl as unknown as { supportedValuesOf?: (k: string) => string[] }
  const zones = intl.supportedValuesOf ? intl.supportedValuesOf("timeZone") : []
  const all = zones.includes("UTC") ? zones : ["UTC", ...zones]
  if (current && !all.includes(current)) all.unshift(current)
  return all.map((z) => ({ value: z, label: z, meta: utcOffset(z, at) }))
}

// pagingChannelOptions: only telegram and webhook channels page; the others
// are listed, dimmed, with the reason. A listed id no channel has stays, so it
// can be removed.
export function pagingChannelOptions(channels: { id: string; type: string; enabled: boolean }[], current: string[]): PickOption[] {
  const out: PickOption[] = channels.map((c) => {
    const pages = c.type === "telegram" || c.type === "webhook"
    return { value: c.id, label: c.id, meta: c.type, disabled: !pages, note: !pages ? `A ${c.type} channel does not page` : !c.enabled ? "Off" : undefined }
  })
  for (const id of current) if (!channels.some((c) => c.id === id)) out.push({ value: id, label: id, note: "No channel has this id" })
  return out
}
