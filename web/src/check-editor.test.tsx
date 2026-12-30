import { describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { CheckEditorView, MapCheckView, createEditorStore, type EditorViewProps } from "@/check-editor"
import { testCheck, type CheckRow } from "@/lib/checks"
import type { ListItem } from "@/lib/config"
import { SignedOut } from "@/lib/data"
import { createFolderStore, type Folder } from "@/lib/folders"
import { MeContext } from "@/lib/role"

const item = (node: string, id: string, config: Record<string, unknown> = {}, over: Partial<ListItem> = {}): ListItem => ({
  id: `${node}/${id}`,
  source: "db",
  hidden: false,
  config: { node, id, type: "http", target: "https://files.example.org/status", interval: "1m0s", ...config },
  ...over,
})
const SECRET = "https://alex:hunter2@files.example.org/status?key=abc"
const rows: ListItem[] = [item("host1", "web", { target: SECRET }), item("host2", "db", { type: "tcp", target: "host2.example.org:5432" }), item("host3", "env", {}, { source: "env" })]

type Req = { url: string; method: string; body?: any }
function server(answers: Record<string, [number, unknown]> = {}) {
  const calls: Req[] = []
  const f = vi.fn(async (input: string | URL | Request, init?: RequestInit) => {
    const url = String(input)
    calls.push({ url, method: init?.method ?? "GET", body: init?.body ? JSON.parse(String(init.body)) : undefined })
    const [status, body] = answers[url] ?? [200, { changed: [] }]
    return new Response(JSON.stringify(body), { status })
  })
  return { calls, f: f as unknown as typeof fetch }
}

const failed = { ok: false, err: "status 503, expected 200", latencyMs: 61.4, detail: { status: 503, body: "down for <maintenance>" } }

function editor(initial: ListItem | null, answers: Record<string, [number, unknown]> = {}) {
  const api = server(answers)
  const saved = vi.fn()
  const store = createEditorStore(api.f, initial, rows, saved)
  return { ...api, store, saved }
}
const noop = () => {}
const html = (store: ReturnType<typeof createEditorStore>, over: Partial<EditorViewProps> = {}) =>
  renderToStaticMarkup(<CheckEditorView state={store.get()} initial={null} onChange={noop} onTest={noop} onSave={noop} onCancel={noop} {...over} />)

describe("testCheck", () => {
  it("throws the server's message on 429 and SignedOut on 401", async () => {
    await expect(testCheck(server({ "/api/checks/test": [429, { error: "too many tests, wait a minute" }] }).f, {})).rejects.toThrow("too many tests, wait a minute")
    await expect(testCheck(server({ "/api/checks/test": [401, {}] }).f, {})).rejects.toBeInstanceOf(SignedOut)
  })
})

describe("check editor test run", () => {
  it("posts the draft with the yaml field names and shows the outcome", async () => {
    const { store, calls } = editor(rows[0], { "/api/checks/test": [200, failed] })
    store.change("timeout", "7s")
    await store.test()
    expect(calls).toEqual([{ url: "/api/checks/test", method: "POST", body: { node: "host1", id: "web", type: "http", target: SECRET, interval: "1m", timeout: "7s" } }])
    const out = html(store)
    expect(out).toContain("status 503")
    expect(out).toContain("HTTP status 503")
    expect(out).toContain("down for &lt;maintenance&gt;")
    expect(out).toContain("61 ms")
    expect(out).toMatch(/<pre[^>]*overflow-auto/)
  })
  it("shows the certificate of a tls check", async () => {
    const { store } = editor(rows[1], {
      "/api/checks/test": [200, { ok: true, latencyMs: 12, certDays: 41.7, detail: { subject: "files.example.org", issuer: "Example CA", notAfter: "2027-02-07T12:00:00Z" } }],
    })
    await store.test()
    const out = html(store)
    expect(out).toContain("The test passed")
    expect(out).toContain("41 days")
    expect(out).toContain("files.example.org")
    expect(out).toContain("Example CA")
    expect(out).toContain("7 Feb 2027")
    expect(out).not.toContain("The last test failed")
  })
  it("keeps Save on after a failed test and says so", async () => {
    const { store } = editor(rows[0], { "/api/checks/test": [200, failed] })
    await store.test()
    const out = html(store)
    expect(out).toContain("The last test failed. You can still save this check")
    expect(out).toMatch(/<button(?![^>]*disabled="")[^>]*>Save check/)
  })
  it("drops the outcome when the draft changes", async () => {
    const { store } = editor(rows[0], { "/api/checks/test": [200, failed] })
    await store.test()
    store.change("keyword", "ok")
    expect(html(store)).not.toContain("status 503")
  })
  it("shows the message of a 429", async () => {
    const { store } = editor(rows[0], { "/api/checks/test": [429, { error: "a test is already running" }] })
    await store.test()
    expect(html(store)).toContain("a test is already running")
  })
  it("does not send a draft that lacks a required field", async () => {
    const { store, calls } = editor(null)
    await store.test()
    expect(calls).toEqual([])
    expect(html(store)).toContain("is required")
  })
})

describe("check editor save", () => {
  it("sends the whole stored list with the edited row replaced, secrets as stored", async () => {
    const { store, calls, saved } = editor(rows[0])
    store.change("interval", "5m")
    await store.save()
    expect(calls).toEqual([
      {
        url: "/api/config/probes",
        method: "PUT",
        body: { list: "probes.checks", rows: [{ ...rows[0].config, target: SECRET, interval: "5m" }, rows[1].config] },
      },
    ])
    expect(saved).toHaveBeenCalledWith("host1/web")
  })
  it("appends a new check", async () => {
    const { store, calls, saved } = editor(null)
    for (const [k, v] of [["node", "host4"], ["id", "ssh"], ["type", "tcp"], ["target", "host4.example.org:22"]]) store.change(k, v)
    await store.save()
    expect(calls[0].body.rows).toEqual([rows[0].config, rows[1].config, { node: "host4", id: "ssh", type: "tcp", target: "host4.example.org:22" }])
    expect(saved).toHaveBeenCalledWith("host4/ssh")
  })
  it("refuses a new check with the name of an existing one", async () => {
    const { store, calls } = editor(null)
    for (const [k, v] of [["node", "host3"], ["id", "env"], ["type", "tcp"], ["target", "host3.example.org:22"]]) store.change(k, v)
    await store.save()
    expect(calls).toEqual([])
    expect(html(store)).toContain("a check host3/env already exists")
  })
  it("shows the conflict of a 409 and keeps the draft", async () => {
    const { store, saved } = editor(rows[0], { "/api/config/probes": [409, { error: "set in the environment", keys: ["probes.checks[host1/web]"] }] })
    store.change("interval", "5m")
    await store.save()
    const out = html(store)
    expect(out).toContain("Not saved")
    expect(out).toContain("set in the environment")
    expect(out).toContain("probes.checks[host1/web]")
    expect(store.get().values.interval).toBe("5m")
    expect(saved).not.toHaveBeenCalled()
  })
  it("shows a refused field under it", async () => {
    const { store } = editor(rows[0], { "/api/config/probes": [400, { error: "interval at least 5s", item: "host1/web", field: "interval" }] })
    store.change("interval", "1s")
    await store.save()
    expect(html(store)).toContain("interval at least 5s")
  })
  it("fixes the node and id of an existing check", () => {
    const { store } = editor(rows[0])
    const out = html(store, { initial: rows[0] })
    expect(out.match(/<input[^>]*disabled=""/g)).toHaveLength(2)
  })
})

describe("read-only checks", () => {
  it("shows an environment check without Save or Test", () => {
    const { store } = editor(rows[2])
    const out = html(store, { initial: rows[2] })
    expect(out).toContain("Set in the environment (probes.checks). Change it there")
    expect(out).not.toContain("<input")
    expect(out).not.toContain("Save check")
    expect(out).not.toContain(">Test<")
  })
  it("shows a map check without Save, with links to its node and to Settings", () => {
    const check = { ref: "host1/tcp22", node: "host1", nodeName: "host1", id: "tcp22", type: "tcp", target: "192.0.2.10:22", origin: "map" } as CheckRow
    const out = renderToStaticMarkup(<MapCheckView check={check} onCancel={noop} />)
    expect(out).toContain("192.0.2.10:22")
    expect(out).not.toContain("Save")
    expect(out).toContain('href="#/map/node/host1"')
    expect(out).toContain('href="#/settings/probes"')
  })
})

describe("deleting a check", () => {
  const list = { values: {}, secrets: {}, lists: { "probes.checks": rows }, secretsAvailable: true, secretsReason: "" }
  const withDelete = (initial: ListItem, answers: Record<string, [number, unknown]> = {}) => {
    const api = server({ "/api/config": [200, list], ...answers })
    const deleted = vi.fn()
    const store = createEditorStore(api.f, initial, rows, noop, deleted)
    return { ...api, store, deleted }
  }
  it("asks first, then saves the list without the row, the others as stored", async () => {
    const { store, calls, deleted } = withDelete(rows[1])
    expect(html(store, { initial: rows[1] })).toContain(">Delete<")
    store.askDelete()
    expect(html(store, { initial: rows[1] })).toContain("Delete check")
    expect(calls).toEqual([])
    await store.remove()
    expect(calls[1]).toEqual({ url: "/api/config/probes", method: "PUT", body: { list: "probes.checks", rows: [rows[0].config] } })
    expect(deleted).toHaveBeenCalledOnce()
  })
  it("shows why a delete was refused", async () => {
    const { store, deleted } = withDelete(rows[1], { "/api/config/probes": [409, { error: "set in the environment", keys: [] }] })
    store.askDelete()
    await store.remove()
    const out = html(store, { initial: rows[1] })
    expect(out).toContain("Not deleted")
    expect(out).toContain("set in the environment")
    expect(deleted).not.toHaveBeenCalled()
  })
  it("offers no Delete for an environment row, a map check or a new check", () => {
    expect(html(withDelete(rows[2]).store, { initial: rows[2] })).not.toContain("Delete")
    expect(html(editor(null).store)).not.toContain("Delete")
    expect(renderToStaticMarkup(<MapCheckView check={{ ref: "host1/tcp22", node: "host1", nodeName: "host1" } as CheckRow} onCancel={noop} />)).not.toContain("Delete")
  })
  it("offers no Delete to a viewer", () => {
    const { store } = withDelete(rows[1])
    const out = renderToStaticMarkup(
      <MeContext.Provider value={{ name: "alex", method: "local", role: "viewer" }}>
        <CheckEditorView state={store.get()} initial={rows[1]} onChange={noop} onTest={noop} onSave={noop} onCancel={noop} />
      </MeContext.Provider>,
    )
    expect(out).not.toContain("Delete")
  })
})

describe("fields by check type", () => {
  const labels = (type: string) => {
    const { store } = editor(null)
    store.change("type", type)
    return [...html(store).matchAll(/<label[^>]*>([^<]*)/g)].map((m) => m[1])
  }
  const dns = ["Record type", "Resolver", "Expected answers"]
  const json = ["JSON path", "Expected JSON value"]
  const http = [...json, "Expected status", "Keyword in the body"]
  it("shows the record fields for dns and hides the http ones", () => {
    const out = labels("dns")
    for (const l of dns) expect(out).toContain(l)
    for (const l of http) expect(out).not.toContain(l)
  })
  it("shows the JSON fields for http", () => {
    const out = labels("http")
    for (const l of http) expect(out).toContain(l)
    for (const l of dns) expect(out).not.toContain(l)
  })
  it("edits expected answers in a box of lines", () => {
    const { store } = editor(null)
    store.change("type", "dns")
    store.change("expect", "a=1, b=2\nc=3")
    expect(html(store)).toMatch(/<textarea[^>]*>a=1, b=2\nc=3<\/textarea>/)
  })
  it("offers the inverted check for every type", () => {
    for (const t of ["tcp", "http", "tls", "dns"]) expect(labels(t)).toContain("Healthy only while it does not answer")
  })
})

describe("test output of dns, JSON and inverted checks", () => {
  const run = async (answer: unknown) => {
    const { store } = editor(rows[0], { "/api/checks/test": [200, answer] })
    await store.test()
    return html(store)
  }
  it("lists the answers of a lookup", async () => {
    const out = await run({ ok: true, latencyMs: 3, detail: { answers: ["192.0.2.10", "192.0.2.11"] } })
    expect(out).toContain("Answers")
    expect(out).toContain(">192.0.2.10</li>")
    expect(out).toContain(">192.0.2.11</li>")
    expect(out).not.toContain("Raw:")
  })
  it("shows the value at the JSON path", async () => {
    expect(await run({ ok: true, latencyMs: 3, detail: { status: 200, jsonValue: "healthy" } })).toContain("JSON value: healthy")
  })
  it("shows an empty value at the JSON path", async () => {
    expect(await run({ ok: true, latencyMs: 3, detail: { status: 200, jsonValue: "" } })).toContain("JSON value: empty string")
  })
  it("says that a target answered which must not", async () => {
    const out = await run({ ok: false, err: "answered: HTTP 200", latencyMs: 8, detail: { status: 200 }, raw: { ok: true, class: "answered" } })
    expect(out).toContain("Raw: answered (HTTP 200). Healthy: no, expected no answer")
  })
  it("says so without a description of the answer", async () => {
    const out = await run({ ok: false, err: "answered", latencyMs: 8, raw: { ok: true, class: "answered" } })
    expect(out).toContain("Raw: answered. Healthy: no, expected no answer")
  })
  it("says that a silent target is healthy", async () => {
    const out = await run({ ok: true, latencyMs: 8, raw: { ok: false, err: "connection refused", class: "no_answer" } })
    expect(out).toContain("Raw: no answer (connection refused). Healthy: yes")
  })
  it("says that a run which cannot tell is not healthy", async () => {
    const out = await run({ ok: false, err: "cannot tell: no such resolver", latencyMs: 8, raw: { ok: false, err: "no such resolver", class: "cannot_tell" } })
    expect(out).toContain("Raw: cannot tell (no such resolver). Healthy: no, the run does not show whether the target answers")
  })
  it("shows the refusal of an inverted check that decides availability", async () => {
    const { store } = editor(rows[0], { "/api/config/probes": [400, { error: "expect_failure cannot be combined with affects_node: true" }] })
    store.change("expect_failure", true)
    store.change("affects_node", "yes")
    await store.save()
    expect(html(store)).toContain("expect_failure cannot be combined with affects_node: true")
  })
})

describe("the folder of a check", () => {
  const folders: Folder[] = [
    { id: 1, parentId: null, name: "Homes", position: 0 },
    { id: 3, parentId: 1, name: "Cellar", position: 0 },
  ]
  // current is where the check is stored, or where a new one starts. filed is
  // what the folders hold, by ref.
  const placing = (initial: ListItem | null, current: number | null, answers: Record<string, [number, unknown]> = {}, filed: Record<string, number> = initial && current !== null ? { [initial.id]: current } : {}) => {
    const api = server({ "/api/folders?screen=checks": [200, { folders, items: {} }], ...answers })
    const saved = vi.fn()
    const folderStore = createFolderStore(api.f, "checks")
    const folder = {
      folders,
      start: initial ? null : current,
      placementOf: (ref: string) => filed[ref] ?? null,
      place: folderStore.place,
      takeError: () => {
        const words = folderStore.get().error
        folderStore.clearError()
        return words
      },
    }
    const store = createEditorStore(api.f, initial, rows, saved, undefined, () => folder)
    const writes = () => api.calls.filter((c) => c.method !== "GET")
    return { ...api, store, saved, writes, folderStore, filed, folder }
  }
  const put = (ref: string, folderId: number | null) => ({ url: "/api/folders/items", method: "PUT", body: { screen: "checks", itemRefs: [ref], folderId } })
  const addNew = (store: ReturnType<typeof createEditorStore>, node = "host4") => {
    for (const [k, v] of [["node", node], ["id", "ssh"], ["type", "tcp"], ["target", "host4.example.org:22"]]) store.change(k, v)
  }

  it("save places the check in the chosen folder", async () => {
    const { store, writes, saved } = placing(rows[0], null)
    store.changeFolder(3)
    await store.save()
    expect(writes().map((c) => c.url)).toEqual(["/api/config/probes", "/api/folders/items"])
    expect(writes()[1]).toEqual(put("host1/web", 3))
    expect(saved).toHaveBeenCalledWith("host1/web")
  })
  it("unfiles a check with Not in a folder", async () => {
    const { store, writes } = placing(rows[0], 3)
    store.changeFolder(null)
    await store.save()
    expect(writes()[1]).toEqual(put("host1/web", null))
  })
  it("places a new check in the folder it starts with", async () => {
    const { store, writes } = placing(null, 3)
    addNew(store)
    await store.save()
    expect(writes()[1]).toEqual(put("host4/ssh", 3))
  })
  it("an unchanged folder sends no placement", async () => {
    for (const [initial, current] of [[rows[0], 3], [rows[0], null]] as const) {
      const { store, writes, saved } = placing(initial, current)
      store.change("interval", "5m")
      await store.save()
      expect(writes().map((c) => c.url)).toEqual(["/api/config/probes"])
      expect(saved).toHaveBeenCalledWith("host1/web")
    }
  })
  it("unfiles the leftover placement of a deleted check of the same ref", async () => {
    const { store, writes } = placing(null, null, {}, { "host4/ssh": 3 })
    addNew(store)
    await store.save()
    expect(writes()[1]).toEqual(put("host4/ssh", null))
  })
  it("unfiles the leftover placement under the new ref of a renamed check", async () => {
    const { store, writes } = placing(rows[0], null, {}, { "host1/status": 3 })
    store.change("id", "status")
    await store.save()
    expect(writes()[1]).toEqual(put("host1/status", null))
  })
  it("leaves a check where another session moved it while the field was untouched", async () => {
    const { store, writes, filed } = placing(rows[0], 3)
    filed["host1/web"] = 1
    store.change("interval", "5m")
    await store.save()
    expect(writes().map((c) => c.url)).toEqual(["/api/config/probes"])
  })
  it("places into folders that loaded after the editor opened", async () => {
    const { f, folder, writes } = placing(rows[0], null)
    let loaded: typeof folder | null = null
    const store = createEditorStore(f, rows[0], rows, noop, undefined, () => loaded)
    loaded = folder
    store.changeFolder(3)
    await store.save()
    expect(writes()[1]).toEqual(put("host1/web", 3))
  })
  it("a renamed check is placed under its new ref", async () => {
    const { store, writes, saved } = placing(rows[0], 3)
    store.change("id", "status")
    await store.save()
    expect(writes()[1]).toEqual(put("host1/status", 3))
    expect(saved).toHaveBeenCalledWith("host1/status")
  })
  it("a failed placement keeps the check saved", async () => {
    const { store, saved, folderStore } = placing(rows[0], null, { "/api/folders/items": [400, { error: "no such folder" }] })
    store.changeFolder(3)
    await store.save()
    expect(saved).toHaveBeenCalledWith("host1/web", true)
    expect(html(store, { initial: rows[0], folders })).toContain("Saved, but not moved to the folder: no such folder")
    // The editor says it, so the screen does not say it again.
    expect(folderStore.get().error).toBeNull()
  })
  it("saving again after a failed placement keeps one row of the new check", async () => {
    const { store, writes } = placing(null, 3, { "/api/folders/items": [400, { error: "no such folder" }] })
    addNew(store)
    await store.save()
    expect(html(store, { folders }).match(/<input[^>]*disabled=""/g)).toHaveLength(2)
    store.change("interval", "5m")
    await store.save()
    const sent = writes().filter((c) => c.url === "/api/config/probes")
    expect(sent[1].body.rows).toEqual([rows[0].config, rows[1].config, { node: "host4", id: "ssh", type: "tcp", target: "host4.example.org:22", interval: "5m" }])
    expect(writes()).toHaveLength(4)
  })
  it("shows the orb until the placement answered", async () => {
    let answer = (_ok: boolean) => {}
    const api = server()
    const store = createEditorStore(api.f, rows[0], rows, noop, undefined, () => ({
      folders,
      start: null,
      placementOf: () => null,
      place: () => new Promise<boolean>((done) => (answer = done)),
      takeError: () => null,
    }))
    store.changeFolder(3)
    const done = store.save()
    await vi.waitFor(() => expect(api.calls).toHaveLength(1))
    await new Promise((r) => setTimeout(r))
    expect(html(store, { initial: rows[0], folders })).toContain('class="orb')
    answer(true)
    await done
    expect(html(store, { initial: rows[0], folders })).not.toContain('class="orb')
  })
  it("draws the field with the folder tree, and none without folders", () => {
    const { store } = placing(rows[0], 3)
    const out = html(store, { initial: rows[0], folders, placed: 3 })
    expect(out).toMatch(/<label[^>]*>Folder<\/label>/)
    // Under the id fields, above the rest.
    expect(out.indexOf(">Check id<")).toBeLessThan(out.indexOf(">Folder<"))
    expect(out.indexOf(">Folder<")).toBeLessThan(out.indexOf(">Type<"))
    expect(out).toContain('<option value="3" selected="">\u00a0\u00a0Cellar</option>')
    expect(html(store, { initial: rows[0] })).not.toContain(">Folder<")
  })
  it("viewer editor shows the folder as text", () => {
    const view = (current: number | null) =>
      renderToStaticMarkup(
        <MeContext.Provider value={{ name: "alex", method: "local", role: "viewer" }}>
          <CheckEditorView state={placing(rows[0], current).store.get()} initial={rows[0]} folders={folders} placed={current} onChange={noop} onTest={noop} onSave={noop} onCancel={noop} />
        </MeContext.Provider>,
      )
    expect(view(3)).toContain("Homes › Cellar")
    expect(view(3)).not.toContain("<option value=\"3\"")
    expect(view(null)).toContain("Not in a folder")
    expect(view(null)).not.toContain(">Not in a folder</option>")
  })
})
