import { BeatStrip } from "@/components/beat-strip"
import { checkHref, uptimeText, type CheckRow } from "@/lib/checks"
import { useJSON } from "@/lib/data"

const LOZENGE: Record<CheckRow["state"], string> = { up: "up", down: "down", unknown: "unknown", paused: "off" }

// useNodeChecks reads the checks of the node id; null reads nothing.
function useNodeChecks(node: string | null, tick: number) {
  const r = useJSON<CheckRow[]>(node === null ? null : `/api/checks?node=${encodeURIComponent(node)}`, tick)
  return { checks: r.data?.filter((c) => c.node === node) ?? null, error: r.data ? null : r.error }
}

// NodeChecks is the "Checks" section of the map's node panel. A node without
// checks has no section.
export function NodeChecks({ node, tick = 0 }: { node: string; tick?: number }) {
  const { checks, error } = useNodeChecks(node, tick)
  if (!error && !checks?.length) return null
  return (
    <div>
      <h3 className="text-[0.75rem] font-semibold uppercase tracking-wide text-ink-2">Checks</h3>
      {error ? (
        <p className="mt-1 text-[0.8125rem] text-blaze">Could not load checks. {error}.</p>
      ) : (
        <ul className="mt-1 divide-y divide-rule border-y border-rule">
          {checks!.map((c) => (
            <li key={c.ref}>
              <a href={checkHref(c)} className="flex flex-wrap items-center gap-x-2 gap-y-1 py-1.5 hover:bg-sunk">
                <span className="flex w-3 justify-center" title={c.state}>
                  <span className="lozenge" data-state={LOZENGE[c.state]} aria-hidden />
                  <span className="sr-only">{c.state}</span>
                </span>
                <span className="min-w-0 break-all font-mono text-[0.8125rem] font-bold">{c.id}</span>
                <span className="ml-auto">
                  <BeatStrip beats={c.beats} max={30} />
                </span>
                <span className="tabular w-full pl-5 font-mono text-[0.75rem] text-ink-2">{uptimeText(c.uptime["24h"])} 24h</span>
              </a>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

// ChecksLink opens the Checks screen on the node, when it has checks.
export function ChecksLink({ node, tick = 0 }: { node: string | null; tick?: number }) {
  const { checks } = useNodeChecks(node, tick)
  if (!node || !checks?.length) return null
  return (
    <a href={`#/checks?node=${encodeURIComponent(node)}`} className="ml-2 underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
      Checks
    </a>
  )
}
