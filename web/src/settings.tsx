import { useEffect, useRef, useState, type ReactNode } from "react"
import { AboutSection } from "@/about"
import { AgentsSection } from "@/agents-settings"
import { ChannelsSection } from "@/channels"
import { DashboardSection } from "@/dashboard-settings"
import { StackLightSection } from "@/stacklight-settings"
import { IntegrationsSection } from "@/integrations"
import { McpSection } from "@/mcp-settings"
import { McpActivitySection } from "@/mcp-activity"
import { ConfigSection } from "@/settings-config"
import { DataRetentionSection } from "@/data-retention"
import { SettingsActivitySection } from "@/settings-activity"
import { AiTargetsSection } from "@/ai-targets"
import { AiTasksSection } from "@/ai-tasks"
import { SmartSection } from "@/smart-settings"
import { SettingsImport } from "@/settings-import"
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
type Section = { slug: string; label: string; render: (tick: number) => ReactNode; admin?: boolean; viewer?: boolean }

// Sections that hold configuration, the only ones Import YAML applies to.
const CONFIG_SLUGS = ["general", "maintenance", "data", "vault", "probes", "history", "integrations"]

export function holdsConfig(slug: string): boolean {
  return CONFIG_SLUGS.includes(slug)
}

const SECTIONS: Section[] = [
  {
    slug: "general",
    label: "General",
    render: (tick) => <ConfigSection section="general" title="General" intro="Timing, the public address, the broker and sign-in." tick={tick} />,
  },
  { slug: "sign-in", label: "Sign-in", admin: true, render: (tick) => <SignInSection tick={tick} /> },
  { slug: "accounts", label: "Accounts", admin: true, render: (tick) => <AccountsSection tick={tick} /> },
  { slug: "account", label: "Your account", viewer: true, render: (tick) => <YourAccountSection tick={tick} /> },
  {
    slug: "maintenance",
    label: "Maintenance and digest",
    render: (tick) => <ConfigSection section="maintenance" title="Maintenance and digest" intro="Maintenance mode and the daily digest." tick={tick} />,
  },
  { slug: "data", label: "Data and retention", render: (tick) => <DataRetentionSection tick={tick} /> },
  { slug: "channels", label: "Channels", viewer: true, render: (tick) => <ChannelsSection tick={tick} /> },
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
    render: (tick) => <ConfigSection section="history" title="History sources" intro="Where series come from, and how long Panopticon keeps its own." tick={tick} />,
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
  { slug: "smart", label: "SMART diagnostics", render: (tick) => <SmartSection tick={tick} /> },
  {
    slug: "ai-targets",
    label: "AI targets",
    render: (tick) => <AiTargetsSection tick={tick} />,
  },
  {
    slug: "ai-tasks",
    label: "AI tasks",
    render: (tick) => <AiTasksSection tick={tick} />,
  },
  {
    slug: "agents",
    label: "Agents",
    viewer: true,
    render: (tick) => <AgentsSection tick={tick} />,
  },
  { slug: "dashboard", label: "Dashboard", viewer: true, render: (tick) => <DashboardSection tick={tick} /> },
  { slug: "status-light", label: "Status light", viewer: true, render: (tick) => <StackLightSection tick={tick} /> },
  { slug: "mcp", label: "MCP", render: (tick) => <McpSection tick={tick} /> },
  { slug: "mcp-activity", label: "MCP activity", viewer: true, render: (tick) => <McpActivitySection tick={tick} /> },
  { slug: "settings-activity", label: "Settings activity", render: (tick) => <SettingsActivitySection tick={tick} /> },
  { slug: "about", label: "About", viewer: true, render: (tick) => <AboutSection tick={tick} /> },
]

// visibleSections is the menu of a role: an administrator sees every section,
// a viewer the ones whose reads are open to a viewer, without edit controls.
export function visibleSections(role: "admin" | "viewer" | undefined): Section[] {
  return role === "viewer" ? SECTIONS.filter((s) => s.viewer) : SECTIONS
}

// sectionFromHash is the section of #/settings/<slug>/..., or the first one.
export function sectionFromHash(hash: string, role?: "admin" | "viewer"): Section {
  const slug = /^#\/settings\/([^/]+)/.exec(hash)?.[1]
  const list = visibleSections(role)
  return list.find((s) => s.slug === slug) ?? list[0]
}

export function SettingsScreen({ tick }: { tick: number }) {
  const me = useMe()
  const loaded = useMeLoaded()
  const role = me?.role
  const sections = visibleSections(role)
  const current = sectionFromHash(location.hash, role)
  // An import changes any page, so the open one loads again afterwards.
  const [version, setVersion] = useState(0)
  const here = useRef<HTMLAnchorElement>(null)
  // On a phone the menu is one scrolling row: bring the current entry in view.
  useEffect(() => {
    const show = () => here.current?.scrollIntoView({ inline: "center", block: "nearest" })
    show()
    // The labels widen when the fonts arrive: centre again.
    void document.fonts?.ready.then(show)
  }, [current.slug])
  // The menu depends on the role, which /api/me tells.
  if (!loaded)
    return (
      <main aria-busy="true" className="mx-auto max-w-[90rem] px-4 py-6 sm:px-6 lg:py-8">
        <h1 className="sr-only">Settings</h1>
        <span aria-hidden className="skeleton w-24" />
      </main>
    )
  return (
    <main className="mx-auto max-w-[90rem] px-4 py-6 sm:px-6 lg:py-8">
      <h1 className="sr-only">Settings</h1>
      <div className="grid gap-x-8 gap-y-4 lg:grid-cols-[11rem_minmax(0,1fr)]">
        <nav aria-label="Settings sections" className="min-w-0">
          <ul className="flex gap-1 overflow-x-auto whitespace-nowrap lg:flex-col lg:gap-0.5 lg:overflow-visible lg:whitespace-normal">
            {sections.map((s) => {
              const on = s.slug === current.slug
              return (
                <li key={s.slug}>
                  <a
                    ref={on ? here : undefined}
                    href={`#/settings/${s.slug}`}
                    aria-current={on ? "page" : undefined}
                    className={cn(
                      "block rounded-sm border px-3 py-1.5 text-sm",
                      on ? "border-ink bg-surface font-bold text-ink" : "border-transparent font-semibold text-ink-2 hover:bg-sunk hover:text-ink",
                    )}
                  >
                    {s.label}
                  </a>
                </li>
              )
            })}
          </ul>
        </nav>
        <div className="min-w-0">
          {(current.slug === "sign-in" || current.slug === "accounts") && <ProxyWarning />}
          {holdsConfig(current.slug) && canWrite(me) && <SettingsImport onApplied={() => setVersion((v) => v + 1)} />}
          <div key={version}>{current.render(tick)}</div>
        </div>
      </div>
    </main>
  )
}
