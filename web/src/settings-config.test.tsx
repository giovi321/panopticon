import { describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { ConfigForm } from "@/settings-config"
import { fieldErrors, saveSection, toWire, type ConfigDoc, type Schema } from "@/lib/config"

const schema: Schema = {
  sections: ["general", "data"],
  keys: [
    { path: "stale_after", section: "general", label: "Stale after", type: "duration", class: "restart", secret: false, default: "5m", min: 1 },
    { path: "public_url", section: "general", label: "Public URL", type: "string", class: "restart", secret: false, pattern: "^https?://[^/\\s]+" },
    { path: "listen", section: "general", label: "Listen address", type: "string", class: "bootstrap", secret: false, default: "127.0.0.1:8080" },
    { path: "storage.retention.resolved_days", section: "data", label: "Keep resolved issues for (days)", type: "int", class: "hot", secret: false, default: 400, min: 0 },
    { path: "storage.retention.notices_days", section: "data", label: "Keep notices for (days)", type: "int", class: "hot", secret: false, default: 0, min: 0 },
  ],
}

const doc: ConfigDoc = {
  values: {
    stale_after: { value: "5m", source: "default", restartPending: false, overridden: false },
    public_url: { value: "", source: "default", restartPending: false, overridden: false },
    listen: { value: "127.0.0.1:8080", source: "default", restartPending: false, overridden: false },
    "storage.retention.resolved_days": { value: 400, source: "file", filePath: "storage.retention.resolved_days", restartPending: false, overridden: false },
    "storage.retention.notices_days": { value: 0, source: "default", restartPending: false, overridden: false },
  },
  secrets: {},
  lists: {},
  secretsAvailable: true,
  secretsReason: "",
}

const resp = (status: number, body: unknown) => Promise.resolve(new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }))

describe("saveSection", () => {
  it("sends one PUT for the page with only the changed, editable keys", async () => {
    const f = vi.fn(() => resp(200, { dryRun: false, changed: ["stale_after"], restartPending: ["stale_after"] }))
    const r = await saveSection(f as unknown as typeof fetch, "general", schema.keys.slice(0, 3), { stale_after: "10m", public_url: "https://example.net" }, doc)
    expect(f).toHaveBeenCalledTimes(1)
    const [url, init] = f.mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toBe("/api/config/general")
    expect(init.method).toBe("PUT")
    expect(JSON.parse(init.body as string)).toEqual({ stale_after: "10m", public_url: "https://example.net" })
    expect(r).toEqual({ kind: "saved", changed: ["stale_after"], restartPending: ["stale_after"] })
  })

  it("does not send a key the file or the environment sets", async () => {
    const f = vi.fn(() => resp(200, { changed: [], restartPending: [] }))
    await saveSection(f as unknown as typeof fetch, "data", schema.keys.slice(3), { "storage.retention.resolved_days": "10", "storage.retention.notices_days": "30" }, doc)
    const body = JSON.parse((f.mock.calls[0] as unknown as [string, RequestInit])[1].body as string)
    expect(body).toEqual({ "storage.retention.notices_days": 30 })
  })

  it("sends nothing when nothing changed", async () => {
    const f = vi.fn(() => resp(200, {}))
    const r = await saveSection(f as unknown as typeof fetch, "general", schema.keys.slice(0, 3), {}, doc)
    expect(f).not.toHaveBeenCalled()
    expect(r.kind).toBe("nothing")
  })

  it("reports the keys of a 409", async () => {
    const f = vi.fn(() => resp(409, { error: "set in the config file or the environment", keys: ["storage.retention.resolved_days"] }))
    const r = await saveSection(f as unknown as typeof fetch, "data", schema.keys.slice(3), { "storage.retention.notices_days": "5" }, doc)
    expect(r).toEqual({ kind: "conflict", message: "set in the config file or the environment", keys: ["storage.retention.resolved_days"] })
  })

  it("reports the loader message of a 400 and the key it names", async () => {
    const f = vi.fn(() => resp(400, { error: "storage.retention.notices_days: must be at least 0" }))
    const r = await saveSection(f as unknown as typeof fetch, "data", schema.keys.slice(3), { "storage.retention.notices_days": "-1" }, doc)
    expect(r.kind).toBe("invalid")
    if (r.kind === "invalid") {
      expect(r.message).toBe("storage.retention.notices_days: must be at least 0")
      expect(r.field).toBe("storage.retention.notices_days")
    }
  })
})

describe("fieldErrors", () => {
  it("names the key at the start of the message", () => {
    expect(fieldErrors("public_url: \"x\" does not have the expected form", schema.keys)).toEqual({ public_url: "\"x\" does not have the expected form" })
  })
  it("finds a key named inside a cross-field message", () => {
    expect(fieldErrors("maintenance.paging_channels names channel c1, which does not page", [{ path: "maintenance.paging_channels", section: "maintenance", label: "x", type: "strings", class: "hot", secret: false }])).toEqual({
      "maintenance.paging_channels": "maintenance.paging_channels names channel c1, which does not page",
    })
  })
  it("keeps a message that names no key out of the fields", () => {
    expect(fieldErrors("the config does not load", schema.keys)).toEqual({})
  })
})

describe("toWire", () => {
  it("types the values for the API", () => {
    const [stale, , , days] = schema.keys
    expect(toWire(stale, "10m")).toBe("10m")
    expect(toWire(days, "30")).toBe(30)
    expect(toWire({ ...days, type: "bool" }, true)).toBe(true)
    expect(toWire({ ...days, type: "strings" }, "a, b\nc")).toEqual(["a", "b", "c"])
  })
})

describe("ConfigForm", () => {
  const base = { schema, doc, section: "general", title: "General", draft: {}, errors: {}, problem: null, saving: false, onChange: () => {}, onSave: () => {}, onClear: () => {} }

  it("shows the keys of a 409 in the page message", () => {
    const html = renderToStaticMarkup(<ConfigForm {...base} section="data" title="Data" problem={{ kind: "conflict", message: "set in the config file or the environment", keys: ["storage.retention.resolved_days"] }} />)
    expect(html).toContain("storage.retention.resolved_days")
    expect(html).toContain("set in the config file or the environment")
    expect(html).toContain('role="alert"')
  })

  it("shows a 400 message under the field it names", () => {
    const html = renderToStaticMarkup(
      <ConfigForm {...base} section="data" title="Data" errors={{ "storage.retention.notices_days": "must be at least 0" }} problem={{ kind: "invalid", message: "storage.retention.notices_days: must be at least 0", field: "storage.retention.notices_days" }} />,
    )
    const field = html.indexOf("Keep notices for")
    const msg = html.indexOf("must be at least 0")
    expect(msg).toBeGreaterThan(field)
    expect(html.indexOf("Keep resolved issues for")).toBeLessThan(field)
  })

  it("counts the Restart needed lozenges in the header", () => {
    const d: ConfigDoc = { ...doc, values: { ...doc.values, stale_after: { value: "10m", source: "db", updatedAt: "2026-12-11T14:02:00Z", updatedBy: "u", restartPending: true, overridden: false } } }
    const html = renderToStaticMarkup(<ConfigForm {...base} doc={d} />)
    expect(html).toContain("1 Restart needed")
    expect(html).toContain("Restart now")
  })

  it("offers Copy as YAML and Clear stored values on the page", () => {
    const html = renderToStaticMarkup(<ConfigForm {...base} />)
    expect(html).toContain("Copy as YAML")
    expect(html).toContain("Clear stored values")
  })

  it("renders only the keys of its section", () => {
    const html = renderToStaticMarkup(<ConfigForm {...base} />)
    expect(html).toContain("Stale after")
    expect(html).not.toContain("Keep notices for")
  })
})
