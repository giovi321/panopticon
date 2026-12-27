import { beatTitle, type Beat, type BeatState } from "@/lib/checks"
import { cn } from "@/lib/utils"

// The fill of one bar. State is carried by shape as well as colour: unknown is
// a short stub, paused an outline, maintenance a dot over the bar.
const BAR: Record<BeatState, string> = {
  up: "h-4 bg-up",
  down: "h-4 bg-blaze",
  unknown: "h-1.5 bg-ink-3",
  paused: "h-4 border border-ink-3",
  maint: "h-2.5 bg-ink-3",
}

// BeatStrip draws the newest max results, one bar each, the newest on the
// right. beats come oldest first.
export function BeatStrip({ beats, max }: { beats: Beat[]; max: number }) {
  const shown = beats.slice(-max)
  const n = (s: BeatState) => shown.filter((b) => b.s === s).length
  return (
    <span role="img" aria-label={`Last ${shown.length} results: ${n("up")} up, ${n("down")} down`} className="flex h-4 items-end gap-px">
      {shown.map((b, i) => (
        <span key={`${b.t}-${i}`} data-state={b.s} title={beatTitle(b)} className="flex h-4 w-1 shrink-0 flex-col items-center justify-end gap-0.5">
          {b.s === "maint" && <span className="size-1 rounded-full bg-ink" />}
          <span className={cn("block w-full", BAR[b.s])} />
        </span>
      ))}
    </span>
  )
}
