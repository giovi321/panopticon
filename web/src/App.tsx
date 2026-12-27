import { Suspense, lazy, useEffect, useRef, useState } from "react"
import { Check, ChevronDown, Copy, Info, LogOut, RefreshCw, SlidersHorizontal, UserRound } from "lucide-react"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { copyText } from "@/components/copy-button"
import { cn } from "@/lib/utils"
import { MeContext, type Me } from "@/lib/role"
import { liveMonitor, useFreshness, useJSON, useLive } from "@/lib/data"
import { ageText, freshLabel } from "@/lib/freshness"
import { versionLabel, type About } from "@/lib/about"
import { PanopticonMark } from "@/components/panopticon-mark"
import { RulesScreen } from "@/rules"
import { MaintenanceScreen } from "@/maintenance"
import { IssuePage, IssuesScreen } from "@/issues"
import { issueRefFromHash } from "@/lib/issues"
import { shouldReload } from "@/lib/reload"
import { StatusScreen } from "@/dashboard/status"
import { pageFromHash } from "@/lib/dashboard-pages"
import { SettingsScreen } from "@/settings"
import { StorageScreen } from "@/storage"
import { GateScreen } from "@/gate"
import { ChecksScreen } from "@/checks"

// The map pulls in xyflow and elkjs; load them only when the Map tab opens.
const MapScreen = lazy(() => import("@/map"))

const TABS = ["Status", "Map", "Checks", "Storage", "Rules", "Issues", "Maintenance", "Settings"] as const
type Route = "status" | "map" | "checks" | "storage" | "rules" | "issues" | "gate" | "maintenance" | "settings"
// Built screens and the hash that opens them; the other tabs stay "soon".
const ROUTE_OF: Partial<Record<(typeof TABS)[number], { route: Route; href: string }>> = {
  Status: { route: "status", href: "#/" },
  Map: { route: "map", href: "#/map" },
  Checks: { route: "checks", href: "#/checks" },
  Storage: { route: "storage", href: "#/storage" },
  Rules: { route: "rules", href: "#/rules" },
  Issues: { route: "issues", href: "#/issues" },
  Maintenance: { route: "maintenance", href: "#/maintenance" },
  Settings: { route: "settings", href: "#/settings" },
}

function currentRoute(): Route {
  const h = location.hash.replace(/^#\/?/, "")
  if (h.startsWith("maintenance")) return "maintenance"
  if (h.startsWith("settings")) return "settings"
  if (h === "gate" || h.startsWith("gate/") || h.startsWith("gate?")) return "gate"
  if (h === "checks" || h.startsWith("checks/") || h.startsWith("checks?")) return "checks"
  if (h === "storage" || h.startsWith("storage/")) return "storage"
  return h.startsWith("rules") ? "rules" : h.startsWith("map") ? "map" : h.startsWith("issues") ? "issues" : "status"
}

// issueRefFromAddress is the ref in #/issues/<ref>, or null for the list.
function issueRefFromAddress(): string | null {
  return issueRefFromHash(location.hash)
}

function useRoute(): { route: Route; issueRef: string | null; statusPage: string | null } {
  const [r, setR] = useState(() => ({ route: currentRoute(), issueRef: issueRefFromAddress(), statusPage: pageFromHash(location.hash) }))
  useEffect(() => {
    const on = () => {
      setR({ route: currentRoute(), issueRef: issueRefFromAddress(), statusPage: pageFromHash(location.hash) })
      window.scrollTo(0, 0)
    }
    window.addEventListener("hashchange", on)
    return () => window.removeEventListener("hashchange", on)
  }, [])
  return r
}

function Freshness() {
  const f = useFreshness()
  const label = freshLabel(f)
  const title =
    f.state === "live"
      ? "Live updates on; the figures were last refreshed " + label.long.replace(/^Updated /, "")
      : f.state === "offline"
        ? "Panopticon has not answered; retrying"
        : "Live updates interrupted; retrying"
  return (
    <span className="fresh" data-state={f.state} title={title}>
      <span key={f.lastUpdate ?? 0} className="fresh-dot" aria-hidden />
      <span className="hidden sm:inline">{label.long}</span>
      <span className={cn("sm:hidden", f.state === "live" && f.ageSecs !== null && "tabular font-mono")}>{label.short}</span>
      <span className="sr-only" role="status">
        {f.state === "live" ? "Live updates on" : f.state === "offline" ? "Offline" : label.long}
      </span>
    </span>
  )
}

const HM = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" })

// OfflineStrip sits under the band once the stream has been down for 30 s.
function OfflineStrip() {
  const f = useFreshness()
  if (f.state !== "offline") return null
  const since = ageText(f.downSecs)
  return (
    <div className="offline-strip text-ink">
      <div className="mx-auto flex max-w-[90rem] flex-wrap items-center gap-x-3 gap-y-1.5 px-4 pt-3 pb-2 text-[0.8125rem] sm:px-6">
        <b className="font-bold">
          {f.lastUpdate === null ? (
            "No figures loaded yet."
          ) : (
            <>
              Showing figures from <span className="tabular font-mono">{HM.format(f.lastUpdate)}</span>.
            </>
          )}
        </b>
        <span className="text-ink-2">
          <span className="hidden sm:inline">Panopticon has not answered for {since}; retrying every 5 s.</span>
          <span className="sm:hidden">No answer for {since}.</span>
        </span>
        <Button type="button" variant="outline" size="sm" className="h-7 px-2 text-xs sm:ml-auto" onClick={() => liveMonitor.retry()}>
          <RefreshCw className="size-3.5!" aria-hidden />
          Retry now
        </Button>
      </div>
    </div>
  )
}

const SIGNED_IN_HOW: Record<string, string> = {
  oidc: "through the identity provider",
  local: "with a password",
  env: "with a password",
  basic: "with a password",
  token: "with a sender token",
}

const BUILT = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" })

// AccountMenu holds who is signed in, the version, the way to Settings and
// About, and Sign out.
function AccountMenu({ me, version, buildDate }: { me: NonNullable<Me>; version?: string; buildDate?: string }) {
  const [copied, setCopied] = useState(false)
  const built = buildDate && !Number.isNaN(Date.parse(buildDate)) ? BUILT.format(new Date(buildDate)) : null
  const name = me.name
  return (
    <DropdownMenu onOpenChange={(open) => !open && setCopied(false)}>
      <DropdownMenuTrigger className="inline-flex h-8 max-w-[10rem] items-center gap-1 rounded-sm px-1.5 font-semibold text-shell-ink hover:bg-shell-ink/8 data-[state=open]:bg-shell-ink/12 sm:max-w-[14rem]">
        <span className="truncate">{name}</span>
        {me.role && <span className="hidden shrink-0 font-normal sm:inline">({me.role})</span>}
        <ChevronDown className="size-3.5 shrink-0" aria-hidden />
        <span className="sr-only">, account menu</span>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-[17.5rem] max-w-[calc(100vw-1rem)]">
        <DropdownMenuLabel>
          {me.method === "none" ? (
            "Sign-in is off: loopback only"
          ) : (
            <>
              Signed in as <b className="font-semibold text-ink">{me.name}</b>
              {me.role ? `, ${me.role}` : ""}
              {SIGNED_IN_HOW[me.method] ? ` ${SIGNED_IN_HOW[me.method]}` : ""}
            </>
          )}
        </DropdownMenuLabel>
        <DropdownMenuSeparator />
        {me.method !== "none" && me.method !== "token" && (
          <DropdownMenuItem asChild>
            <a href="#/settings/account">
              <UserRound aria-hidden />
              Your account
            </a>
          </DropdownMenuItem>
        )}
        <DropdownMenuItem asChild>
          <a href="#/settings">
            <SlidersHorizontal aria-hidden />
            Settings
          </a>
        </DropdownMenuItem>
        <DropdownMenuItem asChild>
          <a href="#/settings/about">
            <Info aria-hidden />
            About this Panopticon
          </a>
        </DropdownMenuItem>
        {version && (
          <>
            <p className="px-2 pt-0.5 pb-1.5 pl-8 text-xs text-ink-2">
              <span className="font-mono text-[0.8125rem] text-ink">{versionLabel(version)}</span>
              {built && <> built {built}</>}
            </p>
            <DropdownMenuItem
              onSelect={(e) => {
                e.preventDefault()
                void copyText(version).then(setCopied)
              }}
            >
              {copied ? <Check aria-hidden /> : <Copy aria-hidden />}
              <span aria-live="polite">{copied ? "Version copied" : "Copy version"}</span>
            </DropdownMenuItem>
          </>
        )}
        {(me.method === "oidc" || me.method === "local" || me.method === "env") && (
          <>
            <DropdownMenuSeparator />
            {/* A form POST, so it signs out without script; the menu stays open until the page leaves. */}
            <form method="post" action="/auth/logout">
              <DropdownMenuItem asChild onSelect={(e) => e.preventDefault()}>
                <button type="submit" className="w-full">
                  <LogOut aria-hidden />
                  Sign out
                </button>
              </DropdownMenuItem>
            </form>
          </>
        )}
        {me.method === "basic" && (
          <>
            <DropdownMenuSeparator />
            <p className="px-2 py-1.5 text-xs text-ink-2">Password sign-in ends when the browser closes.</p>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

function Header({
  me,
  demo,
  route,
  version,
  buildDate,
}: {
  me: Me
  demo: boolean
  route: Route
  version?: string
  buildDate?: string
}) {
  // On a phone the tabs scroll sideways; keep the current one in view.
  useEffect(() => {
    document.querySelector('nav[aria-label="Sections"] [aria-current="page"]')?.scrollIntoView({ block: "nearest", inline: "center" })
  }, [route])
  return (
    <header className="sticky top-0 z-10 bg-shell text-shell-ink [--ring:var(--shell-ink)]">
      <div className="mx-auto flex max-w-[90rem] flex-wrap items-center gap-x-6 px-4 sm:px-6">
        <span className="flex h-12 items-center">
          <span className="flex items-center gap-2 rounded-sm bg-shell-mark px-2.5 py-1 text-[1rem] font-bold tracking-[-0.01em] text-shell">
            <PanopticonMark className="h-[1.125rem] w-auto" />
            Panopticon
          </span>
        </span>
        <span className="ml-auto flex h-12 items-center gap-2.5 text-[0.8125rem] sm:order-last sm:gap-4">
          {demo && (
            <span className="rounded-sm border-2 border-shell-ink px-1.5 py-0.5 font-bold uppercase tracking-wide" title="The server runs with -demo: hosts and issues are sample data">
              <span className="hidden sm:inline">Demo data</span>
              <span className="sm:hidden">Demo</span>
            </span>
          )}
          <Freshness />
          {me && <AccountMenu me={me} version={version} buildDate={buildDate} />}
        </span>
        <nav aria-label="Sections" className="-mx-4 w-[calc(100%+2rem)] overflow-x-auto px-4 sm:mx-0 sm:w-auto sm:px-0">
          <ul className="flex h-10 items-stretch gap-3 pr-4 text-[0.8125rem] sm:h-12 sm:gap-5 sm:pr-0 sm:text-sm">
            {TABS.map((t) => {
              const built = ROUTE_OF[t]
              return built ? (
                <li key={t} className="flex">
                  <a
                    href={built.href}
                    aria-current={built.route === route ? "page" : undefined}
                    className={cn(
                      "flex items-center border-b-[3px] pt-[3px] hover:underline",
                      built.route === route ? "border-shell-mark font-bold" : "border-transparent font-semibold",
                    )}
                  >
                    {t}
                  </a>
                </li>
              ) : (
                <li key={t} className="flex">
                  <span
                    aria-disabled="true"
                    title="Not built yet"
                    className="flex cursor-default items-center gap-1.5 whitespace-nowrap text-shell-ink-2"
                  >
                    {t}
                    <span className="font-mono text-[0.6875rem]">soon</span>
                    <span className="sr-only">, not built yet</span>
                  </span>
                </li>
              )
            })}
          </ul>
        </nav>
      </div>
      <OfflineStrip />
    </header>
  )
}

// useBuildReload reloads the page once when the server runs another build
// than the one this page loaded. It checks at load and each time the live
// connection comes back; sessionStorage keeps a build that did not change the
// page from looping.
function useBuildReload(connected: boolean) {
  const loaded = useRef<string | null>(null)
  useEffect(() => {
    if (!connected && loaded.current !== null) return
    let off = false
    fetch("/api/about", { headers: { Accept: "application/json" } })
      .then((r) => (r.ok ? (r.json() as Promise<About>) : null))
      .then((a) => {
        if (off || !a) return
        if (loaded.current === null) {
          loaded.current = a.commit ?? ""
          return
        }
        let done: string | null = null
        try {
          done = sessionStorage.getItem("panopticon-reloaded-for")
        } catch {
          // storage blocked: reload at most once per page load below
        }
        const server = a.commit ?? ""
        if (!shouldReload(loaded.current, server, done)) return
        try {
          sessionStorage.setItem("panopticon-reloaded-for", server)
        } catch {
          // storage blocked
        }
        location.reload()
      })
      .catch(() => {})
    return () => {
      off = true
    }
  }, [connected])
}

export default function App() {
  const live = useLive()
  useBuildReload(live.connected)
  const { route, issueRef, statusPage } = useRoute()
  const me = useJSON<Me>("/api/me", 0)
  const health = useJSON<{ mode?: string; version?: string }>("/api/health", 0)
  const about = useJSON<About>("/api/about", 0)

  return (
    <MeContext.Provider value={me.loaded || me.error !== null || me.signedOut ? me.data : undefined}>
    <div className={route === "map" ? "flex h-dvh flex-col overflow-hidden" : "min-h-dvh"}>
      <Header
        me={me.data}
        demo={health.data?.mode === "demo"}
        route={route}
        version={about.data?.version ?? health.data?.version}
        buildDate={about.data?.buildDate}
      />
      {route === "issues" ? (
        issueRef === null ? (
          <IssuesScreen tick={live.tick} />
        ) : (
          <IssuePage key={issueRef} issueRef={issueRef} tick={live.tick} />
        )
      ) : route === "gate" ? (
        <GateScreen tick={live.tick} />
      ) : route === "settings" ? (
        <SettingsScreen tick={live.tick} />
      ) : route === "rules" ? (
        <RulesScreen tick={live.tick} />
      ) : route === "maintenance" ? (
        <MaintenanceScreen tick={live.tick} />
      ) : route === "checks" ? (
        <ChecksScreen />
      ) : route === "storage" ? (
        <StorageScreen tick={live.tick} />
      ) : route === "map" ? (
        <Suspense fallback={<MapLoading />}>
          <MapScreen tick={live.tick} />
        </Suspense>
      ) : (
        <StatusScreen tick={live.tick} page={statusPage} />
      )}
    </div>
    </MeContext.Provider>
  )
}

function MapLoading() {
  return (
    <main aria-busy="true" className="relative min-h-0 flex-1 bg-background px-4 py-6 sm:px-6">
      <h1 className="sr-only">Map</h1>
      <span className="skeleton w-24" />
    </main>
  )
}

