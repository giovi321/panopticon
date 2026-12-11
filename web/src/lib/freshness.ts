// How fresh the figures on screen are, from the browser's side: the event
// stream to Panopticon and the last successful fetch. The header shows it as
// "Updated 3 s ago", "Reconnecting", or after OFFLINE_AFTER_MS without the
// stream "Offline for 2 min" with a strip and a retry button.

import { span } from "@/lib/issues"

export const OFFLINE_AFTER_MS = 30_000

export type FreshState = "connecting" | "live" | "reconnecting" | "offline"

export type Freshness = {
  state: FreshState
  // Seconds since the last stream message or successful fetch; null before
  // the first one.
  ageSecs: number | null
  // Seconds since the stream went down; 0 while it is up.
  downSecs: number
  // Time of the last stream message or successful fetch, ms since epoch.
  lastUpdate: number | null
}

// LiveMonitor holds the stream state. useLive feeds it (opened, message,
// dropped) and useJSON reports successful fetches; the header watches it.
export class LiveMonitor {
  private connected = false
  private everConnected = false
  private lastUpdate: number | null = null
  private downSince: number
  private retryFn: (() => void) | null = null

  constructor(private now: () => number = () => Date.now()) {
    this.downSince = now()
  }

  opened() {
    this.connected = true
    this.everConnected = true
    this.lastUpdate = this.now()
  }

  message() {
    this.lastUpdate = this.now()
  }

  fetched() {
    this.lastUpdate = this.now()
  }

  dropped() {
    if (this.connected) this.downSince = this.now()
    this.connected = false
  }

  // onRetry registers how to reconnect now; useLive sets it.
  onRetry(fn: (() => void) | null) {
    this.retryFn = fn
  }

  retry() {
    this.retryFn?.()
  }

  snapshot(): Freshness {
    const t = this.now()
    const ageSecs = this.lastUpdate === null ? null : Math.max(0, Math.floor((t - this.lastUpdate) / 1000))
    if (this.connected) return { state: "live", ageSecs, downSecs: 0, lastUpdate: this.lastUpdate }
    const downMs = Math.max(0, t - this.downSince)
    const state: FreshState = downMs >= OFFLINE_AFTER_MS ? "offline" : this.everConnected ? "reconnecting" : "connecting"
    return { state, ageSecs, downSecs: Math.floor(downMs / 1000), lastUpdate: this.lastUpdate }
  }

  // watch calls fn with a snapshot now and every second until the returned
  // function is called; the header re-renders from it.
  watch(fn: (f: Freshness) => void): () => void {
    fn(this.snapshot())
    const id = setInterval(() => fn(this.snapshot()), 1000)
    return () => clearInterval(id)
  }
}

// ageText is a short age: "3 s" under a minute, then trail time ("2 min",
// "1 h 5 min").
export function ageText(secs: number): string {
  return secs < 60 ? `${secs} s` : span(secs)
}

// freshLabel is the words of the header readout, long (desk) and short
// (phone).
export function freshLabel(f: Freshness): { long: string; short: string } {
  switch (f.state) {
    case "live":
      return f.ageSecs === null ? { long: "Connected", short: "Live" } : { long: `Updated ${ageText(f.ageSecs)} ago`, short: ageText(f.ageSecs) }
    case "connecting":
      return { long: "Connecting", short: "Connecting" }
    case "reconnecting":
      return { long: "Reconnecting", short: "Reconnecting" }
    case "offline":
      return { long: `Offline for ${ageText(f.downSecs)}`, short: "Offline" }
  }
}
