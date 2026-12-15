import { describe, expect, it } from "vitest"
import type { ListItem } from "@/lib/config"
import {
  checkForm,
  defaultEvents,
  editable,
  eventChips,
  eventsLine,
  fieldOfForm,
  formOf,
  isDirty,
  newForm,
  originOf,
  othersOf,
  problemOf,
  refState,
  rowOf,
  secretName,
  toggleEvent,
  withRow,
  withType,
  withoutRow,
  type ChannelForm,
} from "./channel-editor"

const CATALOG = [
  { name: "all", label: "Every event" },
  { name: "raised", label: "Raised" },
  { name: "worse", label: "Got worse" },
  { name: "recovered", label: "Recovered" },
]

const tgRow = {
  id: "tg",
  type: "telegram",
  enabled: true,
  events: ["raised"],
  settings: { chat_id: "-100123", message_thread_id: 7, token_env: "secret:list:channels/tg/settings.token_env", extra: "kept" },
}

const db = (id: string, config: Record<string, unknown>, more: Partial<ListItem> = {}): ListItem => ({ id, source: "db", hidden: false, config, ...more })
const file = (id: string, config: Record<string, unknown> = {}): ListItem => ({ id, source: "file", hidden: false, config })

describe("row and form", () => {
  it("reads a telegram row into its form and back without losing unknown settings", () => {
    const f = formOf(tgRow)
    expect(f).toEqual({
      id: "tg",
      type: "telegram",
      enabled: true,
      events: ["raised"],
      settings: { chat_id: "-100123", token_env: "secret:list:channels/tg/settings.token_env", message_thread_id: "7", api_url: "" },
    })
    expect(rowOf(tgRow, f)).toEqual(tgRow)
  })
  it("writes the thread id as a number and leaves an emptied setting out", () => {
    const f = formOf(tgRow)
    const row = rowOf(tgRow, { ...f, settings: { ...f.settings, message_thread_id: "42", api_url: "" } })
    expect((row.settings as Record<string, unknown>).message_thread_id).toBe(42)
    expect(row.settings).not.toHaveProperty("api_url")
    const none = rowOf(tgRow, { ...f, settings: { ...f.settings, message_thread_id: "" } })
    expect(none.settings).not.toHaveProperty("message_thread_id")
  })
  it("reads every type", () => {
    expect(formOf({ id: "hook", type: "webhook", settings: { url: "https://example.net/h", secret_env: "env:PANOPTICON_INT_HOOK" } }).settings).toEqual({ url: "https://example.net/h", secret_env: "env:PANOPTICON_INT_HOOK" })
    expect(formOf({ id: "m", type: "mqtt", settings: { broker: "b2" } }).settings).toEqual({ broker: "b2", prefix: "" })
    expect(formOf({ id: "v", type: "vault" }).settings).toEqual({})
    const v = formOf({ id: "v", type: "vault", enabled: false })
    expect(rowOf({ id: "v", type: "vault", enabled: false }, v)).toEqual({ id: "v", type: "vault", enabled: false })
  })
  it("shows a row without events as the type's defaults and keeps it without events", () => {
    const row = { id: "tg", type: "telegram", settings: { chat_id: "1" } }
    const f = formOf(row)
    expect(f.events).toEqual(["raised", "worse"])
    expect(f.enabled).toBe(true)
    expect(rowOf(row, f)).not.toHaveProperty("events")
    expect(rowOf(row, { ...f, events: ["all"] }).events).toEqual(["all"])
    expect(formOf({ id: "m", type: "mqtt" }).events).toEqual(["all"])
  })
  it("starts a new channel with the type's defaults and follows a type change", () => {
    const f = newForm()
    expect(f.events).toEqual(defaultEvents("telegram"))
    const w = withType(f, "webhook")
    expect(w.events).toEqual(["all"])
    expect(w.settings).toEqual({ url: "", secret_env: "" })
    const picked = withType({ ...f, events: ["recovered"] }, "mqtt")
    expect(picked.events).toEqual(["recovered"])
  })
  it("drops the settings of another type from a row", () => {
    const f: ChannelForm = { ...withType(newForm(), "mqtt"), id: "m" }
    expect(rowOf({ settings: { chat_id: "1", custom: true } }, f).settings).toEqual({ custom: true })
  })
  it("tells a changed form from the saved row", () => {
    expect(isDirty(tgRow, formOf(tgRow))).toBe(false)
    expect(isDirty(tgRow, { ...formOf(tgRow), enabled: false })).toBe(true)
  })
})

describe("checks", () => {
  const ctx = { isNew: true, others: [{ id: "taken", type: "webhook" }], catalog: CATALOG.map((c) => c.name) }
  const tg = (over: Partial<ChannelForm> = {}, s: Record<string, string> = {}): ChannelForm => ({
    ...newForm("telegram"),
    id: "tg",
    ...over,
    settings: { chat_id: "-1", token_env: "secret:" + secretName("tg", "token_env"), message_thread_id: "", api_url: "", ...s },
  })
  it("accepts a complete telegram channel", () => {
    expect(checkForm(tg(), ctx)).toEqual({})
  })
  it("checks the id of a new channel only", () => {
    expect(checkForm(tg({ id: "" }), ctx).id).toBe("is required")
    expect(checkForm(tg({ id: "Bad Id" }), ctx).id).toMatch(/lowercase/)
    expect(checkForm(tg({ id: "taken" }), ctx).id).toMatch(/taken/)
    expect(checkForm(tg({ id: "Bad Id" }), { ...ctx, isNew: false }).id).toBeUndefined()
  })
  it("needs the chat and the token while on, nothing while off", () => {
    const e = checkForm(tg({}, { chat_id: "", token_env: "" }), ctx)
    expect(e["settings.chat_id"]).toMatch(/required/)
    expect(e["settings.token_env"]).toMatch(/required/)
    expect(checkForm(tg({ enabled: false }, { chat_id: "", token_env: "" }), ctx)).toEqual({})
  })
  it("wants a whole number topic and an http address", () => {
    const e = checkForm(tg({}, { message_thread_id: "1.5", api_url: "ftp://x" }), ctx)
    expect(e["settings.message_thread_id"]).toBe("must be a whole number")
    expect(e["settings.api_url"]).toMatch(/http/)
  })
  it("checks a webhook", () => {
    const f: ChannelForm = { ...withType(newForm(), "webhook"), id: "hook", settings: { url: "example.net", secret_env: "env:PANOPTICON_INT_HOOK" } }
    expect(checkForm(f, ctx)).toEqual({ "settings.url": "must be an http or https address" })
    expect(checkForm({ ...f, settings: { url: "https://example.net/h", secret_env: "env:HOME" } }, ctx)["settings.secret_env"]).toMatch(/reference/)
    expect(checkForm({ ...f, settings: { url: "https://example.net/h", secret_env: "file:hook-secret" } }, ctx)).toEqual({})
  })
  it("checks an mqtt prefix and the one vault channel", () => {
    const m: ChannelForm = { ...withType(newForm(), "mqtt"), id: "m", settings: { broker: "", prefix: "home/#" } }
    expect(checkForm(m, ctx)["settings.prefix"]).toMatch(/wildcards/)
    expect(checkForm({ ...m, settings: { broker: "", prefix: "" } }, ctx)).toEqual({})
    const v: ChannelForm = { ...withType(newForm(), "vault"), id: "v2" }
    expect(checkForm(v, { ...ctx, others: [{ id: "v", type: "vault" }] }).type).toMatch(/only one vault/)
    expect(checkForm(v, ctx)).toEqual({})
  })
  it("names an unknown event by its place", () => {
    expect(checkForm(tg({ events: ["raised", "exploded"] }), ctx)).toEqual({ "events[1]": "exploded is not an event Panopticon sends" })
    expect(checkForm(tg({ events: ["exploded"] }), { ...ctx, catalog: null })).toEqual({})
  })
})

describe("secret references", () => {
  it("never holds a value, only a reference", () => {
    expect(secretName("tg", "token_env")).toBe("list:channels/tg/settings.token_env")
    expect(refState("secret:list:channels/tg/settings.token_env", "tg", "token_env")).toEqual({ kind: "stored" })
    expect(refState("secret:list:channels/old/settings.token_env", "tg", "token_env")).toEqual({ kind: "stale" })
    expect(refState("env:PANOPTICON_INT_TG", "tg", "token_env")).toEqual({ kind: "env", name: "PANOPTICON_INT_TG" })
    expect(refState("env:TELEGRAM_TOKEN", "tg", "token_env")).toEqual({ kind: "invalid" })
    expect(refState("file:tg-token", "tg", "token_env")).toEqual({ kind: "file", name: "tg-token" })
    expect(refState("file:../etc", "tg", "token_env")).toEqual({ kind: "invalid" })
    expect(refState("123456:ABC-token", "tg", "token_env")).toEqual({ kind: "invalid" })
    expect(refState("(withheld)", "tg", "token_env")).toEqual({ kind: "withheld" })
    expect(refState("", "tg", "token_env")).toEqual({ kind: "none" })
  })
  it("refuses a pasted token and a secret stored for another id", () => {
    const f: ChannelForm = { ...newForm(), id: "tg", settings: { chat_id: "1", token_env: "123456:ABC-token", message_thread_id: "", api_url: "" } }
    expect(checkForm(f, { isNew: true, others: [] })["settings.token_env"]).toMatch(/reference/)
    const moved = { ...f, id: "tg2", settings: { ...f.settings, token_env: "secret:" + secretName("tg", "token_env") } }
    expect(checkForm(moved, { isNew: true, others: [] })["settings.token_env"]).toMatch(/another channel id/)
  })
  it("puts only the reference in the row", () => {
    const f: ChannelForm = { ...newForm(), id: "tg", settings: { chat_id: "1", token_env: "env:PANOPTICON_INT_TG", message_thread_id: "", api_url: "" } }
    expect(JSON.stringify(rowOf({}, f))).toContain('"token_env":"env:PANOPTICON_INT_TG"')
  })
})

describe("a refused save", () => {
  it("uses the item and field of the body", () => {
    expect(problemOf({ error: "channels[a]: settings.token_env: is required: name the secret", item: "a", field: "settings.token_env" })).toEqual({
      item: "a",
      field: "settings.token_env",
      message: "is required: name the secret",
    })
    expect(problemOf({ error: 'channels[a]: events[1]: unknown event "exploded"', item: "a", field: "events[1]" }).message).toBe('unknown event "exploded"')
  })
  it("reads the row and a settings path out of the message when the body has none", () => {
    expect(problemOf({ error: "channel tg: telegram needs settings.chat_id and settings.token_env" })).toEqual({
      item: "tg",
      field: "settings.chat_id",
      message: "telegram needs settings.chat_id and settings.token_env",
    })
    expect(problemOf({ error: 'channels: "tg" appears twice' })).toEqual({ message: 'channels: "tg" appears twice' })
  })
  it("puts the error under the field the form has", () => {
    const f = formOf(tgRow)
    expect(fieldOfForm("events[1]", f)).toBe("events")
    expect(fieldOfForm("settings.chat_id", f)).toBe("settings.chat_id")
    expect(fieldOfForm("settings.token", f)).toBe("settings.token_env")
    expect(fieldOfForm("settings.url", f)).toBeNull()
    expect(fieldOfForm(undefined, f)).toBeNull()
  })
})

describe("event chips", () => {
  it("puts all first and shows the rest as included while all is picked", () => {
    const c = eventChips(CATALOG, ["all"])
    expect(c.map((x) => x.name)).toEqual(["all", "raised", "worse", "recovered"])
    expect(c[0]).toMatchObject({ on: true, implied: false })
    expect(c[1]).toMatchObject({ on: false, implied: true })
  })
  it("keeps an event the catalog does not know, so it can be removed", () => {
    expect(eventChips(CATALOG.slice(1), ["old"]).map((x) => x.name)).toEqual(["all", "raised", "worse", "recovered", "old"])
  })
  it("toggles events", () => {
    expect(toggleEvent(["raised"], "worse", CATALOG)).toEqual(["raised", "worse"])
    expect(toggleEvent(["raised", "worse"], "raised", CATALOG)).toEqual(["worse"])
    expect(toggleEvent(["raised"], "all", CATALOG)).toEqual(["all"])
    expect(toggleEvent(["all"], "all", CATALOG)).toEqual([])
    expect(toggleEvent(["all"], "worse", CATALOG)).toEqual(["raised", "recovered"])
  })
  it("says what an empty pick means", () => {
    expect(eventsLine("telegram", [])).toMatch(/raised and worse/)
    expect(eventsLine("mqtt", [])).toMatch(/every event/)
    expect(eventsLine("mqtt", ["all"])).toBeNull()
  })
})

describe("who may change a channel", () => {
  it("reads the origin from the config doc first, then the channel's source", () => {
    expect(originOf("a", undefined, [db("a", {})])).toBe("db")
    expect(originOf("a", "db", [file("a")])).toBe("file")
    expect(originOf("a", undefined, [file("a"), db("a", {}, { hidden: true })])).toBe("hidden")
    expect(originOf("a", "file", [])).toBe("file")
    expect(originOf("a", "db", null)).toBe("unknown")
    expect(originOf("a", undefined, null)).toBe("unknown")
  })
  it("gives edit controls to a writer on a saved channel only", () => {
    expect(editable("db", true)).toBe(true)
    expect(editable("db", false)).toBe(false)
    expect(editable("file", true)).toBe(false)
    expect(editable("hidden", true)).toBe(false)
    expect(editable("unknown", true)).toBe(false)
  })
})

describe("the saved rows", () => {
  const items = [file("f"), db("a", { id: "a", type: "vault" }), db("b", { id: "b", type: "mqtt" })]
  it("replaces, adds and removes one row and sends every other saved row as stored", () => {
    expect(withRow(items, "a", { id: "a", type: "vault", enabled: false })).toEqual([{ id: "a", type: "vault", enabled: false }, { id: "b", type: "mqtt" }])
    expect(withRow(items, null, { id: "c" })).toEqual([{ id: "a", type: "vault" }, { id: "b", type: "mqtt" }, { id: "c" }])
    expect(withoutRow(items, "a")).toEqual([{ id: "b", type: "mqtt" }])
  })
  it("lists the other channels for the checks", () => {
    expect(othersOf(items, [{ id: "f", type: "telegram" }], "a")).toEqual([
      { id: "f", type: "telegram" },
      { id: "b", type: "mqtt" },
    ])
  })
})
