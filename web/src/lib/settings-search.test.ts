import { describe, expect, it } from "vitest"
import { searchSettings } from "@/lib/settings-search"
import type { SchemaKey } from "@/lib/config"

const key = (path: string, section: string, label: string): SchemaKey => ({ path, section, label, type: "string", class: "hot", secret: false })

const sections = [
  { slug: "general", label: "General" },
  { slug: "channels", label: "Channels", keywords: "telegram webhook" },
  { slug: "integrations", label: "Integrations" },
]
const keys = [key("general.public_url", "general", "Public address"), key("network.allow", "network", "Allowed hosts"), key("general.broker", "general", "MQTT broker")]

describe("searchSettings", () => {
  it("lists every section, without hits, for an empty query", () => {
    expect(searchSettings("  ", sections, keys).map((h) => [h.slug, h.keys.length])).toEqual([
      ["general", 0],
      ["channels", 0],
      ["integrations", 0],
    ])
  })
  it("finds a section by its label or its keywords", () => {
    expect(searchSettings("TELEGRAM", sections, keys).map((h) => h.slug)).toEqual(["channels"])
    expect(searchSettings("gen", sections, keys).map((h) => h.slug)).toEqual(["general"])
  })
  it("finds settings by label or path, every word required", () => {
    const h = searchSettings("public address", sections, keys)
    expect(h.map((x) => [x.slug, x.keys.map((k) => k.path)])).toEqual([["general", ["general.public_url"]]])
    expect(searchSettings("public broker", sections, keys)).toEqual([])
  })
  it("puts network settings on the Integrations page", () => {
    expect(searchSettings("allow", sections, keys).map((h) => h.slug)).toEqual(["integrations"])
  })
})
