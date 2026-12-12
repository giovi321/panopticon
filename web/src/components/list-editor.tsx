import { useEffect, useId, useState } from "react"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Input, Select } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { NO_SECRETS_KEY, BAD_SECRETS_KEY, durationText, stamp, type ListItem, type Raw, type SchemaKey } from "@/lib/config"
import { cn } from "@/lib/utils"
import { checkRow, hiddenLine, rowOf, rowSecretName, saveList, valuesOf, type ListField, type ListSave, type ListSpec } from "@/lib/lists"

// A list setting that keeps rows in the database. File rows are read only,
// with their source. Stored rows can be added, edited and removed; one save
// replaces the stored rows of the list, as the API takes them.

type Values = Record<string, Raw>

export type Row = {
  key: string
  isNew: boolean
  id: string
  base: Record<string, unknown>
  values: Values
  initial: Values
  item?: ListItem
  open: boolean
  // A removed stored row stays in view until the list is saved; Undo brings
  // it back, and it is left out of what the save sends.
  removed?: boolean
}

let uid = 0

function fromItems(spec: ListSpec, items: ListItem[], open = false): Row[] {
  return items
    .filter((i) => i.source === "db")
    .map((i) => {
      const base = i.config ?? {}
      const v = valuesOf(spec, base)
      return { key: `s${uid++}`, isNew: false, id: i.id, base, values: v, initial: v, item: i, open }
    })
}

// payloadOf are the rows to send: unchanged rows as stored, edited ones with
// the form applied.
export function payloadOf(spec: ListSpec, rows: Row[]): Record<string, unknown>[] {
  return rows.filter((r) => !r.removed).map((r) => (JSON.stringify(r.values) === JSON.stringify(r.initial) && !r.isNew ? r.base : rowOf(spec, r.base, r.values)))
}

function summary(spec: ListSpec, cfg: Record<string, unknown>): string {
  return spec.fields
    .filter((f) => !f.idPart && cfg[f.name] !== undefined && cfg[f.name] !== "" && f.kind !== "ref")
    .slice(0, 3)
    .map((f) => `${f.name}: ${Array.isArray(cfg[f.name]) ? (cfg[f.name] as unknown[]).join(", ") : f.kind === "duration" ? durationText(String(cfg[f.name])) : String(cfg[f.name])}`)
    .join("  ")
}

function FieldControl({ f, value, onChange, disabled, error, extra }: { f: ListField; value: Raw; onChange: (v: Raw) => void; disabled?: boolean; error?: string; extra?: React.ReactNode }) {
  const id = useId()
  const common = { id, disabled, "aria-invalid": error ? true : undefined, "aria-describedby": error ? `${id}-err` : f.hint ? `${id}-hint` : undefined }
  let control: React.ReactNode
  if (f.kind === "bool") control = <Switch id={id} checked={value === true} onCheckedChange={onChange} disabled={disabled} aria-label={f.label} />
  else if (f.kind === "enum" || f.kind === "tri")
    control = (
      <Select {...common} value={String(value)} onChange={(e) => onChange(e.target.value)} className="max-w-[14rem] font-mono">
        {f.kind === "tri" && <option value="">default</option>}
        {f.kind === "tri" ? (
          ["yes", "no"].map((o) => (
            <option key={o} value={o}>
              {o}
            </option>
          ))
        ) : (
          <>
            {value === "" && <option value="" />}
            {(f.options ?? []).map((o) => (
              <option key={o} value={o}>
                {o}
              </option>
            ))}
          </>
        )}
      </Select>
    )
  else control = <Input {...common} type="text" autoComplete="off" spellCheck={false} value={String(value)} onChange={(e) => onChange(e.target.value)} className={f.kind === "int" || f.kind === "duration" ? "max-w-[10rem]" : "max-w-[26rem]"} />
  return (
    <div className="min-w-0">
      <label htmlFor={id} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
        {f.label}
        {f.required && <span className="font-normal text-ink-3"> (required)</span>}
      </label>
      {control}
      {error ? (
        <p id={`${id}-err`} className="mt-1 text-[0.8125rem] font-semibold text-blaze">
          {error}
        </p>
      ) : (
        f.hint && (
          <p id={`${id}-hint`} className="mt-1 text-[0.75rem] text-ink-3">
            {f.hint}
          </p>
        )
      )}
      {extra}
    </div>
  )
}

// StoreSecret writes a secret of one row's field, write only, and hands back
// the reference that names it.
function StoreSecret({ name, label, available, reason, onStored }: { name: string | null; label: string; available: boolean; reason: string; onStored: (ref: string) => void }) {
  const [text, setText] = useState("")
  const [msg, setMsg] = useState<string | null>(null)
  if (!available) return <p role="status" className="mt-1 text-[0.8125rem] text-ink-2">{reason === "invalid" ? BAD_SECRETS_KEY : NO_SECRETS_KEY}</p>
  return (
    <div className="mt-2">
      <div className="flex flex-wrap items-center gap-2">
        <Input type="password" autoComplete="new-password" spellCheck={false} aria-label={`New ${label} value`} placeholder={`New ${label} value`} value={text} onChange={(e) => setText(e.target.value)} className="max-w-[16rem] placeholder:font-sans" disabled={!name} />
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={!name || !text}
          onClick={async () => {
            const r = await fetch(`/api/config/secrets/${encodeURIComponent(name!)}`, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ value: text }) }).catch(() => null)
            if (r && r.ok) {
              setText("")
              setMsg("Stored. Save the list to use it")
              onStored(`secret:${name}`)
              return
            }
            setMsg(r ? (((await r.json().catch(() => ({}))) as { error?: string }).error ?? `the secret answered ${r.status}`) : "Panopticon could not be reached")
          }}
        >
          Store as secret
        </Button>
      </div>
      {!name && <p className="mt-1 text-[0.75rem] text-ink-3">Fill in the name first</p>}
      {msg && <p role="status" className="mt-1 text-[0.8125rem] text-ink-2">{msg}</p>}
    </div>
  )
}

export function ListEditor({
  k,
  spec,
  items,
  section,
  secretsAvailable,
  secretsReason,
  onSaved,
  savedNotice = false,
  onSavedNotice,
  onDirty,
  openAll = false,
}: {
  k: SchemaKey
  spec: ListSpec
  items: ListItem[]
  section: string
  secretsAvailable: boolean
  secretsReason: string
  onSaved: () => void
  // The page keeps the "Saved." notice, because the editor is mounted again
  // when the saved rows come back.
  savedNotice?: boolean
  onSavedNotice?: (shown: boolean) => void
  // Tells the page whether this list has unsaved rows.
  onDirty?: (list: string, dirty: boolean) => void
  openAll?: boolean
}) {
  const [rows, setRows] = useState<Row[]>(() => fromItems(spec, items, openAll))
  const [result, setResult] = useState<ListSave | { kind: "client"; message: string } | null>(null)
  const [fieldError, setFieldError] = useState<{ key: string; field: string; message: string } | null>(null)
  const [saving, setSaving] = useState(false)
  const initial = JSON.stringify(fromItems(spec, items).map((r) => r.base))
  const dirty = JSON.stringify(payloadOf(spec, rows)) !== initial
  useEffect(() => {
    onDirty?.(k.path, dirty)
    return () => onDirty?.(k.path, false)
  }, [dirty, k.path, onDirty])
  const fileRows = items.filter((i) => i.source === "file")
  const patch = (key: string, fn: (r: Row) => Row) => setRows((rs) => rs.map((r) => (r.key === key ? fn(r) : r)))

  const save = async () => {
    for (const r of rows.filter((x) => !x.removed)) {
      const bad = checkRow(spec, r.values)
      if (bad) {
        patch(r.key, (x) => ({ ...x, open: true }))
        setFieldError({ key: r.key, field: bad.field, message: bad.message })
        setResult(null)
        return
      }
    }
    setFieldError(null)
    setSaving(true)
    onSavedNotice?.(false)
    const res = await saveList(fetch, section, spec.path, payloadOf(spec, rows))
    setSaving(false)
    setResult(res)
    if (res.kind === "saved") {
      onSavedNotice?.(true)
      onSaved()
    }
  }

  return (
    <div className="border-b border-rule px-4 py-3 last:border-b-0">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4">
        <div className="min-w-0">
          <span className="text-[0.9375rem] font-semibold">{k.label}</span>
          <p className="mt-0.5 break-all font-mono text-[0.6875rem] text-ink-3">{k.path}</p>
        </div>
        <p className="font-mono text-[0.75rem] text-ink-3 tabular">
          {fileRows.length} in the file, {rows.filter((x) => !x.removed).length} stored
        </p>
      </div>

      {fileRows.length > 0 && (
        <ul className="mt-2 border border-rule">
          {fileRows.map((i) => (
            <li key={i.id} className="grid gap-x-4 gap-y-1 border-b border-rule px-3 py-2 last:border-b-0 md:grid-cols-[minmax(0,14rem)_minmax(0,1fr)_minmax(0,12rem)]">
              <span className="break-all font-mono text-[0.8125rem] font-semibold">{i.id}</span>
              <div className="min-w-0">
                <p className="break-words font-mono text-[0.75rem] text-ink-2">{summary(spec, i.config ?? {})}</p>
                <p className="mt-0.5 text-[0.8125rem] text-ink-2">Set in the config file ({k.path}). Change it there</p>
              </div>
              <p className="font-mono text-[0.75rem] text-ink-3 md:text-right">file: {k.path}</p>
            </li>
          ))}
        </ul>
      )}

      {rows.length > 0 && (
        <ul className="mt-2 border border-rule">
          {rows.map((r) => {
            const hidden = r.item?.hidden === true
            const quiet = hidden || r.removed
            return (
              <li key={r.key} className="border-b border-rule px-3 py-2 last:border-b-0">
                <div className="grid gap-x-4 gap-y-1 md:grid-cols-[minmax(0,14rem)_minmax(0,1fr)_minmax(0,12rem)]">
                  <span className={cn("break-all font-mono text-[0.8125rem] font-semibold", quiet && "text-ink-2")}>
                    {r.isNew ? spec.idOf(r.values) || `New ${spec.noun}` : r.id}
                    {hidden && <span className="ml-2 border border-rule-strong px-1 align-middle font-normal text-[0.6875rem] text-ink-3">hidden by the file</span>}
                  </span>
                  <div className="min-w-0">
                    <p className={cn("break-words font-mono text-[0.75rem]", quiet ? "text-ink-3" : "text-ink-2")}>{summary(spec, r.isNew ? rowOf(spec, {}, r.values) : r.base)}</p>
                    {hidden && <p className="mt-0.5 text-[0.8125rem] text-ink-2">{hiddenLine(r.id)}</p>}
                    {r.item?.error && (
                      <p role="alert" className="mt-0.5 text-[0.8125rem] font-semibold text-blaze">
                        Not used: {r.item.error}
                      </p>
                    )}
                    <div className="mt-1.5 flex flex-wrap gap-2">
                      {r.removed ? (
                        <>
                          <span className="self-center border border-rule-strong px-1 font-mono text-[0.6875rem] text-ink-2">removed, saved with the list</span>
                          <Button type="button" size="sm" variant="outline" onClick={() => patch(r.key, (x) => ({ ...x, removed: false }))}>
                            Undo
                          </Button>
                        </>
                      ) : (
                        <>
                          <Button type="button" size="sm" variant="outline" aria-expanded={r.open} onClick={() => patch(r.key, (x) => ({ ...x, open: !x.open }))}>
                            {r.open ? "Close" : "Edit"}
                          </Button>
                          <Button
                            type="button"
                            size="sm"
                            variant="ghost"
                            onClick={() => (r.isNew ? setRows((rs) => rs.filter((x) => x.key !== r.key)) : patch(r.key, (x) => ({ ...x, removed: true, open: false })))}
                          >
                            Remove
                          </Button>
                        </>
                      )}
                    </div>
                  </div>
                  <p className="font-mono text-[0.75rem] text-ink-3 md:text-right">{r.isNew ? "not saved yet" : `stored, ${stamp(r.item?.updatedAt)}${r.item?.updatedBy ? ` by ${r.item.updatedBy}` : ""}`}</p>
                </div>
                {r.open && !r.removed && (
                  <div className="mt-2 grid gap-x-6 gap-y-3 border-t border-rule pt-3 sm:grid-cols-2">
                    {spec.fields.map((f) => {
                      const err = fieldError && fieldError.key === r.key && fieldError.field === f.name ? fieldError.message : undefined
                      const fieldPath = f.name
                      return (
                        <FieldControl
                          key={f.name}
                          f={f}
                          value={r.values[f.name] ?? ""}
                          error={err}
                          disabled={f.idPart && !r.isNew}
                          onChange={(v) => {
                            patch(r.key, (x) => ({ ...x, values: { ...x.values, [f.name]: v } }))
                            setFieldError(null)
                          }}
                          extra={
                            f.kind === "ref" ? (
                              <StoreSecret
                                label={f.label}
                                name={spec.idOf(r.values) ? rowSecretName(spec.path, spec.idOf(r.values), fieldPath) : null}
                                available={secretsAvailable}
                                reason={secretsReason}
                                onStored={(ref) => patch(r.key, (x) => ({ ...x, values: { ...x.values, [f.name]: ref } }))}
                              />
                            ) : undefined
                          }
                        />
                      )
                    })}
                  </div>
                )}
              </li>
            )
          })}
        </ul>
      )}

      {result && result.kind !== "saved" && (
        <div role="alert" className="mt-3 border border-blaze bg-blaze-wash p-3 text-sm">
          <p className="font-semibold text-blaze">Not saved</p>
          <p className="mt-1 text-ink-2">{result.message}</p>
          {result.kind === "conflict" && result.keys.length > 0 && (
            <ul className="mt-1 font-mono text-[0.8125rem]">
              {result.keys.map((x) => (
                <li key={x}>{x}</li>
              ))}
            </ul>
          )}
        </div>
      )}
      {(result?.kind === "saved" || (savedNotice && !dirty)) && (
        <p role="status" className="mt-3 text-sm text-ink-2">
          Saved.
        </p>
      )}

      <div className="mt-3 flex flex-wrap items-center gap-2">
        <Button
          type="button"
          size="sm"
          variant="outline"
          onClick={() => {
            const key = `n${uid++}`
            const v = valuesOf(spec, {})
            setRows((rs) => [...rs, { key, isNew: true, id: "", base: {}, values: v, initial: v, open: true }])
          }}
        >
          Add {spec.noun}
        </Button>
        <Button type="button" size="sm" disabled={!dirty || saving} onClick={save}>
          {saving ? "Saving" : `Save ${k.label.toLowerCase()}`}
        </Button>
        {dirty && (
          <Button type="button" size="sm" variant="ghost" onClick={() => { setRows(fromItems(spec, items)); setResult(null); setFieldError(null) }}>
            Discard
          </Button>
        )}
        {dirty && <Badge>unsaved</Badge>}
      </div>
    </div>
  )
}
