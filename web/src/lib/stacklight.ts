import { useCallback, useEffect, useRef, useState } from "react"

// Stack light model for the UI. The towers are computed on the server
// (internal/stacklight), so the console and the MQTT topics agree; this file
// only names, labels and edits them.

export type LampColour = "red" | "yellow" | "green" | "blue" | "white"
export type LampState = "off" | "on" | "blink"

// LampItem is one issue (id set) or node (id 0 or missing) behind a lamp.
export type LampItem = { issue?: number; ref?: string; title: string }
export type Lamp = { color: LampColour; state: LampState; why?: string; detail?: string; items?: LampItem[] }

// lampTotal counts what lights a lamp: the listed items, plus the ones the
// server's detail line ("... and 2 more") says it left out.
export function lampTotal(l: Lamp): number {
  const m = /and (\d+) more$/.exec(l.detail ?? "")
  const listed = l.items?.length ?? 0
  return m ? Math.max(listed, 3 + Number(m[1])) : listed
}
export type Tower = { lamps: Lamp[]; rateHz: number }

export type Signal = "decision_waiting" | "maintenance" | "agent_thinking" | "snoozed" | "none"
export type BlinkRule = "until_seen" | "never"

export type LightSettings = {
  lamps: 3 | 4 | 5
  blue: Signal
  white: Signal
  mode: "all" | "most_severe"
  blink: { red: BlinkRule; yellow: BlinkRule; blue: BlinkRule }
  rateHz: 1 | 2
  ackOnOpen: boolean
  ackOnDecision: boolean
  hostRows: boolean
  greenOnHealthy: boolean
  // broker is the MQTT broker the towers are published on; empty is the default broker.
  broker?: string
  // unlit lists the signals no lamp shows with these settings (read only).
  unlit?: Signal[]
}

export const ORDER: LampColour[] = ["red", "yellow", "green", "blue", "white"]

export const LAMP_NAME: Record<LampColour, string> = { red: "Red", yellow: "Yellow", green: "Green", blue: "Blue", white: "White" }

// IEC 60204-1 meaning of each lamp.
export const LAMP_MEANING: Record<LampColour, string> = {
  red: "Fault, act now",
  yellow: "Abnormal, watch",
  green: "Normal",
  blue: "Operator action required",
  white: "Other, neutral",
}

// What lights the three fixed lamps.
export const FIXED_LIT_BY: Partial<Record<LampColour, string>> = {
  red: "Critical issue open, node down",
  yellow: "Warning open or snoozed, node stale",
  green: "Nothing above in scope",
}

export const SIGNAL_LABEL: Record<Signal, string> = {
  decision_waiting: "Agent answered, decision waiting",
  maintenance: "Maintenance window on",
  agent_thinking: "Agent working on an issue",
  snoozed: "An issue is snoozed",
  none: "Nothing, lamp stays off",
}

export const SIGNALS: Signal[] = ["decision_waiting", "maintenance", "agent_thinking", "snoozed", "none"]

export const DEFAULT_SETTINGS: LightSettings = {
  lamps: 5,
  blue: "decision_waiting",
  white: "maintenance",
  mode: "all",
  blink: { red: "until_seen", yellow: "until_seen", blue: "until_seen" },
  rateHz: 1,
  ackOnOpen: true,
  ackOnDecision: true,
  hostRows: true,
  greenOnHealthy: false,
}

const STATE_WORD: Record<LampState, string> = { off: "off", on: "on", blink: "blinking" }

// towerLabel reads a tower aloud: "Stack light: red blinking, 1 critical;
// yellow on, 2 warnings". Unlit lamps are left out.
export function towerLabel(t: Tower | null | undefined): string {
  if (!t) return "Stack light: no data"
  const lit = t.lamps.filter((l) => l.state !== "off")
  if (lit.length === 0) return "Stack light: all lamps off"
  return `Stack light: ${lit.map((l) => `${l.color} ${STATE_WORD[l.state]}${l.why ? `, ${l.why}` : ""}`).join("; ")}`
}

// emptyTower is a dark tower of n lamps, for loading states and rows the
// server sent no tower for.
export function emptyTower(n = 5): Tower {
  return { lamps: ORDER.slice(0, n).map((color) => ({ color, state: "off" })), rateHz: 1 }
}

// fromSpec builds a tower from "r:blink y:on g:off": the notation of the
// mockup, used by the test walk and the tests.
export function fromSpec(spec: string, rateHz = 1): Tower {
  const by: Record<string, LampColour> = { r: "red", y: "yellow", g: "green", b: "blue", w: "white" }
  return {
    rateHz,
    lamps: spec
      .split(/\s+/)
      .filter(Boolean)
      .map((t) => {
        const [c, s] = t.split(":")
        return { color: by[c], state: (s || "off") as LampState }
      }),
  }
}

export function toSpec(t: Tower): string {
  return t.lamps.map((l) => `${l.color[0]}:${l.state}`).join(" ")
}

// testFrames is the walk of "Run a test": every lamp alone, top to bottom,
// then every lamp blinking, then every lamp off. A real tower wired to the
// MQTT topic would show the same if the walk were published.
export function testFrames(lamps: number): string[] {
  const cs = ORDER.slice(0, lamps)
  const frame = (pick: (i: number) => LampState) => cs.map((c, i) => `${c[0]}:${pick(i)}`).join(" ")
  return [...cs.map((_, k) => frame((i) => (i === k ? "on" : "off"))), frame(() => "blink"), frame(() => "off")]
}

export const TEST_STEP_MS = 900

// startWalk plays the test walk: onFrame gets each frame in turn, one every
// TEST_STEP_MS, then null when the walk is over. It returns a stop function.
export function startWalk(lamps: number, onFrame: (spec: string | null) => void): () => void {
  const frames = testFrames(lamps)
  let i = 0
  let timer: ReturnType<typeof setTimeout> | null = null
  const step = () => {
    if (i >= frames.length) {
      timer = null
      onFrame(null)
      return
    }
    onFrame(frames[i++])
    timer = setTimeout(step, TEST_STEP_MS)
  }
  step()
  return () => {
    if (timer !== null) clearTimeout(timer)
    timer = null
  }
}

// useTowerTest runs the test walk once. frame is null when no test runs.
export function useTowerTest(lamps: number): { frame: Tower | null; running: boolean; run: () => void } {
  const [spec, setSpec] = useState<string | null>(null)
  const stop = useRef<(() => void) | null>(null)
  useEffect(() => () => stop.current?.(), [])
  const run = useCallback(() => {
    stop.current?.()
    stop.current = startWalk(lamps, setSpec)
  }, [lamps])
  return { frame: spec ? fromSpec(spec) : null, running: spec !== null, run }
}

// acknowledge tells the server the issue page was opened. It is an
// explicit call, not a side effect of reading the issue; the server
// ignores it when the owner switched "opening the page" off.
export async function acknowledge(ref: string): Promise<boolean> {
  try {
    const r = await fetch(`/api/issues/${ref.replace(/^#/, "")}/ack`, { method: "POST", headers: { Accept: "application/json" } })
    return r.ok
  } catch {
    return false
  }
}

// nowLine is the preview caption: the lit lamps in words, "1 critical not
// seen, 2 warnings, 1 to decide". unseen marks a blinking red or yellow
// lamp; a blinking blue lamp is an answer not read yet, which "to decide"
// already says. Green reads "all clear".
export function nowLine(t: Tower | null | undefined): { color: LampColour; text: string; unseen: boolean }[] {
  if (!t) return []
  const out: { color: LampColour; text: string; unseen: boolean }[] = []
  for (const l of t.lamps) {
    if (l.state === "off" || !l.why) continue
    if (l.color === "green") {
      out.push({ color: "green", text: "all clear", unseen: false })
      continue
    }
    out.push({ color: l.color, text: l.why, unseen: l.state === "blink" && (l.color === "red" || l.color === "yellow") })
  }
  return out
}

// fieldOf names the settings field a server message is about: the server
// starts its 400 messages with the field ("white: ...").
export function fieldOf(msg: string): string | null {
  const m = /^([a-zA-Z.]+):/.exec(msg)
  return m ? m[1] : null
}
