import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react"
import { useCanWrite } from "@/lib/role"
import { Plus, Send } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { SignInAgain } from "@/components/sign-in-again"
import { useJSON } from "@/lib/data"
import { ago, clock, isoTime } from "@/lib/issues"
import {
  channelHref,
  health,
  lastSent,
  routeChanges,
  TELEGRAM_INTRO,
  outboxSummary,
  TELEGRAM_KEYS,
  selectedFromHash,
  settingRows,
  takes,
  useTestSend,
  type Channel,
  type ChannelDelivery,
  type ChannelOutbox,
  type RoutedRule,
  type TestResult,
  type Tone,
  type TriageState,
} from "@/lib/channels"
import { cn } from "@/lib/utils"
import { choiceText, type BrokersAnswer } from "@/lib/brokers"
import type { ConfigDoc } from "@/lib/config"
import { ChannelEditor } from "@/channel-editor"
import { ConfigSection } from "@/settings-config"
import { CHANNEL_LIST, TYPE_WORD, editable, originLine, originOf, othersOf, type EventName, type Origin } from "@/lib/channel-editor"

const LIST_LIMIT = 20
const DETAIL_LIMIT = 50

const TONE_CLASS: Record<Tone, string> = {
  quiet: "text-ink-2",
  ochre: "font-semibold text-ochre",
  blaze: "font-bold text-blaze",
  off: "text-ink-3",
}

// useOutboxes fetches every channel's outbox state at once; one request per
// channel, refetched with the live tick.
function useOutboxes(ids: string[], tick: number, limit: number) {
  const [data, setData] = useState<Record<string, ChannelOutbox>>({})
  const [error, setError] = useState<string | null>(null)
  const key = ids.join(",")
  useEffect(() => {
    if (!key) return
    let live = true
    Promise.all(
      key.split(",").map((id) =>
        fetch(`/api/channels/${encodeURIComponent(id)}/deliveries?limit=${limit}`, { headers: { Accept: "application/json" } }).then((r) =>
          r.ok ? (r.json() as Promise<ChannelOutbox>) : Promise.reject(new Error(`the outbox of ${id} answered ${r.status}`)),
        ),
      ),
    )
      .then((list) => {
        if (!live) return
        setData(Object.fromEntries(list.map((o) => [o.channel, o])))
        setError(null)
      })
      .catch((e: Error) => live && setError(e.message))
    return () => {
      live = false
    }
  }, [key, tick, limit])
  return { data, error }
}

function Takes({ c }: { c: Channel }) {
  const t = takes(c)
  return t.every ? (
    <span>every event</span>
  ) : (
    <span className="font-mono text-[0.75rem]">{t.kinds.join(", ")}</span>
  )
}

function Health({ c, ob }: { c: Channel; ob: ChannelOutbox | null }) {
  const h = health(c, ob)
  const sent = lastSent(ob)
  if (h.word) return <span className={cn("text-[0.8125rem]", TONE_CLASS[h.tone])}>{h.word}</span>
  if (!ob) return <span className="skeleton w-16" aria-hidden />
  return sent ? (
    <span className="text-[0.8125rem] text-ink-2">
      sent <span className="tabular font-mono">{ago(sent)}</span>
      {ago(sent) !== "now" && " ago"}
    </span>
  ) : (
    <span className="text-[0.8125rem] text-ink-3">nothing sent yet</span>
  )
}

// savedOnly are the channels saved in Settings that the running list does
// not have (a row the server could not use), so they can still be fixed.
function savedOnly(list: Channel[], doc: ConfigDoc | null): Channel[] {
  const have = new Set(list.map((c) => c.id))
  return (doc?.lists?.[CHANNEL_LIST] ?? [])
    .filter((i) => i.source === "db" && !i.hidden && !have.has(i.id))
    .map((i) => {
      const cfg = i.config ?? {}
      return {
        id: i.id,
        type: String(cfg.type ?? ""),
        enabled: cfg.enabled !== false,
        events: Array.isArray(cfg.events) ? (cfg.events as string[]) : [],
        trackedOnly: false,
        settings: {},
        source: "db" as const,
        error: i.error || "Saved, but not in use yet",
      }
    })
}

export function ChannelsSection({ tick }: { tick: number }) {
  const canWrite = useCanWrite()
  // A save bumps version, so the lists load again at once.
  const [version, setVersion] = useState(0)
  const reload = useCallback(() => setVersion((v) => v + 1), [])
  const t = tick + version * 1000003
  const channels = useJSON<Channel[]>("/api/channels", t)
  const rules = useJSON<RoutedRule[]>("/api/rules", tick)
  const triage = useJSON<TriageState>("/api/triage", tick)
  // The saved rows and the event list are an editor's reads; a viewer makes
  // neither and gets no edit controls.
  const doc = useJSON<ConfigDoc>(canWrite ? "/api/config" : null, t)
  const events = useJSON<EventName[]>(canWrite ? "/api/channels/events" : null, version)
  const running = useMemo(() => (Array.isArray(channels.data) ? channels.data : []), [channels.data])
  const list = useMemo(() => [...running, ...savedOnly(running, doc.data)], [running, doc.data])
  const items = doc.data?.lists?.[CHANNEL_LIST] ?? null
  const outboxes = useOutboxes(
    running.map((c) => c.id),
    tick,
    LIST_LIMIT,
  )
  const [picked, setPicked] = useState<string | null>(() => selectedFromHash(location.hash))
  const [adding, setAdding] = useState(false)
  const current = adding ? null : (list.find((c) => c.id === picked) ?? list[0] ?? null)
  const { results, send } = useTestSend()
  const on = list.filter((c) => c.enabled).length
  const canAdd = canWrite && !!doc.data
  const catalog = Array.isArray(events.data) ? events.data : null

  // Selection lives in the hash so a channel can be linked, without a
  // hashchange that would scroll the page.
  // On a narrow screen the detail sits below the list: bring it into view.
  const detail = useRef<HTMLDivElement>(null)
  const show = () => {
    if (!matchMedia("(min-width: 80rem)").matches) window.setTimeout(() => detail.current?.scrollIntoView({ block: "start" }), 0)
  }
  const pick = (id: string) => {
    setAdding(false)
    setPicked(id)
    history.replaceState(null, "", channelHref(id))
    show()
  }
  const editorFor = (c: Channel, origin: Origin): ReactNode => {
    if (!editable(origin, canWrite) || !doc.data) return null
    const item = (items ?? []).find((i) => i.id === c.id && i.source === "db")
    if (!item) return null
    return (
      <ChannelEditor
        key={`${c.id}:${item.updatedAt ?? ""}:${JSON.stringify(item.config ?? {})}`}
        saved={{ id: c.id, row: item.config ?? {} }}
        items={items ?? []}
        others={othersOf(items, list, c.id)}
        catalog={catalog}
        secretsAvailable={doc.data.secretsAvailable}
        secretsReason={doc.data.secretsReason}
        onSaved={reload}
        onDeleted={() => {
          setPicked(null)
          history.replaceState(null, "", "#/settings/channels")
          reload()
        }}
      />
    )
  }

  return (
    <div className="grid gap-x-8 gap-y-6 xl:grid-cols-[minmax(0,1fr)_minmax(0,1.3fr)] xl:grid-rows-[auto_1fr] xl:items-start">
      <section aria-labelledby="channels-h" className="min-w-0">
        <div className="mb-3 flex flex-wrap items-baseline gap-x-4 gap-y-2">
          <h2 id="channels-h" className="text-xl font-bold tracking-[-0.01em]">
            Channels
          </h2>
          {channels.data && list.length > 0 && (
            <p className="text-sm text-ink-2">
              <span className="tabular font-semibold text-ink">{list.length}</span> {list.length === 1 ? "channel" : "channels"},{" "}
              <span className="tabular font-semibold text-ink">{on}</span> on
            </p>
          )}
          {canAdd && (
            <Button
              size="sm"
              variant="outline"
              className="ml-auto self-center"
              aria-pressed={adding}
              onClick={() => {
                setAdding(true)
                show()
              }}
            >
              <Plus aria-hidden /> Add channel
            </Button>
          )}
        </div>

        {channels.signedOut ? (
          <SignInAgain />
        ) : channels.error ? (
          <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
            <p className="font-semibold text-blaze">Could not load channels</p>
            <p className="mt-1 text-ink-2">{channels.error}. This page retries every 30 s.</p>
          </div>
        ) : (
          <div className="border border-rule-strong bg-surface">
            <Table>
              <TableHeader>
                <TableRow className="hover:bg-transparent">
                  <TableHead>Channel</TableHead>
                  <TableHead className="hidden sm:table-cell">Takes</TableHead>
                  <TableHead className="text-right">Outbox</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {!channels.data &&
                  [0, 1, 2].map((i) => (
                    <TableRow key={i} aria-hidden className="hover:bg-transparent">
                      <TableCell className="h-12">
                        <span className="skeleton w-28" />
                      </TableCell>
                      <TableCell className="hidden sm:table-cell">
                        <span className="skeleton w-20" />
                      </TableCell>
                      <TableCell>
                        <span className="skeleton ml-auto w-14" />
                      </TableCell>
                    </TableRow>
                  ))}
                {channels.data && list.length === 0 && (
                  <TableRow className="hover:bg-transparent">
                    <TableCell colSpan={3} className="py-8">
                      <p className="font-semibold">No channels yet</p>
                      <p className="mt-1 text-sm text-ink-2">
                        Issues stay in Panopticon until a channel sends them on: Telegram, a webhook, MQTT or the vault.
                        {canAdd ? " Add one with Add channel." : canWrite ? "" : " An admin can add one here."}
                      </p>
                    </TableCell>
                  </TableRow>
                )}
                {list.map((c) => {
                  const sel = current?.id === c.id
                  const ob = outboxes.data[c.id] ?? null
                  const origin = originOf(c.id, c.source, items)
                  return (
                    <TableRow key={c.id} data-state={sel ? "selected" : undefined} className={cn(sel && "bg-sunk", !c.enabled && "text-ink-2")}>
                      <TableCell className="h-12 py-2">
                        <a
                          href={channelHref(c.id)}
                          aria-current={sel ? "true" : undefined}
                          onClick={(e) => {
                            e.preventDefault()
                            pick(c.id)
                          }}
                          className={cn(
                            "font-mono text-[0.8125rem] underline underline-offset-[0.2em] hover:decoration-ink",
                            sel ? "font-bold decoration-ink" : "font-medium decoration-rule-strong",
                          )}
                        >
                          {c.id}
                        </a>
                        {origin === "env" && <SourceStamp />}
                        <span className="block text-xs text-ink-2">
                          {TYPE_WORD[c.type] ?? c.type}
                          <span className="sm:hidden">
                            {" · "}
                            <Takes c={c} />
                          </span>
                        </span>
                      </TableCell>
                      <TableCell className="hidden text-[0.8125rem] sm:table-cell">
                        <Takes c={c} />
                        {c.trackedOnly && <span className="block text-xs text-ink-2">tracked issues only</span>}
                      </TableCell>
                      <TableCell className="text-right">
                        {c.error ? (
                          <span className="text-[0.8125rem] font-semibold text-blaze">not in use</span>
                        ) : (
                          <Health c={c} ob={ob} />
                        )}
                        {ob && outboxSummary(ob.counts) && <span className="tabular block font-mono text-xs text-ink-3">{outboxSummary(ob.counts)}</span>}
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          </div>
        )}
        {outboxes.error && (
          <p role="alert" className="mt-2 text-sm text-blaze">
            Could not load the outbox: {outboxes.error}.
          </p>
        )}
        {doc.error && canWrite && (
          <p role="alert" className="mt-2 text-sm text-blaze">
            Could not load the saved channels, so they cannot be changed here: {doc.error}.
          </p>
        )}
        <p className="mt-2 text-xs text-ink-3">
          Channels added here take effect at once, without a restart. Channels set in the environment are read only here. A switched-off channel gets nothing but can still send a test.
        </p>
      </section>

      <div ref={detail} className="min-w-0 scroll-mt-28 xl:col-start-2 xl:row-span-2 xl:row-start-1">
        {adding && doc.data ? (
          <section aria-labelledby="new-channel-h" className="min-w-0 border border-rule-strong bg-surface">
            <header className="border-b border-rule px-4 py-3">
              <h2 id="new-channel-h" className="text-lg font-bold leading-snug">
                New channel
              </h2>
              <p className="text-sm text-ink-2">Saved with the channels of Settings. It takes events as soon as it is added.</p>
            </header>
            <div className="px-4 py-4">
              <ChannelEditor
                saved={null}
                items={items ?? []}
                others={othersOf(items, list, null)}
                catalog={catalog}
                secretsAvailable={doc.data.secretsAvailable}
                secretsReason={doc.data.secretsReason}
                onCancel={() => setAdding(false)}
                onSaved={(id) => {
                  pick(id)
                  reload()
                }}
              />
            </div>
          </section>
        ) : (
          current && (
            <Detail
              key={current.id}
              c={current}
              tick={tick}
              rules={rules.data}
              result={results[current.id]}
              onTest={() => send(current.id)}
              origin={originOf(current.id, current.source, items)}
              editor={editorFor(current, originOf(current.id, current.source, items))}
            />
          )
        )}
      </div>

      <TelegramButtonsCard tick={tick} />

      <Triage t={triage} />
    </div>
  )
}

// TelegramButtonsCard is the settings of the buttons. Settings are read by
// administrators only, so a viewer gets no card.
export function TelegramButtonsCard({ tick }: { tick: number }) {
  if (!useCanWrite()) return null
  return (
    <div className="min-w-0 xl:col-span-2">
      <ConfigSection section="channels" title="Telegram buttons" intro={TELEGRAM_INTRO} tick={tick} embedded only={TELEGRAM_KEYS} />
    </div>
  )
}

// SourceStamp marks a channel the page cannot change: it comes from the
// environment.
function SourceStamp() {
  return (
    <span className="ml-2 border border-rule-strong px-1 align-middle font-mono text-[0.6875rem] text-ink-3">
      environment
    </span>
  )
}

function Triage({ t }: { t: ReturnType<typeof useJSON<TriageState>> }) {
  if (!t.data || t.error || t.signedOut) return null
  const targets = t.data.targets ?? []
  const running = t.data.running ?? []
  return (
    <section aria-labelledby="triage-h" className="min-w-0 self-start border border-rule-strong bg-surface xl:col-start-1 xl:row-start-2">
      <h3 id="triage-h" className="border-b border-rule px-4 py-2.5 text-[0.9375rem] font-bold">
        Triage targets
      </h3>
      <div className="px-4 py-3 text-sm">
        {targets.length === 0 ? (
          <p className="text-ink-2">No triage target is set up, so Ask the agent is off. Targets are set up in Settings, under AI targets.</p>
        ) : (
          <>
            <p>
              {targets.map((x, i) => (
                <span key={x}>
                  {i > 0 && <span className="text-ink-2">, then </span>}
                  <span className="font-mono text-[0.8125rem] font-semibold text-alpine">{x}</span>
                </span>
              ))}
            </p>
            <p className="mt-1 text-ink-2">
              The first target that answers ends the run.
              {running.length > 0 && (
                <>
                  {" "}
                  Working on{" "}
                  {running.map((id, i) => (
                    <span key={id}>
                      {i > 0 && ", "}
                      <a href={`#/issues/L${id}`} className="font-mono text-ink underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
                        L{id}
                      </a>
                    </span>
                  ))}
                  .
                </>
              )}
            </p>
          </>
        )}
      </div>
    </section>
  )
}

const STATUS_CLASS: Record<ChannelDelivery["status"], string> = {
  sent: "text-ink-2",
  pending: "font-semibold text-ochre",
  failed: "font-bold text-blaze",
  gated: "font-semibold text-ochre",
  held: "font-semibold text-ochre",
  superseded: "text-ink-3",
  capped: "font-semibold text-ochre",
  covered: "text-ink-3",
  flooded: "font-semibold text-ochre",
}

function TestFeedback({ c, r }: { c: Channel; r?: TestResult }) {
  const text = !r
    ? c.type === "vault"
      ? "For the vault, a test checks that the issues directory is writable; it writes no note."
      : "A test goes out at once, on or off, and is not kept in the outbox."
    : r.phase === "sending"
      ? `Sending a test message through ${c.id}.`
      : r.phase === "delivered"
        ? c.type === "vault"
          ? `Checked at ${clock(r.at)}: the issues directory is writable.`
          : `Delivered at ${clock(r.at)}. ${TYPE_WORD[c.type] ?? c.type} accepted the test message.`
        : ""
  return (
    <div role={r?.phase === "failed" ? "alert" : "status"} aria-live="polite" className="mt-2">
      {r?.phase === "failed" ? (
        <div className="border border-blaze bg-blaze-wash px-3 py-2 text-sm">
          <p className="font-semibold text-blaze">Not delivered at {clock(r.at)}</p>
          <p className="mt-0.5 break-words font-mono text-[0.75rem] text-ink">{r.error}</p>
        </div>
      ) : (
        <p className={cn("text-sm", r?.phase === "delivered" ? "font-semibold text-ink" : "text-ink-2")}>{text}</p>
      )}
    </div>
  )
}

export function Detail({
  c,
  tick,
  rules,
  result,
  onTest,
  origin,
  editor,
}: {
  c: Channel
  tick: number
  rules: RoutedRule[] | null
  result?: TestResult
  onTest: () => void
  // Where the channel comes from; a file channel says so.
  origin?: Origin
  // The editor of a channel saved in Settings, for an account that may
  // change it; it takes the place of the read-only settings.
  editor?: ReactNode
}) {
  const canWrite = useCanWrite()
  const ob = useJSON<ChannelOutbox>(c.error ? null : `/api/channels/${encodeURIComponent(c.id)}/deliveries?limit=${DETAIL_LIMIT}`, tick)
  const fromWhere = originLine(origin ?? (c.source === "env" ? "env" : "unknown"))
  const changes = useMemo(() => routeChanges(c, Array.isArray(rules) ? rules : []), [c, rules])
  const t = takes(c)
  const brokers = useJSON<BrokersAnswer>("/api/brokers", tick)
  const settings = settingRows(c.settings ?? {}).filter(([k]) => !(c.type === "mqtt" && k === "broker"))
  const brokerChoice = c.type === "mqtt" ? choiceText(String(c.settings?.broker ?? ""), brokers.data) : null
  const o = ob.data
  const sending = result?.phase === "sending"
  const sectionH = "mb-2 text-[0.75rem] font-semibold uppercase tracking-[0.04em] text-ink-2"

  return (
    <section aria-labelledby="channel-h" className="min-w-0 border border-rule-strong bg-surface">
      <header className="border-b border-rule px-4 py-3">
        <div className="flex flex-wrap items-start gap-x-4 gap-y-2">
          <div className="min-w-0 flex-1">
            <h2 id="channel-h" className="font-mono text-lg font-bold leading-snug">
              {c.id}
            </h2>
            <p className="text-sm text-ink-2">
              {TYPE_WORD[c.type] ?? c.type}
              {" · "}
              {c.enabled ? <span className="font-semibold text-ink">on</span> : <span>off</span>}
              {c.status && (
                <>
                  {" · "}
                  <span className={cn(c.status === "unavailable" && "font-semibold text-ochre")}>{c.status === "ok" ? "directory reachable" : c.status}</span>
                </>
              )}
            </p>
          </div>
          {canWrite && !c.error && (
            <Button variant="outline" size="sm" disabled={sending} onClick={onTest}>
              <Send aria-hidden /> {sending ? "Sending" : "Send a test message"}
            </Button>
          )}
        </div>
        {fromWhere && <p className="mt-1 text-[0.8125rem] text-ink-2">{fromWhere}</p>}
        {c.error && (
          <p role="alert" className="mt-1 text-[0.8125rem] font-semibold text-blaze">
            Not in use: {c.error}
          </p>
        )}
        {!c.error && <TestFeedback c={c} r={result} />}
      </header>

      <div className={cn("grid gap-x-8 gap-y-5 px-4 py-4", !editor && "sm:grid-cols-2")}>
        <div className="min-w-0">
          <h3 className={sectionH}>Takes</h3>
          <p className="text-sm">
            {!c.enabled ? (
              <span className="text-ink-2">Nothing while it is off. Switched on, it would take </span>
            ) : null}
            {t.every ? (
              c.enabled ? (
                "Every event kind"
              ) : (
                "every event kind"
              )
            ) : (
              <>
                {c.enabled && "Only "}
                <span className="font-mono text-[0.8125rem]">{t.kinds.join(", ")}</span>
              </>
            )}
            {c.trackedOnly && <span className="text-ink-2">, of tracked issues only</span>}
          </p>
          {changes.length === 0 ? (
            <p className="mt-1.5 text-xs text-ink-2">No rule changes this with its routes.</p>
          ) : (
            <ul className="mt-2 space-y-1.5 text-[0.8125rem]">
              {changes.map((r) => (
                <li key={r.id} className={cn(!r.enabled && "text-ink-2")}>
                  <a href="#/rules" className="font-semibold underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
                    {r.name}
                  </a>
                  {!r.enabled && <span className="text-ink-3"> (off)</span>}
                  {r.adds.length > 0 && (
                    <span className="block text-ink-2">
                      also sends <span className="font-mono text-[0.75rem] text-ink">{r.adds.join(", ")}</span>
                    </span>
                  )}
                  {r.removes.length > 0 && (
                    <span className="block text-ink-2">
                      sends <span className="font-mono text-[0.75rem] text-ink">{r.removes.join(", ")}</span> elsewhere
                    </span>
                  )}
                </li>
              ))}
            </ul>
          )}
        </div>

        {!editor && (
        <div className="min-w-0">
          <h3 className={sectionH}>Settings</h3>
          {brokerChoice && (
            <dl className="mb-1 grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 text-sm">
              <dt className="font-mono text-[0.75rem] leading-5 text-ink-2">broker</dt>
              <dd className={cn("break-all font-mono text-[0.75rem] leading-5", brokerChoice.missing && "font-bold text-blaze")}>
                {brokerChoice.text}
                {brokerChoice.missing && <span className="font-sans">. No MQTT broker has this id; nothing is sent</span>}
              </dd>
            </dl>
          )}
          {settings.length === 0 ? (
            brokerChoice ? null : <p className="text-sm text-ink-2">None beyond the defaults.</p>
          ) : (
            <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-sm">
              {settings.map(([k, v]) => (
                <div key={k} className="contents">
                  <dt className="font-mono text-[0.75rem] leading-5 text-ink-2">{k}</dt>
                  <dd className="break-all font-mono text-[0.75rem] leading-5">{v}</dd>
                </div>
              ))}
            </dl>
          )}
          <p className="mt-1.5 text-xs text-ink-3">Tokens and secrets are never shown; values in URLs are hidden.</p>
        </div>
        )}
      </div>

      {editor && (
        <div className="border-t border-rule px-4 py-4">
          <h3 className={sectionH}>Settings</h3>
          {editor}
        </div>
      )}

      <div className="border-t border-rule px-4 py-3">
        <h3 className={sectionH}>Outbox</h3>
        {ob.signedOut ? (
          <p className="text-sm text-ink-2">Your session has ended.</p>
        ) : ob.error ? (
          <p role="alert" className="text-sm text-blaze">
            Could not load the outbox. {ob.error}.
          </p>
        ) : !o ? (
          <span className="skeleton w-48" aria-hidden />
        ) : (
          <p className="flex flex-wrap gap-x-5 gap-y-1 text-sm">
            <span>
              <span className={cn("tabular font-mono font-bold", o.counts.pending > 0 ? "text-ochre" : "text-ink-3")}>{o.counts.pending}</span>{" "}
              <span className="text-ink-2">pending</span>
              {o.oldestPending && (
                <span className="text-ink-2">
                  , oldest <span className="tabular font-mono text-ink">{ago(o.oldestPending)}</span>
                </span>
              )}
            </span>
            <span>
              <span className="tabular font-mono font-bold">{o.counts.sent}</span> <span className="text-ink-2">sent</span>
            </span>
            <span>
              <span className={cn("tabular font-mono font-bold", o.counts.failed > 0 ? "text-blaze" : "text-ink-3")}>{o.counts.failed}</span>{" "}
              <span className="text-ink-2">failed</span>
            </span>
            {((o.counts.gated ?? 0) > 0 || (o.counts.held ?? 0) > 0) && (
              <span>
                <span className="tabular font-mono font-bold text-ochre">{o.counts.gated ?? 0}</span> <span className="text-ink-2">waiting for the gate</span>,{" "}
                <span className="tabular font-mono font-bold text-ochre">{o.counts.held ?? 0}</span> <span className="text-ink-2">held</span>
              </span>
            )}
            {(o.counts.superseded ?? 0) > 0 && (
              <span>
                <span className="tabular font-mono font-bold text-ink-3">{o.counts.superseded}</span>{" "}
                <span className="text-ink-2">superseded (released with another page, not sent)</span>
              </span>
            )}
            {((o.counts.capped ?? 0) > 0 || (o.counts.covered ?? 0) > 0) && (
              <span>
                <span className="tabular font-mono font-bold text-ochre">{o.counts.capped ?? 0}</span>{" "}
                <span className="text-ink-2">over the burst cap, listed at the window's end</span>,{" "}
                <span className="tabular font-mono font-bold text-ink-3">{o.counts.covered ?? 0}</span>{" "}
                <span className="text-ink-2">listed in another page or a summary</span>
              </span>
            )}
            {(o.counts.flooded ?? 0) > 0 && (
              <span>
                <span className="tabular font-mono font-bold text-ochre">{o.counts.flooded}</span>{" "}
                <span className="text-ink-2">held by the flood guard, in the hour's summary</span>
              </span>
            )}
          </p>
        )}
      </div>

      <div className="border-t border-rule">
        <h3 className={cn(sectionH, "px-4 pt-3")}>Recent deliveries</h3>
        {o && o.deliveries.length === 0 ? (
          <p className="px-4 pb-4 text-sm text-ink-2">
            {c.enabled ? "Nothing has been routed to this channel yet." : "Nothing on record. A switched-off channel gets no deliveries."}
          </p>
        ) : o ? (
          <Deliveries list={o.deliveries} />
        ) : null}
        {o && o.deliveries.length >= DETAIL_LIMIT && (
          <p className="border-t border-rule px-4 py-2 text-xs text-ink-3">The newest {DETAIL_LIMIT} are shown.</p>
        )}
      </div>
    </section>
  )
}

function Deliveries({ list }: { list: ChannelDelivery[] }) {
  return (
    <Table>
      <TableHeader>
        <TableRow className="hover:bg-transparent">
          <TableHead className="hidden w-0 whitespace-nowrap sm:table-cell">Queued</TableHead>
          <TableHead>Message</TableHead>
          <TableHead className="text-right">State</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {list.map((d) => (
          <TableRow key={`${d.source}-${d.id}`} className="hover:bg-transparent">
            <TableCell className="tabular hidden whitespace-nowrap py-2 align-top font-mono text-[0.75rem] text-ink-2 sm:table-cell">
              <time dateTime={isoTime(d.created)?.toISOString()} title={clock(d.created)}>
                {ago(d.created)}
              </time>
            </TableCell>
            <TableCell className="min-w-0 py-2 align-top">
              <span className="block text-[0.8125rem]">
                {d.issueId ? (
                  <a href={`#/issues/L${d.issueId}`} className="underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
                    <span className="font-mono text-ink-2">L{d.issueId}</span> {d.title}
                  </a>
                ) : (
                  <span>{d.title}</span>
                )}
              </span>
              <span className="block font-mono text-[0.75rem] text-ink-2">
                {d.kind}
                <span className="sm:hidden"> · {ago(d.created) === "now" ? "now" : `${ago(d.created)} ago`}</span>
              </span>
              {d.lastError && d.status !== "sent" && (
                <span className="mt-0.5 block break-words font-mono text-[0.75rem] text-ink">{d.lastError}</span>
              )}
            </TableCell>
            <TableCell className="whitespace-nowrap py-2 text-right align-top text-[0.8125rem]">
              <span className={STATUS_CLASS[d.status]}>{d.status}</span>
              <span className="tabular block font-mono text-[0.75rem] text-ink-3">
                {d.attempts} {d.attempts === 1 ? "try" : "tries"}
              </span>
              {d.status === "pending" &&
                (d.attempts > 0 && d.nextAt ? (
                  <span className="tabular block font-mono text-[0.75rem] text-ink-2">next {clock(d.nextAt)}</span>
                ) : (
                  <span className="block text-[0.75rem] text-ink-2">queued</span>
                ))}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}
