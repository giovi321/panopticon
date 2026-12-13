import { useState } from "react"
import { Button } from "@/components/ui/button"
import { Dialog } from "@/components/ui/dialog"
import { allowQuestion, call, type Allow, type Proposal } from "@/lib/ai"

// AllowDialog asks before a host joins network.allow. Nothing is added unless
// the user confirms. AI targets and integrations share it; subject says what
// talks to the host ("This target", "This broker").
export function AllowDialog({ proposal, allow, onClose, onAdded, subject }: { proposal: Proposal | null; allow: Allow; onClose: () => void; onAdded: () => void; subject?: string }) {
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
  return <AllowDialogView proposal={proposal} allow={allow} busy={busy} error={error} subject={subject} onClose={close} onAdd={add} />
}

// AllowDialogView is the dialog itself. Cancel, Escape and the close button
// all leave through onClose.
export function AllowDialogView({
  proposal,
  allow,
  busy,
  error,
  subject = "This target",
  onClose,
  onAdd,
}: {
  proposal: Proposal | null
  allow: Allow
  busy: boolean
  error: string | null
  subject?: string
  onClose: () => void
  onAdd: () => void
}) {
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
          Panopticon calls out only to hosts in <span className="font-mono">network.allow</span>. {subject} talks to <span className="font-mono text-ink">{proposal?.host}</span>.
        </p>
        {proposal && proposal.entry !== proposal.host && <p>{proposal.reason}.</p>}
        {allow.editable ? <p>Nothing is added unless you confirm. Calls to the host may be refused until it is listed.</p> : <p>network.allow is set in the {allow.source === "env" ? "environment" : "config file"}. Add the host there.</p>}
        {error && (
          <p role="alert" className="font-semibold text-blaze">
            {error}
          </p>
        )}
      </div>
    </Dialog>
  )
}
