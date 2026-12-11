import { cn } from "@/lib/utils"

// The Panopticon mark: the trail lozenge drawn as an eye with a square pupil, three
// rays leaving its upper edges. This is the small-size cut from assets/logo (heavier
// strokes, wider gaps), cropped tight; it takes the current text colour. Masters:
// assets/logo.
const MARK =
  "M3.14 66.92 L60.44 33.84 L117.73 66.92 L60.44 100 Z " +
  "M29.4 66.92 L60.44 84.84 L91.47 66.92 L60.44 49 Z " +
  "M51.49 66.92 L60.44 57.97 L69.39 66.92 L60.44 75.87 Z M68.2 21.49 L68.2 0 L52.68 0 L52.68 21.49 Z " +
  "M26.37 38.29 L7.76 27.55 L0 40.99 L18.61 51.73 Z " +
  "M102.27 51.73 L120.88 40.99 L113.12 27.55 L94.51 38.29 Z"

export function PanopticonMark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 120.88 100" className={cn("shrink-0", className)} aria-hidden focusable="false">
      <path fill="currentColor" fillRule="evenodd" d={MARK} />
    </svg>
  )
}
