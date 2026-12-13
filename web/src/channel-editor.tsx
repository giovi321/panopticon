import { useId, useState, type ReactNode } from "react"
import { Trash2 } from "lucide-react"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { BrokerPicker } from "@/components/broker-picker"
import { ConfirmPanel, useFocusBack } from "@/components/confirm-panel"
import { StoreSecret } from "@/components/row-secret"
import { Segmented, TokenField } from "@/components/setting-controls"
import type { ListItem } from "@/lib/config"
import { saveList } from "@/lib/lists"
import { joinTokens, tokens } from "@/lib/setting-controls"
import {
  CHANNEL_LIST,
  CHANNEL_SECTION,
  CHANNEL_TYPES,
  SETTINGS,
  checkForm,
  eventChips,
  eventsLine,
  fieldOfForm,
  formOf,
  isDirty,
  newForm,
  problemOf,
  refState,
  rowOf,
  secretIdBlock,
  secretName,
  settingPath,
  toggleEvent,
  withRow,
  withType,
  withoutRow,
  type ChannelForm,
  type EventName,
  type FieldErrors,
  type SettingSpec,
} from "@/lib/channel-editor"
import { cn } from "@/lib/utils"

// The editor of one channel saved in Settings, or of a new one. One save
// replaces the saved rows of the list "channels" with this row in place;
// delete saves the list without it.

const label = "mb-1 block text-[0.75rem] font-semibold text-ink-2"
const sectionH = "mb-2 text-[0.75rem] font-semibold uppercase tracking-[0.04em] text-ink-2"

function Field({ id, title, required, error, hint, children }: { id: string; title: string; required?: boolean | "always" | "on"; error?: string; hint?: string; children: ReactNode }) {
  return (
    <div className="min-w-0">
      <label htmlFor={id} className={label}>
        {title}
        {required && <span className="font-normal text-ink-3">{required === "on" ? " (required while on)" : " (required)"}</span>}
      </label>
      {children}
      {error ? (
        <p id={`${id}-err`} className="mt-1 text-[0.8125rem] font-semibold text-blaze">
          {error}
        </p>
      ) : (
        hint && (
          <p id={`${id}-hint`} className="mt-1 text-[0.75rem] text-ink-3">
            {hint}
          </p>
        )
      )}
    </div>
  )
}

const describedBy = (id: string, error?: string, hint?: string) => (error ? `${id}-err` : hint ? `${id}-hint` : undefined)

// RefField holds a secret reference: the value is stored as a secret of this
// row (write only), or the field names a variable or a file. What is set is
// said in words; the value never comes back.
export function RefField({
  s,
  value,
  channelId,
  idBlock,
  error,
  secretsAvailable,
  secretsReason,
  onChange,
}: {
  s: SettingSpec
  value: string
  channelId: string
  // idBlock is why the id may not hold a secret yet (a new channel whose id is
  // taken): the secret would replace the other channel's.
  idBlock?: string
  error?: string
  secretsAvailable: boolean
  secretsReason: string
  onChange: (v: string) => void
}) {
  const id = useId()
  const st = refState(value, channelId, s.name)
  const idOK = /^[a-z0-9][a-z0-9_-]{0,63}$/.test(channelId.trim())
  const now =
    st.kind === "stored" ? "A stored secret" : st.kind === "env" ? `The variable ${st.name}` : st.kind === "file" ? `The file ${st.name} in the secrets folder` : st.kind === "none" ? "Not set" : null
  const typed = st.kind === "env" || st.kind === "file" || st.kind === "invalid" ? value : ""
  return (
    <div className="min-w-0">
      <span id={`${id}-l`} className={label}>
        {s.label}
        {s.required === "on" && <span className="font-normal text-ink-3"> (required while on)</span>}
      </span>
      {now && (
        <p className={cn("text-[0.8125rem]", st.kind === "none" ? "text-ink-3" : "text-ink")}>
          {st.kind === "env" || st.kind === "file" ? (
            <>
              {st.kind === "env" ? "The variable " : "The file "}
              <span className="font-mono">{st.name}</span>
              {st.kind === "file" && " in the secrets folder"}
            </>
          ) : (
            now
          )}
        </p>
      )}
      <StoreSecret
        label={s.label.toLowerCase()}
        name={idOK && !idBlock ? secretName(channelId.trim(), s.name) : null}
        available={secretsAvailable}
        reason={secretsReason}
        onStored={onChange}
        storedText="Stored. Save the channel to use it"
        needName={idBlock || "Fill in the channel id first"}
      />
      <div className="mt-2">
        <label htmlFor={id} className="mb-1 block text-[0.75rem] text-ink-2">
          Or read it from a variable or a file
        </label>
        <Input
          id={id}
          type="text"
          autoComplete="off"
          spellCheck={false}
          value={typed}
          placeholder="env:PANOPTICON_INT_NAME or file:NAME"
          aria-invalid={error ? true : undefined}
          aria-describedby={describedBy(id, error)}
          onChange={(e) => onChange(e.target.value)}
          className="max-w-[24rem] placeholder:font-sans"
        />
      </div>
      {error && (
        <p id={`${id}-err`} className="mt-1 text-[0.8125rem] font-semibold text-blaze">
          {error}
        </p>
      )}
      {!error && s.hint && <p className="mt-1 text-[0.75rem] text-ink-3">{s.hint}</p>}
    </div>
  )
}

function SettingField({
  s,
  form,
  idBlock,
  error,
  secretsAvailable,
  secretsReason,
  onChange,
}: {
  s: SettingSpec
  form: ChannelForm
  idBlock?: string
  error?: string
  secretsAvailable: boolean
  secretsReason: string
  onChange: (v: string) => void
}) {
  const id = useId()
  const value = form.settings[s.name] ?? ""
  if (s.kind === "ref") return <RefField s={s} value={value} channelId={form.id} idBlock={idBlock} error={error} secretsAvailable={secretsAvailable} secretsReason={secretsReason} onChange={onChange} />
  if (s.kind === "broker")
    return (
      <Field id={id} title={s.label} error={error} hint="Empty uses the default broker">
        <BrokerPicker id={id} label={s.label} value={value} onChange={onChange} invalid={!!error} describedBy={describedBy(id, error, "x")} />
      </Field>
    )
  return (
    <Field id={id} title={s.label} required={s.required} error={error} hint={s.hint}>
      <Input
        id={id}
        type="text"
        inputMode={s.kind === "int" ? "numeric" : s.kind === "url" ? "url" : undefined}
        autoComplete="off"
        spellCheck={false}
        value={value}
        placeholder={s.placeholder}
        aria-invalid={error ? true : undefined}
        aria-describedby={describedBy(id, error, s.hint)}
        onChange={(e) => onChange(e.target.value)}
        className={s.kind === "int" ? "max-w-[12rem]" : "max-w-[26rem]"}
      />
    </Field>
  )
}

// EventPicker: the events as chips, "all" first. Without the list of events
// (an older server) the events are typed as tokens.
function EventPicker({ form, catalog, error, onChange }: { form: ChannelForm; catalog: EventName[] | null; error?: string; onChange: (v: string[]) => void }) {
  const id = useId()
  const line = eventsLine(form.type, form.events)
  if (!catalog || catalog.length === 0)
    return (
      <Field id={id} title="Events" error={error} hint={line ?? "Event names, such as raised, worse or recovered; all for every event"}>
        <TokenField id={id} label="Events" value={joinTokens(form.events)} onChange={(v) => onChange(tokens(v))} invalid={!!error} describedBy={describedBy(id, error, "x")} suggestions={["all", "raised", "worse", "recovered"]} />
      </Field>
    )
  const chips = eventChips(catalog, form.events)
  return (
    <div className="min-w-0">
      <span id={`${id}-l`} className={label}>
        Events
      </span>
      <div role="group" aria-labelledby={`${id}-l`} aria-describedby={describedBy(id, error, line ?? undefined)} className="flex flex-wrap gap-1.5">
        {chips.map((c) => (
          <button
            key={c.name}
            type="button"
            aria-pressed={c.on || c.implied}
            title={c.name}
            onClick={() => onChange(toggleEvent(form.events, c.name, catalog))}
            className={cn(
              "inline-flex h-7 items-center rounded-sm border px-2 text-[0.8125rem] font-semibold transition-colors duration-150",
              c.on ? "border-ink bg-ink text-surface" : c.implied ? "border-ink bg-sunk text-ink" : "border-rule-strong bg-surface text-ink-2 hover:border-ink hover:bg-sunk hover:text-ink",
              error && !c.on && "border-blaze",
            )}
          >
            {c.label}
          </button>
        ))}
      </div>
      {error ? (
        <p id={`${id}-err`} className="mt-1 text-[0.8125rem] font-semibold text-blaze">
          {error}
        </p>
      ) : (
        line && (
          <p id={`${id}-hint`} className="mt-1 text-[0.75rem] text-ink-3">
            {line}
          </p>
        )
      )}
    </div>
  )
}

export type EditorProps = {
  // The saved row, or null for a new channel.
  saved: { id: string; row: Record<string, unknown> } | null
  items: ListItem[]
  // Every channel the page knows except this one, for the id and vault checks.
  others: { id: string; type: string }[]
  catalog: EventName[] | null
  secretsAvailable: boolean
  secretsReason: string
  onSaved: (id: string) => void
  onCancel?: () => void
  onDeleted?: () => void
}

export function ChannelEditor({ saved, items, others, catalog, secretsAvailable, secretsReason, onSaved, onCancel, onDeleted }: EditorProps) {
  const isNew = saved === null
  const base = saved?.row ?? {}
  const [form, setForm] = useState<ChannelForm>(() => (isNew ? newForm() : formOf(base)))
  const [errors, setErrors] = useState<FieldErrors>({})
  const [problem, setProblem] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  const [confirm, setConfirm] = useState(false)
  const trigger = useFocusBack<HTMLButtonElement>(confirm)
  const dirty = isNew || isDirty(base, form)
  const idField = useId()
  const idBlock = secretIdBlock(isNew, form.id, others, errors.id)
  const settings = SETTINGS[form.type] ?? []
  const plain = settings.filter((s) => !s.advanced)
  const advanced = settings.filter((s) => s.advanced)

  const edit = (fn: (f: ChannelForm) => ChannelForm, ...paths: string[]) => {
    setForm(fn)
    setProblem(null)
    if (paths.length) setErrors((e) => Object.fromEntries(Object.entries(e).filter(([k]) => !paths.some((p) => k === p || k.startsWith(`${p}[`) || k.startsWith(`${p}.`)))))
  }
  const setSetting = (name: string, v: string) => edit((f) => ({ ...f, settings: { ...f.settings, [name]: v } }), settingPath(name))

  const refused = (message: string, item?: string, field?: string) => {
    const p = problemOf({ error: message, item, field })
    const mine = !p.item || p.item === form.id.trim() || p.item === saved?.id
    const where = mine ? fieldOfForm(p.field, form) : null
    if (where) {
      setErrors({ [where]: p.message })
      setProblem(null)
    } else setProblem(mine ? p.message : `Channel ${p.item}: ${p.message}`)
  }

  const save = async () => {
    const errs = checkForm(form, { isNew, others, catalog: catalog?.map((c) => c.name) })
    if (Object.keys(errs).length) {
      // Errors of the events list show once, under the chips.
      const shown: FieldErrors = {}
      for (const [k, v] of Object.entries(errs)) shown[k.startsWith("events") ? "events" : k] ??= v
      setErrors(shown)
      setProblem(null)
      return
    }
    setSaving(true)
    const row = rowOf(base, form)
    const r = await saveList(fetch, CHANNEL_SECTION, CHANNEL_LIST, withRow(items, saved?.id ?? null, row))
    setSaving(false)
    if (r.kind === "saved") {
      setErrors({})
      setProblem(null)
      onSaved(String(row.id))
    } else if (r.kind === "invalid") refused(r.message, r.item, r.field)
    else setProblem(r.message)
  }

  const remove = async () => {
    if (!saved) return
    setSaving(true)
    const r = await saveList(fetch, CHANNEL_SECTION, CHANNEL_LIST, withoutRow(items, saved.id))
    setSaving(false)
    setConfirm(false)
    if (r.kind === "saved") onDeleted?.()
    else setProblem(r.kind === "invalid" ? problemOf({ error: r.message, item: r.item, field: r.field }).message : r.message)
  }

  return (
    <form
      aria-label={isNew ? "New channel" : `Settings of ${saved?.id}`}
      onSubmit={(e) => {
        e.preventDefault()
        void save()
      }}
    >
      <div className="grid gap-x-6 gap-y-4 sm:grid-cols-2">
        {isNew && (
          <>
            <div className="min-w-0 sm:col-span-2">
              <span id={`${idField}-type`} className={label}>
                Type
              </span>
              <Segmented id={`${idField}-t`} label="Type" value={form.type} options={[...CHANNEL_TYPES]} onChange={(t) => edit((f) => withType(f, t), "type", "settings", "events")} describedBy={errors.type ? `${idField}-type-err` : undefined} />
              {errors.type && (
                <p id={`${idField}-type-err`} className="mt-1 text-[0.8125rem] font-semibold text-blaze">
                  {errors.type}
                </p>
              )}
            </div>
            <Field id={idField} title="Channel id" required error={errors.id} hint="Lowercase letters, digits, - and _. Rules route events by this id; it is fixed once saved">
              <Input
                id={idField}
                type="text"
                autoComplete="off"
                spellCheck={false}
                value={form.id}
                placeholder={form.type === "vault" ? "vault" : `${form.type}-ops`}
                aria-invalid={errors.id ? true : undefined}
                aria-describedby={describedBy(idField, errors.id, "x")}
                onChange={(e) => edit((f) => ({ ...f, id: e.target.value }), "id")}
                className="max-w-[18rem]"
              />
            </Field>
          </>
        )}
        <div className="min-w-0">
          <span className={label}>On</span>
          <div className="flex items-center gap-2">
            <Switch checked={form.enabled} onCheckedChange={(v) => edit((f) => ({ ...f, enabled: v }), "enabled", "settings")} aria-label="Channel on" />
            <span className="text-[0.8125rem] text-ink-2">{form.enabled ? "Takes events" : "Off: takes nothing, can still send a test"}</span>
          </div>
          {errors.enabled && <p className="mt-1 text-[0.8125rem] font-semibold text-blaze">{errors.enabled}</p>}
        </div>
        <div className="min-w-0 sm:col-span-2">
          <EventPicker form={form} catalog={catalog} error={errors.events} onChange={(v) => edit((f) => ({ ...f, events: v }), "events")} />
        </div>
        {plain.map((s) => (
          <SettingField key={`${form.type}:${s.name}`} s={s} form={form} idBlock={idBlock} error={errors[settingPath(s.name)]} secretsAvailable={secretsAvailable} secretsReason={secretsReason} onChange={(v) => setSetting(s.name, v)} />
        ))}
        {form.type === "vault" && (
          <p className="text-[0.8125rem] text-ink-2 sm:col-span-2">The vault channel has no settings of its own: it writes issue notes to the folder set under Vault and outbox.</p>
        )}
      </div>
      {advanced.length > 0 && (
        <details className="mt-4 border-t border-rule pt-3" open={advanced.some((s) => (form.settings[s.name] ?? "") !== "" || errors[settingPath(s.name)])}>
          <summary className={cn(sectionH, "mb-0 cursor-pointer select-none hover:text-ink")}>Advanced</summary>
          <div className="mt-3 grid gap-x-6 gap-y-4 sm:grid-cols-2">
            {advanced.map((s) => (
              <SettingField key={`${form.type}:${s.name}`} s={s} form={form} idBlock={idBlock} error={errors[settingPath(s.name)]} secretsAvailable={secretsAvailable} secretsReason={secretsReason} onChange={(v) => setSetting(s.name, v)} />
            ))}
          </div>
        </details>
      )}

      {problem && (
        <div role="alert" className="mt-4 border border-blaze bg-blaze-wash p-3 text-sm">
          <p className="font-semibold text-blaze">Not saved</p>
          <p className="mt-1 text-ink-2">{problem}</p>
        </div>
      )}
      {Object.keys(errors).length > 0 && !problem && (
        <p role="alert" className="mt-4 text-sm font-semibold text-blaze">
          Not saved: {Object.keys(errors).length === 1 ? "a field needs a change" : `${Object.keys(errors).length} fields need a change`}.
        </p>
      )}

      <div className="mt-4 flex flex-wrap items-center gap-2 border-t border-rule pt-3">
        <Button type="submit" size="sm" disabled={!dirty || saving}>
          {saving ? "Saving" : isNew ? "Add channel" : "Save channel"}
        </Button>
        {isNew ? (
          <Button type="button" size="sm" variant="ghost" onClick={onCancel}>
            Cancel
          </Button>
        ) : (
          dirty && (
            <Button
              type="button"
              size="sm"
              variant="ghost"
              onClick={() => {
                setForm(formOf(base))
                setErrors({})
                setProblem(null)
              }}
            >
              Discard
            </Button>
          )
        )}
        {!isNew && dirty && <Badge>unsaved</Badge>}
        {!isNew && dirty && <span className="text-[0.75rem] text-ink-3">A test uses the saved settings</span>}
        {!isNew && !confirm && (
          <Button ref={trigger} type="button" size="sm" variant="ghost" className="ml-auto" disabled={saving} onClick={() => setConfirm(true)}>
            <Trash2 aria-hidden /> Delete
          </Button>
        )}
      </div>
      {!isNew && confirm && (
        <ConfirmPanel label="Confirm deleting the channel" confirm={`Delete ${saved?.id}`} disabled={saving} className="mt-3 border border-rule-strong bg-surface p-3 text-[0.8125rem]" onConfirm={() => void remove()} onCancel={() => setConfirm(false)}>
          <p>
            Delete <span className="font-mono font-semibold">{saved?.id}</span>? It stops taking events at once. Its stored secrets are kept. This cannot be undone.
          </p>
        </ConfirmPanel>
      )}
    </form>
  )
}
