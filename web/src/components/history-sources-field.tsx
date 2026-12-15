import { ArrowDown, ArrowUp, X } from "lucide-react"
import { OptionPicker } from "@/components/option-picker"
import { ReadValue, useReadOnly } from "@/components/read-only"
import { useJSON } from "@/lib/data"
import { addOptions, historyNotices, joinSources, moveItem, sourceEntries, splitSources, type HistorySources } from "@/lib/history-sources"
import { cn } from "@/lib/utils"

// HistorySourcesField is the ordered list of history.sources: each entry is an
// integration instance (by name, type and id), the own history, or an old
// type name (every instance of that type). The order is the order the sources are asked.

type Props = { id: string; label: string; raw: string; onChange: (v: string) => void; invalid?: boolean; describedBy?: string }

export function HistorySourcesField(p: Props) {
  const h = useJSON<HistorySources>("/api/history/sources", 0)
  return <HistorySourcesView {...p} answer={h.data} loading={!h.data && !h.error} error={h.error} />
}

// HistorySourcesView is the field with its answer passed in.
export function HistorySourcesView({ id, label, raw, onChange, invalid, describedBy, answer, loading, error }: Props & { answer: HistorySources | null; loading?: boolean; error?: string | null }) {
  const ro = useReadOnly()
  const value = splitSources(raw)
  const entries = sourceEntries(value, answer)
  const set = (l: string[]) => onChange(joinSources(l))
  if (ro) {
    return (
      <div id={id} className="grid gap-1 text-[0.8125rem]">
        {entries.length === 0 && <ReadValue id={`${id}-none`} mono value="Not set" />}
        {entries.map((e, i) => (
          <p key={e.id}>
            <span className="tabular mr-2 text-ink-3">{i + 1}</span>
            <span className="font-medium">{e.title}</span>
            {e.meta && <span className="ml-2 font-mono text-[0.75rem] text-ink-2">{e.meta}</span>}
            {e.note && <span className={cn("ml-2 text-[0.75rem]", e.kind === "missing" ? "font-semibold text-blaze" : "text-ink-2")}>{e.note}</span>}
          </p>
        ))}
      </div>
    )
  }
  return (
    <div className="grid max-w-[36rem] gap-2">
      {entries.length > 0 && (
        <ol aria-label={`${label}, in the order they are asked`} className="border border-rule-strong bg-surface">
          {entries.map((e, i) => (
            <li key={e.id} className={cn("flex flex-wrap items-center gap-x-2 gap-y-1 border-b border-rule px-2 py-1.5 last:border-b-0", e.kind === "missing" && "border-l-2 border-l-blaze")}>
              <span className="tabular w-4 shrink-0 text-right text-[0.8125rem] text-ink-3">{i + 1}</span>
              <span className="min-w-[7rem] flex-1">
                <span className={cn("block text-[0.875rem] font-medium", e.off && "text-ink-2")}>{e.title}</span>
                {e.meta && <span className="block break-words font-mono text-[0.75rem] text-ink-2">{e.meta}</span>}
                {e.note && <span className={cn("block text-[0.75rem]", e.kind === "missing" ? "font-semibold text-blaze" : "text-ink-2")}>{e.note}</span>}
              </span>
              <span className="ml-auto flex shrink-0">
                <button type="button" aria-label={`Move ${e.title} earlier`} disabled={i === 0} onClick={() => set(moveItem(value, i, -1))} className="grid size-7 place-items-center rounded-sm text-ink-3 hover:bg-sunk hover:text-ink disabled:opacity-30">
                  <ArrowUp aria-hidden className="size-3.5" />
                </button>
                <button type="button" aria-label={`Move ${e.title} later`} disabled={i === entries.length - 1} onClick={() => set(moveItem(value, i, 1))} className="grid size-7 place-items-center rounded-sm text-ink-3 hover:bg-sunk hover:text-ink disabled:opacity-30">
                  <ArrowDown aria-hidden className="size-3.5" />
                </button>
                <button type="button" aria-label={`Remove ${e.title}`} onClick={() => set(value.filter((x) => x !== e.id))} className="grid size-7 place-items-center rounded-sm text-ink-3 hover:bg-sunk hover:text-ink">
                  <X aria-hidden className="size-3.5" />
                </button>
              </span>
            </li>
          ))}
        </ol>
      )}
      <OptionPicker
        id={id}
        label={label}
        options={addOptions(value, answer)}
        value={[]}
        onChange={(v) => v[0] && set([...value, v[0]])}
        emptyLabel={value.length === 0 ? "Add a source" : "Add another source"}
        loading={loading}
        error={error}
        invalid={invalid}
        describedBy={describedBy}
        className="max-w-[24rem]"
      />
      {answer && (answer.candidates ?? []).length === 0 && (
        <p className="text-[0.75rem] text-ink-2">No Home Assistant or OpenObserve integration is set up. Add one under Settings &gt; Integrations.</p>
      )}
    </div>
  )
}

// HistorySourcesNotice tells what is left of the old history settings: the
// server's notice, and which old keys to delete.
export function HistorySourcesNotice({ answer }: { answer: HistorySources | null }) {
  const { notice, legacy } = historyNotices(answer)
  if (!notice && legacy.length === 0) return null
  return (
    <div role="status" className="mb-3 grid max-w-[60rem] gap-1 border border-ochre bg-surface px-3 py-2.5 text-sm">
      <p className="font-semibold text-ochre">{legacy.length > 0 && !notice ? "History source settings moved to Integrations" : "History sources setup"}</p>
      {notice && <p className="text-ink-2">{notice}</p>}
      {legacy.length > 0 && (
        <>
          <p className="text-ink-2">These old history source settings are ignored, because their sources are integrations now.</p>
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

// HistorySourcesPageNotice loads the answer for the page's notice.
export function HistorySourcesPageNotice({ tick }: { tick: number }) {
  const h = useJSON<HistorySources>("/api/history/sources", tick)
  return <HistorySourcesNotice answer={h.data} />
}
