import { useId, useState, type ReactNode } from "react"
import { Button } from "@/components/ui/button"
import { Dialog } from "@/components/ui/dialog"
import { Field, Input, Select } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { CopyButton } from "@/components/copy-button"
import { BrokerPicker } from "@/components/broker-picker"
import { NO_SECRETS_KEY, BAD_SECRETS_KEY } from "@/lib/config"
import {
  TYPE_LABEL,
  call,
  capNote,
  checkTarget,
  formOf,
  isApiType,
  isPaid,
  keyedApiType,
  applyToolsChoice,
  hostKeyChanged,
  keyHint as keyHintText,
  keyWillClear,
  pinHostKey,
  rowOf,
  saveTarget,
  targetHost,
  targetUrl,
  hostOf,
  type Form,
  type Problem,
  type TargetType,
  type TargetView,
} from "@/lib/ai"

// One target's editor. It holds no <form>: every action is a button, so the
// page around it stays one form-free list. A new target has no id yet, and the
// key, test and pin actions need a saved target.

type Props = {
  type: TargetType
  view: TargetView | null
  takenIds: string[]
  secretsAvailable: boolean
  secretsReason: string
  // onSaved gets the id and the host the saved target talks to.
  onSaved: (id: string, host: string, note?: string) => void
  onChanged: () => void
  onCancel: () => void
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <fieldset className="min-w-0 border-t border-rule pt-3">
      <legend className="pr-2 text-[0.8125rem] font-bold text-ink">{title}</legend>
      <div className="mt-2 grid items-start gap-x-6 gap-y-3 sm:grid-cols-2">{children}</div>
    </fieldset>
  )
}

function Note({ children, tone = "quiet", id }: { children: ReactNode; tone?: "quiet" | "ochre"; id?: string }) {
  return (
    <p id={id} className={tone === "ochre" ? "text-[0.8125rem] font-semibold text-ochre" : "text-[0.8125rem] text-ink-2"}>
      {children}
    </p>
  )
}

// ToolsConfirm is the second step of choosing read-write. Cancel has focus.
export function ToolsConfirm({ open, onCancel, onConfirm }: { open: boolean; onCancel: () => void; onConfirm: () => void }) {
  return (
    <Dialog
      open={open}
      onClose={onCancel}
      title="Allow this target to write?"
      footer={
        <div className="ml-auto flex gap-2">
          <Button type="button" variant="outline" size="sm" onClick={onCancel} data-autofocus>
            Cancel
          </Button>
          <Button type="button" size="sm" className="bg-blaze text-surface hover:bg-blaze/88" onClick={onConfirm}>
            Allow writes
          </Button>
        </div>
      }
    >
      <div className="space-y-2 p-4 text-sm text-ink-2">
        <p>With read-write, the model may call the tools that change things (the write tools of the connected integrations), not only the ones that read.</p>
        <p>The change is audited with who made it. Read is the safer default.</p>
      </div>
    </Dialog>
  )
}

const priceHint = (type: TargetType): string | undefined =>
  type === "openai-compatible" ? "With a price the endpoint is metered and needs a cap" : type === "anthropic" || type === "openai" ? "Needed unless the model has known prices" : undefined

type Test = { status: string; runner?: string; kinds: string[]; hostKeyFingerprint?: string; message?: string }

// SshActions are the key, test and pin steps of a saved ssh-agent target.
function SshActions({ view, problem, secretsAvailable, secretsReason, onChanged }: { view: TargetView | null; problem: Problem | undefined; secretsAvailable: boolean; secretsReason: string; onChanged: () => void }) {
  const [busy, setBusy] = useState<"" | "key" | "test" | "pin">("")
  const [dialog, setDialog] = useState<"" | "replace" | "key" | "pin">("")
  const [msg, setMsg] = useState<ReactNode>(null)
  const [gen, setGen] = useState<{ line: string; fingerprint: string } | null>(null)
  const [test, setTest] = useState<Test | null>(null)
  const [changed, setChanged] = useState<string | null>(null)
  if (!view || view.source !== "db") return <Note>Save the target first. Then generate its key, test the connection and pin the host key here</Note>
  const id = view.id
  const sshCfg = (view.config.ssh ?? {}) as Record<string, unknown>
  const generate = async () => {
    setDialog("")
    setBusy("key")
    setMsg(null)
    const r = await call<{ authorizedKeysLine: string; fingerprint: string }>(fetch, "POST", targetUrl(id, "/generate-key"))
    setBusy("")
    if (!r.ok) return setMsg(r.message)
    setGen({ line: r.data.authorizedKeysLine, fingerprint: r.data.fingerprint })
    setDialog("key")
    onChanged()
  }
  const runTest = async () => {
    setBusy("test")
    setMsg(null)
    setChanged(null)
    setTest(null)
    const r = await call<Test>(fetch, "POST", targetUrl(id, "/test"))
    setBusy("")
    if (!r.ok) return setMsg(r.message)
    setTest(r.data)
  }
  const seen = test?.hostKeyFingerprint
  const pin = async () => {
    if (!seen) return
    setDialog("")
    setBusy("pin")
    // The pin carries the fingerprint the user was shown. A host that presented
    // another key since the test is refused, and the user tests again.
    const r = await pinHostKey(fetch, id, seen)
    setBusy("")
    if (!r.ok) {
      if (hostKeyChanged(r.message)) {
        setTest(null)
        return setChanged(r.message)
      }
      return setMsg(r.message)
    }
    setMsg(
      <>
        {r.data.repinned ? "Host key pinned again: " : "Host key pinned: "}
        <span className="break-all font-mono text-[0.75rem]">{r.data.fingerprint}</span>
      </>,
    )
    setTest(null)
    onChanged()
  }
  const pinned = view.pinnedFingerprint
  const canPin = !!seen && seen !== pinned
  return (
    <div className="min-w-0 space-y-3 sm:col-span-2">
      <div>
        <p className="text-[0.75rem] font-semibold text-ink-2">Key</p>
        <p className="mt-1 text-[0.8125rem] text-ink-2">{view.sshKeySet ? "A key is stored. Its private half is never shown." : "No key is stored."}</p>
        {!secretsAvailable && <Note>{secretsReason === "invalid" ? BAD_SECRETS_KEY : NO_SECRETS_KEY}</Note>}
        <div className="mt-1.5 flex flex-wrap items-center gap-2">
          <Button type="button" size="sm" variant="outline" disabled={!secretsAvailable || busy !== ""} onClick={() => (view.sshKeySet ? setDialog("replace") : generate())}>
            {busy === "key" ? "Generating" : view.sshKeySet ? "Generate a new key" : "Generate key"}
          </Button>
          <span className="text-[0.75rem] text-ink-3">Save a command first: the key only runs that command</span>
        </div>
        {problem?.field === "key" && <Note tone="ochre">{problem.message}</Note>}
      </div>
      <div>
        <p className="text-[0.75rem] font-semibold text-ink-2">Host key</p>
        <p className="mt-1 break-all font-mono text-[0.75rem] text-ink-2">{pinned ? `pinned ${pinned}` : sshCfg.known_hosts_env ? "known_hosts reference in use" : "not pinned"}</p>
        <div className="mt-1.5 flex flex-wrap items-center gap-2">
          <Button type="button" size="sm" variant="outline" disabled={busy !== ""} onClick={runTest}>
            {busy === "test" ? "Testing" : "Test connection"}
          </Button>
          {canPin && (
            <Button type="button" size="sm" disabled={busy !== ""} onClick={() => setDialog("pin")}>
              Pin this host key
            </Button>
          )}
          <span className="text-[0.75rem] text-ink-3">Tests the saved target</span>
        </div>
        {test && (
          <div role="status" className="mt-2 border border-rule-strong bg-surface p-2.5 text-[0.8125rem]">
            <p className={test.status === "ok" ? "font-semibold" : hostKeyChanged(test.message) ? "font-semibold text-blaze" : "font-semibold text-ochre"}>
              {test.status === "ok" ? `Connected${test.runner ? `: ${test.runner}` : ""}` : test.status === "unpinned" ? "Host key not pinned yet" : "Test failed"}
            </p>
            {(test.status === "unpinned" || test.message) && <p className="mt-0.5 text-ink-2">{test.status === "unpinned" ? "Compare it with the runner host, then pin it" : test.message}</p>}
            {seen && <p className="mt-1 break-all font-mono text-[0.75rem]">host presents {seen}</p>}
            {test.kinds.length > 0 && <p className="mt-1 font-mono text-[0.75rem] text-ink-2">kinds: {test.kinds.join(", ")}</p>}
          </div>
        )}
        {changed && (
          <div role="alert" className="mt-2 border border-blaze bg-blaze-wash p-2.5 text-[0.8125rem]">
            <p className="font-semibold text-blaze">{changed}</p>
            <p className="mt-0.5 text-ink-2">Nothing was pinned. Test the connection again to see the key the host presents now, and compare it with the runner host before you pin it.</p>
          </div>
        )}
        {problem?.field === "pin" && <Note tone="ochre">{problem.message}</Note>}
      </div>
      {msg && (
        <p role="status" className="text-[0.8125rem] text-ink-2">
          {msg}
        </p>
      )}
      <Dialog
        open={dialog === "replace"}
        onClose={() => setDialog("")}
        title="Replace the key?"
        footer={
          <div className="ml-auto flex gap-2">
            <Button type="button" variant="outline" size="sm" onClick={() => setDialog("")} data-autofocus>
              Cancel
            </Button>
            <Button type="button" size="sm" onClick={generate}>
              Generate a new key
            </Button>
          </div>
        }
      >
        <p className="p-4 text-sm text-ink-2">The stored key is replaced. The runner host keeps the old one until you put the new line in its authorized_keys, and until then this target cannot connect.</p>
      </Dialog>
      <Dialog
        open={dialog === "pin"}
        onClose={() => setDialog("")}
        title={pinned ? "Pin a different host key?" : "Pin this host key?"}
        footer={
          <div className="ml-auto flex gap-2">
            <Button type="button" variant="outline" size="sm" onClick={() => setDialog("")} data-autofocus>
              Cancel
            </Button>
            <Button type="button" size="sm" onClick={pin}>
              Pin host key
            </Button>
          </div>
        }
      >
        <div className="space-y-2 p-4 text-sm text-ink-2">
          <p className="break-all font-mono text-[0.8125rem] text-ink">{seen}</p>
          <p>Compare it with the fingerprint on the runner host (ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub). Panopticon connects only to a host that presents this key.</p>
          {pinned && <p className="font-semibold text-ochre">This replaces {pinned}. A changed key can mean the host was reinstalled, or that something sits in between.</p>}
        </div>
      </Dialog>
      <Dialog
        open={dialog === "key" && gen !== null}
        onClose={() => setDialog("")}
        title="Add this line to authorized_keys"
        footer={
          <div className="ml-auto flex gap-2">
            {gen && <CopyButton text={gen.line} label="Copy line" />}
            <Button type="button" size="sm" onClick={() => setDialog("")} data-autofocus>
              Done
            </Button>
          </div>
        }
      >
        <div className="space-y-2 p-4 text-sm text-ink-2">
          <p>On the runner host, in the authorized_keys of the target's user. The line restricts the key to the target's command.</p>
          <pre className="max-h-48 overflow-auto border border-rule-strong bg-sunk p-2.5 font-mono text-[0.75rem] break-all whitespace-pre-wrap text-ink">{gen?.line}</pre>
          <p className="text-[0.75rem] text-ink-3">
            Key fingerprint <span className="break-all font-mono">{gen?.fingerprint}</span>
          </p>
          <p>It is shown now only. The private half stays sealed in Panopticon.</p>
        </div>
      </Dialog>
    </div>
  )
}

export function TargetEditor({ type, view, takenIds, secretsAvailable, secretsReason, onSaved, onChanged, onCancel }: Props) {
  const base = view?.config ?? {}
  const initial = formOf(base)
  if (!view && type !== "ssh-agent" && isApiType(type)) initial.api_tools = "read"
  const [form, setForm] = useState<Form>(initial)
  const [id, setId] = useState(view?.id ?? "")
  const [apiKey, setApiKey] = useState("")
  const [confirmTools, setConfirmTools] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const uid = useId()
  const set = (name: string, v: string | boolean) => {
    setForm((f) => ({ ...f, [name]: v }))
    setError(null)
  }
  const fid = (n: string) => `${uid}-${n}`

  const sshCfg = (base.ssh ?? {}) as Record<string, unknown>
  const webhookCfg = (base.webhook ?? {}) as Record<string, unknown>
  // A stored key does not survive a change of the endpoint host.
  const clears = type !== "ssh-agent" && keyWillClear(type, base, form, view?.apiKeySet === true)
  const ctx = {
    hasKey: type === "ssh-agent" ? view?.sshKeySet === true : view?.apiKeySet === true && !clears,
    typedKey: apiKey !== "",
    pinned: !!view?.pinnedFingerprint || !!sshCfg.known_hosts_env,
    hasRef: !!webhookCfg.secret_env,
    saved: view?.config.enabled === true,
  }
  const problem = checkTarget(type, form, ctx)
  const idProblem = !view && id !== "" ? (!/^[A-Za-z0-9][A-Za-z0-9._-]*$/.test(id) ? "Use letters, digits, dot, dash and underscore" : takenIds.includes(id) ? "A target with this id exists" : undefined) : undefined
  const err = (field: string) => (problem?.field === field ? problem.message : undefined)
  const paid = isPaid(type, form)
  const note = capNote(type, form)
  const dirty = !view || JSON.stringify(form) !== JSON.stringify(initial) || apiKey !== ""
  const canSave = dirty && !saving && id !== "" && !idProblem && !problem

  const save = async () => {
    setSaving(true)
    setError(null)
    const row = rowOf(type, base, form)
    const r = await saveTarget(fetch, { type, id, row, typed: apiKey, oldRef: String(webhookCfg.secret_env ?? "") })
    setSaving(false)
    if (!r.ok) return setError(r.message)
    setApiKey("")
    const message = r.secretError
      ? `${id} saved, but the signing secret was not replaced: ${r.secretError}. Enter it again`
      : r.keyCleared
        ? "The stored key was cleared because the endpoint changed. Enter the key again before enabling"
        : undefined
    onSaved(id, hostOf(type, form) || targetHost(row), message)
  }

  const keyHint = keyHintText(clears, apiKey !== "", view?.apiKeySet === true)
  return (
    <div className="mt-2 min-w-0 space-y-4 border-t border-rule pt-3">
      <div className="grid items-start gap-x-6 gap-y-3 sm:grid-cols-2">
        <Field id={fid("id")} label="Id" hint={view ? "Fixed once the target exists" : "Names the target in task lists and in spend"} error={idProblem}>
          {(a) => <Input {...a} value={id} disabled={!!view} autoComplete="off" spellCheck={false} onChange={(e) => setId(e.target.value.trim())} className="max-w-[20rem]" />}
        </Field>
        <Field id={fid("name")} label="Name">
          {(a) => <Input {...a} mono={false} value={String(form.name)} autoComplete="off" onChange={(e) => set("name", e.target.value)} className="max-w-[26rem]" />}
        </Field>
        <div className="flex items-center gap-3 sm:col-span-2">
          <Switch id={fid("enabled")} checked={form.enabled === true} onCheckedChange={(v) => set("enabled", v)} aria-label="Enabled" />
          <label htmlFor={fid("enabled")} className="text-[0.8125rem] font-semibold">
            Enabled
          </label>
        </div>
        <Field id={fid("timeout")} label="Timeout" hint="A duration such as 90s or 5m. Empty is the type's default" error={err("timeout")}>
          {(a) => <Input {...a} value={String(form.timeout)} autoComplete="off" spellCheck={false} onChange={(e) => set("timeout", e.target.value)} className="max-w-[10rem]" />}
        </Field>
        <Field id={fid("cap")} label="Daily cap (USD)" hint={paid ? "Summed over the tasks that use this target, per UTC day" : undefined} error={err("daily_cap_usd")}>
          {(a) => <Input {...a} inputMode="decimal" value={String(form.daily_cap_usd)} autoComplete="off" onChange={(e) => set("daily_cap_usd", e.target.value)} className="max-w-[10rem]" />}
        </Field>
        {note && (
          <p className="text-[0.8125rem] text-ink-2 sm:col-span-2" data-cap-note>
            {note}
          </p>
        )}
      </div>

      {type === "ssh-agent" && (
        <Section title="SSH">
          <Field id={fid("host")} label="Host" hint="The host Panopticon runs on, or the host of the runner" error={err("ssh_host")}>
            {(a) => <Input {...a} value={String(form.ssh_host)} autoComplete="off" spellCheck={false} onChange={(e) => set("ssh_host", e.target.value)} className="max-w-[20rem]" />}
          </Field>
          <Field id={fid("port")} label="Port" hint="Empty is 22" error={err("ssh_port")}>
            {(a) => <Input {...a} inputMode="numeric" value={String(form.ssh_port)} autoComplete="off" onChange={(e) => set("ssh_port", e.target.value)} className="max-w-[8rem]" />}
          </Field>
          <Field id={fid("user")} label="User">
            {(a) => <Input {...a} value={String(form.ssh_user)} autoComplete="off" spellCheck={false} onChange={(e) => set("ssh_user", e.target.value)} className="max-w-[14rem]" />}
          </Field>
          <Field id={fid("command")} label="Command" hint="Sent over SSH with the session id appended. The generated key is restricted to it" error={err("ssh_command")}>
            {(a) => <Input {...a} value={String(form.ssh_command)} autoComplete="off" spellCheck={false} onChange={(e) => set("ssh_command", e.target.value)} />}
          </Field>
          <Field id={fid("label")} label="Agent label" hint="Names the agent in notes and in the issue thread">
            {(a) => <Input {...a} mono={false} value={String(form.ssh_agent_label)} autoComplete="off" onChange={(e) => set("ssh_agent_label", e.target.value)} className="max-w-[16rem]" />}
          </Field>
          <Field id={fid("hint")} label="Model hint" hint="Passed to the runner in the payload">
            {(a) => <Input {...a} value={String(form.ssh_model_hint)} autoComplete="off" spellCheck={false} onChange={(e) => set("ssh_model_hint", e.target.value)} className="max-w-[16rem]" />}
          </Field>
          <SshActions view={view} problem={problem && (problem.field === "key" || problem.field === "pin") ? problem : undefined} secretsAvailable={secretsAvailable} secretsReason={secretsReason} onChanged={onChanged} />
        </Section>
      )}

      {isApiType(type) && (
        <Section title={TYPE_LABEL[type]}>
          <Field id={fid("endpoint")} label="Endpoint" hint={keyedApiType(type) ? "Empty is the provider's own address. Changing the host clears the stored key" : "A base URL. Changing the host clears the stored key"} error={err("api_endpoint")}>
            {(a) => <Input {...a} value={String(form.api_endpoint)} autoComplete="off" spellCheck={false} onChange={(e) => set("api_endpoint", e.target.value)} />}
          </Field>
          <Field id={fid("model")} label="Model" error={err("api_model")}>
            {(a) => <Input {...a} value={String(form.api_model)} autoComplete="off" spellCheck={false} onChange={(e) => set("api_model", e.target.value)} className="max-w-[20rem]" />}
          </Field>
          {type !== "ollama" && (
            <Field id={fid("key")} label="API key" hint={keyHint ?? "Write only: stored sealed, never shown again"} error={clears && err("api_key") ? keyHint : err("api_key")}>
              {(a) =>
                secretsAvailable ? (
                  <Input {...a} type="password" autoComplete="new-password" spellCheck={false} placeholder={view?.apiKeySet && !clears ? "stored" : ""} value={apiKey} onChange={(e) => setApiKey(e.target.value)} className="max-w-[22rem]" />
                ) : (
                  <p className="text-[0.8125rem] text-ink-2">{secretsReason === "invalid" ? BAD_SECRETS_KEY : NO_SECRETS_KEY}</p>
                )
              }
            </Field>
          )}
          <Field id={fid("effort")} label="Effort" hint="Sent only when set">
            {(a) => (
              <Select {...a} value={String(form.api_effort)} onChange={(e) => set("api_effort", e.target.value)} className="max-w-[12rem] font-mono">
                <option value="">default</option>
                {["low", "medium", "high", "xhigh", "max"].map((o) => (
                  <option key={o} value={o}>
                    {o}
                  </option>
                ))}
              </Select>
            )}
          </Field>
          <Field id={fid("tokens")} label="Tokens per run" hint={paid ? "Needed for a paid target: it bounds one run" : "Empty is the provider default"} error={err("api_tokens_per_run")}>
            {(a) => <Input {...a} inputMode="numeric" value={String(form.api_tokens_per_run)} autoComplete="off" onChange={(e) => set("api_tokens_per_run", e.target.value)} className="max-w-[10rem]" />}
          </Field>
          <div className="grid min-w-0 items-start gap-x-6 gap-y-3 sm:col-span-2 sm:grid-cols-2">
            <Field id={fid("in")} label="Input price (USD per million tokens)" hint={priceHint(type)} error={err("api_in_usd_per_mtok")}>
              {(a) => <Input {...a} inputMode="decimal" value={String(form.api_in_usd_per_mtok)} autoComplete="off" onChange={(e) => set("api_in_usd_per_mtok", e.target.value)} className="max-w-[10rem]" />}
            </Field>
            <Field id={fid("out")} label="Output price (USD per million tokens)" hint={type === "anthropic" || type === "openai" ? "Both prices are needed unless the model has known prices" : undefined} error={err("api_out_usd_per_mtok")}>
              {(a) => <Input {...a} inputMode="decimal" value={String(form.api_out_usd_per_mtok)} autoComplete="off" onChange={(e) => set("api_out_usd_per_mtok", e.target.value)} className="max-w-[10rem]" />}
            </Field>
          </div>
          <div className="min-w-0 sm:col-span-2">
            <Field id={fid("tools")} label="Tools" hint="off: none. read: tools that only read (the default). read-write: the write tools too">
              {(a) => (
                <Select
                  {...a}
                  value={String(form.api_tools)}
                  onChange={(e) => applyToolsChoice(String(form.api_tools), e.target.value, (v) => set("api_tools", v), () => setConfirmTools(true))}
                  className="max-w-[12rem] font-mono"
                >
                  {["off", "read", "read-write"].map((o) => (
                    <option key={o} value={o}>
                      {o}
                    </option>
                  ))}
                </Select>
              )}
            </Field>
            {form.api_tools === "read-write" && <p className="mt-1 text-[0.8125rem] font-semibold text-ochre">Read-write: this target may change things. Changes to this switch are audited</p>}
          </div>
        </Section>
      )}

      {type === "webhook" && (
        <Section title="Webhook">
          <Field id={fid("url")} label="URL" error={err("webhook_url")}>
            {(a) => <Input {...a} value={String(form.webhook_url)} autoComplete="off" spellCheck={false} onChange={(e) => set("webhook_url", e.target.value)} />}
          </Field>
          <Field id={fid("secret")} label="Signing secret" hint={webhookCfg.secret_env ? "A secret is set. Leave empty to keep it; a new value replaces it" : "Write only: signs the payload (HMAC)"} error={err("secret")}>
            {(a) =>
              secretsAvailable ? (
                <Input {...a} type="password" autoComplete="new-password" spellCheck={false} value={apiKey} onChange={(e) => setApiKey(e.target.value)} className="max-w-[22rem]" />
              ) : (
                <p className="text-[0.8125rem] text-ink-2">{secretsReason === "invalid" ? BAD_SECRETS_KEY : NO_SECRETS_KEY}</p>
              )
            }
          </Field>
        </Section>
      )}

      {type === "mqtt" && (
        <Section title="MQTT">
          <Field id={fid("broker")} label="Broker" hint="The broker the payload is published on">
            {(a) => <BrokerPicker id={a.id} value={String(form.mqtt_broker ?? "")} onChange={(v) => set("mqtt_broker", v)} describedBy={a["aria-describedby"]} invalid={a["aria-invalid"]} />}
          </Field>
          <Field id={fid("prefix")} label="Topic prefix" hint="The payload is published under it">
            {(a) => <Input {...a} value={String(form.mqtt_prefix)} autoComplete="off" spellCheck={false} onChange={(e) => set("mqtt_prefix", e.target.value)} className="max-w-[20rem]" />}
          </Field>
        </Section>
      )}

      <Field id={fid("notes")} label="Notes">
        {(a) => <Input {...a} mono={false} value={String(form.notes)} autoComplete="off" onChange={(e) => set("notes", e.target.value)} />}
      </Field>

      {error && (
        <div role="alert" className="border border-blaze bg-blaze-wash p-3 text-sm">
          <p className="font-semibold text-blaze">Not saved</p>
          <p className="mt-1 text-ink-2">{error}</p>
        </div>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <Button type="button" size="sm" disabled={!canSave} onClick={save}>
          {saving ? "Saving" : view ? "Save target" : "Add target"}
        </Button>
        <Button type="button" size="sm" variant="ghost" onClick={onCancel}>
          {view ? "Close" : "Cancel"}
        </Button>
        {problem && form.enabled === true && problem.field !== "key" && problem.field !== "pin" && <span className="text-[0.8125rem] text-ink-2">{problem.message}</span>}
      </div>
      <ToolsConfirm
        open={confirmTools}
        onCancel={() => setConfirmTools(false)}
        onConfirm={() => {
          set("api_tools", "read-write")
          setConfirmTools(false)
        }}
      />
    </div>
  )
}
