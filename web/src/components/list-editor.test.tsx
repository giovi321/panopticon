import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { ListEditor, payloadOf, type Row } from "@/components/list-editor"
import { LIST_SPECS, valuesOf } from "@/lib/lists"
import type { ListItem, SchemaKey } from "@/lib/config"

const k: SchemaKey = { path: "ingest.senders", section: "general", label: "Ingest senders", type: "list", class: "hot", secret: false }
const spec = LIST_SPECS["ingest.senders"]
const items: ListItem[] = [
  { id: "host1", source: "env", hidden: false, config: { name: "host1", token_env: "env:PANOPTICON_INT_T1" } },
  { id: "host2", source: "db", hidden: false, config: { name: "host2", token_env: "secret:list:ingest.senders/host2/token_env" }, updatedAt: "2026-12-11T14:02:00Z", updatedBy: "admin" },
  { id: "host3", source: "db", hidden: false, error: "token_env: must be a reference", config: { name: "host3" } },
]
const props = { k, spec, items, section: "general", secretsAvailable: true, secretsReason: "", onSaved: () => {} }

describe("ListEditor", () => {
  it("shows environment rows read only with their source", () => {
    const html = renderToStaticMarkup(<ListEditor {...props} />)
    expect(html).toContain("env: ingest.senders")
    expect(html).toContain("Set in the environment (ingest.senders). Change it there")
  })
  it("shows stored rows as editable, with no file wording", () => {
    const html = renderToStaticMarkup(<ListEditor {...props} items={items.filter((i) => i.source === "db")} />)
    expect(html).toContain(">Remove<")
    expect(html).not.toMatch(/config file|in the file|file:/)
  })
  it("shows stored rows with who stored them and an error when a row is not used", () => {
    const html = renderToStaticMarkup(<ListEditor {...props} />)
    expect(html).toContain("by admin")
    expect(html).toContain("Not used: token_env: must be a reference")
  })
  it("labels every field and keeps the id of a stored row fixed", () => {
    const html = renderToStaticMarkup(<ListEditor {...props} openAll />)
    expect(html).toMatch(/<label for="([^"]+)"[^>]*>Name/)
    expect(html).toMatch(/<input[^>]*\sdisabled=""[^>]*>/)
  })
  it("takes a reference for a secret field and stores a value only as a write-only secret", () => {
    const html = renderToStaticMarkup(<ListEditor {...props} openAll />)
    expect(html).toContain("A reference: secret:NAME")
    expect(html).toContain('type="password"')
    expect(html).not.toMatch(/value="[^"]*sk-/)
  })
  it("says secrets cannot be stored without the key", () => {
    const html = renderToStaticMarkup(<ListEditor {...props} secretsAvailable={false} secretsReason="unset" openAll />)
    expect(html).toContain("Secrets cannot be stored: PANOPTICON_SECRETS_KEY is not set. Set it in the environment, or name a variable here")
  })
  it("keeps the saved notice the page hands it, so it survives the remount after a save", () => {
    expect(renderToStaticMarkup(<ListEditor {...props} />)).not.toContain("Saved.")
    expect(renderToStaticMarkup(<ListEditor {...props} savedNotice />)).toContain("Saved.")
  })
  it("offers to add a row and saves nothing until something changed", () => {
    const html = renderToStaticMarkup(<ListEditor {...props} />)
    expect(html).toContain("Add sender")
    expect(html).toMatch(/<button[^>]*\sdisabled=""[^>]*>Save ingest senders/)
  })
  it("sends unchanged stored rows as they are, hidden and refused ones included", () => {
    const rows = items
      .filter((i) => i.source === "db")
      .map((i, n) => ({ key: `r${n}`, isNew: false, id: i.id, base: i.config ?? {}, values: valuesOf(spec, i.config ?? {}), initial: valuesOf(spec, i.config ?? {}), item: i, open: false }))
    expect(payloadOf(spec, rows)).toEqual([items[1].config, items[2].config])
  })
})

describe("ListEditor removal and hidden rows", () => {
  const row = (item: ListItem, over: Partial<Row> = {}): Row => {
    const base = item.config ?? {}
    const v = valuesOf(spec, base)
    return { key: item.id, isNew: false, id: item.id, base, values: v, initial: v, item, open: false, ...over }
  }
  it("leaves a removed row out of what the save sends, and keeps it until then", () => {
    const rows = [row(items[1]), row(items[2], { removed: true })]
    expect(payloadOf(spec, rows)).toEqual([items[1].config])
    expect(payloadOf(spec, [row(items[1], { removed: false }), row(items[2])])).toEqual([items[1].config, items[2].config])
  })
  it("marks a hidden stored row as hidden by the environment, in ink 2", () => {
    const hid: ListItem[] = [{ id: "host1", source: "db", hidden: true, config: { name: "host1" } }]
    const html = renderToStaticMarkup(<ListEditor {...props} items={hid} />)
    expect(html).toContain("hidden by the environment")
    expect(html).toContain("text-ink-2")
  })
  it("starts with Remove and no removed stamp", () => {
    const html = renderToStaticMarkup(<ListEditor {...props} />)
    expect(html).toContain(">Remove<")
    expect(html).not.toContain("removed, saved with the list")
  })
})

describe("ListEditor secret field name", () => {
  it("names the field in the label and the placeholder", () => {
    const html = renderToStaticMarkup(<ListEditor {...props} openAll />)
    expect(html).toContain('aria-label="New Token value"')
    expect(html).not.toContain("New secret value")
  })
})
