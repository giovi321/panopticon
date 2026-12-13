import { useId, useMemo, useState, type ReactNode } from "react"
import { HistorySourcesField } from "@/components/history-sources-field"
import { OptionPicker } from "@/components/option-picker"
import { DurationField, NumberField, Segmented, SelectField, TimeField, TokenField } from "@/components/setting-controls"
import { unitOf } from "@/lib/setting-controls"
import { useJSON } from "@/lib/data"
import type { Channel } from "@/lib/channels"
import { pagingChannelOptions, timeZoneOptions } from "@/lib/option-picker"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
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

// Keys whose values come from a known list get a picker in place of a text
// field. Their value travels as the same text the field would hold.
const PICKERS: Record<string, "paging-channels" | "time-zone"> = {
  "maintenance.paging_channels": "paging-channels",
  "digest.timezone": "time-zone",
  "vault.timezone": "time-zone",
}

export function hasPicker(path: string): boolean {
  return path in PICKERS
}

function splitList(raw: Raw): string[] {
  return String(raw)
    .split(",")
    .map((x) => x.trim())
    .filter(Boolean)
}

function ChannelsPicker({ k, id, raw, onChange, error, describedBy }: { k: SchemaKey; id: string; raw: Raw; onChange: (v: Raw) => void; error?: string; describedBy?: string }) {
  const channels = useJSON<Channel[]>("/api/channels", 0)
  const value = splitList(raw)
  return (
    <OptionPicker
      id={id}
      label={k.label}
      multi
      options={pagingChannelOptions(channels.data ?? [], value)}
      value={value}
      onChange={(v) => onChange(v.join(", "))}
      emptyLabel="Every telegram and webhook channel"
      loading={!channels.data && !channels.error}
      error={channels.error}
      invalid={!!error}
      describedBy={describedBy}
      className="max-w-[28rem]"
    />
  )
}

function TimeZonePicker({ k, id, raw, onChange, error, describedBy }: { k: SchemaKey; id: string; raw: Raw; onChange: (v: Raw) => void; error?: string; describedBy?: string }) {
  const current = String(raw)
  const options = useMemo(() => timeZoneOptions(current), [current])
  return (
    <OptionPicker
      id={id}
      label={k.label}
      options={options}
      value={current ? [current] : []}
      onChange={(v) => onChange(v[0] ?? "")}
      emptyLabel={k.path === "digest.timezone" ? "Same as the vault time zone" : "Europe/Berlin"}
      invalid={!!error}
      describedBy={describedBy}
      className="max-w-[20rem]"
    />
  )
}

// Known values offered under a list, and lists whose order is the order of use.
const SUGGEST: Record<string, { values: string[]; ordered?: boolean }> = {
  "triage.order": { values: ["claudecode", "claudeapi", "webhook", "mqtt"], ordered: true },
  "auth.oidc.scopes": { values: ["openid", "profile", "email", "groups"] },
}

// Times of day ("HH:MM").
const TIMES = new Set(["storage.snapshot.at"])

// segmentable: a choice short enough for one row of buttons.
function segmentable(options: string[]): boolean {
  return options.length <= 4 && options.join("").length <= 28
}

function Control({ k, id, raw, onChange, error, describedBy }: { k: SchemaKey; id: string; raw: Raw; onChange: (v: Raw) => void; error?: string; describedBy?: string }) {
  if (PICKERS[k.path] === "paging-channels") return <ChannelsPicker k={k} id={id} raw={raw} onChange={onChange} error={error} describedBy={describedBy} />
  if (PICKERS[k.path] === "time-zone") return <TimeZonePicker k={k} id={id} raw={raw} onChange={onChange} error={error} describedBy={describedBy} />
  if (k.type === "bool") {
    return <Switch id={id} checked={raw === true} onCheckedChange={onChange} aria-label={k.label} aria-describedby={describedBy} />
  }
  const base = { id, label: k.label, value: String(raw), onChange: (v: string) => onChange(v), invalid: !!error, describedBy }
  if (k.type === "enum" && k.enum) {
    // A sign-in method of none is the file's or the environment's decision.
    const options = k.path === "auth.mode" ? k.enum.filter((e) => e !== "none" || raw === "none") : k.enum
    return segmentable(options) ? <Segmented {...base} options={options} /> : <SelectField {...base} options={options} />
  }
  if (k.type === "duration") return <DurationField {...base} />
  if (k.type === "int" || k.type === "float") return <NumberField {...base} min={k.min} max={k.max} float={k.type === "float"} unit={unitOf(k.label)} />
  if (k.type === "strings" && k.path === "history.sources") return <HistorySourcesField id={id} label={k.label} raw={String(raw)} onChange={onChange} invalid={!!error} describedBy={describedBy} />
  if (k.type === "strings") {
    const sg = SUGGEST[k.path]
    return <TokenField {...base} suggestions={sg?.values} ordered={sg?.ordered} />
  }
  if (TIMES.has(k.path)) return <TimeField {...base} />
  const url = !!k.pattern?.startsWith("^https?://")
  return (
    <Input
      id={id}
      aria-describedby={describedBy}
      aria-invalid={error ? true : undefined}
      type={url ? "url" : "text"}
      inputMode={url ? "url" : undefined}
      autoComplete="off"
      spellCheck={false}
      placeholder={url ? "https://" : undefined}
      value={String(raw)}
      onChange={(e) => onChange(e.target.value)}
      className="max-w-[28rem]"
    />
  )
}

// enterSaves says whether a key press in a secret field saves it. Enter does,
// and the event stops there so the page's own save does not run.
export function enterSaves(key: string): boolean {
  return key === "Enter"
}

// Hints under a control, by type; the typed controls explain themselves.
const HINT: Record<string, string> = {}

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
  const describedBy = [error ? `${id}-err` : "", HINT[k.type] && !hasPicker(k.path) && !error ? `${id}-hint` : ""].filter(Boolean).join(" ") || undefined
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
          {!error && HINT[k.type] && !hasPicker(k.path) && (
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
        <p className="mt-1 text-[0.8125rem] text-ink-2">
          Taken from the environment{s.envName ? <> (<span className="font-mono">{s.envName}</span>)</> : null}. The environment wins over a value stored here; remove the variable from .env to manage it on this page.
        </p>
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
