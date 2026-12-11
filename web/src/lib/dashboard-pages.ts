import { answer, JSON_HEADERS, type Dashboard } from "./dashboard"

export type DashboardPage = { id: string; name: string; position: number; isDefault: boolean; updatedAt?: string }

export const HOME_ID = "home"

const PAGE_HASH = /^#\/status\/([^/]+)\/?$/

export function pageFromHash(hash: string): string | null {
  const m = PAGE_HASH.exec(hash)
  if (!m) return null
  try {
    return decodeURIComponent(m[1])
  } catch {
    return null
  }
}

export const pageHref = (id: string) => `#/status/${encodeURIComponent(id)}`

const byPosition = (pages: DashboardPage[]) => [...pages].sort((a, b) => a.position - b.position)

export function pickPage(pages: DashboardPage[] | null, want: string | null): { id: string | null; missing: string | null } {
  if (pages === null) return { id: null, missing: null }
  if (pages.length === 0) return { id: HOME_ID, missing: null }
  if (want !== null && pages.some((pg) => pg.id === want)) return { id: want, missing: null }
  return { id: byPosition(pages)[0].id, missing: want }
}

export function moveTarget(pages: DashboardPage[], id: string, dir: -1 | 1): number | null {
  const order = byPosition(pages)
  const i = order.findIndex((pg) => pg.id === id)
  if (i < 0) return null
  const to = i + dir
  return to < 0 || to >= order.length ? null : to
}

export function createPage(name: string): Promise<Dashboard> {
  return fetch("/api/dashboards", { method: "POST", headers: JSON_HEADERS, body: JSON.stringify({ name }) }).then(answer<Dashboard>)
}

export function updatePage(id: string, change: { name?: string; position?: number }): Promise<DashboardPage[]> {
  return fetch(`/api/dashboards/${encodeURIComponent(id)}`, { method: "PATCH", headers: JSON_HEADERS, body: JSON.stringify(change) }).then(answer<DashboardPage[]>)
}

export function deletePage(id: string): Promise<DashboardPage[]> {
  return fetch(`/api/dashboards/${encodeURIComponent(id)}`, { method: "DELETE", headers: { Accept: "application/json" } }).then(answer<DashboardPage[]>)
}
