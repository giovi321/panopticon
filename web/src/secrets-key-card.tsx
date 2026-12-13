import { useState } from "react"
import { Input } from "@/components/ui/input"
import { useMe } from "@/lib/role"
import { needsPassword } from "@/lib/signin"
import { Button } from "@/components/ui/button"
import { Dialog } from "@/components/ui/dialog"
import { useJSON } from "@/lib/data"
import { when } from "@/lib/about"
import type { ConfigDoc } from "@/lib/config"
import { backupFileName, CONFIRM_WARNING, countStored, downloadKeyBackup, KEY_DOCS_URL, NO_BACKUP_WARNING, NO_EXPORT_WITHOUT_SIGN_IN, needsBackupWarning, saveBlob, type Download, type SecretsKeyState } from "@/lib/secrets-key"

// Back up the secrets key, on Data and retention. A banner stays above the
// page until a backup was done; the card shows the key id and the last backup
// and downloads the key only after a confirmation.

export function BackupBanner({ state }: { state: SecretsKeyState | undefined }) {
  if (!needsBackupWarning(state)) return null
  return (
    <div role="status" className="mb-4 flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 border border-ochre bg-ochre-wash px-4 py-3 text-[0.875rem]">
      <p className="min-w-0 font-semibold text-ink">{NO_BACKUP_WARNING}</p>
      {state?.signInRequired ? (
        <p className="min-w-0 basis-full text-ink-2">{NO_EXPORT_WITHOUT_SIGN_IN}</p>
      ) : (
        <button
          type="button"
          onClick={() => document.getElementById("secrets-key")?.scrollIntoView({ behavior: "smooth", block: "center" })}
          className="font-semibold text-ink underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        >
          Back up the key
        </button>
      )}
    </div>
  )
}

export type CardProps = {
  state: SecretsKeyState
  storedSecrets: number
  confirming: boolean
  busy: boolean
  result: Download | null
  onAsk: () => void
  onCancel: () => void
  onConfirm: () => void
  // A local or environment session proves itself with its password.
  askPassword?: boolean
  password?: string
  onPassword?: (v: string) => void
}

export function SecretsKeyView(p: CardProps) {
  const { state: s } = p
  const last = s.lastBackup
  return (
    <section aria-labelledby="secrets-key-h" id="secrets-key" className="border border-rule-strong bg-surface p-4">
      <h3 id="secrets-key-h" className="text-base font-bold">
        Back up the secrets key
      </h3>
      <p className="mt-0.5 text-[0.8125rem] text-ink-2">Stored secrets are sealed with the key in PANOPTICON_SECRETS_KEY. Without the same key they cannot be read again.</p>
      {s.set ? (
        <>
          <dl className="mt-3 grid grid-cols-1 gap-x-6 gap-y-2 font-mono text-[0.8125rem] tabular sm:grid-cols-[10rem_minmax(0,1fr)]">
            <dt className="font-sans text-[0.75rem] font-semibold text-ink-2">Key id</dt>
            <dd className="break-all">{s.keyId}</dd>
            <dt className="font-sans text-[0.75rem] font-semibold text-ink-2">Last backup</dt>
            <dd>{last ? `${when(last.at, true) ?? last.at} by ${last.actor || "unknown"}` : "never"}</dd>
            <dt className="font-sans text-[0.75rem] font-semibold text-ink-2">Stored secrets (settings and list rows)</dt>
            <dd>{p.storedSecrets}</dd>
          </dl>
          <div className="mt-3 flex flex-wrap items-center gap-3">
            {s.signInRequired ? (
              <p className="min-w-0 text-[0.8125rem] font-semibold">{NO_EXPORT_WITHOUT_SIGN_IN}</p>
            ) : (
              <Button size="sm" variant="outline" disabled={p.busy} onClick={p.onAsk}>
                Download key backup
              </Button>
            )}
            {p.result?.kind === "done" && (
              <p role="status" className="min-w-0 break-all font-mono text-[0.8125rem] text-ink-2">
                Downloaded {p.result.fileName}
              </p>
            )}
            {p.result?.kind === "failed" && !p.confirming && (
              <p role="alert" className="text-[0.8125rem] font-semibold text-blaze">
                {p.result.message}
              </p>
            )}
          </div>
        </>
      ) : (
        <div className="mt-3 text-[0.8125rem]">
          <p className="font-semibold">{s.reason === "invalid" ? "The secrets key is set but too short: use 32 bytes or more." : "No secrets key is set."}</p>
          <p className="mt-1 text-ink-2">
            Secrets cannot be stored until it is.{" "}
            <a href={KEY_DOCS_URL} target="_blank" rel="noreferrer" className="font-semibold text-ink underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
              How to set it
            </a>
          </p>
        </div>
      )}
      <Dialog
        open={p.confirming}
        onClose={p.onCancel}
        title="Download the secrets key"
        className="max-w-[28rem]"
        footer={
          <>
            <Button size="sm" disabled={p.busy || (!!p.askPassword && !p.password)} onClick={p.onConfirm}>
              {p.busy ? "Downloading" : "Download key"}
            </Button>
            <Button size="sm" variant="ghost" onClick={p.onCancel}>
              Cancel
            </Button>
          </>
        }
      >
        <div className="p-4 text-[0.875rem]">
          <p className="font-semibold">{CONFIRM_WARNING}</p>
          {p.askPassword && (
            <div className="mt-3">
              <label htmlFor="key-password" className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
                Your current password
              </label>
              <Input id="key-password" type="password" mono={false} autoComplete="current-password" value={p.password ?? ""} onChange={(e) => p.onPassword?.(e.target.value)} />
            </div>
          )}
          {p.result?.kind === "failed" && p.confirming && (
            <p role="alert" className="mt-2 text-[0.8125rem] font-semibold text-blaze">
              {p.result.message}
            </p>
          )}
          <p className="mt-2 text-ink-2">
            The file is named <span className="break-all font-mono text-[0.8125rem]">{backupFileName(s.keyId ?? "")}</span> and holds the key, its id, this address and how to restore it.
          </p>
        </div>
      </Dialog>
    </section>
  )
}

export type SecretsKeyData = { state: SecretsKeyState | undefined; stored: number; reload: () => void }

// useSecretsKey loads the key state, for the banner and the card.
export function useSecretsKey(tick: number): SecretsKeyData {
  const [version, setVersion] = useState(0)
  const config = useJSON<ConfigDoc & { secretsKey?: SecretsKeyState }>("/api/config", tick + version * 1000003)
  const stored = countStored(config.data?.secrets)
  return { state: config.data?.secretsKey, stored, reload: () => setVersion((v) => v + 1) }
}

// SecretsKeyCard runs the download behind its confirmation.
export function SecretsKeyCard({ sk }: { sk: SecretsKeyData }) {
  const [confirming, setConfirming] = useState(false)
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState<Download | null>(null)
  const [password, setPassword] = useState("")
  const askPassword = needsPassword(useMe()?.method)
  const state = sk.state
  if (!state) return null
  return (
    <SecretsKeyView
      state={state}
      storedSecrets={sk.stored}
      confirming={confirming}
      busy={busy}
      result={result}
      askPassword={askPassword}
      password={password}
      onPassword={setPassword}
      onAsk={() => {
        setResult(null)
        setPassword("")
        setConfirming(true)
      }}
      onCancel={() => setConfirming(false)}
      onConfirm={async () => {
        setBusy(true)
        const r = await downloadKeyBackup(fetch, saveBlob, backupFileName(state.keyId ?? ""), password)
        setBusy(false)
        setPassword("")
        // A refusal stays in the dialog, so the password can be typed again.
        if (r.kind === "failed" && askPassword) {
          setResult(r)
          return
        }
        setConfirming(false)
        setResult(r)
        if (r.kind === "done") sk.reload()
      }}
    />
  )
}
