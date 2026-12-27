import { describe, expect, it, vi } from "vitest"
import { Children, isValidElement, type ReactElement, type ReactNode } from "react"
import { renderToStaticMarkup } from "react-dom/server"
import { RefusedChecks, RefusedList, removeRow, type RefusedListProps } from "@/check-refused"
import { CheckEditorPane } from "@/check-editor"
import type { ConfigDoc, ListItem } from "@/lib/config"
import { MeContext } from "@/lib/role"

// Server rendering runs no effects, so the reads are answered here by URL.
const data = vi.hoisted(() => ({ answers: {} as Record<string, unknown>, asked: [] as (string | null)[] }))
vi.mock("@/lib/data", async (orig) => ({
  ...(await orig<typeof import("@/lib/data")>()),
  useJSON: (url: string | null) => {
    data.asked.push(url)
    return { data: (url && data.answers[url]) || null, error: null, signedOut: false, loaded: true }
  },
}))

const item = (id: string, over: Partial<ListItem> = {}): ListItem => {
  const [node, check] = id.split("/")
  return { id, source: "db", hidden: false, config: { node, id: check, type: "tcp", target: `${node}.example.org:22` }, ...over }
}
const good = item("host1/ssh")
const bad = item("host2/web", { error: "probes.checks[host2/web]: interval at least 5s" })
const items = [good, bad, item("host3/env", { source: "env", error: "not from the database" })]
const doc = { values: {}, secrets: {}, lists: { "probes.checks": items }, secretsAvailable: true, secretsReason: "" } as ConfigDoc

const screen = (role: "admin" | "viewer") => {
  data.answers = { "/api/config": doc }
  data.asked = []
  return renderToStaticMarkup(
    <MeContext.Provider value={{ name: "alex", method: "local", role }}>
      <RefusedChecks version={0} onEdit={() => {}} onRemoved={() => {}} />
    </MeContext.Provider>,
  )
}

type El = ReactElement<Record<string, unknown>>
function find(n: ReactNode, match: (e: El) => boolean, out: El[] = []): El[] {
  Children.forEach(n, (c) => {
    if (!isValidElement(c)) return
    const e = c as El
    if (match(e)) out.push(e)
    find(e.props.children as ReactNode, match, out)
  })
  return out
}
const props = (over: Partial<RefusedListProps> = {}): RefusedListProps => ({
  items: [bad],
  confirming: null,
  busy: false,
  failure: null,
  onEdit: vi.fn(),
  onAsk: vi.fn(),
  onRemove: vi.fn(),
  onCancel: vi.fn(),
  ...over,
})
const click = (p: RefusedListProps, label: string) => {
  const [b] = find(RefusedList(p), (e) => e.props.children === label && typeof e.props.onClick === "function")
  ;(b.props.onClick as () => void)()
}

describe("stored checks that are not used", () => {
  it("lists only the refused stored rows, with their error", () => {
    const out = screen("admin")
    expect(out).toContain("host2/web")
    expect(out).toContain("Not used: probes.checks[host2/web]: interval at least 5s")
    expect(out).not.toContain("host1/ssh")
    expect(out).not.toContain("host3/env")
  })
  it("shows a viewer nothing and reads no config", () => {
    expect(screen("viewer")).toBe("")
    expect(data.asked).toEqual([null])
  })
  it("asks to edit and to remove the row", () => {
    const p = props()
    click(p, "Edit")
    expect(p.onEdit).toHaveBeenCalledWith("host2/web")
    click(p, "Remove")
    expect(p.onAsk).toHaveBeenCalledWith("host2/web")
    expect(p.onRemove).not.toHaveBeenCalled()
  })
  it("removes only after a confirmation", () => {
    const p = props({ confirming: "host2/web" })
    const [panel] = find(RefusedList(p), (e) => e.props.confirm === "Remove check")
    ;(panel.props.onConfirm as () => void)()
    expect(p.onRemove).toHaveBeenCalledWith("host2/web")
  })
  it("opens the editor on the refused row", () => {
    data.answers = { "/api/config": doc }
    const out = renderToStaticMarkup(<CheckEditorPane refId="host2/web" onSaved={() => {}} onCancel={() => {}} />)
    expect(out).toContain('aria-label="Check host2/web"')
    expect(out).toContain('value="host2.example.org:22"')
    expect(out).toContain("Save check")
  })
})

describe("removeRow", () => {
  const server = (put: [number, unknown]) => {
    const calls: { url: string; method: string; body?: unknown }[] = []
    const f = vi.fn(async (input: string | URL | Request, init?: RequestInit) => {
      const method = init?.method ?? "GET"
      calls.push({ url: String(input), method, body: init?.body ? JSON.parse(String(init.body)) : undefined })
      const [status, body] = method === "GET" ? [200, doc] : put
      return new Response(JSON.stringify(body), { status })
    })
    return { calls, f: f as unknown as typeof fetch }
  }
  it("saves the list as it is now without that row", async () => {
    const api = server([200, { changed: [] }])
    expect((await removeRow(api.f, "host2/web")).kind).toBe("saved")
    expect(api.calls).toEqual([
      { url: "/api/config", method: "GET", body: undefined },
      { url: "/api/config/probes", method: "PUT", body: { list: "probes.checks", rows: [good.config] } },
    ])
  })
  it("answers the conflict of a 409, which the list shows", async () => {
    const res = await removeRow(server([409, { error: "set in the environment", keys: ["probes.checks[host1/ssh]"] }]).f, "host2/web")
    expect(res).toEqual({ kind: "conflict", message: "set in the environment", keys: ["probes.checks[host1/ssh]"] })
    const out = renderToStaticMarkup(<RefusedList {...props({ failure: res as RefusedListProps["failure"] })} />)
    expect(out).toContain("Not removed")
    expect(out).toContain("set in the environment")
    expect(out).toContain("probes.checks[host1/ssh]")
  })
  it("saves nothing when the list cannot be read", async () => {
    const f = vi.fn(async () => new Response("{}", { status: 500 }))
    expect((await removeRow(f as unknown as typeof fetch, "host2/web")).kind).toBe("failed")
    expect(f).toHaveBeenCalledTimes(1)
  })
})
