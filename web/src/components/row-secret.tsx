import { useState } from "react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { NO_SECRETS_KEY, BAD_SECRETS_KEY } from "@/lib/config"

// A write-only secret of a list row: the value goes to
// PUT /api/config/secrets/{name} and only the reference that names it comes
// back. Shared by the list editor and the channel editor.
export function StoreSecret({ name, label, available, reason, onStored, storedText = "Stored. Save the list to use it", needName = "Fill in the name first" }: { name: string | null; label: string; available: boolean; reason: string; onStored: (ref: string) => void; storedText?: string; needName?: string }) {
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
              setMsg(storedText)
              onStored(`secret:${name}`)
              return
            }
            setMsg(r ? (((await r.json().catch(() => ({}))) as { error?: string }).error ?? `the secret answered ${r.status}`) : "Panopticon could not be reached")
          }}
        >
          Store as secret
        </Button>
      </div>
      {!name && <p className="mt-1 text-[0.75rem] text-ink-3">{needName}</p>}
      {msg && <p role="status" className="mt-1 text-[0.8125rem] text-ink-2">{msg}</p>}
    </div>
  )
}
