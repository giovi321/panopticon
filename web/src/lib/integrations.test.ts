import { describe, expect, it } from "vitest"
import {
  buildConfig,
  countsLine,
  entryErrors,
  entryProblems,
  fieldErrors,
  formField,
  mapRows,
  mapText,
  healthLine,
  hostOf,
  initialValues,
  matchType,
  panelFromHash,
  panelHref,
  pasteKeyName,
  previewText,
  pushUrl,
  receiptEffect,
  secretsToReselect,
  sizeText,
  type Health,
  type Receipt,
  type Schema,
} from "./integrations"

const schema: Schema = {
  urlField: "url",
  fields: [
    { key: "url", label: "Address", type: "url", required: true },
    { key: "token", label: "Access token", type: "secret_ref" },
    { key: "devices", label: "Devices", type: "int", default: 3 },
    { key: "fail", label: "Fail", type: "bool", default: false },
    { key: "allow_networks", label: "Also allow networks", type: "list" },
    { key: "rules", label: "Rules", type: "object" },
  ],
}

const h = (over: Partial<Health> = {}): Health => ({ status: "ok", lastRunMs: 3, nodes: 2, proposed: 0, items: 4, ...over })

describe("healthLine", () => {
  const now = Date.parse("2026-12-08T10:00:00Z")
  it("is quiet when healthy", () => {
    expect(healthLine(h({ lastOkAt: "2026-12-08T09:48:00Z" }), now)).toEqual({ tone: "quiet", text: "reporting, last success 12 min ago" })
    expect(healthLine(h({ lastOkAt: "2026-12-08T09:59:50Z" }), now).text).toBe("reporting, last success now")
  })
  it("is ochre when degraded and blaze when failing, with the reason", () => {
    expect(healthLine(h({ status: "degraded", detail: "last poll failed, retrying" }), now)).toEqual({ tone: "ochre", text: "last poll failed, retrying" })
    expect(healthLine(h({ status: "error", lastError: "401" }), now)).toEqual({ tone: "blaze", text: "401" })
    expect(healthLine(h({ status: "disabled" }), now).tone).toBe("off")
  })
})

describe("countsLine", () => {
  it("names nodes, items and the inbox", () => {
    expect(countsLine(h())).toBe("2 nodes, 4 items")
    expect(countsLine(h({ nodes: 1, items: 1, proposed: 3 }))).toBe("1 node, 1 item, 3 waiting to be added")
  })
})

describe("buildConfig", () => {
  it("converts form values for a new instance and requires fields", () => {
    const v = initialValues(schema)
    expect(v.devices).toBe("3")
    expect(buildConfig(schema, v).errors).toEqual({ url: "address is required" })
    v.url = "http://hub.lan"
    v.allow_networks = "127.0.0.1/32\n10.0.0.0/8"
    v.rules = '{"a": 1}'
    expect(buildConfig(schema, v)).toEqual({
      config: { url: "http://hub.lan", devices: 3, fail: false, allow_networks: ["127.0.0.1/32", "10.0.0.0/8"], rules: { a: 1 } },
      errors: {},
    })
    v.devices = "2.5"
    v.rules = "{"
    expect(buildConfig(schema, v).errors).toEqual({ devices: "a whole number", rules: "not valid JSON" })
  })
  it("sends only changes on an edit, and a secret only when selected again", () => {
    const saved = { url: "http://hub.lan", token: "env:PANOPTICON_INT_A", devices: 3, fail: false }
    const v = initialValues(schema, saved)
    expect(buildConfig(schema, v, { saved, touched: new Set() }).config).toEqual({})
    v.url = "http://other.lan"
    expect(buildConfig(schema, v, { saved, touched: new Set() }).config).toEqual({ url: "http://other.lan" })
    expect(buildConfig(schema, v, { saved, touched: new Set(["token"]) }).config).toEqual({ url: "http://other.lan", token: "env:PANOPTICON_INT_A" })
    v.token = ""
    expect(buildConfig(schema, v, { saved, touched: new Set(["token"]) }).config).toEqual({ url: "http://other.lan", token: null })
  })
})

describe("secretsToReselect", () => {
  it("asks again when the host changes", () => {
    const v = initialValues(schema, { url: "http://hub.lan:8123", token: "env:PANOPTICON_INT_A" })
    const hosts = { token: "hub.lan:8123" }
    expect(secretsToReselect(schema, v, hosts, new Set())).toEqual([])
    v.url = "http://hub.lan:8123/api"
    expect(secretsToReselect(schema, v, hosts, new Set())).toEqual([])
    v.url = "http://evil.example"
    expect(secretsToReselect(schema, v, hosts, new Set())).toEqual(["token"])
    expect(secretsToReselect(schema, v, hosts, new Set(["token"]))).toEqual([])
  })
  it("reads hosts like the server", () => {
    expect(hostOf("HTTP://HA.lan:8123/x")).toBe("ha.lan:8123")
    expect(hostOf("nonsense")).toBe("")
  })
})

describe("fieldErrors", () => {
  it("splits the server's message per field", () => {
    expect(fieldErrors("invalid: config.url: address is required\ninvalid: config.token: env:HOME: no\nsomething else")).toEqual({
      byField: { url: "address is required", token: "env:HOME: no" },
      rest: ["something else"],
    })
  })
})

describe("panel hash", () => {
  it("round-trips", () => {
    for (const p of [{ kind: "none" }, { kind: "new" }, { kind: "new", type: "demo" }, { kind: "edit", id: "ha-1" }] as const) {
      expect(panelFromHash(panelHref(p))).toEqual(p)
    }
    expect(panelFromHash("#/settings/channels/x")).toEqual({ kind: "none" })
  })
})

describe("matchType", () => {
  it("searches name, description and id", () => {
    const t = { id: "homeassistant", name: "Home Assistant", description: "Entities as items" } as never
    expect(matchType(t, "assist")).toBe(true)
    expect(matchType(t, "ENTIT")).toBe(true)
    expect(matchType(t, "proxmox")).toBe(false)
  })
})

const rc = (over: Partial<Receipt> = {}): Receipt => ({
  id: 1, instance: "reporter", at: "2026-12-08T09:00:00Z", sender: "nas", size: 100, preview: "{}", accepted: true, nodes: 1, links: 0, items: 3, waitingCount: 0, ...over,
})

describe("push receipts helpers", () => {
  it("formats sizes", () => {
    expect(sizeText(212)).toBe("212 B")
    expect(sizeText(3500)).toBe("3.4 KB")
    expect(sizeText(20480)).toBe("20 KB")
    expect(sizeText(5 * 1024 * 1024)).toBe("5.0 MB")
  })
  it("says what an accepted push did", () => {
    expect(receiptEffect(rc())).toBe("Applied 1 node, 0 links, 3 items")
    expect(receiptEffect(rc({ complete: true, waitingCount: 2 }))).toBe("Applied 1 node, 0 links, 3 items, full snapshot; 2 in the inbox")
  })
  it("builds the push address", () => {
    expect(pushUrl("https://p.example/", "my id")).toBe("https://p.example/api/integrations/my%20id/push")
  })
  it("indents whole JSON only", () => {
    expect(previewText(rc({ preview: '{"v":1}' }))).toBe('{\n  "v": 1\n}')
    expect(previewText(rc({ preview: '{"v":1', truncated: true }))).toBe('{"v":1')
    expect(previewText(rc({ preview: "nope" }))).toBe("nope")
  })
})

describe("pasteKeyName", () => {
  it("joins the instance id and the field, in file name characters", () => {
    expect(pasteKeyName("ha", "token")).toBe("ha_token")
    expect(pasteKeyName("My Lab/1", "api key")).toBe("My_Lab_1_api_key")
    expect(pasteKeyName("a..b", "t")).toBe("a.b_t")
    expect(pasteKeyName("_x", "t")).toBe("x_t")
    expect(pasteKeyName("a".repeat(200), "t").length).toBe(128)
  })
})

describe("sealed secrets", () => {
  it("chooses where a typed secret goes", async () => {
    const { secretStore } = await import("@/lib/integrations")
    expect(secretStore({ secretsDir: false, sealed: true })).toBe("sealed")
    expect(secretStore({ secretsDir: true, sealed: true })).toBe("sealed")
    expect(secretStore({ secretsDir: true, sealed: false })).toBe("file")
    expect(secretStore({ secretsDir: true })).toBe("file")
    expect(secretStore({ secretsDir: false, sealed: false })).toBeNull()
    expect(secretStore(null)).toBeNull()
  })
  it("names the secret after the instance, or after a token before it is saved", async () => {
    const { sealedSecretName, newToken } = await import("@/lib/integrations")
    expect(sealedSecretName("mqtt", "password", "")).toBe("int.mqtt.password")
    expect(sealedSecretName(undefined, "password", "a1b2c3")).toBe("int.new-a1b2c3.password")
    expect(sealedSecretName("My Broker", "password", "")).toBe("int.my-broker.password")
    expect(newToken(() => 0.5)).toBe("888888")
    expect(newToken()).toMatch(/^[0-9a-f]{6}$/)
    expect(sealedSecretName(undefined, "password", newToken())).toMatch(/^int\.new-[0-9a-f]{6}\.password$/)
  })
  it("calls a password a password", async () => {
    const { secretNoun } = await import("@/lib/integrations")
    expect(secretNoun("password", "sealed")).toBe("password")
    expect(secretNoun("api_token", "sealed")).toBe("secret")
    expect(secretNoun("api_token", "file")).toBe("key")
  })
  it("sends the store only for a sealed secret and reads the reference back", async () => {
    const { storeSecret, secretUrl, refName } = await import("@/lib/integrations")
    const bodies: string[] = []
    const real = globalThis.fetch
    globalThis.fetch = (async (_u: string, init?: RequestInit) => {
      bodies.push(String(init?.body))
      return new Response(JSON.stringify({ ref: "secret:int.mqtt.password" }), { status: 200 })
    }) as typeof fetch
    try {
      expect(await storeSecret("int.mqtt.password", "pw", "sealed")).toEqual({ ok: true, ref: "secret:int.mqtt.password" })
      await storeSecret("k", "pw")
    } finally {
      globalThis.fetch = real
    }
    expect(JSON.parse(bodies[0])).toEqual({ value: "pw", store: "sealed" })
    expect(JSON.parse(bodies[1])).toEqual({ value: "pw" })
    expect(secretUrl("int.mqtt.password", "sealed")).toBe("/api/integration-secrets/int.mqtt.password?store=sealed")
    expect(secretUrl("k", "file")).toBe("/api/integration-secrets/k")
    expect(refName("secret:a.b")).toEqual({ store: "sealed", name: "a.b" })
    expect(refName("file:key")).toEqual({ store: "file", name: "key" })
    expect(refName("env:X")).toBeNull()
  })
})

describe("field groups", () => {
  const fields = [
    { key: "broker", label: "Broker", type: "url" as const },
    { key: "agents", label: "Server-status agents", type: "bool" as const, group: "Server-status agents" },
    { key: "base_topic", label: "Base topic", type: "string" as const, group: "Server-status agents" },
    { key: "shutdown_grace", label: "Shutdown grace", type: "duration" as const, group: "Server-status agents" },
  ]
  it("splits ungrouped fields from a group and takes its switch out of the list", async () => {
    const { fieldGroups } = await import("@/lib/integrations")
    const r = fieldGroups(fields, { agents: true })
    expect(r.plain.map((f) => f.key)).toEqual(["broker"])
    expect(r.groups).toHaveLength(1)
    expect(r.groups[0].gate?.key).toBe("agents")
    expect(r.groups[0].fields.map((f) => f.key)).toEqual(["base_topic", "shutdown_grace"])
    expect(r.groups[0].off).toBe(false)
  })
  it("turns the group off with its switch, and keeps the fields", async () => {
    const { fieldGroups } = await import("@/lib/integrations")
    const r = fieldGroups(fields, { agents: false })
    expect(r.groups[0].off).toBe(true)
    expect(r.groups[0].fields).toHaveLength(2)
  })
  it("draws only the broker widget of the fields that carry a widget", async () => {
    const { formField } = await import("@/lib/integrations")
    expect(formField({ key: "a", label: "A", type: "string" })).toBe(true)
    expect(formField({ key: "b", label: "B", type: "string", widget: "mqtt-broker" })).toBe(true)
    expect(formField({ key: "c", label: "C", type: "list", widget: "ha-entities" })).toBe(false)
  })
})

describe("key map rows", () => {
  it("reads and writes the form text", () => {
    expect(mapRows("")).toEqual([])
    expect(mapText([])).toBe("")
    const rows = [{ key: "fs_usage/*", query: "up" }, { key: "", query: "" }]
    expect(mapRows(mapText(rows))).toEqual(rows)
    expect(mapRows('[{"key":"a"}]')).toEqual([{ key: "a", query: "" }])
  })
  it("leaves anything that is not a list of entries to the JSON box", () => {
    expect(mapRows("{")).toBeNull()
    expect(mapRows('{"key":"a"}')).toBeNull()
    expect(mapRows('[1]')).toBeNull()
    expect(mapRows('[{"key":2}]')).toBeNull()
  })
  it("draws the widget in the form", () => {
    expect(formField({ key: "map", label: "Key map", type: "object", widget: "openobserve-map" } as never)).toBe(true)
    expect(formField({ key: "x", label: "X", type: "object", widget: "other" } as never)).toBe(false)
  })
  it("maps server errors to entries", () => {
    const f = fieldErrors("invalid: config.map[2].query: is required\nconfig.map[0].key: is required\nconfig.map[1]: is not an object\nconfig.map: at least one entry\nconfig.url: bad")
    expect(f.rest).toEqual([])
    expect(f.byField.map).toBe("at least one entry")
    expect(f.byField.url).toBe("bad")
    expect(entryErrors(f.byField, "map")).toEqual({ 2: { query: "is required" }, 0: { key: "is required" }, 1: { entry: "is not an object" } })
    expect(entryProblems(entryErrors(f.byField, "map"))).toBe(3)
    expect(entryProblems({ 0: {}, 1: { query: "is required" } })).toBe(1)
    expect(entryErrors({ "other[1].key": "x" }, "map")).toEqual({})
  })
})
