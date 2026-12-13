import { useEffect, useRef, useState, type ReactNode } from "react"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Dialog } from "@/components/ui/dialog"
import { Select } from "@/components/ui/input"
import { CopyButton } from "@/components/copy-button"
import { SignInAgain } from "@/components/sign-in-again"
import { LoadFailure } from "@/components/load-failure"
import { TargetEditor } from "@/ai-target-editor"
import { useJSON } from "@/lib/data"
import { BAD_SECRETS_KEY, NO_SECRETS_KEY, stamp, type ConfigDoc } from "@/lib/config"
import { TARGET_TYPES, TYPE_LABEL, allowProposal, allowQuestion, call, capNote, formOf, isType, targetHost, targetUrl, type Proposal, type TargetType, type TargetView } from "@/lib/ai"

// Settings > AI targets: where the model-backed tasks run. A target from the
// config file is read only here; a saved one is edited in place.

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
  shadowed: boolean
  open: boolean
  proposal: Proposal | null
  secretsAvailable: boolean
  secretsReason: string
  onEdit: () => void
  onRemove: () => void
  onMove: () => void
  onAllow: () => void
  children?: ReactNode
}

// TargetRow is one target. A file target has no input: it shows its source and
// the way to change it.
export function TargetRow({ v, shadowed, open, proposal, secretsAvailable, secretsReason, onEdit, onRemove, onMove, onAllow, children }: RowProps) {
  const cfg = v.config
  const type = str(cfg.type)
  const file = v.source === "file"
  const hidden = v.hidden && !file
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
          {file && <p className="mt-1 text-[0.8125rem] text-ink-2">Set in the config file (<span className="font-mono">ai.targets</span>). Change it there</p>}
          {file && shadowed && <p className="mt-0.5 text-[0.8125rem] text-ink-2">A saved target with this id is hidden behind this one. Its spend history stays on the id</p>}
          {hidden && <p className="mt-0.5 text-[0.8125rem] text-ink-2">Hidden: the config file declares a target with this id. Delete that entry to use this one</p>}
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
            {!file && !hidden && (
              <Button type="button" size="sm" variant="outline" aria-expanded={open} onClick={onEdit}>
                {open ? "Close" : "Edit"}
              </Button>
            )}
            {!file && (
              <Button type="button" size="sm" variant={hidden ? "outline" : "ghost"} onClick={onRemove}>
                Remove
              </Button>
            )}
            {file && type === "ssh-agent" && (
              <Button type="button" size="sm" variant="outline" disabled={!secretsAvailable} onClick={onMove}>
                Move to database
              </Button>
            )}
          </div>
          {file && type === "ssh-agent" && !secretsAvailable && <p className="mt-1 text-[0.8125rem] text-ink-2">{secretsReason === "invalid" ? BAD_SECRETS_KEY : NO_SECRETS_KEY}</p>}
        </div>
        <p className="font-mono text-[0.75rem] text-ink-3 md:text-right">{file ? "file: ai.targets" : storedLine(v)}</p>
      </div>
      {children}
    </li>
  )
}

type Allow = { list: string[]; editable: boolean; source: string }

// AllowDialog asks before a host joins network.allow. Nothing is added unless
// the user confirms.
export function AllowDialog({ proposal, allow, onClose, onAdded }: { proposal: Proposal | null; allow: Allow; onClose: () => void; onAdded: () => void }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const add = async () => {
    if (!proposal?.entry) return
    setBusy(true)
    const r = await call(fetch, "PUT", "/api/config/network", { "network.allow": [...allow.list, proposal.entry] })
    setBusy(false)
    if (!r.ok) return setError(r.message)
    setError(null)
    onAdded()
  }
  const close = () => {
    setError(null)
    onClose()
  }
  return <AllowDialogView proposal={proposal} allow={allow} busy={busy} error={error} onClose={close} onAdd={add} />
}

// AllowDialogView is the dialog itself. Cancel, Escape and the close button
// all leave through onClose.
export function AllowDialogView({ proposal, allow, busy, error, onClose, onAdd }: { proposal: Proposal | null; allow: Allow; busy: boolean; error: string | null; onClose: () => void; onAdd: () => void }) {
  return (
    <Dialog
      open={proposal !== null}
      onClose={onClose}
      title={proposal?.entry ? allowQuestion(proposal.entry) : ""}
      footer={
        <div className="ml-auto flex gap-2">
          <Button type="button" variant="outline" size="sm" onClick={onClose} data-autofocus>
            {allow.editable ? "Cancel" : "Close"}
          </Button>
          {allow.editable && (
            <Button type="button" size="sm" disabled={busy} onClick={onAdd}>
              Add to network.allow
            </Button>
          )}
        </div>
      }
    >
      <div className="space-y-2 p-4 text-sm text-ink-2">
        <p>
          Panopticon calls out only to hosts in <span className="font-mono">network.allow</span>. This target talks to <span className="font-mono text-ink">{proposal?.host}</span>.
        </p>
        {proposal && proposal.entry !== proposal.host && <p>{proposal.reason}.</p>}
        {allow.editable ? <p>Nothing is added unless you confirm. Calls to the target may be refused until the host is listed.</p> : <p>network.allow is set in the {allow.source === "env" ? "environment" : "config file"}. Add the host there.</p>}
        {error && (
          <p role="alert" className="font-semibold text-blaze">
            {error}
          </p>
        )}
      </div>
    </Dialog>
  )
}

function MoveDialog({ v, onClose, onDone }: { v: TargetView | null; onClose: () => void; onDone: () => void }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [lines, setLines] = useState<string | null>(null)
  const done = useRef<HTMLButtonElement>(null)
  // The dialog opened on Cancel; once the lines show, Done takes the focus.
  useEffect(() => {
    if (lines !== null) done.current?.focus()
  }, [lines])
  const close = () => {
    const moved = lines !== null
    setLines(null)
    setError(null)
    onClose()
    if (moved) onDone()
  }
  const go = async () => {
    if (!v) return
    setBusy(true)
    setError(null)
    const r = await call<{ deleteFromConfigFile: string }>(fetch, "POST", targetUrl(v.id, "/move-to-db"))
    setBusy(false)
    if (!r.ok) return setError(r.message)
    setLines(r.data.deleteFromConfigFile || "")
  }
  return (
    <Dialog
      open={v !== null}
      onClose={close}
      title={lines === null ? `Move ${v?.id ?? ""} to the database?` : `Delete this from the config file`}
      footer={
        lines === null ? (
          <div className="ml-auto flex gap-2">
            <Button type="button" variant="outline" size="sm" onClick={close} data-autofocus>
              Cancel
            </Button>
            <Button type="button" size="sm" disabled={busy} onClick={go}>
              {busy ? "Moving" : "Move to database"}
            </Button>
          </div>
        ) : (
          <div className="ml-auto flex gap-2">
            <CopyButton text={lines} label="Copy" />
            <Button ref={done} type="button" size="sm" onClick={close} data-autofocus>
              Done
            </Button>
          </div>
        )
      }
    >
      <div className="space-y-2 p-4 text-sm text-ink-2">
        {lines === null ? (
          <>
            <p>Panopticon reads the key file and the known_hosts of this target on its own host, stores the key sealed and pins the host key. The key file is not changed.</p>
            <p>The target in the config file stays in use until you delete its lines and reload.</p>
          </>
        ) : (
          <>
            <p>The key and the host key are stored. Until these lines are deleted, the config file&apos;s target is the one in use, and the saved one stays hidden.</p>
            <pre className="max-h-64 overflow-auto border border-rule-strong bg-sunk p-2.5 font-mono text-[0.75rem] whitespace-pre-wrap text-ink">{lines}</pre>
          </>
        )}
        {error && (
          <p role="alert" className="font-semibold text-blaze">
            {error}
          </p>
        )}
      </div>
    </Dialog>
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
        <p>The target, its stored keys and its place in the task lists are removed. A target from the config file stays. Past spend stays in the history.</p>
        {error && (
          <p role="alert" className="font-semibold text-blaze">
            {error}
          </p>
        )}
      </div>
    </Dialog>
  )
}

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
  const [moving, setMoving] = useState<TargetView | null>(null)
  const [propose, setPropose] = useState<Proposal | null>(null)
  const missing = (v: TargetView): Proposal | null => {
    const h = targetHost(v.config)
    return h ? allowProposal(h, allow.list) : null
  }
  const offer = (host: string) => {
    const p = host ? allowProposal(host, allow.list) : null
    if (p?.entry) setPropose(p)
  }
  const editable = (v: TargetView) => v.source === "db" && !v.hidden
  const shadowed = (v: TargetView) => targets.some((x) => x.id === v.id && x.source === "db" && x.hidden)
  const used = (v: TargetView) => !(v.source === "db" && v.hidden)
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
                shadowed={shadowed(v)}
                open={editing === v.id && editable(v)}
                proposal={used(v) ? missing(v) : null}
                secretsAvailable={secretsAvailable}
                secretsReason={secretsReason}
                onEdit={() => setEditing(editing === v.id ? null : v.id)}
                onRemove={() => setRemoving(v)}
                onMove={() => setMoving(v)}
                onAllow={() => setPropose(missing(v))}
              >
                {editing === v.id && editable(v) && isType(v.config.type) && (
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
      <MoveDialog v={moving} onClose={() => setMoving(null)} onDone={onChanged} />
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
        <Stamp>ai.targets</Stamp> A target saved here and one from the config file can share an id: the file one is used.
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
  const a = c.data.values["network.allow"]
  const allow: Allow = {
    list: Array.isArray(a?.value) ? (a.value as unknown[]).map(String) : [],
    editable: !a || a.source === "db" || a.source === "default",
    source: a?.source ?? "default",
  }
  return <TargetsPage targets={t.data.targets} secretsAvailable={c.data.secretsAvailable} secretsReason={c.data.secretsReason} allow={allow} onChanged={() => setVersion((v) => v + 1)} />
}
