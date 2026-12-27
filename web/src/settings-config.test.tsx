import { describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { ConfigForm } from "@/settings-config"
import { afterEdit, fieldErrors, footerText, fromWire, restartCount, saveSection, toWire, type ConfigDoc, type Schema } from "@/lib/config"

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
    "storage.retention.resolved_days": { value: 400, source: "env", envName: "PANOPTICON_STORAGE_RETENTION_RESOLVED_DAYS", restartPending: false, overridden: false },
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

  it("does not send a key the environment sets", async () => {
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
    const f = vi.fn(() => resp(409, { error: "set in the environment", keys: ["storage.retention.resolved_days"] }))
    const r = await saveSection(f as unknown as typeof fetch, "data", schema.keys.slice(3), { "storage.retention.notices_days": "5" }, doc)
    expect(r).toEqual({ kind: "conflict", message: "set in the environment", keys: ["storage.retention.resolved_days"] })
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
    const html = renderToStaticMarkup(<ConfigForm {...base} section="data" title="Data" problem={{ kind: "conflict", message: "set in the environment", keys: ["storage.retention.resolved_days"] }} />)
    expect(html).toContain("storage.retention.resolved_days")
    expect(html).toContain("set in the environment")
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
    expect(html).toContain("1 key needs a restart")
    expect(html).toContain("Restart now")
  })

  it("offers Clear stored values on the page and no YAML buttons", () => {
    const html = renderToStaticMarkup(<ConfigForm {...base} />)
    expect(html).not.toContain("Copy as YAML")
    expect(html).not.toContain("Import YAML")
    expect(html).toContain("Clear stored values")
  })

  it("renders only the keys of its section", () => {
    const html = renderToStaticMarkup(<ConfigForm {...base} />)
    expect(html).toContain("Stale after")
    expect(html).not.toContain("Keep notices for")
  })
})

describe("Clear stored values", () => {
  const base = { schema, doc, section: "data", title: "Data", draft: {}, errors: {}, problem: null, saving: false, onChange: () => {}, onSave: () => {}, onClear: () => {} }
  it("is off when nothing is stored", () => {
    const html = renderToStaticMarkup(<ConfigForm {...base} />)
    expect(html).toMatch(/<button[^>]*\sdisabled=""[^>]*>Clear stored values/)
  })
  it("counts a stored value the environment now overrides", () => {
    const d: ConfigDoc = { ...doc, values: { ...doc.values, "storage.retention.resolved_days": { value: 400, source: "env", envName: "PANOPTICON_STORAGE_RETENTION_RESOLVED_DAYS", restartPending: false, overridden: true } } }
    const html = renderToStaticMarkup(<ConfigForm {...base} doc={d} />)
    expect(html).not.toMatch(/<button[^>]*\sdisabled=""[^>]*>Clear stored values/)
  })
})

describe("after an edit", () => {
  it("drops the refusal that named the edited field and keeps others", () => {
    const p = { kind: "invalid", message: "m", field: "public_url" } as const
    expect(afterEdit(p, "public_url")).toBeNull()
    expect(afterEdit(p, "stale_after")).toBe(p)
    const c = { kind: "conflict", message: "m", keys: [] } as const
    expect(afterEdit(c, "public_url")).toBe(c)
  })
})

describe("durations in inputs", () => {
  it("drop zero units", () => {
    const k = schema.keys[0]
    expect(fromWire(k, "2h0m0s")).toBe("2h")
    expect(fromWire(k, "10m0s")).toBe("10m")
    expect(fromWire(k, "1h30m0s")).toBe("1h30m")
    expect(fromWire(k, "0s")).toBe("0s")
  })
})

describe("list rows on a page", () => {
  const listKey = { path: "ingest.senders", section: "general", label: "Ingest senders", type: "list", class: "hot" as const, secret: false }
  const withList: Schema = { sections: ["general"], keys: [...schema.keys, listKey, { path: "auth.basic.users", section: "general", label: "Basic auth users", type: "list", class: "restart" as const, secret: false }] }
  const d: ConfigDoc = {
    ...doc,
    lists: {
      "ingest.senders": [
        { id: "host1", source: "env", hidden: false, config: { name: "host1", token_env: "env:PANOPTICON_INT_T1" } },
        { id: "host2", source: "db", hidden: false, config: { name: "host2" }, updatedAt: "2026-12-11T14:02:00Z", updatedBy: "admin" },
        { id: "host1", source: "db", hidden: true, config: { name: "host1" } },
      ],
      "auth.basic.users": [{ id: "u1", source: "env", hidden: false }],
    },
  }
  const base = { schema: withList, doc: d, section: "general", title: "General", draft: {}, errors: {}, problem: null, saving: false, onChange: () => {}, onSave: () => {}, onClear: () => {} }
  it("edits stored rows and keeps environment rows read only", () => {
    const html = renderToStaticMarkup(<ConfigForm {...base} />)
    expect(html).toContain("Set in the environment (ingest.senders). Change it there")
    expect(html).toContain("Add sender")
    expect(html).toContain(">Edit<")
    expect(html).toContain(">Remove<")
  })
  it("says a stored row is hidden by an environment row", () => {
    expect(renderToStaticMarkup(<ConfigForm {...base} />)).toContain("host1 is hidden by the row of the same id set in the environment")
  })
  it("does not tell the owner to edit a file to change a stored row", () => {
    expect(renderToStaticMarkup(<ConfigForm {...base} />)).not.toContain("Edit this list in the environment")
  })
  it("keeps a list without a row editor read only", () => {
    expect(renderToStaticMarkup(<ConfigForm {...base} />)).toContain("Set in the environment (auth.basic.users). Change it there")
  })
  it("says an empty read only list is not set and where to set it", () => {
    const empty = { ...d, lists: { ...d.lists, "auth.basic.users": [] } }
    const html = renderToStaticMarkup(<ConfigForm {...base} doc={empty} />)
    expect(html).toContain("Not set. Set it in the environment (auth.basic.users)")
    expect(html).not.toContain("No items")
  })
  it("hides the keys it is told to", () => {
    expect(renderToStaticMarkup(<ConfigForm {...base} hide={["ingest.senders"]} />)).not.toContain("Ingest senders")
  })
  it("counts a stored list as stored for Clear stored values", () => {
    expect(renderToStaticMarkup(<ConfigForm {...base} />)).not.toMatch(/<button[^>]*\sdisabled=""[^>]*>Clear stored values/)
  })
})

describe("form structure", () => {
  const secretKey = { path: "mqtt.password", section: "general", label: "Broker password", type: "string", class: "hot" as const, secret: true }
  const listKey = { path: "ingest.senders", section: "general", label: "Ingest senders", type: "list", class: "hot" as const, secret: false }
  const sc: Schema = { sections: ["general"], keys: [...schema.keys, secretKey, listKey] }
  const d: ConfigDoc = {
    ...doc,
    secrets: { "mqtt.password": { set: true, source: "db", updatedAt: "2026-12-11T14:02:00Z", updatedBy: "admin", unreadable: false, restartPending: false } },
    lists: { "ingest.senders": [{ id: "host2", source: "db", hidden: false, config: { name: "host2" } }] },
  }
  const base = { schema: sc, doc: d, section: "general", title: "General", draft: {}, errors: {}, problem: null, saving: false, onChange: () => {}, onSave: () => {}, onClear: () => {} }
  const html = renderToStaticMarkup(<ConfigForm {...base} />)

  it("has no form inside a form: the secret row is a group and the page form is the only one before the lists", () => {
    expect(html.match(/<form/g)?.length).toBe(1)
    const form = html.slice(html.indexOf("<form"), html.indexOf("</form>"))
    expect(form).toContain('role="group" aria-label="Broker password"')
    expect(form.match(/<form/g)?.length).toBe(1)
    expect(form).not.toContain("Ingest senders")
  })
  it("renders the lists after the page form as their own panel that saves on its own", () => {
    const after = html.slice(html.indexOf("</form>"))
    expect(after).toContain("Ingest senders")
    expect(after).toContain("Each list saves on its own.")
  })
  it("words the footer: the page, and a pointer to the lists when only a list is unsaved", () => {
    expect(footerText(0, 0)).toBe("No changes")
    expect(footerText(2, 1)).toBe("2 unsaved changes")
    expect(footerText(0, 1)).toBe("No changes on this page; lists save separately")
  })
  it("words the restart count", () => {
    expect(restartCount(1)).toBe("1 key needs a restart")
    expect(restartCount(3)).toBe("3 keys need a restart")
  })
  it("skips a group heading that repeats the page title", () => {
    const one: Schema = { sections: ["general"], keys: [{ path: "general.a", section: "general", label: "A", type: "string", class: "hot", secret: false }, { path: "other.b", section: "general", label: "B", type: "string", class: "hot", secret: false }] }
    const dd: ConfigDoc = { ...doc, values: { "general.a": { value: "", source: "default", restartPending: false, overridden: false }, "other.b": { value: "", source: "default", restartPending: false, overridden: false } } }
    const out = renderToStaticMarkup(<ConfigForm {...base} schema={one} doc={dd} />)
    expect(out).not.toContain(">General</h3>")
    expect(out).toContain(">Other</h3>")
  })
  it("puts Clear stored values behind a divider", () => {
    expect(html).toContain("sm:border-l sm:border-rule")
  })
})

describe("footer sentence", () => {
  it("is set in sans, not Mono", () => {
    const html = renderToStaticMarkup(<ConfigForm schema={schema} doc={doc} section="general" title="General" draft={{}} errors={{}} problem={null} saving={false} onChange={() => {}} onSave={() => {}} onClear={() => {}} />)
    expect(html).toMatch(/<span class="text-\[0\.75rem\] text-ink-3">No changes</)
  })
})

describe("Probes page", () => {
  it("links to the Checks screen instead of the checks list, and keeps the groups", () => {
    const probes: Schema = {
      sections: ["probes"],
      keys: [
        { path: "probes.checks", section: "probes", label: "Probe checks", type: "list", class: "hot", secret: false },
        { path: "probes.groups", section: "probes", label: "Probe groups", type: "list", class: "hot", secret: false },
      ],
    }
    const d: ConfigDoc = { ...doc, lists: { "probes.checks": [{ id: "host1/web", source: "db", hidden: false, config: { node: "host1", id: "web" } }] } }
    const html = renderToStaticMarkup(<ConfigForm schema={probes} doc={d} section="probes" title="Probes" draft={{}} errors={{}} problem={null} saving={false} onChange={() => {}} onSave={() => {}} onClear={() => {}} />)
    expect(html).toContain("Checks are added and edited on the Checks screen")
    expect(html).toContain('href="#/checks"')
    expect(html).not.toContain("Add check")
    expect(html).not.toContain("Save probe checks")
    expect(html).toContain("Add group")
  })
})
