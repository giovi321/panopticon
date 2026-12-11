import { StackLight } from "@/components/stack-light"
import { Picker, pickNodes } from "@/components/picker"
import { Switch } from "@/components/ui/switch"
import { issueHref } from "@/lib/issues"
import { LAMP_NAME, lampTotal, type Lamp } from "@/lib/stacklight"
import { cn } from "@/lib/utils"
import { CardPlate } from "@/dashboard/plate"
import { customTitle, type CardType } from "@/dashboard/registry"

// Stack light: the one tower for the whole estate, as on MQTT
// homelab/stacklight/estate, or the tower of one host of the fleet table
// (GET /api/stacklight "nodes"), with each lit lamp in words.

type LightSettings = { title?: string; words: boolean; node: string }

// LampWords says one lit lamp in words: its IEC name and state, what lights
// it, then the top issue with its full title (wrapped, linked to its page,
// complete on hover and focus) and "+N more" when more sit behind the lamp.
function LampWords({ lamp: l }: { lamp: Lamp }) {
  const top = l.items?.[0]
  const more = Math.max(0, lampTotal(l) - 1)
  return (
    <li className="min-w-0">
      <span className={cn("block font-semibold", l.state === "blink" && "underline decoration-dotted underline-offset-2")}>
        {LAMP_NAME[l.color]} {WORD[l.state]}
      </span>
      {top &&
        (top.issue ? (
          <a
            href={issueHref(top.ref ?? `L${top.issue}`)}
            title={top.title}
            className="line-clamp-2 break-words underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink"
          >
            {top.ref && <span className="mr-1.5 font-mono text-xs text-ink-2">{top.ref}</span>}
            {top.title}
          </a>
        ) : (
          <span title={top.title} className="line-clamp-2 break-words">
            {top.title}
          </span>
        ))}
      {!top && l.detail && (
        <span title={l.detail} className="line-clamp-2 break-words">
          {l.detail}
        </span>
      )}
      <span className="block text-xs text-ink-2">
        {l.why}
        {more > 0 && (
          <>
            {l.why && " · "}
            <a href="#/issues" className="font-semibold text-ink underline decoration-rule-strong underline-offset-[0.2em] hover:decoration-ink">
              +{more} more
            </a>
          </>
        )}
      </span>
    </li>
  )
}

const WORD = { off: "off", on: "on", blink: "blinking" } as const

export const estateLightCard: CardType<LightSettings> = {
  type: "estate-light",
  label: "Stack light",
  description: "One tower for the whole estate or one node",
  group: "Issues",
  size: { initial: { w: 3, h: 5 }, min: { w: 2, h: 2 }, maxH: 12 },
  read: (raw) => ({ title: customTitle(raw), words: raw.words !== false, node: typeof raw.node === "string" ? raw.node.trim().slice(0, 200) : "" }),
  title: (s) => s.title ?? (s.node ? `Stack light, ${s.node}` : "Stack light"),
  summary: (s) => (s.node ? s.node : "whole estate"),
  Thumb: () => (
    <svg viewBox="0 0 72 48" aria-hidden className="thumb">
      <path d="M30 4h12v30H30zM36 34v8M28 42h16" />
      <path d="M32 7h8v6h-8z" className="thumb-accent thumb-fill" />
    </svg>
  ),
  View: ({ settings, data, headingId }) => {
    const tower = settings.node ? data.light.data?.nodes?.[settings.node] : data.light.data?.estate
    const host = settings.node ? data.hosts.data?.find((h) => h.id === settings.node) : undefined
    const lit = tower?.lamps.filter((l) => l.state !== "off") ?? []
    return (
      <CardPlate
        headingId={headingId}
        title={settings.title ?? (settings.node ? (host?.name ?? settings.node) : "Stack light")}
        link={{ href: "#/settings/status-light", label: "Settings" }}
      >
        {settings.node && data.light.data && !tower ? (
          <p className="text-sm text-ink-2">No tower for {settings.node}: only hosts of the fleet table have one.</p>
        ) : data.light.error && !tower ? (
          <p className="text-sm text-ink-2">The stack light is switched off or not answering: {data.light.error}.</p>
        ) : (
          <div className="sl-card h-full min-h-0">
            <div className="sl-body">
              <StackLight tower={tower} size="lg" className="sl-tower-wide" />
              <StackLight tower={tower} size="ml" className="sl-tower-narrow" />
              {settings.words && (
                <ul className="sl-words min-w-0 flex-1 space-y-2 text-[0.8125rem] leading-snug">
                  {!tower ? (
                    <li className="skeleton w-24" />
                  ) : lit.length === 0 ? (
                    <li className="text-ink-2">All lamps off</li>
                  ) : (
                    lit.map((l) => <LampWords key={l.color} lamp={l} />)
                  )}
                </ul>
              )}
            </div>
          </div>
        )}
      </CardPlate>
    )
  },
  Editor: ({ idPrefix, settings, onChange, data }) => (
    <div className="space-y-4">
    <div>
      <label htmlFor={`${idPrefix}-node`} className="mb-1 block text-[0.75rem] font-semibold text-ink-2">
        Tower
      </label>
      <Picker
        id={`${idPrefix}-node`}
        mode="node"
        none="The whole estate"
        loading={!data.hosts.data}
        value={settings.node ? { node: settings.node } : null}
        nodes={pickNodes((data.hosts.data ?? []).map((h) => ({ ...h, id: h.id ?? h.name })))}
        onChange={(v) => onChange({ ...settings, node: v?.node ?? "" })}
      />
    </div>
    <div className="flex items-center justify-between gap-3 text-sm">
      <label htmlFor={`${idPrefix}-words`}>
        <span className="block font-semibold">Lamps in words</span>
        <span className="block text-xs text-ink-2">Lists each lit lamp with what lights it, next to the tower</span>
      </label>
      <Switch id={`${idPrefix}-words`} checked={settings.words} onCheckedChange={(words) => onChange({ ...settings, words })} />
    </div>
    </div>
  ),
}
