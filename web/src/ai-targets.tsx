import { useState, type ReactNode } from "react"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Dialog } from "@/components/ui/dialog"
import { Select } from "@/components/ui/input"
import { SignInAgain } from "@/components/sign-in-again"
import { LoadFailure } from "@/components/load-failure"
import { TargetEditor } from "@/ai-target-editor"
import { AllowDialog, AllowDialogView } from "@/components/allow-dialog"
import { useJSON } from "@/lib/data"
import { stamp, type ConfigDoc } from "@/lib/config"
import { TARGET_TYPES, TYPE_LABEL, allowOf, allowProposal, call, capNote, formOf, isType, targetHost, targetUrl, type Allow, type Proposal, type TargetType, type TargetView } from "@/lib/ai"

// Settings > AI targets: where the model-backed tasks run. A target is saved
// in the database and edited in place.

const TARGETS_INTRO = "Where the AI tasks run: a coding agent reached over SSH, a model API, a webhook or an MQTT topic. Tasks pick from these in their own order."

const obj = (v: unknown): Record<string, unknown> => (v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : {})
const str = (v: unknown): string => (v === undefined || v === null ? "" : String(v))

// capLine is the cap of a target in one line. A target whose cost is unknown
// counts runs only, and says so here; the editor has the full sentence.
export function capLine(v: TargetView): string {
  const cfg = v.config
  const cap = Number(cfg.daily_cap_usd)
  const type = str(cfg.type)
  const unmetered = isType(type) && capNote(type, formOf(cfg)) !== null
  const parts: string[] = []
  if (cap > 0) parts.push(`cap USD ${cap.toFixed(2)} per day${unmetered ? ", not enforced" : ""}`)
  else parts.push(unmetered ? "no cap (runs counted, cost unknown)" : "no cap")
  if (unmetered && cap > 0) parts.push("counts runs only")
  if (typeof v.spendTodayUsd === "number") parts.push(`USD ${v.spendTodayUsd.toFixed(2)} today`)
  return parts.join(", ")
}

// storedLine is the right-hand column of a saved target.
export function storedLine(v: Pick<TargetView, "updatedAt" | "updatedBy">): string {
  const by = v.updatedBy ? `by ${v.updatedBy}` : ""
  if (v.updatedAt) return `stored, ${stamp(v.updatedAt)}${by ? ` ${by}` : ""}`
  return by ? `stored ${by}` : "stored"
}

// whatLine is where the target runs, in one line of Mono.
export function whatLine(cfg: Record<string, unknown>): string {
  const type = str(cfg.type)
  if (type === "ssh-agent") {
    const s = obj(cfg.ssh)
    return `${str(s.user) ? `${str(s.user)}@` : ""}${str(s.host)}${s.port ? `:${str(s.port)}` : ""}`
  }
  if (type === "webhook") return targetHost(cfg) || str(obj(cfg.webhook).url)
  if (type === "mqtt") return str(obj(cfg.mqtt).prefix)
  const a = obj(cfg.api)
  return [str(a.model), targetHost(cfg) && `at ${targetHost(cfg)}`, str(a.tools) === "read-write" ? "tools read-write" : str(a.tools) === "off" ? "tools off" : ""].filter(Boolean).join("  ")
}

function Stamp({ children }: { children: ReactNode }) {
  return <span className="inline-block border border-rule-strong px-1.5 py-px font-mono text-[0.6875rem] tracking-[0.04em] text-ink-2">{children}</span>
}

type RowProps = {
  v: TargetView
  open: boolean
  proposal: Proposal | null
  onEdit: () => void
  onRemove: () => void
  onAllow: () => void
  children?: ReactNode
}

// TargetRow is one target.
export function TargetRow({ v, open, proposal, onEdit, onRemove, onAllow, children }: RowProps) {
  const cfg = v.config
  const type = str(cfg.type)
  const on = cfg.enabled === true
  return (
    <li className="border-b border-rule px-3 py-2.5 last:border-b-0">
      <div className="grid gap-x-4 gap-y-1 md:grid-cols-[minmax(0,15rem)_minmax(0,1fr)_minmax(0,14rem)]">
        <div className="min-w-0">
          <p className="break-all font-mono text-[0.8125rem] font-semibold">{v.id}</p>
          <p className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[0.75rem] text-ink-2">
            {isType(type) ? TYPE_LABEL[type] : type}
            {on ? <Badge>on</Badge> : <Badge className="border-rule text-ink-3">off</Badge>}
          </p>
        </div>
        <div className="min-w-0">
          {str(cfg.name) && <p className="text-[0.875rem] font-semibold">{str(cfg.name)}</p>}
          <p className="break-words font-mono text-[0.75rem] text-ink-2">{whatLine(cfg)}</p>
          <p className="mt-0.5 font-mono text-[0.75rem] text-ink-2 tabular">{capLine(v)}</p>
          {type === "ssh-agent" && <p className="mt-0.5 text-[0.75rem] text-ink-3">{v.pinnedFingerprint ? (
            <>
              host key pinned <span className="break-all font-mono">{v.pinnedFingerprint}</span>
            </>
          ) : (
            "host key not pinned"
          )}</p>}
          {isType(type) && type !== "ssh-agent" && type !== "mqtt" && type !== "webhook" && type !== "ollama" && type !== "openai-compatible" && <p className="mt-0.5 text-[0.75rem] text-ink-3">{v.apiKeySet ? "key stored" : "no stored key"}</p>}
          {v.error && (
            <p role="alert" className="mt-0.5 text-[0.8125rem] font-semibold text-blaze">
              Not used: {v.error}
            </p>
          )}
          {proposal && on && (
            <p className="mt-0.5 text-[0.8125rem] text-ochre">
              {proposal.reason}. Calls to it may be refused.{" "}
              {proposal.entry && (
                <button type="button" className="font-semibold underline underline-offset-2" onClick={onAllow}>
                  Add {proposal.entry}
                </button>
              )}
            </p>
          )}
          <div className="mt-1.5 flex flex-wrap gap-2">
            <Button type="button" size="sm" variant="outline" aria-expanded={open} onClick={onEdit}>
              {open ? "Close" : "Edit"}
            </Button>
            <Button type="button" size="sm" variant="ghost" onClick={onRemove}>
              Remove
            </Button>
          </div>
        </div>
        <p className="font-mono text-[0.75rem] text-ink-3 md:text-right">{storedLine(v)}</p>
      </div>
      {children}
    </li>
  )
}

function RemoveDialog({ v, onClose, onDone }: { v: TargetView | null; onClose: () => void; onDone: (msg: string) => void }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const go = async () => {
    if (!v) return
    setBusy(true)
    const r = await call(fetch, "DELETE", targetUrl(v.id))
    setBusy(false)
    if (!r.ok) return setError(r.message)
    setError(null)
    onDone(`${v.id} removed`)
  }
  return (
    <Dialog
      open={v !== null}
      onClose={() => {
        setError(null)
        onClose()
      }}
      title={`Remove ${v?.id ?? "target"}?`}
      footer={
        <div className="ml-auto flex gap-2">
          <Button type="button" variant="outline" size="sm" onClick={onClose} data-autofocus>
            Cancel
          </Button>
          <Button type="button" size="sm" className="bg-blaze text-surface hover:bg-blaze/88" disabled={busy} onClick={go}>
            Remove target
          </Button>
        </div>
      }
    >
      <div className="space-y-2 p-4 text-sm text-ink-2">
        <p>The target, its stored keys and its place in the task lists are removed. Past spend stays in the history.</p>
        {error && (
          <p role="alert" className="font-semibold text-blaze">
            {error}
          </p>
        )}
      </div>
    </Dialog>
  )
}

// The dialog lives in a shared component; the tests of this page import it from here.
export { AllowDialog, AllowDialogView }

export type PageProps = {
  targets: TargetView[]
  secretsAvailable: boolean
  secretsReason: string
  allow: Allow
  onChanged: () => void
}

// TargetsPage is the page with everything it shows passed in.
export function TargetsPage({ targets, secretsAvailable, secretsReason, allow, onChanged }: PageProps) {
  const [editing, setEditing] = useState<string | null>(null)
  const [adding, setAdding] = useState<TargetType | "">("")
  const [pick, setPick] = useState<TargetType>("anthropic")
  const [notice, setNotice] = useState<string | null>(null)
  const [removing, setRemoving] = useState<TargetView | null>(null)
  const [propose, setPropose] = useState<Proposal | null>(null)
  const missing = (v: TargetView): Proposal | null => {
    const h = targetHost(v.config)
    return h ? allowProposal(h, allow.list) : null
  }
  const offer = (host: string) => {
    const p = host ? allowProposal(host, allow.list) : null
    if (p?.entry) setPropose(p)
  }
  return (
    <section aria-labelledby="ai-targets-h" className="min-w-0 max-w-[60rem]">
      <div className="mb-4">
        <h2 id="ai-targets-h" className="text-xl font-bold tracking-[-0.01em]">
          AI targets
        </h2>
        <p className="mt-0.5 text-sm text-ink-2">{TARGETS_INTRO}</p>
      </div>
      {notice && (
        <p role="status" className="mb-4 border border-rule-strong bg-surface p-3 text-sm text-ink-2">
          {notice}
        </p>
      )}
      <div className="border border-rule-strong bg-surface">
        {targets.length === 0 ? (
          <div className="px-4 py-3">
            <p className="text-[0.9375rem] font-semibold">No AI targets</p>
            <p className="mt-0.5 text-sm text-ink-2">Add one below: tasks run only on targets listed here.</p>
          </div>
        ) : (
          <ul>
            {targets.map((v) => (
              <TargetRow
                key={`${v.source}:${v.id}`}
                v={v}
                open={editing === v.id}
                proposal={missing(v)}
                onEdit={() => setEditing(editing === v.id ? null : v.id)}
                onRemove={() => setRemoving(v)}
                onAllow={() => setPropose(missing(v))}
              >
                {editing === v.id && isType(v.config.type) && (
                  <TargetEditor
                    key={v.updatedAt ?? v.id}
                    type={v.config.type}
                    view={v}
                    takenIds={targets.map((x) => x.id)}
                    secretsAvailable={secretsAvailable}
                    secretsReason={secretsReason}
                    onChanged={onChanged}
                    onCancel={() => setEditing(null)}
                    onSaved={(id, host, note) => {
                      setNotice(note ?? `${id} saved`)
                      setEditing(null)
                      onChanged()
                      offer(host)
                    }}
                  />
                )}
              </TargetRow>
            ))}
          </ul>
        )}
        <div className="border-t border-rule px-3 py-3">
          {adding === "" ? (
            <div className="flex flex-wrap items-center gap-2">
              <label htmlFor="ai-new-type" className="text-[0.8125rem] font-semibold text-ink-2">
                Type
              </label>
              <Select id="ai-new-type" value={pick} onChange={(e) => setPick(e.target.value as TargetType)} className="max-w-[18rem]">
                {TARGET_TYPES.map((t) => (
                  <option key={t} value={t}>
                    {TYPE_LABEL[t]}
                  </option>
                ))}
              </Select>
              <Button type="button" size="sm" variant="outline" onClick={() => setAdding(pick)}>
                Add target
              </Button>
            </div>
          ) : (
            <div>
              <h3 className="text-[0.9375rem] font-bold">New {TYPE_LABEL[adding].toLowerCase()} target</h3>
              <TargetEditor
                type={adding}
                view={null}
                takenIds={targets.map((x) => x.id)}
                secretsAvailable={secretsAvailable}
                secretsReason={secretsReason}
                onChanged={onChanged}
                onCancel={() => setAdding("")}
                onSaved={(id, host, note) => {
                  setNotice(note ?? `${id} saved`)
                  setAdding("")
                  onChanged()
                  offer(host)
                }}
              />
            </div>
          )}
        </div>
      </div>
      <RemoveDialog
        v={removing}
        onClose={() => setRemoving(null)}
        onDone={(m) => {
          setRemoving(null)
          setNotice(m)
          onChanged()
        }}
      />
      <AllowDialog
        proposal={propose}
        allow={allow}
        onClose={() => setPropose(null)}
        onAdded={() => {
          setNotice(`${propose?.entry} added to network.allow`)
          setPropose(null)
          onChanged()
        }}
      />
      <p className="mt-4 text-[0.75rem] text-ink-3">
        <Stamp>ai.targets</Stamp> Targets are stored in the database. Tasks pick from them in their own order.
      </p>
    </section>
  )
}

export function AiTargetsSection({ tick }: { tick: number }) {
  const [version, setVersion] = useState(0)
  const t = useJSON<{ targets: TargetView[] }>("/api/ai/targets", tick + version * 1000003)
  const c = useJSON<ConfigDoc>("/api/config", tick + version * 1000003)
  if (t.signedOut || c.signedOut) return <SignInAgain />
  const failure = t.error ?? c.error
  if (failure) return <LoadFailure id="ai-targets-h" title="AI targets" intro={TARGETS_INTRO} what="the AI targets" message={failure} />
  if (!t.data || !c.data) return <span aria-hidden className="skeleton h-40!" />
  const allow = allowOf(c.data.values)
  return <TargetsPage targets={t.data.targets} secretsAvailable={c.data.secretsAvailable} secretsReason={c.data.secretsReason} allow={allow} onChanged={() => setVersion((v) => v + 1)} />
}
