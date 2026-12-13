import { useCallback, useEffect, useRef, useState, type ReactNode } from "react"
import { Lock, RefreshCw } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Select } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { SignInAgain } from "@/components/sign-in-again"
import { StackLight } from "@/components/stack-light"
import { BrokerPicker } from "@/components/broker-picker"
import { useJSON } from "@/lib/data"
import { clock } from "@/lib/issues"
import { useCanWrite } from "@/lib/role"
import {
  FIXED_LIT_BY,
  LAMP_MEANING,
  LAMP_NAME,
  ORDER,
  SIGNALS,
  SIGNAL_LABEL,
  fieldOf,
  nowLine,
  useTowerTest,
  type BlinkRule,
  type LampColour,
  type LightSettings,
  type Signal,
  type Tower,
} from "@/lib/stacklight"
import { cn } from "@/lib/utils"

const SWATCH: Record<LampColour, string> = {
  red: "var(--lamp-red)",
  yellow: "var(--lamp-amber)",
  green: "var(--lamp-green)",
  blue: "var(--lamp-blue)",
  white: "var(--lamp-white)",
}

type Save = { phase: "idle" } | { phase: "saving" } | { phase: "saved"; at: string } | { phase: "failed"; error: string; field: string | null }

// useSettings loads the stored settings and saves every change at once.
// The newest change wins: an older answer arriving late is dropped.
function useSettings(tick: number) {
  const loaded = useJSON<LightSettings>("/api/settings/stacklight", tick)
  const [draft, setDraft] = useState<LightSettings | null>(null)
  const [save, setSave] = useState<Save>({ phase: "idle" })
  const seq = useRef(0)
  useEffect(() => {
    if (loaded.data && save.phase !== "saving") setDraft((d) => d ?? loaded.data)
  }, [loaded.data, save.phase])

  const change = useCallback(async (next: LightSettings) => {
    setDraft(next)
    const n = ++seq.current
    setSave({ phase: "saving" })
    try {
      const { unlit: _unlit, ...body } = next
      const r = await fetch("/api/settings/stacklight", {
        method: "PUT",
        headers: { "Content-Type": "application/json", Accept: "application/json" },
        body: JSON.stringify(body),
      })
      if (n !== seq.current) return
      if (r.ok) {
        const saved = (await r.json()) as LightSettings
        setDraft(saved)
        setSave({ phase: "saved", at: new Date().toISOString() })
        return
      }
      if (r.status === 401) return setSave({ phase: "failed", error: "Your session has ended. Sign in again, then repeat the change.", field: null })
      const msg = await r
        .json()
        .then((b: { error?: string }) => b.error ?? "")
        .catch(() => "")
      setSave({ phase: "failed", error: msg ? `Not saved: ${msg}.` : `Not saved: the server answered ${r.status}.`, field: msg ? fieldOf(msg) : null })
    } catch {
      if (n === seq.current) setSave({ phase: "failed", error: "Not saved: Panopticon did not answer. Check the connection and try again.", field: null })
    }
  }, [])
  return { loaded, draft, save, change }
}

// usePreview asks the server for the estate tower now with the draft
// settings, so the preview uses the same model as the lists and MQTT.
function usePreview(draft: LightSettings | null, tick: number, canWrite: boolean) {
  const [tower, setTower] = useState<Tower | null>(null)
  const [error, setError] = useState<string | null>(null)
  const key = draft ? JSON.stringify({ ...draft, unlit: undefined }) : ""
  useEffect(() => {
    if (!key) return
    let live = true
    // A viewer cannot post a draft: the saved settings give the same tower.
    const ask = canWrite
      ? fetch("/api/stacklight/preview", { method: "POST", headers: { "Content-Type": "application/json", Accept: "application/json" }, body: key })
      : fetch("/api/stacklight", { headers: { Accept: "application/json" } })
    ask
      .then((r) => (r.ok ? r.json() : Promise.reject(new Error(`the preview answered ${r.status}`))))
      .then((b: { estate: Tower }) => {
        if (!live) return
        setTower(b.estate)
        setError(null)
      })
      .catch((e: Error) => live && setError(e.message))
    return () => {
      live = false
    }
  }, [key, tick, canWrite])
  return { tower, error }
}

function Panel({ title, label, children }: { title?: string; label?: string; children: ReactNode }) {
  return (
    <section aria-label={title ? undefined : label} className="min-w-0 border border-rule-strong bg-surface">
      {title && (
        <div className="flex min-h-11 items-center gap-3 border-b border-rule px-4 py-2">
          <h3 className="text-[0.9375rem] font-bold">{title}</h3>
        </div>
      )}
      {children}
    </section>
  )
}

function Row({ name, hint, children, id }: { name: string; hint?: string; children: ReactNode; id?: string }) {
  return (
    <div className="grid gap-x-6 gap-y-2 border-b border-rule px-4 py-3.5 last:border-b-0 sm:grid-cols-[minmax(0,15rem)_minmax(0,1fr)] sm:items-start">
      <div id={id}>
        <p className="text-sm font-semibold">{name}</p>
        {hint && <p className="mt-0.5 text-xs text-ink-2">{hint}</p>}
      </div>
      <div className="min-w-0">{children}</div>
    </div>
  )
}

function Seg<T extends string | number>({ label, value, options, onChange, disabled }: { label: string; value: T; options: [T, string][]; onChange: (v: T) => void; disabled?: boolean }) {
  return (
    <div role="group" aria-label={label} className="flex flex-wrap">
      {options.map(([v, text]) => (
        <button key={String(v)} type="button" className="seg disabled:opacity-50" aria-pressed={value === v} disabled={disabled} onClick={() => onChange(v)}>
          {text}
        </button>
      ))}
    </div>
  )
}

function Check({ checked, onChange, children }: { checked: boolean; onChange: (v: boolean) => void; children: ReactNode }) {
  return (
    <label className="flex cursor-pointer items-start gap-2.5 text-sm">
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} className="mt-0.5 size-4 shrink-0 accent-[var(--ink)]" />
      <span>{children}</span>
    </label>
  )
}

function Swatch({ c }: { c: LampColour }) {
  return (
    <span
      aria-hidden
      className="inline-block size-3.5 shrink-0 rounded-[1px]"
      style={{ background: SWATCH[c], boxShadow: c === "white" ? "inset 0 0 0 1.5px var(--ink-2)" : undefined }}
    />
  )
}

const BLINK_WORD: Record<BlinkRule, string> = { until_seen: "Until seen", never: "Never" }

// unlitLine says which assigned state the chosen lamp count leaves dark.
function unlitLine(s: LightSettings): string | null {
  const dropped: Signal[] = []
  if (s.lamps < 4 && s.blue !== "none") dropped.push(s.blue)
  if (s.lamps < 5 && s.white !== "none") dropped.push(s.white)
  if (dropped.length === 0) return null
  const names = dropped.map((d) => SIGNAL_LABEL[d].toLowerCase())
  return `With ${s.lamps} lamps no lamp shows ${names.join(" or ")}.`
}

function LampTable({ s, set, error }: { s: LightSettings; set: (n: LightSettings) => void; error: Save }) {
  const fieldErr = (f: string) => (error.phase === "failed" && error.field === f ? error.error : undefined)
  return (
    <Panel title="What lights each lamp">
      <Table>
        <TableHeader>
          <TableRow className="hover:bg-transparent">
            <TableHead>Lamp</TableHead>
            <TableHead>Lit by</TableHead>
            <TableHead className="hidden sm:table-cell">Blinks</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {ORDER.slice(0, s.lamps).map((c) => {
            const assignable = c === "blue" || c === "white"
            const blinkable = c === "red" || c === "yellow" || c === "blue"
            const other = c === "blue" ? s.white : s.blue
            const err = assignable ? fieldErr(c) : undefined
            return (
              <TableRow key={c} className="hover:bg-transparent">
                <TableCell className="h-13 align-middle">
                  <span className="flex items-center gap-2.5">
                    <Swatch c={c} />
                    <span>
                      <span className="block text-sm font-semibold">{LAMP_NAME[c]}</span>
                      <span className="block text-xs text-ink-2">{LAMP_MEANING[c]}</span>
                    </span>
                  </span>
                </TableCell>
                <TableCell className="align-middle">
                  {assignable ? (
                    <>
                      <Select
                        aria-label={`${LAMP_NAME[c]} lamp shows`}
                        aria-invalid={err ? true : undefined}
                        className="max-w-[19rem]"
                        value={c === "blue" ? s.blue : s.white}
                        onChange={(e) => set({ ...s, [c]: e.target.value as Signal })}
                      >
                        {SIGNALS.map((sig) => (
                          <option key={sig} value={sig} disabled={sig !== "none" && sig === other}>
                            {SIGNAL_LABEL[sig]}
                            {sig !== "none" && sig === other ? ` (on ${c === "blue" ? "white" : "blue"})` : ""}
                          </option>
                        ))}
                      </Select>
                      {err && <p className="mt-1 text-[0.8125rem] font-semibold text-blaze">{err}</p>}
                    </>
                  ) : (
                    <span className="inline-flex items-center gap-1.5 text-sm">
                      <Lock className="size-3.5 text-ink-3" aria-label="Fixed by IEC 60204-1" />
                      {FIXED_LIT_BY[c]}
                    </span>
                  )}
                  {blinkable && (
                    <span className="mt-2 block sm:hidden">
                      <BlinkSelect c={c as "red" | "yellow" | "blue"} s={s} set={set} />
                    </span>
                  )}
                </TableCell>
                <TableCell className="hidden align-middle sm:table-cell">
                  {blinkable ? <BlinkSelect c={c as "red" | "yellow" | "blue"} s={s} set={set} /> : <span className="text-sm text-ink-3">Never</span>}
                </TableCell>
              </TableRow>
            )
          })}
        </TableBody>
      </Table>
      {unlitLine(s) && <p className="border-t border-rule px-4 py-2.5 text-sm text-ink-2">{unlitLine(s)}</p>}
    </Panel>
  )
}

function BlinkSelect({ c, s, set }: { c: "red" | "yellow" | "blue"; s: LightSettings; set: (n: LightSettings) => void }) {
  return (
    <Select
      aria-label={`${LAMP_NAME[c]} lamp blinks`}
      className="w-40"
      value={s.blink[c]}
      onChange={(e) => set({ ...s, blink: { ...s.blink, [c]: e.target.value as BlinkRule } })}
    >
      {(["until_seen", "never"] as const).map((b) => (
        <option key={b} value={b}>
          {BLINK_WORD[b]}
        </option>
      ))}
    </Select>
  )
}

const NOW_CLASS: Record<LampColour, string> = {
  red: "font-semibold text-blaze",
  yellow: "font-semibold text-ochre",
  green: "text-ink-2",
  blue: "font-semibold text-ink",
  white: "font-semibold text-ink",
}

function Preview({ s, tick }: { s: LightSettings; tick: number }) {
  const { tower, error } = usePreview(s, tick, useCanWrite())
  const test = useTowerTest(s.lamps)
  const words = nowLine(tower)
  const agentBlue = s.blue === "decision_waiting" || s.blue === "agent_thinking"
  return (
    <aside aria-label="Preview" className="min-w-0 border border-rule-strong bg-surface lg:sticky lg:top-16">
      <div className="flex min-h-11 items-center gap-3 border-b border-rule px-4 py-2">
        <h3 className="text-[0.9375rem] font-bold">Preview</h3>
        <Button variant="outline" size="sm" className="ml-auto" onClick={test.run} disabled={test.running}>
          <RefreshCw aria-hidden /> Run a test
        </Button>
      </div>
      <div className="grid justify-items-center gap-3 px-4 py-5">
        <StackLight tower={test.frame ?? tower} size="lg" lamps={s.lamps} />
        <p className="text-center text-sm text-ink-2" role="status">
          {test.running ? (
            "Test: each lamp alone, then all blinking"
          ) : error ? (
            <span className="text-blaze">Could not compute the preview: {error}.</span>
          ) : !tower ? (
            "Computing"
          ) : words.length === 0 ? (
            "Now: every lamp off, no data yet"
          ) : (
            <>
              Now:{" "}
              {words.map((w, i) => (
                <span key={w.color}>
                  {i > 0 && ", "}
                  <span className={cn(NOW_CLASS[w.color], w.color === "blue" && agentBlue && "text-alpine")}>{w.text}</span>
                  {w.unseen && " not seen"}
                </span>
              ))}
            </>
          )}
        </p>
        <p className="text-center text-xs text-ink-3">The whole estate with these settings. The test runs on this screen only.</p>
      </div>
    </aside>
  )
}

export function StackLightSection({ tick }: { tick: number }) {
  const { loaded, draft: s, save, change } = useSettings(tick)
  // A viewer reads the settings: the controls are disabled.
  const canWrite = useCanWrite()

  return (
    <section aria-labelledby="stacklight-h" className="min-w-0">
      <header className="mb-4">
        <h2 id="stacklight-h" className="text-xl font-bold tracking-[-0.01em]">
          Status light
        </h2>
        <p className="mt-0.5 max-w-[70ch] text-sm text-ink-2">
          A signal tower per issue, per host and for the estate. Red, yellow and green keep their IEC 60204-1 meaning; blue and white are yours to
          assign. Changes are saved at once. With an MQTT broker set up, the towers are also published on it under stacklight/.
        </p>
        <p role="status" className={cn("mt-1 min-h-5 text-xs", save.phase === "failed" ? "font-semibold text-blaze" : "text-ink-2")}>
          {save.phase === "saving" && "Saving"}
          {save.phase === "saved" && (
            <>
              Saved at <span className="tabular font-mono">{clock(save.at)}</span>
            </>
          )}
          {save.phase === "failed" && !save.field?.match(/^(blue|white)$/) && save.error}
        </p>
      </header>

      {loaded.signedOut ? (
        <SignInAgain />
      ) : loaded.error && !s ? (
        <div role="alert" className="border border-blaze bg-blaze-wash p-4 text-sm">
          <p className="font-semibold text-blaze">Could not load the status light settings</p>
          <p className="mt-1 text-ink-2">{loaded.error}. This page retries every 30 s.</p>
        </div>
      ) : !s ? (
        <div aria-hidden className="space-y-2">
          <span className="skeleton h-24!" />
          <span className="skeleton h-40!" />
        </div>
      ) : (
        <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_16.25rem] lg:items-start">
          <fieldset disabled={!canWrite} className="order-last m-0 grid min-w-0 gap-6 border-0 p-0 lg:order-first">
            <Panel label="Tower">
              <Row name="Lamps" hint="Top to bottom: red, yellow, green, then blue and white">
                <Seg
                  label="Number of lamps"
                  value={s.lamps}
                  options={[
                    [3, "3"],
                    [4, "4"],
                    [5, "5"],
                  ]}
                  onChange={(v) => change({ ...s, lamps: v })}
                />
              </Row>
              <Row name="Several states at once" hint="Real towers light every lamp that applies">
                <Seg
                  label="Several states at once"
                  value={s.mode}
                  options={[
                    ["all", "Light every lamp"],
                    ["most_severe", "Only the most severe"],
                  ]}
                  onChange={(v) => change({ ...s, mode: v })}
                />
              </Row>
            </Panel>

            <LampTable s={s} set={change} error={save} />

            <Panel title="Blinking">
              <Row name="Seen means" hint="When a blinking lamp turns steady">
                <div className="grid gap-2">
                  <Check checked={s.ackOnOpen} onChange={(v) => change({ ...s, ackOnOpen: v })}>
                    The issue page was opened
                  </Check>
                  <Check checked={s.ackOnDecision} onChange={(v) => change({ ...s, ackOnDecision: v })}>
                    A decision was taken: snooze, ignore, unsnooze, ask the agent
                  </Check>
                  {!s.ackOnOpen && !s.ackOnDecision && <p className="text-xs text-ink-2">With both off, a lamp blinks until its issue is resolved.</p>}
                </div>
              </Row>
              <Row name="Rate" hint="IEC 60073 asks for a slow, even flash">
                <Seg
                  label="Blink rate"
                  value={s.rateHz}
                  options={[
                    [1, "1 Hz"],
                    [2, "2 Hz"],
                  ]}
                  onChange={(v) => change({ ...s, rateHz: v })}
                />
              </Row>
              <Row name="Reduced motion" hint="Follows the operating system">
                <p className="text-sm text-ink-2">A blinking lamp stops and gets a ring of its own colour.</p>
              </Row>
            </Panel>

            <Panel title="Publishing">
              <Row name="MQTT broker" hint="The towers are published under stacklight/ on this broker">
                <BrokerPicker id="stacklight-broker" label="MQTT broker" value={s.broker ?? ""} onChange={(v) => change({ ...s, broker: v })} />
              </Row>
            </Panel>

            <Panel title="Where it shows">
              <Row name="Always">
                <p className="text-sm">Issues list and issue page</p>
              </Row>
              <Row name="Host rows" hint="Replaces the lozenge on Status">
                <div className="grid justify-items-start gap-2">
                  <span className="flex items-center gap-2 text-sm">
                    <Switch checked={s.hostRows} onCheckedChange={(v) => change({ ...s, hostRows: v })} aria-labelledby="hostrows-l" />
                    <span id="hostrows-l">Show in host tables</span>
                  </span>
                  <Seg
                    label="Healthy hosts"
                    value={s.greenOnHealthy ? "green" : "unlit"}
                    disabled={!s.hostRows}
                    options={[
                      ["unlit", "Healthy: unlit"],
                      ["green", "Healthy: green"],
                    ]}
                    onChange={(v) => change({ ...s, greenOnHealthy: v === "green" })}
                  />
                </div>
              </Row>
            </Panel>
          </fieldset>
          <Preview s={s} tick={tick} />
        </div>
      )}
    </section>
  )
}
