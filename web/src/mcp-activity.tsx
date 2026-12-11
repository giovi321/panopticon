import { useState } from "react"
import { Check, ChevronRight, X } from "lucide-react"
import { SignInAgain } from "@/components/sign-in-again"
import { useJSON } from "@/lib/data"
import { when } from "@/lib/about"
import { prettyArguments, summary, wasCut, type AuditEntry, type AuditList } from "@/lib/mcp-activity"
import { cn } from "@/lib/utils"

// McpActivitySection is Settings, MCP activity (#/settings/mcp-activity):
// the calls of the MCP write tools, newest first, with who made them, and
// each call's arguments on expanding the row.

function Row({ e }: { e: AuditEntry }) {
  const [open, setOpen] = useState(false)
  const failed = e.outcome === "error"
  const time = when(e.at, false)
  return (
    <li className="border-b border-rule last:border-b-0">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className="grid w-full grid-cols-[auto_minmax(0,1fr)] items-start gap-x-3 gap-y-1 px-4 py-3 text-left hover:bg-sunk sm:grid-cols-[auto_14rem_minmax(0,1fr)_auto]"
      >
        <ChevronRight aria-hidden className={cn("mt-0.5 size-4 shrink-0 text-ink-3 transition-transform", open && "rotate-90")} />
        <span className="col-start-2 min-w-0 sm:col-start-auto">
          <span className="block truncate font-mono text-[0.8125rem] font-semibold">{e.tool}</span>
          <span className="block truncate text-[0.75rem] text-ink-2">{e.actor}</span>
        </span>
        <span className="col-start-2 min-w-0 truncate font-mono text-[0.75rem] text-ink-3 sm:col-start-auto">{summary(e.arguments)}</span>
        <span className="col-start-2 flex items-center gap-2 text-[0.75rem] sm:col-start-auto sm:justify-end">
          <span className={cn("inline-flex items-center gap-1 font-semibold", failed ? "text-blaze" : "text-ink-2")}>
            {failed ? <X aria-hidden className="size-3.5" /> : <Check aria-hidden className="size-3.5" />}
            {failed ? "Failed" : "Done"}
          </span>
          <time dateTime={e.at} className="text-ink-3">
            {time ?? e.at}
          </time>
        </span>
      </button>
      {open && (
        <div className="space-y-2 border-t border-rule bg-sunk px-4 py-3">
          {failed && (
            <p role="alert" className="text-sm font-semibold text-blaze">
              {e.error}
            </p>
          )}
          <pre className="max-h-80 overflow-auto whitespace-pre-wrap break-words rounded-sm border border-rule bg-surface p-2.5 font-mono text-[0.75rem] leading-5">
            {prettyArguments(e.arguments)}
          </pre>
          {wasCut(e.arguments) && <p className="text-[0.75rem] text-ink-3">The arguments were cut where they went over the stored size.</p>}
        </div>
      )}
    </li>
  )
}

export function McpActivitySection({ tick }: { tick: number }) {
  const log = useJSON<AuditList>("/api/mcp/audit?limit=200", tick)
  const list = log.data
  return (
    <section aria-labelledby="mcp-activity-h" className="min-w-0 max-w-[60rem]">
      <div className="mb-4">
        <h2 id="mcp-activity-h" className="text-xl font-bold tracking-[-0.01em]">
          MCP activity
        </h2>
        <p className="mt-0.5 text-sm text-ink-2">
          What MCP clients changed: dashboards, rules, mutes and map bindings. Reads are not listed.
          {list && ` The newest ${list.keep} calls are kept.`}
        </p>
      </div>
      {log.signedOut ? (
        <SignInAgain />
      ) : log.error ? (
        <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
          <p className="font-semibold text-blaze">Could not load the activity</p>
          <p className="mt-1 text-ink-2">{log.error}.</p>
        </div>
      ) : !list ? (
        <span aria-hidden className="skeleton h-40!" />
      ) : list.entries.length === 0 ? (
        <p className="border border-rule-strong bg-surface p-4 text-sm text-ink-2">No MCP client has changed anything yet.</p>
      ) : (
        <ul className="border border-rule-strong bg-surface">
          {list.entries.map((e) => (
            <Row key={e.id} e={e} />
          ))}
        </ul>
      )}
    </section>
  )
}
