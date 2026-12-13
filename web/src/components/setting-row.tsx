import { useId, useState, type ReactNode } from "react"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Input, Select } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { ConfirmPanel, useFocusBack } from "@/components/confirm-panel"
import {
  BAD_SECRETS_KEY,
  NO_SECRETS_KEY,
  OTHER_KEY,
  formatValue,
  fromWire,
  isEditable,
  readOnlyLine,
  sourceText,
  stamp,
  type ConfigSecret,
  type ConfigValue,
  type Raw,
  type SchemaKey,
} from "@/lib/config"

// A setting is a row: the label (with the key in Mono and the Restart needed
// lozenge), then the control, then the source in Mono. On a phone the three
// stack in that order. A source is not a state, so it takes no signal colour.

// settingAnchor is the element id of a setting's row, the target of a search hit.
export function settingAnchor(path: string): string {
  return `setting-${path.replace(/[^a-zA-Z0-9_-]/g, "-")}`
}

function RowFrame({ k, pending, source, labelFor, children }: { k: SchemaKey; pending: boolean; source: ReactNode; labelFor?: string; children: ReactNode }) {
  return (
    <div id={settingAnchor(k.path)} className="setting-row grid scroll-mt-24 gap-x-6 gap-y-1.5 border-b border-rule px-4 py-3 last:border-b-0 md:grid-cols-[minmax(0,15rem)_minmax(0,1fr)_minmax(0,15rem)]">
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          {labelFor ? (
            <label htmlFor={labelFor} className="text-[0.9375rem] font-semibold">
              {k.label}
            </label>
          ) : (
            <span className="text-[0.9375rem] font-semibold">{k.label}</span>
          )}
          {pending && <Badge variant="warning">Restart needed</Badge>}
        </div>
        <p className="mt-0.5 break-all font-mono text-[0.6875rem] text-ink-3">{k.path}</p>
      </div>
      <div className="min-w-0">{children}</div>
      <p className="min-w-0 break-words font-mono text-[0.75rem] leading-5 text-ink-3 md:text-right">{source}</p>
    </div>
  )
}

function Control({ k, id, raw, onChange, error, describedBy }: { k: SchemaKey; id: string; raw: Raw; onChange: (v: Raw) => void; error?: string; describedBy?: string }) {
  const common = { id, "aria-describedby": describedBy, "aria-invalid": error ? true : undefined }
  if (k.type === "bool") {
    return <Switch id={id} checked={raw === true} onCheckedChange={onChange} aria-label={k.label} aria-describedby={describedBy} />
  }
  if (k.type === "enum" && k.enum) {
    return (
      <Select {...common} value={String(raw)} onChange={(e) => onChange(e.target.value)} className="max-w-[20rem] font-mono">
        {k.enum.map((e) => (
          <option key={e} value={e}>
            {e}
          </option>
        ))}
      </Select>
    )
  }
  const numeric = k.type === "int" || k.type === "float"
  return (
    <Input
      {...common}
      type="text"
      inputMode={numeric ? "decimal" : undefined}
      autoComplete="off"
      spellCheck={false}
      value={String(raw)}
      onChange={(e) => onChange(e.target.value)}
      className={numeric || k.type === "duration" ? "max-w-[12rem]" : "max-w-[28rem]"}
    />
  )
}

// enterSaves says whether a key press in a secret field saves it. Enter does,
// and the event stops there so the page's own save does not run.
export function enterSaves(key: string): boolean {
  return key === "Enter"
}

const HINT: Record<string, string> = { duration: "A duration such as 5m, 90s or 2h15m", strings: "Separate entries with commas" }

// SettingRow is one scalar setting. A value the file or the environment sets
// (and a bootstrap value) has no control: the value, and a line saying where
// to change it. `value` is the input's content while the page has a draft.
export function SettingRow({ k, r, value, onChange, error, onClear, confirming = false }: { k: SchemaKey; r: ConfigValue; value?: Raw; onChange: (v: Raw) => void; error?: string; onClear?: () => void; confirming?: boolean }) {
  const id = useId()
  const [confirm, setConfirm] = useState(confirming)
  const clearTrigger = useFocusBack<HTMLButtonElement>(confirm)
  const editable = isEditable(k, r)
  const line = readOnlyLine(k, r)
  const raw = value ?? fromWire(k, r.value)
  const describedBy = [error ? `${id}-err` : "", HINT[k.type] && !error ? `${id}-hint` : ""].filter(Boolean).join(" ") || undefined
  return (
    <RowFrame k={k} pending={r.restartPending} source={sourceText(k, r)} labelFor={editable ? id : undefined}>
      {editable ? (
        <>
          <Control k={k} id={id} raw={raw} onChange={onChange} error={error} describedBy={describedBy} />
          {error && (
            <p id={`${id}-err`} className="mt-1 text-[0.8125rem] font-semibold text-blaze">
              {error}
            </p>
          )}
          {!error && HINT[k.type] && (
            <p id={`${id}-hint`} className="mt-1 text-[0.75rem] text-ink-3">
              {HINT[k.type]}
            </p>
          )}
        </>
      ) : (
        <>
          <p className="font-mono text-[0.8125rem] font-medium tabular">{formatValue(k, r.value)}</p>
          {line && <p className="mt-1 text-[0.8125rem] text-ink-2">{line}</p>}
          {r.overridden && (
            <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1">
              <p className="text-[0.8125rem] text-ink-2">A stored value is overridden by the file.</p>
              {onClear && !confirm && (
                <Button ref={clearTrigger} type="button" variant="outline" size="sm" onClick={() => setConfirm(true)}>
                  Clear stored value
                </Button>
              )}
              {onClear && confirm && (
                <ConfirmPanel
                  label={`Confirm clearing the stored ${k.label}`}
                  confirm="Clear stored value"
                  className="basis-full max-w-[26rem] border border-rule-strong bg-surface p-3 text-[0.8125rem]"
                  onConfirm={() => {
                    setConfirm(false)
                    onClear()
                  }}
                  onCancel={() => setConfirm(false)}
                >
                  <p>Clear the stored value of {k.label}? The file keeps setting it.</p>
                </ConfirmPanel>
              )}
            </div>
          )}
        </>
      )}
    </RowFrame>
  )
}

// SecretRow is a secret setting. It never shows the value, only whether one
// is set and where from; the field writes a new one.
export function SecretRow({
  k,
  s,
  available,
  reason,
  onSave,
  onClear,
  error,
  confirming = false,
}: {
  k: SchemaKey
  s: ConfigSecret
  available: boolean
  reason: string
  onSave: (value: string) => void
  onClear: () => void
  error?: string
  // Start with the clear confirmation open (for a static render).
  confirming?: boolean
}) {
  const id = useId()
  const [text, setText] = useState("")
  const [confirm, setConfirm] = useState(confirming)
  const clearTrigger = useFocusBack<HTMLButtonElement>(confirm)
  const fromEnv = s.source === "env"
  const stored = s.source === "db"
  const source = fromEnv
    ? `env: ${s.envName || ""}`
    : stored
      ? `stored, ${stamp(s.updatedAt)}${s.updatedBy ? ` by ${s.updatedBy}` : ""}`
      : "not set"
  // Not a form: the row sits in the page, and a nested form would send Enter
  // to the page's own save.
  const save = () => {
    if (!text) return
    onSave(text)
    setText("")
  }
  return (
    <RowFrame k={k} pending={s.restartPending} source={source} labelFor={!fromEnv && available ? id : undefined}>
      <p className="font-mono text-[0.8125rem] font-medium">{s.set ? "Set" : "Not set"}</p>
      {s.unreadable && (
        <p role="status" className="mt-1 text-[0.8125rem] text-ink-2">
          {OTHER_KEY}
        </p>
      )}
      {fromEnv ? (
        <p className="mt-1 text-[0.8125rem] text-ink-2">{s.envName ? `Set in the environment (${s.envName}). Change it there` : "Set in the environment. Change it there"}</p>
      ) : k.class === "bootstrap" ? (
        <p className="mt-1 text-[0.8125rem] text-ink-2">Set in the config file or the environment only. Change it there</p>
      ) : !available ? (
        <p role="status" className="mt-1 text-[0.8125rem] text-ink-2">
          {reason === "invalid" ? BAD_SECRETS_KEY : NO_SECRETS_KEY}
        </p>
      ) : confirm ? (
        <ConfirmPanel
          label={`Confirm clearing ${k.label}`}
          confirm="Clear"
          className="mt-1.5 max-w-[26rem] border border-rule-strong bg-surface p-3 text-[0.8125rem]"
          onConfirm={() => {
            setConfirm(false)
            onClear()
          }}
          onCancel={() => setConfirm(false)}
        >
          <p>Clear the stored {k.label}? Panopticon uses the environment or nothing after a restart.</p>
        </ConfirmPanel>
      ) : (
        <div role="group" aria-label={k.label} className="mt-1.5 flex flex-wrap items-center gap-2">
          <Input
            id={id}
            type="password"
            autoComplete="new-password"
            spellCheck={false}
            aria-invalid={error ? true : undefined}
            aria-describedby={error ? `${id}-err` : undefined}
            placeholder="New value"
            value={text}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={(e) => {
              if (enterSaves(e.key)) {
                e.preventDefault()
                e.stopPropagation()
                save()
              }
            }}
            className="max-w-[24rem] flex-1 placeholder:font-sans"
          />
          <Button type="button" size="sm" variant="outline" disabled={!text} onClick={save}>
            {s.set ? "Replace" : "Save"}
          </Button>
          {stored && (
            <Button ref={clearTrigger} type="button" size="sm" variant="ghost" onClick={() => setConfirm(true)}>
              Clear
            </Button>
          )}
        </div>
      )}
      {error && (
        <p id={`${id}-err`} className="mt-1 text-[0.8125rem] font-semibold text-blaze">
          {error}
        </p>
      )}
    </RowFrame>
  )
}
