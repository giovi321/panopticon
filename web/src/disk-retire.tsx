import { useState } from "react"
import { Button } from "@/components/ui/button"
import { Input, Select } from "@/components/ui/input"
import { ConfirmPanel, useFocusBack } from "@/components/confirm-panel"
import { useJSON } from "@/lib/data"
import { useCanWrite } from "@/lib/role"
import { physicalDisks, type AnyDisk } from "@/lib/disks"
import {
  dateOf,
  replacedByText,
  replacementChoices,
  replacesText,
  retireConfirmText,
  retireDisk,
  type ReplacedDisk,
  type RetireChoice,
  type RetiredDisk,
} from "@/lib/disk-retire"

// The lines on a disk that replaced others: "Replaces SER0001 (retired
// 2026-12-20)".
export function ReplacesNote({ replaces }: { replaces?: ReplacedDisk[] }) {
  if (!replaces || replaces.length === 0) return null
  return (
    <ul className="space-y-0.5 text-[0.8125rem]">
      {replaces.map((r) => (
        <li key={r.component + r.retiredAt}>{replacesText(r)}</li>
      ))}
    </ul>
  )
}

export type RetireViewProps = {
  label: string
  component: string
  choices: RetireChoice[]
  step: "idle" | "form" | "confirm"
  replacedBy: string
  note: string
  busy: boolean
  message: string
  // silent is false for a disk that still reports.
  silent: boolean
  onStart: () => void
  onPick: (id: string) => void
  onNote: (v: string) => void
  onNext: () => void
  onConfirm: () => void
  onCancel: () => void
}

// RetireView is the "Disk removed" action of a drive's block: a button, then
// the "Replaced by" picker and a note, then a confirmation that says what
// happens.
export function RetireView(p: RetireViewProps) {
  const trigger = useFocusBack<HTMLButtonElement>(p.step !== "idle")
  const picked = p.choices.find((c) => c.id === p.replacedBy)
  const id = `retire-${p.component}`
  return (
    <div className="space-y-2">
      {p.step === "idle" && (
        <Button ref={trigger} type="button" size="sm" variant="outline" onClick={p.onStart}>
          Disk removed
        </Button>
      )}
      {p.step === "form" && (
        <div role="group" aria-label={`Disk removed: ${p.label}`} className="space-y-2">
          <div className="flex flex-wrap items-center gap-2">
            <label htmlFor={`${id}-by`} className="text-[0.8125rem]">
              Replaced by
            </label>
            <Select id={`${id}-by`} value={p.replacedBy} onChange={(e) => p.onPick(e.target.value)} className="w-auto max-w-full">
              <option value="">No replacement</option>
              {p.choices.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.text}
                </option>
              ))}
            </Select>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <label htmlFor={`${id}-note`} className="text-[0.8125rem]">
              Note
            </label>
            <Input id={`${id}-note`} mono={false} value={p.note} maxLength={500} onChange={(e) => p.onNote(e.target.value)} placeholder="Optional" className="max-w-[32rem] flex-1 basis-64" />
          </div>
          <div className="flex flex-wrap gap-2">
            <Button type="button" size="sm" onClick={p.onNext}>
              Continue
            </Button>
            <Button type="button" size="sm" variant="ghost" onClick={p.onCancel}>
              Cancel
            </Button>
          </div>
        </div>
      )}
      {p.step === "confirm" && (
        <ConfirmPanel label={`Confirm disk removed: ${p.label}`} confirm={`Mark ${p.label} removed`} onConfirm={p.onConfirm} onCancel={p.onCancel} disabled={p.busy}>
          <p className="max-w-[65ch] text-[0.8125rem]">{retireConfirmText(p.label, picked, p.silent)}</p>
        </ConfirmPanel>
      )}
      {p.message && (
        <p role="status" className="text-[0.8125rem] text-ink-2">
          {p.message}
        </p>
      )}
    </div>
  )
}

// DiskLifecycle is the part of a drive's block about its place in the host:
// the disks it replaced, and for an admin the "Disk removed" action.
export function DiskLifecycle({ node, component, tick }: { node: string; component: string; tick: number }) {
  const rows = useJSON<AnyDisk[]>(`/api/disks?host=${encodeURIComponent(node)}`, tick)
  const canWrite = useCanWrite()
  const [step, setStep] = useState<RetireViewProps["step"]>("idle")
  const [replacedBy, setReplacedBy] = useState("")
  const [note, setNote] = useState("")
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState("")
  const physical = rows.data ? physicalDisks(rows.data) : null
  const disk = physical?.find((d) => d.id === component)
  if (rows.error && !rows.data) return <p className="text-[0.8125rem] text-ink-2">The disks of this host could not be loaded: {rows.error}</p>
  if (!rows.data) return null
  const label = disk?.label || disk?.serial || component
  const reset = () => {
    setStep("idle")
    setReplacedBy("")
    setNote("")
  }
  return (
    <div className="space-y-2">
      <ReplacesNote replaces={disk?.replaces} />
      {canWrite && disk && (
        <RetireView
          label={label}
          component={component}
          choices={replacementChoices(physical ?? [], node, component)}
          step={step}
          replacedBy={replacedBy}
          note={note}
          busy={busy}
          message={message}
          silent={disk.silent === true}
          onStart={() => {
            setMessage("")
            setStep("form")
          }}
          onPick={setReplacedBy}
          onNote={setNote}
          onNext={() => setStep("confirm")}
          onCancel={reset}
          onConfirm={async () => {
            setBusy(true)
            const r = await retireDisk(fetch, node, component, replacedBy, note)
            setBusy(false)
            reset()
            setMessage(r.ok ? `${label} marked removed; the list updates on the next refresh` : r.message)
          }}
        />
      )}
    </div>
  )
}

// RetiredDrives lists the drives of a host marked removed and not back
// since: serial first with the old device, when, by whom and what replaced
// them. It stays folded.
export function RetiredDrives({ list }: { list: RetiredDisk[] }) {
  const shown = list.filter((r) => !r.returnedAt)
  if (shown.length === 0) return null
  return (
    <details className="border-t border-rule px-3 py-2 text-[0.8125rem]">
      <summary className="cursor-pointer text-ink-2">{shown.length === 1 ? "1 retired drive" : `${shown.length} retired drives`}</summary>
      <ul className="mt-1 space-y-1">
        {shown.map((r) => (
          <li key={r.id}>
            <span className="font-mono font-bold">{r.label}</span>
            {r.model && <span className="ml-2 text-ink-2">{r.model}</span>}
            <span className="ml-2 font-mono text-xs text-ink-2">
              retired {dateOf(r.retiredAt)}
              {r.retiredBy ? ` by ${r.retiredBy}` : ""}
            </span>
            {replacedByText(r) && <span className="ml-2">{replacedByText(r)}</span>}
            {r.note && <span className="block text-ink-2">{r.note}</span>}
          </li>
        ))}
      </ul>
    </details>
  )
}
