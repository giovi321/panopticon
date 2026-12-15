import { useJSON } from "@/lib/data"
import type { ConfigDoc } from "@/lib/config"

// ImportNoticeView is the one plain notice shown while a config file is still
// read. It renders nothing when the text is empty.
export function ImportNoticeView({ text }: { text?: string }) {
  const t = (text ?? "").trim()
  if (!t) return null
  return (
    <section role="status" aria-label="Import pending" className="mb-6 max-w-[60rem] border border-rule-strong bg-surface p-4 text-sm">
      <p>{t}</p>
    </section>
  )
}

// ImportNotice reads GET /api/config and shows importNotice at the top of
// Settings when the server reports one.
export function ImportNotice({ tick }: { tick: number }) {
  const doc = useJSON<ConfigDoc>("/api/config", tick)
  return <ImportNoticeView text={doc.data?.importNotice} />
}
