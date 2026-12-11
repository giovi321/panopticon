import { SignInAgain } from "@/components/sign-in-again"
import { StackLight } from "@/components/stack-light"
import { ThinkingOrb } from "@/components/thinking-orb"
import { Input } from "@/components/ui/input"
import { ago, clock, isHeld, isSnoozed, isoTime, issueHref, sortIssues, splitInformational, stampText, stateOf, type Issue } from "@/lib/issues"
import { customTitle, type CardType } from "@/dashboard/registry"
import { useFoldCount } from "@/dashboard/fold"

// Issues list: the signpost of the Status screen, one finger sign per
// open or snoozed issue with its compact stack light and thinking orb.

type IssuesSettings = { title?: string; limit: number }

export const issuesCard: CardType<IssuesSettings> = {
  type: "issues",
  label: "Issues",
  description: "Finger signs with stack light and orb",
  group: "Issues",
  sizing: "content",
  size: { initial: { w: 5, h: 8 }, min: { w: 3, h: 3 }, maxH: 40 },
  read: (raw) => ({
    title: customTitle(raw),
    limit: typeof raw.limit === "number" && raw.limit > 0 ? Math.min(50, Math.round(raw.limit)) : 0,
  }),
  title: (s) => s.title ?? "Issues",
  summary: (_s, data) => (data.issues.data ? `${splitInformational(sortIssues(data.issues.data)).regular.length} open` : "open issues"),
  Thumb: () => (
    <svg viewBox="0 0 72 48" aria-hidden className="thumb">
      <path d="M8 8h48l6 5-6 5H8zM8 26h48l6 5-6 5H8z" />
      <path d="M56 8l6 5-6 5M56 26l6 5-6 5" className="thumb-accent" />
    </svg>
  ),
  View: ({ settings, data, headingId }) => {
    const rules = data.rules.data
    const enabledRules = Array.isArray(rules) ? rules.filter((r) => r.enabled).length : null
    return <Issues settings={settings} issues={data.issues} enabledRules={enabledRules} headingId={headingId} />
  },
  Editor: ({ idPrefix, settings, onChange }) => (
    <div>
      <label htmlFor={`${idPrefix}-limit`} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
        Show at most
      </label>
      <div className="flex items-center gap-2">
        <Input
          id={`${idPrefix}-limit`}
          type="number"
          min={0}
          max={50}
          className="w-20"
          value={settings.limit || ""}
          placeholder="all"
          onChange={(e) => onChange({ ...settings, limit: Math.max(0, Math.min(50, Number(e.target.value) || 0)) })}
        />
        <span className="text-sm text-ink-2">issues, most urgent first. Empty shows all.</span>
      </div>
    </div>
  ),
}

function Signpost({ issues }: { issues: Issue[] }) {
  return (
    <ul className="space-y-2" aria-label="Open issues">
      {issues.map((p) => {
        const stamp = stampText(p)
        return (
          <li key={p.id}>
            <a href={issueHref(p.ref)} className="block w-full text-left">
              <span className="finger" data-severity={p.severity} data-snoozed={isSnoozed(p) || isHeld(p) || p.state === "ignored"}>
                <span className="finger-face py-2.5 pl-3">
                  <span className="flex items-center gap-2 sm:gap-2.5">
                    {p.light && (
                      <>
                        <StackLight tower={p.light} size="md" className="hidden sm:inline-flex" />
                        <StackLight tower={p.light} size="sm" className="sm:hidden" />
                      </>
                    )}
                    <ThinkingOrb state={p.triage} size={18} />
                  </span>
                  <span className="min-w-0">
                    <span className="flex items-baseline gap-2">
                      <span className="truncate font-semibold">{p.title}</span>
                    </span>
                    <span className="mt-0.5 block text-xs text-ink-2">
                      <span className="font-mono">{p.ref}</span>
                      <span className="mx-1.5 text-ink-3">·</span>
                      <wbr />
                      {p.severity === "critical" ? (
                        <span className="font-semibold text-blaze">critical</span>
                      ) : (
                        <span className="font-semibold text-ochre">warning</span>
                      )}
                      <span className="mx-1.5 text-ink-3">·</span>
                      <wbr />
                      opened <span className="tabular font-mono">{clock(p.opened)}</span>
                      {p.children?.length ? (
                        <>
                          <span className="mx-1.5 text-ink-3">·</span>
                          <wbr />
                          {p.children.length} folded in
                        </>
                      ) : null}
                    </span>
                    {stamp && (
                      <span className="mt-1.5 inline-block border border-rule-strong px-1.5 py-px font-mono text-[0.6875rem] text-ink-2">
                        {stamp}
                      </span>
                    )}
                  </span>
                  <span className="text-right">
                    {isoTime(p.opened) && (
                      <>
                        <span className="sr-only">open for </span>
                        <span className="tabular whitespace-nowrap font-mono text-base font-bold">{ago(p.opened)}</span>
                      </>
                    )}
                  </span>
                  <span className="finger-tip" aria-hidden />
                </span>
              </span>
              <span className="sr-only">, {stateOf(p)}; open the issue page</span>
            </a>
          </li>
        )
      })}
    </ul>
  )
}

// UpdatesAvailable lists the image-update issues apart from the open ones,
// collapsed by default: they wait for the owner and are not incidents.
function UpdatesAvailable({ issues }: { issues: Issue[] }) {
  const live = issues.filter((p) => ["open", "snoozed"].includes(stateOf(p)))
  if (live.length === 0) return null
  return (
    <details className="updates border border-rule-strong bg-surface">
      <summary className="flex cursor-pointer items-baseline gap-2 px-3 py-2.5 text-sm font-semibold">
        <span>Updates available</span>
        <span className="tabular font-mono text-ink-2">{live.length}</span>
        <span className="ml-auto text-xs font-normal text-ink-3">not counted as open issues</span>
      </summary>
      <ul aria-label="Updates available" className="divide-y divide-rule border-t border-rule">
        {live.map((p) => (
          <li key={p.id} className="flex flex-col gap-0.5 px-3 py-2 text-sm sm:flex-row sm:items-baseline sm:gap-3">
            <a href={issueHref(p.ref)} className="min-w-0 font-semibold underline sm:truncate decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
              {p.title}
            </a>
            <span className="whitespace-nowrap font-mono text-xs text-ink-2 sm:ml-auto">
              {p.node || p.root}
              {isoTime(p.opened) ? ` · ${ago(p.opened)}` : ""}
            </span>
          </li>
        ))}
      </ul>
    </details>
  )
}

function Issues({
  settings,
  issues,
  enabledRules,
  headingId,
}: {
  settings: IssuesSettings
  issues: Parameters<CardType<IssuesSettings>["View"]>[0]["data"]["issues"]
  enabledRules: number | null
  headingId: string
}) {
  const { regular: open, updates } = splitInformational(sortIssues(issues.data ?? []))
  const shown = settings.limit > 0 ? open.slice(0, settings.limit) : open
  useFoldCount(issues.data ? shown.length : undefined, { one: "issue", many: "issues" })

  return (
    <section aria-labelledby={headingId} className="min-w-0 space-y-3">
      <div className="card-head flex items-baseline gap-3">
        <h2 id={headingId} className="text-xl font-bold tracking-[-0.01em]">
          {settings.title ?? "Issues"}
        </h2>
        {issues.data && open.length > 0 && (
          <span className="tabular text-sm text-ink-2">
            {shown.length < open.length ? `${shown.length} of ${open.length} open` : `${open.length} open`}
          </span>
        )}
        <a href="#/issues" className="ml-auto text-sm font-semibold text-ink underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
          All issues
        </a>
      </div>
      {issues.signedOut ? (
        <SignInAgain />
      ) : issues.error ? (
        <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
          <p className="font-semibold text-blaze">Could not load issues</p>
          <p className="mt-1 text-ink-2">{issues.error}. This page retries every 30 s.</p>
        </div>
      ) : !issues.data ? (
        <div aria-hidden className="space-y-2">
          <span className="skeleton h-14!" />
          <span className="skeleton h-14!" />
        </div>
      ) : open.length === 0 ? (
        <div className="border border-rule-strong bg-surface p-4">
          <p className="flex items-center gap-2.5 font-semibold">
            <span className="lozenge" aria-hidden />
            No open issues
          </p>
          <p className="mt-1 text-sm text-ink-2">
            {enabledRules === 0
              ? "No rules are switched on yet, so nothing can raise one. Once they are, issues appear here with the hosts folded into them."
              : enabledRules !== null
                ? `All ${enabledRules} ${enabledRules === 1 ? "rule is" : "rules are"} quiet. Ignored and resolved issues leave this list; snoozed ones stay.`
                : "Nothing is wrong right now. Ignored and resolved issues leave this list; snoozed ones stay."}
          </p>
        </div>
      ) : (
        <Signpost issues={shown} />
      )}
      {issues.data && <UpdatesAvailable issues={updates} />}
    </section>
  )
}
