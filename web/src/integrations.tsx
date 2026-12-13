import { useEffect, useMemo, useRef, useState, type ReactNode } from "react"
import { ImportButton } from "@/settings-import"
import { ArrowLeft, ArrowRight, Braces, Check, CircleCheck, CircleX, Download, FlaskConical, House, ListChecks, Network, Plug, Plus, Radio, RotateCw, Search, ServerCog, TriangleAlert, Upload, X, type LucideIcon } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Field as FormField, Input, Select } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { Picker } from "@/components/picker"
import { AllowDialog } from "@/components/allow-dialog"
import { BrokerPicker } from "@/components/broker-picker"
import { KeyMapEditor } from "@/components/key-map-editor"
import { DurationField } from "@/components/setting-controls"
import { ReadOnlyProvider } from "@/components/read-only"
import { SignInAgain } from "@/components/sign-in-again"
import { useJSON } from "@/lib/data"
import { ago, clock } from "@/lib/issues"
import {
  apiError,
  buildConfig,
  countsLine,
  entryErrors,
  fieldErrors,
  healthLine,
  mapRows,
  mapText,
  MAP_WIDGET,
  hostOf,
  initialValues,
  fieldGroups,
  formField,
  matchType,
  newToken,
  panelFromHash,
  panelHref,
  previewText,
  pushUrl,
  receiptEffect,
  secretsToReselect,
  pasteKeyName,
  refName,
  sealedSecretName,
  secretNoun,
  secretStore,
  secretUrl,
  storeSecret,
  sizeText,
  type Field,
  type FormValues,
  type Instance,
  type IntegrationType,
  type Panel,
  type Receipt,
  type Schema,
  type SecretRefs,
  type SecretStore,
  type TestAnswer,
  type Tone,
} from "@/lib/integrations"
import { cn } from "@/lib/utils"
import { allowOf, allowProposal } from "@/lib/ai"
import type { ConfigDoc } from "@/lib/config"
import { BROKER_TYPE, BROKER_WIDGET, brokerNotices, brokerStatus, hostnameOf, lastMessageText, refusedByAllowlist, type BrokersAnswer, type BrokerView } from "@/lib/brokers"
import { HAPicker, HAReview } from "@/ha-picker"
import { emptySelection, hasPicker, selectionFromValues, selectionLine, selectionToValues, summarize, type CatalogAnswer, type Selection } from "@/lib/ha"

// A read-only control reads as a value, not as a field to type in.
const RO = "border-rule bg-sunk hover:border-rule"

const TONE_CLASS: Record<Tone, string> = {
  quiet: "text-ink-2",
  ochre: "font-semibold text-ochre",
  blaze: "font-bold text-blaze",
  off: "text-ink-3",
}

const ICONS: Record<string, LucideIcon> = { "flask-conical": FlaskConical, house: House, "server-cog": ServerCog, network: Network, braces: Braces, radio: Radio, upload: Upload }
const iconOf = (name?: string): LucideIcon => (name && ICONS[name]) || Plug

function Logo({ icon, muted }: { icon?: string; muted?: boolean }) {
  const I = iconOf(icon)
  return (
    <span aria-hidden className={cn("grid size-10 shrink-0 place-items-center border border-rule-strong bg-surface", muted && "text-ink-3")}>
      <I className="size-[1.125rem]" strokeWidth={1.75} />
    </span>
  )
}

function Stamp({ children }: { children: ReactNode }) {
  return <span className="inline-block border border-rule-strong px-1.5 py-px font-mono text-[0.6875rem] tracking-[0.04em] text-ink-2">{children}</span>
}

// setPanel keeps the open dialog in the hash without a hashchange, so the
// page does not scroll or re-route.
function usePanel(): [Panel, (p: Panel) => void] {
  const [panel, set] = useState<Panel>(() => panelFromHash(location.hash))
  useEffect(() => {
    const on = () => set(panelFromHash(location.hash))
    window.addEventListener("hashchange", on)
    return () => window.removeEventListener("hashchange", on)
  }, [])
  return [
    panel,
    (p: Panel) => {
      history.replaceState(null, "", panelHref(p))
      set(p)
    },
  ]
}

export function IntegrationsSection({ tick }: { tick: number }) {
  const [brokersVersion, setBrokersVersion] = useState(0)
  const list = useJSON<Instance[]>("/api/integrations", tick)
  const types = useJSON<{ types: IntegrationType[] }>("/api/integrations/types", 0)
  const brokers = useJSON<BrokersAnswer>("/api/brokers", tick + brokersVersion * 1000003)
  const brokerOf = (id: string): BrokerView | undefined => brokers.data?.brokers.find((b) => b.id === id)
  const [panel, setPanel] = usePanel()
  const instances = useMemo(() => (Array.isArray(list.data) ? list.data : []), [list.data])
  const typeList = types.data?.types ?? []
  const typeOf = (id: string) => typeList.find((t) => t.id === id)
  const failing = instances.filter((i) => i.health.status === "error").length
  const late = instances.filter((i) => i.health.status === "degraded").length
  const editing = panel.kind === "edit" ? instances.find((i) => i.id === panel.id) : undefined
  const close = () => setPanel({ kind: "none" })

  return (
    <section aria-labelledby="int-h" className="min-w-0 max-w-[68rem]">
      <header className="mb-3 flex flex-wrap items-end gap-x-4 gap-y-2">
        <div className="min-w-0">
          <h2 id="int-h" className="text-xl font-bold tracking-[-0.01em]">
            Integrations
          </h2>
          <p className="text-sm text-ink-2">
            {list.data && instances.length > 0 ? (
              <>
                <span className="tabular font-semibold text-ink">{instances.length}</span> {instances.length === 1 ? "source" : "sources"}
                {failing > 0 && (
                  <>
                    , <span className="font-bold text-blaze">{failing} failing</span>
                  </>
                )}
                {late > 0 && (
                  <>
                    , <span className="font-semibold text-ochre">{late} retrying</span>
                  </>
                )}
                {failing + late === 0 && ", all reporting"}
              </>
            ) : (
              "What feeds Panopticon with values and states, besides the agents, the probes and the webhook."
            )}
          </p>
        </div>
        <div className="ml-auto flex flex-wrap gap-2">
          <ImportButton />
          {instances.length > 0 && (
            <Button asChild variant="ghost" size="sm">
              <a href="/api/integrations/export" download="integrations.yaml">
                <Download />
                Export YAML
              </a>
            </Button>
          )}
          <Button variant="outline" size="sm" onClick={() => setPanel({ kind: "new" })} disabled={!types.data}>
            <Plus />
            Add integration
          </Button>
        </div>
      </header>

      <BrokerNotice answer={brokers.data} />

      {list.signedOut ? (
        <SignInAgain />
      ) : list.error ? (
        <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
          <p className="font-semibold text-blaze">Could not load integrations</p>
          <p className="mt-1 text-ink-2">{list.error}. This page retries every 30 s.</p>
        </div>
      ) : (
        <ul className="border border-rule-strong bg-surface">
          {!list.data &&
            [0, 1].map((i) => (
              <li key={i} aria-hidden className="flex items-center gap-3 border-b border-rule px-4 py-3.5 last:border-b-0">
                <span className="size-10 bg-sunk" />
                <span className="grid flex-1 gap-2">
                  <span className="skeleton w-40" />
                  <span className="skeleton w-56" />
                </span>
              </li>
            ))}
          {list.data && instances.length === 0 && (
            <li className="px-4 py-8">
              <p className="font-semibold">No integration added yet</p>
              <p className="mt-1 max-w-[60ch] text-sm text-ink-2">
                Add one to bring in a source Panopticon has no agent for. Instances can also be declared under{" "}
                <span className="font-mono">integrations.instances</span> in the config file.
              </p>
            </li>
          )}
          {instances.map((i) => (
            <Row key={i.id} i={i} icon={typeOf(i.type)?.icon} broker={i.type === BROKER_TYPE ? brokerOf(i.id) : undefined} onOpen={() => setPanel({ kind: "edit", id: i.id })} />
          ))}
        </ul>
      )}
      <p className="mt-2 text-xs text-ink-3">
        Secrets are references to a variable or a file on the Panopticon host, never values. Entries from the config file are read-only here.
      </p>

      {panel.kind === "new" && types.data && (
        <AddDialog types={typeList} initialType={panel.type} onClose={close} onSaved={(id) => setPanel({ kind: "edit", id })} />
      )}
      {panel.kind === "edit" && editing && (
        <EditDialog key={editing.id} inst={editing} type={typeOf(editing.type)} broker={editing.type === BROKER_TYPE ? brokerOf(editing.id) : undefined} onBrokersChanged={() => setBrokersVersion((v) => v + 1)} onClose={close} />
      )}
    </section>
  )
}

// BrokerNotice tells the user what is left of the old MQTT settings: the
// server's notice, and what to delete now the broker is an integration.
export function BrokerNotice({ answer }: { answer: BrokersAnswer | null }) {
  const { notice, legacy } = brokerNotices(answer)
  if (!notice && legacy.length === 0) return null
  return (
    <div role="status" className="mb-3 grid gap-1 border border-ochre bg-surface px-3 py-2.5 text-sm">
      <p className="font-semibold text-ochre">{legacy.length > 0 ? "MQTT broker settings moved to Integrations" : "MQTT broker setup"}</p>
      {notice && <p className="text-ink-2">{notice}</p>}
      {legacy.length > 0 && (
        <>
          <p className="text-ink-2">The old mqtt settings are ignored now that a broker is set up here.</p>
          <ul className="text-ink-2">
            {legacy.map((l) => (
              <li key={l}>{l}</li>
            ))}
          </ul>
        </>
      )}
    </div>
  )
}

// GeneralBrokerNotice is the notice on Settings > General, where the MQTT
// group used to be. It is empty when nothing is left to delete.
export function GeneralBrokerNotice({ tick }: { tick: number }) {
  const brokers = useJSON<BrokersAnswer>("/api/brokers", tick)
  return <BrokerNotice answer={brokers.data} />
}

function Row({ i, icon, broker, onOpen }: { i: Instance; icon?: string; broker?: BrokerView; onOpen: () => void }) {
  const h = broker && i.enabled ? brokerStatus(broker) : healthLine(i.health)
  return (
    <li className={cn("grid grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-3 border-b border-rule px-4 py-3 last:border-b-0", !i.enabled && "text-ink-2")}>
      <Logo icon={icon} muted={!i.enabled} />
      <div className="min-w-0">
        <p className="flex flex-wrap items-baseline gap-x-2">
          <span className="font-bold">{i.name}</span>
          <span className="font-mono text-[0.75rem] text-ink-3">{i.id}</span>
          {broker?.default && <Stamp>default broker</Stamp>}
        </p>
        <p className="text-[0.8125rem] text-ink-2">
          {i.typeName}
          <span aria-hidden> · </span>
          {broker ? <span className="font-mono text-[0.75rem]">{broker.broker}</span> : <span className="tabular">{countsLine(i.health)}</span>}
        </p>
        <p className={cn("text-[0.8125rem]", TONE_CLASS[h.tone])}>
          {h.tone === "blaze" && <span className="sr-only">Failing: </span>}
          {h.text}
        </p>
      </div>
      <div className="flex items-center gap-2">
        {i.managedBy === "file" && (
          <span className="hidden sm:inline">
            <Stamp>config file</Stamp>
          </span>
        )}
        <Button variant="outline" size="sm" onClick={onOpen} aria-label={`${i.managedBy === "file" ? "Details of" : "Configure"} ${i.name}`}>
          {i.managedBy === "file" ? "Details" : "Configure"}
        </Button>
      </div>
    </li>
  )
}

// Modal is a native dialog: focus is trapped and Escape closes it.
function Modal({ label, onClose, wide, full, children }: { label: string; onClose: () => void; wide?: boolean; full?: boolean; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const d = ref.current
    if (d && !d.open) d.showModal()
    return () => d?.close()
  }, [])
  return (
    <dialog
      ref={ref}
      aria-label={label}
      onClose={onClose}
      className={cn(
        "fixed inset-x-0 top-4 mx-auto flex max-h-[calc(100dvh-2rem)] flex-col border border-ink bg-surface p-0 text-ink backdrop:bg-[oklch(0.18_0.02_250/0.45)] sm:top-16 sm:max-h-[calc(100dvh-6rem)]",
        full
          ? "h-[calc(100dvh-2rem)] w-[min(76rem,calc(100%-1.5rem))] sm:top-12 sm:h-[calc(100dvh-4.5rem)] sm:max-h-[calc(100dvh-4.5rem)]"
          : wide
            ? "w-[min(52rem,calc(100%-1.5rem))]"
            : "w-[min(40rem,calc(100%-1.5rem))]",
      )}
    >
      {children}
    </dialog>
  )
}

function DialogHead({ icon, title, onClose, children }: { icon?: string; title: string; onClose: () => void; children?: ReactNode }) {
  const I = icon ? iconOf(icon) : null
  return (
    <div className="flex items-center gap-2 border-b border-rule px-4 py-3">
      {I && <I aria-hidden className="size-4" strokeWidth={1.75} />}
      <h3 className="min-w-0 truncate text-[0.9375rem] font-bold">{title}</h3>
      {children}
      <Button variant="ghost" size="icon" className="ml-auto size-8" onClick={onClose} aria-label="Close">
        <X />
      </Button>
    </div>
  )
}

const STEPS = ["Choose", "Connect and save"]
const PICKER_STEPS = ["Choose", "Connect", "Choose what to ingest", "Review"]

function Steps({ step, steps = STEPS }: { step: number; steps?: string[] }) {
  return (
    <ol className="flex gap-4 overflow-x-auto border-b border-rule px-4 py-2 text-[0.8125rem] whitespace-nowrap">
      {steps.map((s, i) => {
        const n = i + 1
        const cur = n === step
        return (
          <li key={s} aria-current={cur ? "step" : undefined} className={cn("flex items-center gap-1.5", cur ? "font-bold text-ink" : "text-ink-2")}>
            <span
              className={cn(
                "grid size-5 place-items-center border font-mono text-[0.6875rem]",
                cur ? "border-ink bg-ink text-surface" : n < step ? "border-ink text-ink" : "border-rule-strong",
              )}
            >
              {n < step ? <Check className="size-3" /> : n}
            </span>
            {s}
          </li>
        )
      })}
    </ol>
  )
}

function useSecretRefs() {
  return useJSON<SecretRefs>("/api/integrations/secret-refs", 0)
}

function AddDialog({
  types,
  initialType,
  onClose,
  onSaved,
}: {
  types: IntegrationType[]
  initialType?: string
  onClose: () => void
  onSaved: (id: string) => void
}) {
  const [type, setType] = useState<IntegrationType | undefined>(() => types.find((t) => t.id === initialType))
  const [q, setQ] = useState("")
  const [picked, setPicked] = useState<string>(initialType ?? types[0]?.id ?? "")
  const [step, setStep] = useState(2)
  const picker = !!type && hasPicker(type.schema.fields)
  const shown = types.filter((t) => matchType(t, q))
  const choose = (t: IntegrationType) => {
    history.replaceState(null, "", panelHref({ kind: "new", type: t.id }))
    setType(t)
  }

  return (
    <Modal label={type ? `Add ${type.name}` : "Add integration"} onClose={onClose} wide={!type} full={picker && step === 3}>
      <DialogHead icon={type?.icon} title={type ? `Add ${type.name}` : "Add integration"} onClose={onClose} />
      <Steps step={type ? step : 1} steps={picker ? PICKER_STEPS : STEPS} />
      {!type ? (
        <>
          <div className="grid gap-3 overflow-y-auto p-4">
            <label className="relative block">
              <span className="sr-only">Search integrations</span>
              <Search aria-hidden className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-ink-3" />
              <Input mono={false} value={q} onChange={(e) => setQ(e.target.value)} placeholder="Search integrations" className="pl-8 text-[0.875rem]" autoFocus />
            </label>
            {shown.length === 0 ? (
              <p className="py-6 text-sm text-ink-2">No built integration matches “{q}”.</p>
            ) : (
              <div role="radiogroup" aria-label="Integration type" className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
                {shown.map((t) => {
                  const on = picked === t.id
                  return (
                    <button
                      key={t.id}
                      type="button"
                      role="radio"
                      aria-checked={on}
                      onClick={() => setPicked(t.id)}
                      onDoubleClick={() => choose(t)}
                      className={cn(
                        "flex items-start gap-3 border p-3 text-left focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
                        on ? "border-ink bg-sunk" : "border-rule-strong hover:border-ink hover:bg-sunk",
                      )}
                    >
                      <Logo icon={t.icon} />
                      <span className="min-w-0">
                        <span className="block font-bold">{t.name}</span>
                        <span className="block text-[0.8125rem] text-ink-2">{t.description}</span>
                        <span className="mt-1 block font-mono text-[0.6875rem] text-ink-3">
                          {t.mode === "poll" ? "polls" : "live connection"} · v{t.version}
                        </span>
                      </span>
                    </button>
                  )
                })}
              </div>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-2 border-t border-rule px-4 py-3">
            <p className="text-[0.8125rem] text-ink-2">Only integrations built into this Panopticon are listed.</p>
            <span className="ml-auto" />
            <Button variant="outline" size="sm" onClick={onClose}>
              Cancel
            </Button>
            <Button
              size="sm"
              className="bg-ink text-surface hover:bg-ink/85"
              disabled={!types.find((t) => t.id === picked)}
              onClick={() => {
                const t = types.find((x) => x.id === picked)
                if (t) choose(t)
              }}
            >
              Next
            </Button>
          </div>
        </>
      ) : (
        <ConnectStep
          type={type}
          onBack={
            initialType
              ? undefined
              : () => {
                  history.replaceState(null, "", panelHref({ kind: "new" }))
                  setType(undefined)
                }
          }
          onCancel={onClose}
          onSaved={onSaved}
          step={step}
          onStep={setStep}
        />
      )}
    </Modal>
  )
}

type TestState = { phase: "idle" } | { phase: "testing" } | { phase: "done"; answer: TestAnswer; at: string } | { phase: "failed"; error: string }

async function postJSON(url: string, body: unknown, method = "POST"): Promise<{ ok: true; data: unknown } | { ok: false; error: string; status: number }> {
  try {
    const r = await fetch(url, { method, headers: { "Content-Type": "application/json", Accept: "application/json" }, body: JSON.stringify(body) })
    if (!r.ok) return { ok: false, error: await apiError(r), status: r.status }
    return { ok: true, data: r.status === 204 ? null : await r.json() }
  } catch {
    return { ok: false, error: "Panopticon did not answer. Check the connection and try again", status: 0 }
  }
}

type CatalogState = { phase: "idle" } | { phase: "loading" } | { phase: "done"; answer: CatalogAnswer } | { phase: "failed"; error: string }

// selConfig is the selection as config fields, left out when empty.
function selConfig(type: IntegrationType, sel: Selection): Record<string, unknown> {
  const { config } = buildConfig({ fields: type.schema.fields.filter((f) => f.widget && f.widget !== BROKER_WIDGET) }, selectionToValues(sel))
  return config
}

// useMapNodes lists the map's node ids, for the node field of the picker.
function useMapNodes(): string[] {
  const nodes = useJSON<{ id: string }[]>("/api/nodes", 0)
  return useMemo(() => (Array.isArray(nodes.data) ? nodes.data.map((n) => n.id).sort() : []), [nodes.data])
}

function ConnectStep({
  type,
  onBack,
  onCancel,
  onSaved,
  step,
  onStep,
}: {
  type: IntegrationType
  onBack?: () => void
  onCancel: () => void
  onSaved: (id: string) => void
  step: number
  onStep: (n: number) => void
}) {
  const refs = useSecretRefs()
  const [token] = useState(() => newToken())
  const picker = hasPicker(type.schema.fields)
  const [sel, setSel] = useState<Selection>(emptySelection)
  const [cat, setCat] = useState<CatalogState>({ phase: "idle" })
  const mapNodes = useMapNodes()
  const [name, setName] = useState(type.name)
  const [values, setValues] = useState<FormValues>(() => initialValues(type.schema))
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [other, setOther] = useState<string[]>([])
  const [test, setTest] = useState<TestState>({ phase: "idle" })
  const [saving, setSaving] = useState(false)
  const [confirmUntested, setConfirmUntested] = useState(false)

  const collect = () => {
    const { config, errors: e } = buildConfig(type.schema, values)
    setErrors(e)
    setOther([])
    return Object.keys(e).length ? null : config
  }
  const fail = (text: string) => {
    const f = fieldErrors(text)
    setErrors(f.byField)
    setOther(f.rest)
  }
  const runTest = async () => {
    const config = collect()
    if (!config) return
    setTest({ phase: "testing" })
    const r = await postJSON("/api/integrations/test", { type: type.id, config })
    if (r.ok) setTest({ phase: "done", answer: r.data as TestAnswer, at: new Date().toISOString() })
    else if (r.status === 400) {
      setTest({ phase: "idle" })
      fail(r.error)
    } else setTest({ phase: "failed", error: r.error })
  }
  const passed = test.phase === "done" && test.answer.ok
  const save = async () => {
    const config = collect()
    if (!config) return
    if (!passed && !confirmUntested) {
      setConfirmUntested(true)
      return
    }
    setSaving(true)
    const r = await postJSON("/api/integrations", { type: type.id, name, config: picker ? { ...config, ...selConfig(type, sel) } : config })
    setSaving(false)
    if (r.ok) onSaved((r.data as Instance).id)
    else fail(r.error)
  }

  const loadCatalog = async () => {
    const config = collect()
    if (!config) return
    setCat({ phase: "loading" })
    const r = await postJSON("/api/integrations/catalog", { type: type.id, config })
    if (r.ok) {
      setCat({ phase: "done", answer: r.data as CatalogAnswer })
      onStep(3)
    } else if (r.status === 400) {
      setCat({ phase: "idle" })
      fail(r.error)
    } else setCat({ phase: "failed", error: r.error })
  }
  const defaultNode = String(values.default_node ?? "")

  if (picker && step === 3 && cat.phase === "done") {
    return (
      <>
        <HAPicker answer={cat.answer} sel={sel} onChange={setSel} defaultNode={defaultNode} mapNodes={mapNodes} />
        <div className="flex flex-wrap items-center gap-2 border-t border-rule px-4 py-3">
          <Button variant="outline" size="sm" onClick={() => onStep(2)}>
            <ArrowLeft />
            Back
          </Button>
          <span className="ml-auto" />
          <Button variant="outline" size="sm" onClick={onCancel}>
            Cancel
          </Button>
          <Button size="sm" className="bg-ink text-surface hover:bg-ink/85" onClick={() => onStep(4)}>
            Next
            <ArrowRight />
          </Button>
        </div>
      </>
    )
  }
  if (picker && step === 4 && cat.phase === "done") {
    return (
      <>
        <div className="overflow-y-auto p-4">
          <HAReview answer={cat.answer} sel={sel} defaultNode={defaultNode} />
          {other.length > 0 && (
            <div className="mt-4">
              <ErrorBox lines={[...other, ...Object.entries(errors).map(([k, v]) => `${k}: ${v}`)]} />
            </div>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2 border-t border-rule px-4 py-3">
          <Button variant="outline" size="sm" onClick={() => onStep(3)}>
            <ArrowLeft />
            Back
          </Button>
          <span className="ml-auto" />
          <Button variant="outline" size="sm" onClick={onCancel}>
            Cancel
          </Button>
          <Button size="sm" className="bg-ink text-surface hover:bg-ink/85" onClick={save} disabled={saving}>
            Save
          </Button>
        </div>
      </>
    )
  }

  return (
    <>
      <div className="grid gap-4 overflow-y-auto p-4">
        <FormField id="f-name" label="Name">
          {(a) => <Input {...a} mono={false} value={name} onChange={(e) => setName(e.target.value)} className="text-[0.875rem]" />}
        </FormField>
        <ConfigForm
          schema={type.schema}
          values={values}
          onChange={(k, v) => {
            setValues((s) => ({ ...s, [k]: v }))
            setConfirmUntested(false)
          }}
          errors={errors}
          refs={refs.data}
          typeId={type.id}
          secretToken={token}
        />
        <TestBlock state={test} onTest={runTest} host={testHost(type.schema, values)} />
        {!picker && type.capabilities?.includes("catalog") && <MappingPreview typeId={type.id} collect={collect} onInvalid={fail} />}
        {picker && cat.phase === "failed" && <ErrorBox lines={[cat.error]} />}
        {other.length > 0 && <ErrorBox lines={other} />}
      </div>
      <div className="flex flex-wrap items-center gap-2 border-t border-rule px-4 py-3">
        {onBack && (
          <Button variant="outline" size="sm" onClick={onBack}>
            <ArrowLeft />
            Back
          </Button>
        )}
        {!picker && confirmUntested && !passed && (
          <p role="status" className="text-[0.8125rem] font-semibold text-ochre">
            Not tested yet. Save anyway?
          </p>
        )}
        {picker && <p className="text-[0.8125rem] text-ink-2">Next reads what Home Assistant offers.</p>}
        <span className="ml-auto" />
        <Button variant="outline" size="sm" onClick={onCancel}>
          Cancel
        </Button>
        {picker ? (
          <Button size="sm" className="bg-ink text-surface hover:bg-ink/85" onClick={loadCatalog} disabled={cat.phase === "loading"}>
            {cat.phase === "loading" ? "Reading" : "Next"}
            <ArrowRight />
          </Button>
        ) : (
          <Button size="sm" className="bg-ink text-surface hover:bg-ink/85" onClick={save} disabled={saving}>
            {confirmUntested && !passed ? "Save without a test" : "Save"}
          </Button>
        )}
      </div>
    </>
  )
}

type PreviewAnswer = {
  data: {
    status?: number
    bytes: number
    response: string
    items: { node: string; key: string; value: string; unit?: string }[]
    problems?: string[]
    links?: { from: string; to: string; type: string }[]
  }
  nodes: { ext: string; name: string; kind?: string; node?: string; match: string; auto: boolean }[]
}

type PreviewState = { phase: "idle" } | { phase: "loading" } | { phase: "done"; answer: PreviewAnswer } | { phase: "failed"; error: string }

// MappingPreview shows the source's answer next to the nodes and values the
// mapping makes of it, so a mapping is written by trial in the form.
function MappingPreview({ typeId, collect, onInvalid }: { typeId: string; collect: () => Record<string, unknown> | null; onInvalid: (text: string) => void }) {
  const [st, setSt] = useState<PreviewState>({ phase: "idle" })
  const run = async () => {
    const config = collect()
    if (!config) return
    setSt({ phase: "loading" })
    const r = await postJSON("/api/integrations/catalog", { type: typeId, config })
    if (r.ok) setSt({ phase: "done", answer: r.data as PreviewAnswer })
    else if (r.status === 400) {
      setSt({ phase: "idle" })
      onInvalid(r.error)
    } else setSt({ phase: "failed", error: r.error })
  }
  return (
    <div className="grid justify-items-start gap-2">
      <Button variant="outline" size="sm" onClick={run} disabled={st.phase === "loading"}>
        <ListChecks />
        {st.phase === "loading" ? "Reading" : "Show what it extracts"}
      </Button>
      <div aria-live="polite" className="w-full">
        {st.phase === "failed" && <ErrorBox lines={[st.error]} />}
        {st.phase === "done" && <PreviewBody a={st.answer} />}
      </div>
    </div>
  )
}

function PreviewBody({ a }: { a: PreviewAnswer }) {
  const nodes = a.nodes ?? []
  const items = a.data.items ?? []
  const issues = a.data.problems ?? []
  return (
    <div className="grid gap-3 border border-rule-strong px-3 py-2.5 text-sm">
      <p className="font-semibold">
        <span className="tabular font-mono">{nodes.length}</span> nodes, <span className="tabular font-mono">{items.length}</span> values from{" "}
        <span className="tabular font-mono">{a.data.bytes}</span> bytes
      </p>
      {issues.length > 0 && (
        <ul className="grid gap-1 text-[0.8125rem] font-semibold text-ochre">
          {issues.map((p) => (
            <li key={p} className="break-words">
              {p}
            </li>
          ))}
        </ul>
      )}
      {nodes.length > 0 && (
        <table className="w-full text-left text-[0.8125rem]">
          <caption className="sr-only">Nodes the mapping makes</caption>
          <thead>
            <tr className="border-b border-rule text-ink-2">
              <th className="py-1 pr-3 font-semibold">Object</th>
              <th className="py-1 pr-3 font-semibold">Kind</th>
              <th className="py-1 font-semibold">Goes to</th>
            </tr>
          </thead>
          <tbody>
            {nodes.slice(0, 30).map((n) => (
              <tr key={n.ext} className="border-b border-rule last:border-0">
                <td className="py-1 pr-3 font-mono break-words">{n.ext}</td>
                <td className="py-1 pr-3">{n.kind || "none"}</td>
                <td className="py-1 font-mono break-all">
                  {n.node}
                  <span className="ml-1.5 font-sans text-ink-2">{n.match === "new" ? (n.auto ? "new node" : "inbox") : n.match === "bound" ? "bound" : "match, inbox"}</span>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {items.length > 0 && (
        <table className="w-full text-left text-[0.8125rem]">
          <caption className="sr-only">Values the mapping makes</caption>
          <thead>
            <tr className="border-b border-rule text-ink-2">
              <th className="py-1 pr-3 font-semibold">Object</th>
              <th className="py-1 pr-3 font-semibold">Key</th>
              <th className="py-1 text-right font-semibold">Value</th>
            </tr>
          </thead>
          <tbody>
            {items.slice(0, 40).map((it) => (
              <tr key={it.node + it.key} className="border-b border-rule last:border-0">
                <td className="py-1 pr-3 font-mono break-all">{it.node}</td>
                <td className="py-1 pr-3 font-mono break-all">{it.key}</td>
                <td className="tabular py-1 text-right font-mono">
                  {it.value}
                  {it.unit ? " " + it.unit : ""}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <details>
        <summary className="cursor-pointer text-[0.8125rem] font-semibold text-ink-2 hover:text-ink">The answer</summary>
        <pre className="mt-2 max-h-56 overflow-auto border border-rule bg-sunk p-2 font-mono text-[0.75rem] whitespace-pre-wrap break-words">{a.data.response}</pre>
      </details>
    </div>
  )
}

function ErrorBox({ lines }: { lines: string[] }) {
  return (
    <div role="alert" className="border border-blaze bg-blaze-wash px-3 py-2 text-sm">
      {lines.map((l) => (
        <p key={l} className="break-words text-ink">
          {l}
        </p>
      ))}
    </div>
  )
}

// testHost is the host the form's address names, for the allow-list offer.
function testHost(schema: Schema, values: FormValues): string {
  const key = schema.urlField || (schema.fields.some((f) => f.key === "broker") ? "broker" : "")
  return key ? hostnameOf(String(values[key] ?? "")) || hostOf(String(values[key] ?? "")).replace(/:\d+$/, "") : ""
}

// AllowOffer proposes adding the host a test was refused for to network.allow.
// It loads the list only once a test has been refused.
function AllowOffer({ host }: { host: string }) {
  const [version, setVersion] = useState(0)
  const [open, setOpen] = useState(false)
  const [added, setAdded] = useState<string | null>(null)
  const cfg = useJSON<ConfigDoc>("/api/config", version)
  if (!cfg.data) return null
  const allow = allowOf(cfg.data.values)
  const proposal = allowProposal(host, allow.list)
  if (added) {
    return (
      <p role="status" className="text-[0.8125rem] text-ink-2">
        {added} added to network.allow. Test again.
      </p>
    )
  }
  if (!proposal?.entry) return null
  return (
    <>
      <Button variant="outline" size="sm" onClick={() => setOpen(true)}>
        Add {proposal.entry} to network.allow
      </Button>
      <AllowDialog
        proposal={open ? proposal : null}
        allow={allow}
        subject="This broker"
        onClose={() => setOpen(false)}
        onAdded={() => {
          setAdded(proposal.entry)
          setOpen(false)
          setVersion((v) => v + 1)
        }}
      />
    </>
  )
}

function TestBlock({ state, onTest, disabled, host }: { state: TestState; onTest: () => void; disabled?: boolean; host?: string }) {
  return (
    <div className="grid justify-items-start gap-2">
      <Button variant="outline" size="sm" onClick={onTest} disabled={disabled || state.phase === "testing"}>
        <Plug />
        {state.phase === "testing" ? "Testing" : "Test connection"}
      </Button>
      <div aria-live="polite" className="w-full">
        {state.phase === "done" && (
          <div className={cn("flex gap-2 border px-3 py-2 text-sm", state.answer.ok ? "border-rule-strong" : "border-blaze bg-blaze-wash")}>
            {state.answer.ok ? <Check aria-hidden className="mt-0.5 size-4 shrink-0" /> : <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-blaze" />}
            <p className="min-w-0">
              <span className={cn("font-bold", !state.answer.ok && "text-blaze")}>{state.answer.ok ? "Connected." : "Not connected:"}</span>{" "}
              {state.answer.summary}
              {state.answer.durationMs > 0 && <span className="tabular ml-1 font-mono text-[0.75rem] text-ink-2">{state.answer.durationMs} ms</span>}
            </p>
          </div>
        )}
        {state.phase === "failed" && <ErrorBox lines={[state.error]} />}
        {state.phase === "done" && !state.answer.ok && host && refusedByAllowlist(state.answer.summary) && (
          <div className="mt-2">
            <AllowOffer host={host} />
          </div>
        )}
      </div>
    </div>
  )
}

// ConfigForm renders a type's schema: its own fields first, then the
// common Panopticon fields folded under one heading.
function ConfigForm({
  schema,
  values,
  onChange,
  errors,
  refs,
  readOnly,
  reselect = [],
  onReselect,
  extra,
  instanceId,
  typeId,
  secretToken = "",
}: {
  schema: Schema
  values: FormValues
  onChange: (key: string, v: string | boolean) => void
  errors: Record<string, string>
  refs: SecretRefs | null
  readOnly?: boolean
  reselect?: string[]
  onReselect?: (key: string) => void
  extra?: ReactNode
  instanceId?: string
  typeId?: string
  // secretToken is the random part of the sealed secret names of an instance that is not saved yet.
  secretToken?: string
}) {
  const drawn = schema.fields.filter(formField)
  const main = drawn.filter((f) => !f.advanced)
  const advanced = drawn.filter((f) => f.advanced)
  const { plain, groups } = fieldGroups(main, values)
  const schemaId = typeId ?? "integration"
  const host = schema.urlField ? hostOf(String(values[schema.urlField] ?? "")) : ""
  const one = (f: Field) => (
    <FieldControl
      key={f.key}
      f={f}
      value={values[f.key]}
      onChange={(v) => onChange(f.key, v)}
      error={errors[f.key]}
      errors={f.widget === MAP_WIDGET ? errors : undefined}
      refs={refs}
      readOnly={readOnly}
      reselect={reselect.includes(f.key) ? host : undefined}
      onReselect={onReselect ? () => onReselect(f.key) : undefined}
      keyBase={pasteKeyName(instanceId || schemaId, f.key)}
      sealedName={sealedSecretName(instanceId, f.key, secretToken)}
    />
  )
  return (
    <div className="grid gap-4">
      {plain.map(one)}
      {groups.map((g) => (
        <div key={g.name} role="group" aria-label={g.name} className="grid gap-4 border border-rule-strong p-3">
          <p className="text-[0.8125rem] font-bold">{g.name}</p>
          {g.gate && one(g.gate)}
          <fieldset disabled={g.off} className={cn("m-0 grid min-w-0 gap-4 border-0 p-0", g.off && "opacity-60")}>
            {g.fields.map(one)}
          </fieldset>
          {g.off && <p className="-mt-2 text-[0.75rem] text-ink-3">Off: these settings are kept and not used</p>}
        </div>
      ))}
      {extra}
      {advanced.length > 0 && (
        <details className="group border-t border-rule pt-3" open={advanced.some((f) => errors[f.key])}>
          <summary className="cursor-pointer text-[0.8125rem] font-semibold text-ink-2 hover:text-ink">How Panopticon uses it</summary>
          <div className="mt-3 grid gap-4">{advanced.map(one)}</div>
        </details>
      )}
    </div>
  )
}

// PasteKey stores a typed secret on the Panopticon host and fills the field
// with its reference. With a secrets key the value is sealed in the database
// (reference secret:<name>); otherwise it goes to a file in
// secrets_dir/integrations (reference file:<name>). The value goes to the host
// once and is never shown again; entering it again replaces it.
function PasteKey({
  id,
  store,
  noun,
  defaultName,
  current,
  stored,
  onStored,
}: {
  id: string
  store: SecretStore | null
  noun: string
  defaultName: string
  current: string
  stored: boolean
  onStored: (ref: string) => void
}) {
  const [open, setOpen] = useState(false)
  const [name, setName] = useState(defaultName)
  const [value, setValue] = useState("")
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const [exists, setExists] = useState<boolean | null>(null)
  const held = refName(current)
  const heldKey = held ? `${held.store}:${held.name}` : ""
  useEffect(() => {
    if (!held || stored || store === null) {
      setExists(null)
      return
    }
    let live = true
    fetch(secretUrl(held.name, held.store), { headers: { Accept: "application/json" } })
      .then((r) => (r.ok ? r.json() : null))
      .then((a: { stored?: boolean } | null) => live && setExists(a ? a.stored === true : null))
      .catch(() => live && setExists(null))
    return () => {
      live = false
    }
    // held is derived from current; heldKey stands for it.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [store, heldKey, stored])
  if (store === null) {
    return <p className="mt-1 text-[0.75rem] text-ink-3">To enter a {noun} here, set PANOPTICON_SECRETS_KEY or set integrations.secrets_dir to a writable folder in the Panopticon config</p>
  }
  const sealed = store === "sealed"
  const verb = sealed ? "Enter" : "Paste"
  const save = async () => {
    setBusy(true)
    setError("")
    const r = await storeSecret(sealed ? defaultName : name.trim(), value, store)
    setBusy(false)
    if (!r.ok) {
      setError(r.error)
      return
    }
    setValue("")
    setOpen(false)
    onStored(r.ref)
  }
  if (!open) {
    const isStored = stored || exists === true
    return (
      <div className="mt-1.5 flex flex-wrap items-center gap-2">
        <Button
          variant="outline"
          size="sm"
          onClick={() => {
            if (!sealed) setName(held?.store === "file" && held.name !== name ? held.name : defaultName)
            setOpen(true)
          }}
        >
          {isStored ? `Replace ${noun}` : `${verb} ${noun}`}
        </Button>
        {isStored && (
          <span className="text-[0.75rem] text-ink-2">{held?.store === "sealed" || (stored && sealed) ? `Stored sealed in the Panopticon database. It is not shown again` : `Stored on the Panopticon host. It is not shown again`}</span>
        )}
      </div>
    )
  }
  return (
    <div className="mt-2 grid gap-2 rounded-sm border border-rule p-3">
      <label htmlFor={`${id}-paste`} className="text-[0.8125rem] font-semibold">
        {verb} {noun}
      </label>
      <Input id={`${id}-paste`} type="password" value={value} onChange={(e) => setValue(e.target.value)} autoComplete="new-password" spellCheck={false} placeholder={`${verb} the ${noun}`} />
      {sealed ? (
        <p className="text-[0.75rem] text-ink-2">Stored sealed in the Panopticon database with the secrets key</p>
      ) : (
        <>
          <label htmlFor={`${id}-paste-name`} className="text-[0.75rem] text-ink-2">
            Stored as the file secrets_dir/integrations/&lt;name&gt;
          </label>
          <Input id={`${id}-paste-name`} value={name} onChange={(e) => setName(e.target.value)} autoComplete="off" spellCheck={false} />
        </>
      )}
      {error && <p className="text-[0.8125rem] font-semibold text-blaze">{error}</p>}
      <div className="flex gap-2">
        <Button size="sm" onClick={save} disabled={busy || !value || (!sealed && !name.trim())}>
          {busy ? "Saving" : `Save ${noun}`}
        </Button>
        <Button
          variant="outline"
          size="sm"
          onClick={() => {
            setValue("")
            setError("")
            setOpen(false)
          }}
        >
          Cancel
        </Button>
      </div>
    </div>
  )
}

function FieldControl({
  f,
  value,
  onChange,
  error,
  errors,
  refs,
  readOnly,
  reselect,
  onReselect,
  keyBase,
  sealedName,
}: {
  f: Field
  value: string | boolean | undefined
  onChange: (v: string | boolean) => void
  error?: string
  // errors are all the field errors, for a widget that shows per-entry messages.
  errors?: Record<string, string>
  refs: SecretRefs | null
  readOnly?: boolean
  reselect?: string
  onReselect?: () => void
  keyBase?: string
  sealedName?: string
}) {
  const id = `f-${f.key}`
  const [storedRef, setStoredRef] = useState<string | null>(null)
  const label = f.required ? f.label : `${f.label} (optional)`
  if (f.type === "bool") {
    return (
      <div className="flex items-start gap-2">
        <Switch id={id} checked={value === true} onCheckedChange={onChange} disabled={readOnly} aria-describedby={f.help ? `${id}-hint` : undefined} className="-ml-1.5" />
        <div className="pt-1.5">
          <label htmlFor={id} className="text-sm font-semibold">
            {f.label}
          </label>
          {f.help && (
            <p id={`${id}-hint`} className="text-[0.75rem] text-ink-3">
              {f.help}
            </p>
          )}
          {error && <p className="text-[0.8125rem] font-semibold text-blaze">{error}</p>}
        </div>
      </div>
    )
  }
  const text = typeof value === "string" ? value : ""
  if (f.type === "secret_ref") {
    const known = refs?.refs.find((r) => r.ref === text)
    const listId = `${id}-refs`
    const store = secretStore(refs)
    const hint = [f.help, `env:${refs?.envPrefix ?? "PANOPTICON_INT_"}<NAME>${refs?.secretsDir ? " or file:<name> in secrets_dir/integrations" : ""}${store === "sealed" ? ", or enter it below to store it sealed" : ""}`]
      .filter(Boolean)
      .join(". ")
    return (
      <FormField id={id} label={label} hint={hint} error={error ?? (reselect !== undefined ? `The address is now ${reselect || "different"}. Select the secret again so it is not sent to a new host by mistake.` : undefined)}>
        {(a) => (
          <div>
            <div className="flex gap-2">
              <Input
                {...a}
                list={listId}
                value={text}
                readOnly={readOnly}
                className={cn(readOnly && RO)}
                onChange={(e) => onChange(e.target.value)}
                placeholder={readOnly ? "Not set" : `env:${refs?.envPrefix ?? "PANOPTICON_INT_"}TOKEN`}
                autoComplete="off"
                spellCheck={false}
              />
              {reselect !== undefined && onReselect && text && (
                <Button variant="outline" size="sm" className="h-9 shrink-0" onClick={onReselect}>
                  Use it for {reselect || "the new address"}
                </Button>
              )}
            </div>
            <datalist id={listId}>
              {refs?.refs.map((r) => (
                <option key={r.ref} value={r.ref}>
                  {r.set ? "set" : "not set"}
                </option>
              ))}
            </datalist>
            {text && known && (
              <p className={cn("mt-1 text-[0.75rem]", known.set || storedRef === text ? "text-ink-2" : "font-semibold text-ochre")}>
                {known.set || storedRef === text ? "Set on the Panopticon host" : "Not set on the Panopticon host"}
              </p>
            )}
            {!readOnly && refs && (
              <PasteKey
                id={id}
                store={store}
                noun={secretNoun(f.key, store ?? "file")}
                defaultName={store === "sealed" ? (sealedName ?? "") : (keyBase ?? "")}
                current={text}
                stored={storedRef === text}
                onStored={(ref) => {
                  setStoredRef(ref)
                  onChange(ref)
                }}
              />
            )}
          </div>
        )}
      </FormField>
    )
  }
  if (f.type === "enum") {
    return (
      <FormField id={id} label={label} hint={f.help} error={error}>
        {(a) => (
          <Select {...a} value={text} disabled={readOnly} className={cn(readOnly && RO)} onChange={(e) => onChange(e.target.value)}>
            {!f.required && !f.default && <option value="">Not set</option>}
            {f.options?.map((o) => (
              <option key={o.value} value={o.value}>
                {o.label}
              </option>
            ))}
          </Select>
        )}
      </FormField>
    )
  }
  const rows = f.widget === MAP_WIDGET && typeof value === "string" ? mapRows(value) : null
  if (rows) {
    return (
      <FormField id={id} label={label} hint={f.help} error={error}>
        {() => <KeyMapEditor id={id} rows={rows} onChange={(r) => onChange(mapText(r))} errors={entryErrors(errors ?? {}, f.key)} readOnly={readOnly} />}
      </FormField>
    )
  }
  if (f.type === "list" || f.type === "object") {
    return (
      <FormField id={id} label={label} hint={f.type === "list" ? [f.help, "One per line"].filter(Boolean).join(". ") : f.help} error={error}>
        {(a) => (
          <textarea
            {...a}
            value={text}
            readOnly={readOnly}
            rows={f.type === "object" ? (f.key === "nodes" ? 14 : 5) : 2}
            placeholder={readOnly ? "Not set" : f.placeholder}
            onChange={(e) => onChange(e.target.value)}
            className={cn(
              "w-full rounded-sm border border-rule-strong bg-surface px-2.5 py-1.5 font-mono text-[0.8125rem] text-ink placeholder:text-ink-3 hover:border-ink aria-[invalid=true]:border-blaze",
              readOnly && RO,
            )}
          />
        )}
      </FormField>
    )
  }
  if (f.widget === BROKER_WIDGET) {
    return (
      <FormField id={id} label={f.label} hint={f.help} error={error}>
        {(a) => (
          <ReadOnlyProvider value={!!readOnly}>
            <BrokerPicker id={a.id} value={text} onChange={onChange} describedBy={a["aria-describedby"]} invalid={a["aria-invalid"]} />
          </ReadOnlyProvider>
        )}
      </FormField>
    )
  }
  if (f.type === "duration" && !readOnly) {
    return (
      <FormField id={id} label={label} hint={f.help} error={error}>
        {(a) => <DurationField id={a.id} label={f.label} value={text} onChange={onChange} invalid={a["aria-invalid"]} describedBy={a["aria-describedby"]} />}
      </FormField>
    )
  }
  if (f.type === "node" && !readOnly) {
    return (
      <FormField id={id} label={label} hint={f.help} error={error}>
        {(a) => (
          <Picker
            id={a.id}
            mode="node"
            freeText
            none={f.required ? undefined : f.placeholder ? `Default: ${f.placeholder}` : "Not set"}
            placeholder={f.placeholder}
            value={text ? { node: text } : null}
            onChange={(v) => onChange(v?.node ?? "")}
            describedBy={a["aria-describedby"]}
            invalid={a["aria-invalid"]}
          />
        )}
      </FormField>
    )
  }
  const mono = f.type !== "string"
  return (
    <FormField id={id} label={label} hint={f.help} error={error}>
      {(a) => (
        <Input
          {...a}
          mono={mono}
          className={cn(!mono && "text-[0.875rem]", f.type === "int" || f.type === "duration" ? "max-w-[12rem]" : undefined, readOnly && RO)}
          value={text}
          readOnly={readOnly}
          inputMode={f.type === "int" ? "numeric" : undefined}
          type={f.type === "url" ? "url" : "text"}
          placeholder={readOnly ? "Not set" : f.placeholder}
          onChange={(e) => onChange(e.target.value)}
          spellCheck={false}
        />
      )}
    </FormField>
  )
}

// DefaultBroker shows whether a broker is the default one and makes it so.
function DefaultBroker({ broker, onChanged }: { broker: BrokerView; onChanged: () => void }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const make = async () => {
    setBusy(true)
    setError("")
    const r = await postJSON("/api/brokers/default", { id: broker.id }, "PUT")
    setBusy(false)
    if (r.ok) onChanged()
    else setError(r.error)
  }
  return (
    <div className="grid gap-1">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-sm font-semibold">Default broker</span>
        {broker.default ? (
          <Stamp>default</Stamp>
        ) : (
          <Button variant="outline" size="sm" onClick={make} disabled={busy}>
            {busy ? "Saving" : "Make default"}
          </Button>
        )}
      </div>
      <p className="text-[0.75rem] text-ink-3">
        {broker.default ? "Channels, the status light, mqtt_json instances and AI targets with no broker chosen use this one. Make another broker the default to change it." : "Consumers with no broker chosen use the default broker. This takes effect at once."}
      </p>
      {error && <p className="text-[0.8125rem] font-semibold text-blaze">{error}</p>}
    </div>
  )
}

function EditDialog({ inst, type, broker, onBrokersChanged, onClose }: { inst: Instance; type?: IntegrationType; broker?: BrokerView; onBrokersChanged: () => void; onClose: () => void }) {
  const refs = useSecretRefs()
  const ro = inst.managedBy === "file" || !type
  const schema = type?.schema ?? { fields: [] }
  const [name, setName] = useState(inst.name)
  const [enabled, setEnabled] = useState(inst.enabled)
  const [values, setValues] = useState<FormValues>(() => initialValues(schema, inst.config))
  const [touched, setTouched] = useState<Set<string>>(() => new Set())
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [other, setOther] = useState<string[]>([])
  const [test, setTest] = useState<TestState>({ phase: "idle" })
  const [busy, setBusy] = useState(false)
  const [saved, setSaved] = useState<string | null>(null)
  const [del, setDel] = useState(false)
  const reselect = ro ? (inst.reselect ?? []) : secretsToReselect(schema, values, inst.secretHosts, touched)
  const picker = hasPicker(schema.fields)
  const sel = useMemo(() => (picker ? selectionFromValues(values) : emptySelection()), [picker, values])
  const [picking, setPicking] = useState(false)
  const [cat, setCat] = useState<CatalogState>({ phase: "idle" })
  const mapNodes = useMapNodes()
  const defaultNode = String(values.default_node ?? "")
  const openPicker = async () => {
    if (cat.phase === "done") return setPicking(true)
    let config: Record<string, unknown> = {}
    if (!ro) {
      const c = patchBody()
      if (!c) return
      config = c
    }
    setCat({ phase: "loading" })
    const r = await postJSON("/api/integrations/catalog", { id: inst.id, config })
    if (r.ok) {
      setCat({ phase: "done", answer: r.data as CatalogAnswer })
      setPicking(true)
    } else setCat({ phase: "failed", error: r.error })
  }
  const setSel = (next: Selection) => {
    setValues((v) => ({ ...v, ...selectionToValues(next) }))
    setSaved(null)
  }
  const touch = (k: string) => setTouched((t) => new Set(t).add(k))

  const fail = (text: string) => {
    const f = fieldErrors(text)
    setErrors(f.byField)
    setOther(f.rest)
  }
  const patchBody = () => {
    const { config, errors: e } = buildConfig(schema, values, { saved: inst.config, touched })
    setErrors(e)
    setOther([])
    if (Object.keys(e).length) return null
    return config
  }
  const runTest = async () => {
    setTest({ phase: "testing" })
    let r
    if (ro) r = await postJSON(`/api/integrations/${encodeURIComponent(inst.id)}/test`, {})
    else {
      const config = patchBody()
      if (!config) return setTest({ phase: "idle" })
      r = await postJSON("/api/integrations/test", { id: inst.id, config })
    }
    if (r.ok) setTest({ phase: "done", answer: r.data as TestAnswer, at: new Date().toISOString() })
    else if (r.status === 400) {
      setTest({ phase: "idle" })
      fail(r.error)
    } else setTest({ phase: "failed", error: r.error })
  }
  const save = async () => {
    const config = patchBody()
    if (!config) return
    setBusy(true)
    const body: Record<string, unknown> = { config }
    if (name !== inst.name) body.name = name
    if (enabled !== inst.enabled) body.enabled = enabled
    const r = await postJSON(`/api/integrations/${encodeURIComponent(inst.id)}`, body, "PATCH")
    setBusy(false)
    if (r.ok) {
      setTouched(new Set())
      setSaved(new Date().toISOString())
    } else fail(r.error)
  }
  const reload = async () => {
    setBusy(true)
    const r = await postJSON(`/api/integrations/${encodeURIComponent(inst.id)}/reload`, {})
    setBusy(false)
    if (!r.ok) setOther([r.error])
  }
  const remove = async (nodes: "keep" | "forget") => {
    setBusy(true)
    const r = await postJSON(`/api/integrations/${encodeURIComponent(inst.id)}?nodes=${nodes}`, undefined, "DELETE")
    setBusy(false)
    if (r.ok) onClose()
    else setOther([r.error])
  }

  if (picking && cat.phase === "done") {
    return (
      <Modal label={`${inst.name}: choose entities`} onClose={onClose} full>
        <DialogHead icon={type?.icon} title={`${inst.name}: choose what to ingest`} onClose={onClose}>
          <span className="font-mono text-[0.75rem] text-ink-3">{inst.id}</span>
        </DialogHead>
        <HAPicker answer={cat.answer} sel={sel} onChange={ro ? () => {} : setSel} defaultNode={defaultNode} mapNodes={mapNodes} />
        <div className="flex flex-wrap items-center gap-2 border-t border-rule px-4 py-3">
          <p className="text-[0.8125rem] text-ink-2">{ro ? "Read-only: this instance comes from the config file." : "Changes are kept when you go back; Save applies them."}</p>
          <span className="ml-auto" />
          <Button size="sm" className="bg-ink text-surface hover:bg-ink/85" onClick={() => setPicking(false)}>
            <ArrowLeft />
            Back to settings
          </Button>
        </div>
      </Modal>
    )
  }

  return (
    <Modal label={inst.name} onClose={onClose}>
      <DialogHead icon={type?.icon} title={inst.name} onClose={onClose}>
        <span className="font-mono text-[0.75rem] text-ink-3">{inst.id}</span>
        {inst.managedBy === "file" && <Stamp>config file</Stamp>}
      </DialogHead>
      <div className="grid gap-5 overflow-y-auto p-4">
        <HealthPanel inst={inst} broker={broker} />
        {inst.type === "push" && <PushInbox inst={inst} />}
        {inst.managedBy === "file" && (
          <p className="text-sm text-ink-2">
            Declared under <span className="font-mono">integrations.instances</span> in the config file. Change it there and restart Panopticon.
          </p>
        )}
        {!type && <ErrorBox lines={[`The type ${inst.type} is not built into this Panopticon, so it cannot run or be edited.`]} />}
        <div className="grid gap-4">
          {!ro && (
            <>
              <FormField id="e-name" label="Name">
                {(a) => <Input {...a} mono={false} value={name} onChange={(e) => setName(e.target.value)} className="text-[0.875rem]" />}
              </FormField>
              {broker && <DefaultBroker broker={broker} onChanged={onBrokersChanged} />}
              <div className="flex items-center gap-2">
                <Switch id="e-enabled" checked={enabled} onCheckedChange={setEnabled} className="-ml-1.5" />
                <label htmlFor="e-enabled" className="text-sm font-semibold">
                  {enabled ? "On" : "Off"}
                </label>
                <span className="text-[0.75rem] text-ink-3">An instance that is off keeps its nodes and stops reporting</span>
              </div>
            </>
          )}
          <ConfigForm
            schema={schema}
            values={values}
            onChange={(k, v) => {
              setValues((s) => ({ ...s, [k]: v }))
              if (schema.fields.find((f) => f.key === k)?.type === "secret_ref") touch(k)
              setSaved(null)
            }}
            errors={errors}
            refs={refs.data}
            instanceId={inst.id}
            readOnly={ro}
            reselect={reselect}
            onReselect={ro ? undefined : touch}
            extra={
              picker && (
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2 border border-rule-strong px-3 py-2.5">
              <ListChecks aria-hidden className="size-4 shrink-0 text-ink-2" />
              <div className="min-w-0 flex-1">
                <p className="text-sm font-semibold">Entities</p>
                <p className="text-[0.8125rem] text-ink-2">
                  {selectionLine(sel)}
                  {cat.phase === "done" && (() => {
                    const sum = summarize(cat.answer.data, sel, new Map(cat.answer.nodes.map((x) => [x.ext, x])), defaultNode)
                    return `; ${sum.entities} ${sum.entities === 1 ? "entity" : "entities"} on ${sum.nodes} ${sum.nodes === 1 ? "node" : "nodes"}`
                  })()}
                </p>
              </div>
              <Button variant="outline" size="sm" onClick={openPicker} disabled={cat.phase === "loading" || (!ro && reselect.length > 0)}>
                {cat.phase === "loading" ? "Reading" : ro ? "Show entities" : "Choose entities"}
              </Button>
              {cat.phase === "failed" && (
                <div className="w-full">
                  <ErrorBox lines={[cat.error]} />
                </div>
              )}
            </div>
              )
            }
          />
        </div>
        {type && <TestBlock state={test} onTest={runTest} disabled={!ro && reselect.length > 0} host={testHost(schema, values)} />}
        {other.length > 0 && <ErrorBox lines={other} />}
        {del && (
          <div role="alertdialog" aria-labelledby="del-int-h" className="border border-blaze p-3">
            <p id="del-int-h" className="font-semibold">
              Delete {inst.name}?
            </p>
            <p className="mt-1 text-sm text-ink-2">
              {inst.health.nodes === 0
                ? "It has no nodes on the map."
                : `Its ${inst.health.nodes} ${inst.health.nodes === 1 ? "node stays" : "nodes stay"} on the map as manual nodes, or ${inst.health.nodes === 1 ? "is" : "are"} forgotten with their items and issues. Nodes with edits on the map are kept either way.`}
            </p>
            <div className="mt-2 flex flex-wrap gap-2">
              <Button size="sm" variant="outline" onClick={() => remove("keep")} disabled={busy}>
                Delete, keep nodes
              </Button>
              <Button size="sm" variant="outline" className="border-blaze text-blaze hover:border-blaze" onClick={() => remove("forget")} disabled={busy}>
                Delete and forget nodes
              </Button>
              <Button size="sm" variant="ghost" onClick={() => setDel(false)}>
                Cancel
              </Button>
            </div>
          </div>
        )}
      </div>
      <div className="flex flex-wrap items-center gap-2 border-t border-rule px-4 py-3">
        {!ro && !del && (
          <Button variant="ghost" size="sm" className="text-blaze hover:text-blaze" onClick={() => setDel(true)}>
            Delete
          </Button>
        )}
        {type && (
          <Button variant="outline" size="sm" onClick={reload} disabled={busy} title="Restart it and read file: secrets again">
            <RotateCw />
            Reload
          </Button>
        )}
        {saved && (
          <p role="status" className="text-[0.8125rem] text-ink-2">
            Saved at {clock(saved)}, restarted
          </p>
        )}
        <span className="ml-auto" />
        <Button variant="outline" size="sm" onClick={onClose}>
          {ro ? "Close" : "Cancel"}
        </Button>
        {!ro && (
          <Button size="sm" className="bg-ink text-surface hover:bg-ink/85" onClick={save} disabled={busy || reselect.length > 0}>
            Save
          </Button>
        )}
      </div>
    </Modal>
  )
}

function HealthPanel({ inst, broker }: { inst: Instance; broker?: BrokerView }) {
  const h = inst.health
  const line = broker && inst.enabled ? brokerStatus(broker) : healthLine(h)
  const lastMessage = broker?.lastMessageAt ?? h.lastMessageAt
  const errs = h.errors ?? []
  return (
    <div className="border border-rule-strong">
      <dl className="grid grid-cols-[6.5rem_minmax(0,1fr)] gap-x-3 gap-y-1 px-3 py-2.5 text-sm sm:grid-cols-[8rem_minmax(0,1fr)]">
        <dt className="text-ink-2">Health</dt>
        <dd className={cn("[overflow-wrap:anywhere]", TONE_CLASS[line.tone])}>{line.text}</dd>
        {!broker && (
          <>
            <dt className="text-ink-2">Brings in</dt>
            <dd className="tabular">{countsLine(h)}</dd>
          </>
        )}
        {broker && (
          <>
            <dt className="text-ink-2">Connection</dt>
            <dd className="tabular">{!inst.enabled ? "switched off" : broker.connected ? "connected" : "not connected"}</dd>
          </>
        )}
        {(broker || lastMessage) && (
          <>
            <dt className="text-ink-2">Last message</dt>
            <dd className="tabular font-mono text-[0.8125rem]">{lastMessage ? `${clock(lastMessage)}, ${lastMessageText(lastMessage).replace(/^last message /, "")}` : "none yet"}</dd>
          </>
        )}
        {broker?.lastError && (
          <>
            <dt className="text-ink-2">Last error</dt>
            <dd className="text-[0.8125rem] [overflow-wrap:anywhere]">{broker.lastError}</dd>
          </>
        )}
        {!broker && (
          <>
            <dt className="text-ink-2">Last success</dt>
            <dd className="tabular font-mono text-[0.8125rem]">{h.lastOkAt ? `${clock(h.lastOkAt)}, ${ago(h.lastOkAt)}${ago(h.lastOkAt) === "now" ? "" : " ago"}` : "never"}</dd>
          </>
        )}
        {h.lastRunMs > 0 && (
          <>
            <dt className="text-ink-2">Last poll took</dt>
            <dd className="tabular font-mono text-[0.8125rem]">{h.lastRunMs} ms</dd>
          </>
        )}
      </dl>
      {errs.length > 0 && (
        <details className="border-t border-rule px-3 py-2">
          <summary className="cursor-pointer text-[0.8125rem] font-semibold text-ink-2 hover:text-ink">
            Recent errors <span className="tabular font-mono">({errs.length})</span>
          </summary>
          <ol className="mt-2 grid max-h-48 gap-1 overflow-y-auto">
            {errs.map((e, i) => (
              <li key={i} className="grid grid-cols-[4.5rem_minmax(0,1fr)] gap-2 text-[0.8125rem]">
                <span className="tabular font-mono text-ink-2">{clock(e.at)}</span>
                <span className="break-words">{e.error}</span>
              </li>
            ))}
          </ol>
        </details>
      )}
    </div>
  )
}

// PushInbox lists the last pushes a push instance received, newest first.
function PushInbox({ inst }: { inst: Instance }) {
  const [tick, setTick] = useState(0)
  useEffect(() => {
    const t = setInterval(() => setTick((n) => n + 1), 10_000)
    return () => clearInterval(t)
  }, [])
  const { data, error, signedOut } = useJSON<Receipt[]>(`/api/integrations/${encodeURIComponent(inst.id)}/receipts`, tick)
  const url = pushUrl(location.origin, inst.id)
  const sender = String(inst.config.sender ?? "")
  return (
    <section aria-labelledby="push-inbox-h" className="border border-rule-strong">
      <div className="flex flex-wrap items-center gap-x-2 border-b border-rule px-3 py-1.5">
        <h3 id="push-inbox-h" className="text-sm font-bold whitespace-nowrap">
          Pushes received
        </h3>
        {data && data.length > 0 && <span className="tabular font-mono text-[0.8125rem] whitespace-nowrap text-ink-2">last {data.length}</span>}
        <Button variant="ghost" size="sm" className="ml-auto" onClick={() => setTick((n) => n + 1)} title="Read the list again">
          <RotateCw />
          Refresh
        </Button>
      </div>
      {signedOut && <SignInAgain />}
      {error && !signedOut && <p className="px-3 py-2.5 text-sm text-blaze">Could not read the pushes: {error}</p>}
      {data && data.length === 0 && (
        <div className="grid gap-1.5 px-3 py-3 text-sm">
          <p className="font-semibold">Nothing received yet</p>
          <p className="text-ink-2">
            Send a first payload with <span className="font-mono">POST</span> to the address below, with the bearer token of the ingest sender{" "}
            {sender ? <span className="font-mono">{sender}</span> : "this instance names"}. The token is not shown here.
          </p>
          <p className="break-all border border-rule bg-sunk px-2 py-1.5 font-mono text-[0.8125rem]">{url}</p>
        </div>
      )}
      {data && data.length > 0 && (
        <ol className="divide-y divide-rule">
          {data.map((r) => (
            <ReceiptRow key={r.id} r={r} />
          ))}
        </ol>
      )}
    </section>
  )
}

function ReceiptRow({ r }: { r: Receipt }) {
  const Mark = r.accepted ? CircleCheck : CircleX
  const when = ago(r.at)
  return (
    <li className="px-3 py-2">
      <div className="grid grid-cols-[minmax(0,1fr)_auto] items-baseline gap-x-3 gap-y-0.5 sm:grid-cols-[7rem_minmax(0,1fr)_auto]">
        <span className={cn("inline-flex items-center gap-1.5 text-sm", r.accepted ? "font-semibold text-ink" : "font-bold text-blaze")}>
          <Mark aria-hidden className="size-4 shrink-0" />
          {r.accepted ? "Accepted" : "Rejected"}
        </span>
        <span className="tabular order-last col-span-2 font-mono text-[0.8125rem] text-ink-2 sm:order-none sm:col-span-1">
          {clock(r.at)}, {when === "now" ? "now" : `${when} ago`}
        </span>
        <span className="tabular font-mono text-[0.8125rem] text-ink-2">{sizeText(r.size)}</span>
      </div>
      <p className={cn("mt-1 text-[0.8125rem] [overflow-wrap:anywhere]", r.accepted ? "text-ink-2" : "text-blaze")}>
        {r.accepted ? receiptEffect(r) : r.error || "Refused"}
      </p>
      {r.accepted && r.waiting && r.waiting.length > 0 && (
        <p className="mt-0.5 text-[0.8125rem] text-ink-2 [overflow-wrap:anywhere]">
          Waiting: <span className="font-mono">{r.waiting.join(", ")}</span>
          {r.waitingCount > r.waiting.length && ` and ${r.waitingCount - r.waiting.length} more`}
        </p>
      )}
      <details className="mt-1">
        <summary className="cursor-pointer text-[0.8125rem] font-semibold text-ink-2 hover:text-ink">
          Payload{r.truncated ? ", first 2 KB" : ""}
          {r.sender && <span className="font-normal"> from {r.sender}</span>}
        </summary>
        <pre className="mt-1 max-h-60 overflow-auto border border-rule bg-sunk p-2 font-mono text-xs leading-snug whitespace-pre-wrap break-all">
          {previewText(r) || "(empty body)"}
          {r.truncated ? "\n..." : ""}
        </pre>
      </details>
    </li>
  )
}
