import type { ReactNode } from "react"
import { ExternalLink } from "lucide-react"
import { CopyButton } from "@/components/copy-button"
import { SignInAgain } from "@/components/sign-in-again"
import { useJSON } from "@/lib/data"
import { bytes, commitURL, uptime, versionLabel, when, type About } from "@/lib/about"

type Me = { name: string; method: "basic" | "oidc" | "none" | "token" } | null

const METHOD: Record<string, string> = {
  oidc: "signed in through the identity provider (OIDC)",
  basic: "signed in with a password",
  local: "signed in with a local account password",
  env: "signed in with an environment account password",
  none: "sign-in off, loopback only",
  token: "signed in with a sender token",
}

function Row({ k, children }: { k: string; children: ReactNode }) {
  return (
    <div className="grid gap-x-6 gap-y-1 border-b border-rule px-4 py-3 last:border-b-0 sm:grid-cols-[minmax(0,12rem)_minmax(0,1fr)]">
      <dt className="text-[0.8125rem] font-semibold">{k}</dt>
      <dd className="min-w-0 text-sm">{children}</dd>
    </div>
  )
}

function Panel({ id, title, children }: { id: string; title: string; children: ReactNode }) {
  return (
    <section aria-labelledby={id} className="border border-rule-strong bg-surface">
      <h3 id={id} className="border-b border-rule px-4 py-2.5 text-[0.9375rem] font-bold">
        {title}
      </h3>
      <dl>{children}</dl>
    </section>
  )
}

const unknown = <span className="text-ink-3">unknown</span>

export function AboutSection({ tick }: { tick: number }) {
  const about = useJSON<About>("/api/about", tick)
  const me = useJSON<Me>("/api/me", 0)
  const a = about.data
  const url = a ? commitURL(a.commit) : null
  const built = a ? when(a.buildDate) : null
  const started = a ? when(a.startedAt, false) : null
  const snapAt = a ? when(a.lastSnapshotAt, false) : null
  const snapNext = a ? when(a.nextSnapshotAt, false) : null

  return (
    <section aria-labelledby="about-h" className="min-w-0 max-w-[60rem]">
      <div className="mb-4">
        <h2 id="about-h" className="text-xl font-bold tracking-[-0.01em]">
          About
        </h2>
        <p className="mt-0.5 text-sm text-ink-2">This Panopticon, its build and its storage.</p>
      </div>

      {about.signedOut ? (
        <SignInAgain />
      ) : about.error ? (
        <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
          <p className="font-semibold text-blaze">Could not load the build details</p>
          <p className="mt-1 text-ink-2">{about.error}. This page retries every 30 s.</p>
        </div>
      ) : !a ? (
        <div aria-hidden className="space-y-6">
          <span className="skeleton h-48!" />
          <span className="skeleton h-28!" />
        </div>
      ) : (
        <div className="space-y-6">
          <Panel id="about-build" title="Build">
            <Row k="Version">
              <span className="font-mono text-[0.8125rem] font-medium">{versionLabel(a.version)}</span>
            </Row>
            <Row k="Commit">
              {a.commit === "unknown" ? (
                unknown
              ) : (
                <span className="flex flex-wrap items-center gap-x-3 gap-y-2">
                  {url ? (
                    <a
                      href={url}
                      target="_blank"
                      rel="noreferrer"
                      className="inline-flex min-w-0 items-center gap-1 break-all font-mono text-[0.8125rem] font-medium underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink"
                    >
                      {a.commit}
                      <ExternalLink className="size-3.5 shrink-0 text-ink-2" aria-hidden />
                      <span className="sr-only"> (opens GitHub)</span>
                    </a>
                  ) : (
                    <span className="break-all font-mono text-[0.8125rem] font-medium">{a.commit}</span>
                  )}
                  <CopyButton text={a.commit} label="Copy commit" />
                </span>
              )}
            </Row>
            <Row k="Built">{built ? <span className="tabular font-mono text-[0.8125rem]">{built}</span> : unknown}</Row>
            <Row k="Running since">
              {started ? (
                <>
                  <span className="tabular font-mono text-[0.8125rem]">{started}</span>
                  <span className="text-ink-2">, for </span>
                  <span className="tabular font-mono text-[0.8125rem]">{uptime(a.uptimeSeconds)}</span>
                </>
              ) : (
                unknown
              )}
            </Row>
            <Row k="Mode">
              {a.mode === "demo" ? "demo, sample hosts and issues" : "live"}
              {me.data?.method && METHOD[me.data.method] && <span className="text-ink-2">, {METHOD[me.data.method]}</span>}
            </Row>
          </Panel>

          <Panel id="about-storage" title="Storage">
            <Row k="Database">
              {a.databaseBytes !== undefined ? (
                <>
                  <span className="tabular font-mono text-[0.8125rem]">{bytes(a.databaseBytes)}</span>
                  {a.walBytes ? (
                    <>
                      <span className="text-ink-2">, write-ahead log </span>
                      <span className="tabular font-mono text-[0.8125rem]">{bytes(a.walBytes)}</span>
                    </>
                  ) : null}
                </>
              ) : a.databaseError ? (
                <span className="text-ochre">Size not readable: {a.databaseError}</span>
              ) : (
                unknown
              )}
            </Row>
            <Row k="Last snapshot">
              {!a.snapshots ? (
                <span className="text-ink-2">Nightly snapshots are off (storage.snapshot.keep is 0)</span>
              ) : (
                <span className="block space-y-1">
                  <span className="block">
                    {snapAt ? (
                      <span className="tabular font-mono text-[0.8125rem]">{snapAt}</span>
                    ) : (
                      <span className="text-ink-2">none since this start</span>
                    )}
                    {snapNext && (
                      <>
                        <span className="text-ink-2">; next at </span>
                        <span className="tabular font-mono text-[0.8125rem]">{snapNext}</span>
                      </>
                    )}
                  </span>
                  {a.lastSnapshotError && (
                    <span className="block font-semibold text-ochre">Last attempt failed: {a.lastSnapshotError}</span>
                  )}
                </span>
              )}
            </Row>
          </Panel>
        </div>
      )}
    </section>
  )
}
