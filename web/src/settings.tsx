import { useEffect, useMemo, useRef, useState, type ReactNode } from "react"
import { Search, X } from "lucide-react"
import { AboutSection } from "@/about"
import { AgentsSection } from "@/agents-settings"
import { ChannelsSection } from "@/channels"
import { DashboardSection } from "@/dashboard-settings"
import { StackLightSection } from "@/stacklight-settings"
import { GeneralBrokerNotice, IntegrationsSection } from "@/integrations"
import { McpSection } from "@/mcp-settings"
import { McpActivitySection } from "@/mcp-activity"
import { HistorySourcesPageNotice } from "@/components/history-sources-field"
import { ConfigSection } from "@/settings-config"
import { DataRetentionSection } from "@/data-retention"
import { SettingsActivitySection } from "@/settings-activity"
import { AiTargetsSection } from "@/ai-targets"
import { AiTasksSection } from "@/ai-tasks"
import { SmartSection } from "@/smart-settings"
import { ImportContext, SettingsImport } from "@/settings-import"
import { FileSettingsNotice } from "@/settings-adopt"
import { settingAnchor } from "@/components/setting-row"
import { useJSON } from "@/lib/data"
import type { Schema } from "@/lib/config"
import { searchSettings } from "@/lib/settings-search"
import { SignInSection, ProxyWarning } from "@/signin-settings"
import { AccountsSection } from "@/accounts"
import { YourAccountSection } from "@/your-account"
import { useMe, useMeLoaded, canWrite } from "@/lib/role"
import { cn } from "@/lib/utils"

// Settings sections, in menu order. A new section is one entry here: its
// slug opens at #/settings/<slug>.
// viewer sections read only paths a viewer may read; they render without
// their edit controls. The others read /api/config, /api/ai, /api/data and
// the like, which only an administrator may.
// keywords are extra words the settings search finds the section by, for
// sections whose settings are not rows of the configuration schema.
type Section = { slug: string; label: string; keywords?: string; render: (tick: number) => ReactNode; admin?: boolean; viewer?: boolean }

// Sections that hold configuration, the only ones Import YAML applies to.
const CONFIG_SLUGS = ["general", "maintenance", "data", "vault", "probes", "history", "integrations"]

export function holdsConfig(slug: string): boolean {
  return CONFIG_SLUGS.includes(slug)
}

const SECTIONS: Section[] = [
  {
    slug: "general",
    label: "General",
    render: (tick) => (
      <>
        <GeneralBrokerNotice tick={tick} />
        <ConfigSection section="general" title="General" intro="Timing, the public address and sign-in." tick={tick} />
      </>
    ),
  },
  { slug: "sign-in", label: "Sign-in", keywords: "oidc single sign-on password local break-glass proxy", admin: true, render: (tick) => <SignInSection tick={tick} /> },
  { slug: "accounts", label: "Accounts", keywords: "users people roles admin viewer passwords", admin: true, render: (tick) => <AccountsSection tick={tick} /> },
  { slug: "account", label: "Your account", keywords: "password sessions sign out", viewer: true, render: (tick) => <YourAccountSection tick={tick} /> },
  {
    slug: "maintenance",
    label: "Maintenance and digest",
    render: (tick) => <ConfigSection section="maintenance" title="Maintenance and digest" intro="Maintenance mode and the daily digest." tick={tick} />,
  },
  { slug: "data", label: "Data and retention", keywords: "database backup snapshot compaction secrets key", render: (tick) => <DataRetentionSection tick={tick} /> },
  { slug: "channels", label: "Channels", keywords: "notifications telegram mqtt webhook vault alerts", viewer: true, render: (tick) => <ChannelsSection tick={tick} /> },
  {
    slug: "vault",
    label: "Vault and outbox",
    render: (tick) => <ConfigSection section="vault" title="Vault and outbox" intro="Issue notes in the vault and the retry of deliveries." tick={tick} />,
  },
  {
    slug: "probes",
    label: "Probes",
    render: (tick) => <ConfigSection section="probes" title="Probes" intro="Defaults for the checks Panopticon runs itself." tick={tick} />,
  },
  {
    slug: "history",
    label: "History sources",
    keywords: "series home assistant openobserve integration retention",
    render: (tick) => (
      <>
        <HistorySourcesPageNotice tick={tick} />
        <ConfigSection section="history" title="History sources" intro="Where series come from, and how long Panopticon keeps its own. Home Assistant and OpenObserve sources are integrations: set them up under Integrations, then list them here in the order to ask." tick={tick} />
      </>
    ),
  },
  {
    slug: "integrations",
    label: "Integrations",
    render: (tick) => (
      <div className="max-w-[60rem] space-y-8">
        <IntegrationsSection tick={tick} />
        <ConfigSection section="integrations" title="Integration settings" tick={tick} embedded hide={["integrations.instances"]} />
        <ConfigSection section="network" title="Outbound allowlist" intro="Hosts Panopticon may call out to." tick={tick} embedded />
      </div>
    ),
  },
  { slug: "smart", label: "SMART diagnostics", keywords: "disks drives self-test health", render: (tick) => <SmartSection tick={tick} /> },
  {
    slug: "ai-targets",
    keywords: "claude ollama openai models providers prices",
    label: "AI targets",
    render: (tick) => <AiTargetsSection tick={tick} />,
  },
  {
    slug: "ai-tasks",
    keywords: "triage smart review routing",
    label: "AI tasks",
    render: (tick) => <AiTasksSection tick={tick} />,
  },
  {
    slug: "agents",
    keywords: "hosts nodes server-status",
    label: "Agents",
    viewer: true,
    render: (tick) => <AgentsSection tick={tick} />,
  },
  { slug: "dashboard", label: "Dashboard", keywords: "status board tiles pages", viewer: true, render: (tick) => <DashboardSection tick={tick} /> },
  { slug: "status-light", label: "Status light", keywords: "stack light lamp tower", viewer: true, render: (tick) => <StackLightSection tick={tick} /> },
  { slug: "mcp", label: "MCP", keywords: "model context protocol tokens clients", render: (tick) => <McpSection tick={tick} /> },
  { slug: "mcp-activity", label: "MCP activity", keywords: "audit calls log", viewer: true, render: (tick) => <McpActivitySection tick={tick} /> },
  { slug: "settings-activity", label: "Settings activity", keywords: "audit changes history log", render: (tick) => <SettingsActivitySection tick={tick} /> },
  { slug: "about", label: "About", keywords: "version build licence", viewer: true, render: (tick) => <AboutSection tick={tick} /> },
]

// visibleSections is the menu of a role: an administrator sees every section,
// a viewer the ones whose reads are open to a viewer, without edit controls.
export function visibleSections(role: "admin" | "viewer" | undefined): Section[] {
  return role === "viewer" ? SECTIONS.filter((s) => s.viewer) : SECTIONS
}

// findFromHash is the setting a search hit points at: #/settings/<slug>?find=<path>.
export function findFromHash(hash: string): string | null {
  const m = /^#\/settings\/[^/?]+\?find=([^&]+)/.exec(hash)
  return m ? decodeURIComponent(m[1]) : null
}

// sectionFromHash is the section of #/settings/<slug>/..., or the first one.
export function sectionFromHash(hash: string, role?: "admin" | "viewer"): Section {
  const slug = /^#\/settings\/([^/?]+)/.exec(hash)?.[1]
  const list = visibleSections(role)
  return list.find((s) => s.slug === slug) ?? list[0]
}

// useFoundSetting brings the row a search hit points at into view once its
// page has drawn it, marks it for a moment, and puts the focus in it.
function useFoundSetting(find: string | null, slug: string) {
  useEffect(() => {
    if (!find) return
    const id = settingAnchor(find)
    let tries = 0
    let clear: number | undefined
    const timer = window.setInterval(() => {
      const row = document.getElementById(id)
      if (!row && ++tries < 40) return
      window.clearInterval(timer)
      if (!row) return
      row.scrollIntoView({ block: "center" })
      row.setAttribute("data-found", "")
      row.querySelector<HTMLElement>("input, select, textarea, button[role=switch]")?.focus({ preventScroll: true })
      clear = window.setTimeout(() => row.removeAttribute("data-found"), 2400)
    }, 75)
    return () => {
      window.clearInterval(timer)
      window.clearTimeout(clear)
    }
  }, [find, slug])
}

export function SettingsScreen({ tick }: { tick: number }) {
  const me = useMe()
  const loaded = useMeLoaded()
  const role = me?.role
  const sections = visibleSections(role)
  const current = sectionFromHash(location.hash, role)
  const find = findFromHash(location.hash)
  // An import changes any page, so the open one loads again afterwards.
  const [version, setVersion] = useState(0)
  const [importing, setImporting] = useState(false)
  const [query, setQuery] = useState("")
  const schema = useJSON<Schema>("/api/config/schema", 0)
  const hits = useMemo(() => searchSettings(query, sections, schema.data?.keys ?? []), [query, sections, schema.data])
  const searching = query.trim() !== ""
  const here = useRef<HTMLAnchorElement>(null)
  // On a phone the menu is one scrolling row: bring the current entry in view.
  useEffect(() => {
    const show = () => here.current?.scrollIntoView({ inline: "center", block: "nearest" })
    show()
    // The labels widen when the fonts arrive: centre again.
    void document.fonts?.ready.then(show)
  }, [current.slug])
  // The import panel belongs to the page it was opened on.
  useEffect(() => setImporting(false), [current.slug])
  useFoundSetting(find, current.slug)
  // The menu depends on the role, which /api/me tells.
  if (!loaded)
    return (
      <main aria-busy="true" className="mx-auto max-w-[90rem] px-4 pb-6 pt-4 sm:px-6 lg:pb-8 lg:pt-5">
        <h1 className="sr-only">Settings</h1>
        <span aria-hidden className="skeleton w-24" />
      </main>
    )
  const importable = holdsConfig(current.slug) && canWrite(me)
  const go = (href: string) => {
    location.hash = href
    setQuery("")
  }
  return (
    <main className="mx-auto max-w-[90rem] px-4 pb-6 pt-4 sm:px-6 lg:pb-8 lg:pt-5">
      <h1 className="sr-only">Settings</h1>
      <div className="grid gap-x-8 gap-y-4 lg:grid-cols-[13rem_minmax(0,1fr)]">
        <nav aria-label="Settings sections" className="min-w-0">
          <div role="search" className="relative mb-2 lg:mb-3">
            <Search aria-hidden className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-ink-3" />
            <input
              type="search"
              aria-label="Search settings"
              aria-controls="settings-menu"
              placeholder="Search settings"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Escape") setQuery("")
                if (e.key === "Enter" && hits[0]) {
                  const k = hits[0].keys[0]
                  go(k ? `#/settings/${hits[0].slug}?find=${encodeURIComponent(k.path)}` : `#/settings/${hits[0].slug}`)
                }
              }}
              className="h-9 w-full rounded-sm border border-rule-strong bg-surface pl-8 pr-8 text-sm text-ink placeholder:text-ink-3 hover:border-ink [&::-webkit-search-cancel-button]:appearance-none"
            />
            {searching && (
              <button
                type="button"
                aria-label="Clear search"
                onClick={() => setQuery("")}
                className="absolute right-0.5 top-1/2 grid size-8 -translate-y-1/2 place-items-center rounded-sm text-ink-3 hover:bg-sunk hover:text-ink"
              >
                <X aria-hidden className="size-4" />
              </button>
            )}
          </div>
          {searching && hits.length === 0 && (
            <p role="status" className="px-3 py-1.5 text-sm text-ink-2">
              No setting matches <span className="font-semibold text-ink">{query.trim()}</span>.
            </p>
          )}
          <ul id="settings-menu" className="flex gap-1 overflow-x-auto whitespace-nowrap lg:flex-col lg:gap-0.5 lg:overflow-visible lg:whitespace-normal">
            {hits.map((h) => {
              const on = h.slug === current.slug
              return (
                <li key={h.slug}>
                  <a
                    ref={on ? here : undefined}
                    href={`#/settings/${h.slug}`}
                    onClick={() => setQuery("")}
                    aria-current={on ? "page" : undefined}
                    className={cn(
                      "block rounded-sm border px-3 py-1.5 text-sm",
                      on ? "border-ink bg-surface font-bold text-ink" : "border-transparent font-semibold text-ink-2 hover:bg-sunk hover:text-ink",
                    )}
                  >
                    {h.label}
                  </a>
                  {searching && h.keys.length > 0 && (
                    <ul className="mb-1 hidden lg:block">
                      {h.keys.slice(0, 6).map((k) => (
                        <li key={k.path}>
                          <a
                            href={`#/settings/${h.slug}?find=${encodeURIComponent(k.path)}`}
                            onClick={() => setQuery("")}
                            className="block rounded-sm py-1 pl-6 pr-3 text-[0.8125rem] leading-snug text-ink-2 hover:bg-sunk hover:text-ink"
                          >
                            {k.label}
                          </a>
                        </li>
                      ))}
                      {h.keys.length > 6 && <li className="py-1 pl-6 pr-3 text-[0.75rem] text-ink-3">and {h.keys.length - 6} more</li>}
                    </ul>
                  )}
                </li>
              )
            })}
          </ul>
        </nav>
        <ImportContext.Provider value={importable ? { open: () => setImporting(true), isOpen: importing } : null}>
          <div className="min-w-0">
            {(current.slug === "sign-in" || current.slug === "accounts") && <ProxyWarning />}
            {importable && <FileSettingsNotice tick={tick + version} />}
            {importable && importing && <SettingsImport onApplied={() => setVersion((v) => v + 1)} onClose={() => setImporting(false)} />}
            <div key={version}>{current.render(tick)}</div>
          </div>
        </ImportContext.Provider>
      </div>
    </main>
  )
}
