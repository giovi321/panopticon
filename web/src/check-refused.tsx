import { useState } from "react"
import { ConfirmPanel } from "@/components/confirm-panel"
import { Button } from "@/components/ui/button"
import type { ConfigDoc, ListItem } from "@/lib/config"
import { useJSON } from "@/lib/data"
import { LIST_SPECS, saveList, storedItems, type ListSave } from "@/lib/lists"
import { useCanWrite } from "@/lib/role"

// Stored checks the loader refuses do not run, so GET /api/checks does not
// list them. Administrators fix or remove them from here.

const LIST = LIST_SPECS["probes.checks"].path

type Failure = Exclude<ListSave, { kind: "saved" }>

// removeRow saves the list without the row id. It reads the list first: this
// screen can be open for long, and an older list would undo other changes.
export async function removeRow(f: typeof fetch, id: string): Promise<ListSave> {
  let doc: ConfigDoc
  try {
    const r = await f("/api/config", { headers: { Accept: "application/json" } })
    if (!r.ok) return { kind: "failed", message: `the list could not be read: ${r.status}` }
    doc = (await r.json()) as ConfigDoc
  } catch {
    return { kind: "failed", message: "Panopticon could not be reached" }
  }
  const rest = storedItems(doc.lists[LIST] ?? []).filter((i) => i.id !== id)
  return saveList(f, "probes", LIST, rest.map((i) => i.config ?? {}))
}

export type RefusedListProps = {
  items: ListItem[]
  confirming: string | null // the id of the row to remove
  busy: boolean
  failure: Failure | null // of the last remove
  onEdit: (id: string) => void
  onAsk: (id: string) => void
  onRemove: (id: string) => void
  onCancel: () => void
}

export function RefusedList({ items, confirming, busy, failure, onEdit, onAsk, onRemove, onCancel }: RefusedListProps) {
  if (items.length === 0 && !failure) return null
  return (
    <div className="mb-4 space-y-2">
      {failure && (
        <div role="alert" className="border border-blaze bg-blaze-wash p-3 text-sm">
          <p className="font-semibold text-blaze">Not removed</p>
          <p className="mt-1 text-ink-2">{failure.message}</p>
          {failure.kind === "conflict" && failure.keys.length > 0 && (
            <ul className="mt-1 break-all font-mono text-[0.8125rem]">
              {failure.keys.map((k) => (
                <li key={k}>{k}</li>
              ))}
            </ul>
          )}
        </div>
      )}
      {items.length > 0 && (
        <ul aria-label="Checks that are not used" className="divide-y divide-rule border border-blaze bg-surface">
          {items.map((i) => (
            <li key={i.id} className="px-3 py-2">
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                <span className="min-w-0 break-all font-mono text-[0.875rem] font-bold">{i.id}</span>
                <span className="min-w-0 flex-1 break-words text-[0.8125rem] font-semibold text-blaze">Not used: {i.error}</span>
                <Button type="button" variant="outline" size="sm" onClick={() => onEdit(i.id)}>
                  Edit
                </Button>
                <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={() => onAsk(i.id)}>
                  Remove
                </Button>
              </div>
              {confirming === i.id && (
                <ConfirmPanel label={`Confirm removing ${i.id}`} confirm="Remove check" disabled={busy} className="mt-2 text-[0.8125rem]" onConfirm={() => onRemove(i.id)} onCancel={onCancel}>
                  <p>Remove the stored check {i.id}? This cannot be undone</p>
                </ConfirmPanel>
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

// RefusedChecks reads the config list, for administrators only. version makes
// it read again after a save.
export function RefusedChecks({ version, onEdit, onRemoved }: { version: number; onEdit: (id: string) => void; onRemoved: () => void }) {
  const canWrite = useCanWrite()
  const config = useJSON<ConfigDoc>(canWrite ? "/api/config" : null, version)
  const [confirming, setConfirming] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [failure, setFailure] = useState<Failure | null>(null)
  if (!canWrite) return null
  if (!config.data && config.error)
    return (
      <p role="alert" className="mb-4 text-sm font-semibold text-blaze">
        Could not load the stored checks. {config.error}
      </p>
    )
  const items = (config.data?.lists[LIST] ?? []).filter((i) => i.source === "db" && i.error)
  const remove = async (id: string) => {
    setBusy(true)
    const res = await removeRow((input, init) => fetch(input, init), id)
    setBusy(false)
    setConfirming(null)
    setFailure(res.kind === "saved" ? null : res)
    // Also after a refusal: the list may have changed.
    onRemoved()
  }
  return (
    <RefusedList
      items={items}
      confirming={confirming}
      busy={busy}
      failure={failure}
      onEdit={onEdit}
      onAsk={(id) => {
        setConfirming(id)
        setFailure(null)
      }}
      onRemove={remove}
      onCancel={() => setConfirming(null)}
    />
  )
}
