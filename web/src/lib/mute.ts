// Time logic of the "Mute until..." control. Local time is the browser's, as on
// every other screen; the API takes RFC 3339.
import { fromLocalInput, tomorrowAt, toLocalInput } from "@/lib/maintenance"
import { isoTime } from "@/lib/issues"

export type Quick = { id: string; label: string; until: (now: Date) => Date }

const minutes = (n: number) => (now: Date) => new Date(now.getTime() + n * 60e3)

// QUICK are the buttons of the popover. "Tomorrow 08:00" is 08:00 local time
// on the next calendar day, also after midnight, and holds across a clock change.
export const QUICK: Quick[] = [
  { id: "10m", label: "10 min", until: minutes(10) },
  { id: "30m", label: "30 min", until: minutes(30) },
  { id: "1h", label: "1 h", until: minutes(60) },
  { id: "5h", label: "5 h", until: minutes(300) },
  { id: "1d", label: "1 day", until: (now) => new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1, now.getHours(), now.getMinutes(), 0, 0) },
  { id: "1w", label: "1 week", until: (now) => new Date(now.getFullYear(), now.getMonth(), now.getDate() + 7, now.getHours(), now.getMinutes(), 0, 0) },
  { id: "tomorrow", label: "Until tomorrow 08:00", until: (now) => tomorrowAt(now, 8) },
]

// checkCustom reads the picker value. It returns the moment, or the message to show.
export function checkCustom(value: string, now: Date): { at: Date } | { error: string } {
  if (!value.trim()) return { error: "Pick a date and time" }
  const d = fromLocalInput(value)
  if (!d) return { error: "Pick a date and time" }
  if (d.getTime() <= now.getTime()) return { error: "The time must be in the future" }
  return { at: d }
}

// The smallest value the picker offers: the next whole minute.
export function pickerMin(now: Date): string {
  return toLocalInput(new Date(now.getTime() + 60e3))
}

// activeUntil is the mute end when it lies in the future, else null.
export function activeUntil(iso: string | null | undefined, now: Date): Date | null {
  if (!iso) return null
  const d = isoTime(iso)
  return d && d.getTime() > now.getTime() ? d : null
}

const DAY_TIME = new Intl.DateTimeFormat(undefined, { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" })
const TIME = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" })

// untilText: "14:30" on the same day, "Wed 9 Dec, 08:00" otherwise.
export function untilText(d: Date, now: Date): string {
  return d.toDateString() === now.toDateString() ? TIME.format(d) : DAY_TIME.format(d)
}
