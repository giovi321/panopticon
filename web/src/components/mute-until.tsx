import { useEffect, useId, useLayoutEffect, useRef, useState } from "react"
import { createPortal } from "react-dom"
import { Bell, BellOff } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Field, Input } from "@/components/ui/input"
import { QUICK, type Quick, activeUntil, checkCustom, pickerMin, untilText } from "@/lib/mute"
import { cn } from "@/lib/utils"

// MuteUntil is the one "Mute until..." control: a button that opens a popover
// with quick durations, a date and time for an exact moment, and, while muted,
// the end and an Unmute action. An issue's mute is its snooze; a rule's mute
// holds its paging. The caller does the request; the popover closes when the
// request succeeds and shows the caller's error when it does not.
const DEFAULT_WORDS = { button: "Mute until...", heading: "Mute until...", active: "Muted until", end: "Unmute", submit: "Mute" }
export type MuteWords = typeof DEFAULT_WORDS

export function MuteUntil({
  until,
  subject,
  onMute,
  onUnmute,
  busy = false,
  error,
  size = "sm",
  className,
  iconOnly = false,
  quick = QUICK,
  words = DEFAULT_WORDS,
  note,
  opened,
  onOpenedChange,
  returnFocus,
}: {
  // until is the end of the current mute (RFC 3339), or empty.
  until?: string | null
  // subject names what is muted, for the screen reader: "rule Disk usage".
  subject: string
  onMute: (until: Date, note: string) => Promise<boolean | void> | boolean | void
  onUnmute: () => Promise<boolean | void> | boolean | void
  busy?: boolean
  error?: string | null
  size?: "sm" | "default"
  className?: string
  iconOnly?: boolean
  // quick replaces the quick duration buttons.
  quick?: Quick[]
  // words replaces the texts that say "mute".
  words?: MuteWords
  // note adds a text field above the quick buttons; its value goes to onMute.
  note?: { label: string; initial?: string; max: number }
  // opened and onOpenedChange let another control open the popover.
  opened?: boolean
  onOpenedChange?: (open: boolean) => void
  // returnFocus takes the focus on closing while the button is not shown.
  returnFocus?: React.RefObject<HTMLElement | null>
}) {
  const [own, setOwn] = useState(false)
  const open = opened ?? own
  const setOpen = (v: boolean) => (onOpenedChange ?? setOwn)(v)
  const [custom, setCustom] = useState("")
  const [customErr, setCustomErr] = useState<string | undefined>()
  const [noteText, setNoteText] = useState(note?.initial ?? "")
  const [noteErr, setNoteErr] = useState<string | undefined>()
  const btn = useRef<HTMLButtonElement>(null)
  const ids = useId()
  const now = new Date()
  const end = activeUntil(until, now)

  const close = (refocus: boolean) => {
    setOpen(false)
    setCustomErr(undefined)
    setNoteErr(undefined)
    setNoteText(note?.initial ?? "")
    if (refocus) (btn.current?.offsetParent ? btn.current : (returnFocus?.current ?? btn.current))?.focus()
  }
  const run = async (f: () => Promise<boolean | void> | boolean | void) => {
    const ok = await f()
    if (ok !== false) close(true)
  }
  // mute runs onMute with the trimmed note; a too long note stops it.
  const mute = (at: Date) => {
    const text = noteText.trim()
    if (note && text.length > note.max) {
      setNoteErr(`At most ${note.max} characters`)
      return
    }
    setNoteErr(undefined)
    return run(() => onMute(at, text))
  }

  return (
    <>
      <Button
        ref={btn}
        type="button"
        variant="outline"
        size={iconOnly ? "icon" : size}
        className={cn(iconOnly && "size-8", className)}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label={end ? `${words.active} ${untilText(end, now)}, ${subject}. Change or ${words.end.toLowerCase()}` : words === DEFAULT_WORDS ? `Mute ${subject} until...` : `${words.button} ${subject}`}
        title={end ? `${words.active} ${untilText(end, now)}` : words.button}
        onClick={() => setOpen(!open)}
      >
        {end ? <BellOff aria-hidden /> : <Bell aria-hidden />}
        {!iconOnly && (end ? <span className="tabular">{words.active} {untilText(end, now)}</span> : words.button)}
      </Button>
      {open && (
        <Popover anchor={btn} onClose={close} label={words.heading}>
          <div className="border-b border-rule px-3 py-2.5">
            <h3 id={`${ids}-h`} className="text-[0.9375rem] font-bold">
              {words.heading}
            </h3>
            <p className="mt-0.5 break-words text-[0.8125rem] text-ink-2">{subject}</p>
          </div>

          {end && (
            <div className="flex items-center gap-2 border-b border-rule px-3 py-2.5">
              <p role="status" className="min-w-0 flex-1 text-[0.8125rem]">
                {words.active} <span className="tabular font-mono font-semibold">{untilText(end, now)}</span>
              </p>
              <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => run(onUnmute)}>
                {words.end}
              </Button>
            </div>
          )}

          {note && (
            <div className="border-b border-rule px-3 py-2.5">
              <Field id={`${ids}-note`} label={note.label} error={noteErr}>
                {(a) => (
                  <Input
                    {...a}
                    type="text"
                    mono={false}
                    value={noteText}
                    onChange={(e) => {
                      setNoteText(e.target.value)
                      setNoteErr(undefined)
                    }}
                    onKeyDown={(e) => {
                      // Enter must not submit a form around the picker.
                      if (e.key === "Enter") e.preventDefault()
                    }}
                  />
                )}
              </Field>
            </div>
          )}

          <fieldset className="min-w-0 px-3 pt-2.5 pb-3">
            <legend className="mb-1.5 text-[0.75rem] font-semibold text-ink-2">{end ? "Change to" : "For"}</legend>
            <div className="grid grid-cols-3 gap-1.5">
              {quick.map((q) => (
                <Button
                  key={q.id}
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={busy}
                  className={cn("px-2", q.id === "tomorrow" && "col-span-3")}
                  onClick={() => mute(q.until(new Date()))}
                >
                  {q.label}
                </Button>
              ))}
            </div>
          </fieldset>

          <form
            noValidate
            className="flex flex-wrap items-end gap-2 border-t border-rule px-3 py-3"
            onSubmit={(e) => {
              e.preventDefault()
              e.stopPropagation()
              const r = checkCustom(custom, new Date())
              if ("error" in r) return setCustomErr(r.error)
              setCustomErr(undefined)
              mute(r.at)
            }}
          >
            <Field id={`${ids}-at`} label="Or until an exact time" error={customErr} className="min-w-0 flex-1 basis-44">
              {(a) => (
                <Input
                  {...a}
                  type="datetime-local"
                  value={custom}
                  min={pickerMin(new Date())}
                  onChange={(e) => {
                    setCustom(e.target.value)
                    setCustomErr(undefined)
                  }}
                />
              )}
            </Field>
            <Button type="submit" size="sm" disabled={busy} className={cn(customErr ? "mb-6" : "mb-px")}>
              {words.submit}
            </Button>
          </form>
          {error && (
            <p role="alert" className="border-t border-rule px-3 py-2.5 text-[0.8125rem] font-semibold text-blaze">
              {error}
            </p>
          )}
          <p className="border-t border-rule px-3 py-2 text-[0.75rem] text-ink-3">Times are in your browser's time zone.</p>
        </Popover>
      )}
    </>
  )
}

// Popover: under its button on a wide screen, a bottom sheet on a phone. It is
// drawn in the document body so a table or a clipped column cannot cut it off.
function Popover({
  anchor,
  onClose,
  label,
  children,
}: {
  label: string
  anchor: React.RefObject<HTMLButtonElement | null>
  onClose: (refocus: boolean) => void
  children: React.ReactNode
}) {
  const box = useRef<HTMLDivElement>(null)
  const [pos, setPos] = useState<{ top: number; left: number } | null>(null)

  useLayoutEffect(() => {
    const place = () => {
      const a = anchor.current?.getBoundingClientRect()
      const b = box.current
      if (!a || !b) return
      const w = b.offsetWidth
      const left = Math.max(8, Math.min(a.left, window.innerWidth - w - 8))
      let top = a.bottom + 6
      if (top + b.offsetHeight > window.innerHeight - 8) top = Math.max(8, a.top - b.offsetHeight - 6)
      setPos({ top, left })
    }
    place()
    window.addEventListener("resize", place)
    window.addEventListener("scroll", place, true)
    return () => {
      window.removeEventListener("resize", place)
      window.removeEventListener("scroll", place, true)
    }
  }, [anchor])

  // Focus waits for the position: a hidden box cannot take it. Once, so that a
  // render while open leaves the focus in its field.
  const placed = pos !== null
  useEffect(() => {
    if (placed) box.current?.focus()
  }, [placed])

  useEffect(() => {
    const down = (e: PointerEvent) => {
      const t = e.target as Node
      if (box.current?.contains(t) || anchor.current?.contains(t)) return
      onClose(false)
    }
    document.addEventListener("pointerdown", down)
    return () => document.removeEventListener("pointerdown", down)
  }, [onClose, anchor])

  return createPortal(
    <>
      <div aria-hidden className="fixed inset-0 z-30 bg-ink/20 sm:hidden" />
      <div
        ref={box}
        role="dialog"
        aria-label={label}
        tabIndex={-1}
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            e.stopPropagation()
            onClose(true)
          }
        }}
        style={pos ? { top: pos.top, left: pos.left } : { visibility: "hidden", top: 0, left: 0 }}
        className={cn(
          "z-40 border-rule-strong bg-surface text-ink outline-none",
          "fixed inset-x-0 bottom-0 max-h-[80dvh] overflow-y-auto border-t max-sm:!top-auto max-sm:!left-0",
          "sm:w-[22rem] sm:max-h-[calc(100dvh-1rem)] sm:overflow-y-auto sm:rounded-sm sm:border sm:inset-x-auto sm:bottom-auto",
        )}
      >
        {children}
      </div>
    </>,
    document.body,
  )
}
