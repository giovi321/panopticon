import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { HistorySourcesNotice, HistorySourcesView } from "@/components/history-sources-field"
import { KeyMapEditor } from "@/components/key-map-editor"
import { ReadOnlyProvider } from "@/components/read-only"
import type { HistorySources } from "@/lib/history-sources"

const answer: HistorySources = {
  enabled: true,
  order: ["ha-main"],
  missing: [{ id: "gone", why: "is switched off" }],
  candidates: [{ id: "ha-main", name: "Main house", type: "home_assistant", typeName: "Home Assistant", enabled: true }],
}
const props = { id: "hs", label: "History sources", onChange: () => {} }

describe("HistorySourcesView", () => {
  it("lists entries in order with name, type and id, legacy names and missing reasons", () => {
    const html = renderToStaticMarkup(<HistorySourcesView {...props} raw="ha-main, openobserve, gone, own" answer={answer} />)
    expect(html).toContain("Main house")
    expect(html).toContain("Home Assistant, ha-main")
    expect(html).toContain("Every OpenObserve instance")
    expect(html).toContain("Is switched off")
    expect(html).toContain("Own history")
    expect(html).toContain("Move Main house later")
  })
  it("calls a type name old only when the config file sets it", () => {
    const def = renderToStaticMarkup(<HistorySourcesView {...props} raw="openobserve" answer={answer} />)
    expect(def).toContain("Every OpenObserve instance")
    expect(def).not.toContain("Old name from the config file")
    const file = renderToStaticMarkup(<HistorySourcesView {...props} raw="openobserve" answer={{ ...answer, legacyKeys: [{ key: "history.sources", source: "file" }] }} />)
    expect(file).toContain("Old name from the config file")
  })
  it("has no edit controls for a viewer", () => {
    const html = renderToStaticMarkup(
      <ReadOnlyProvider value>
        <HistorySourcesView {...props} raw="ha-main, own" answer={answer} />
      </ReadOnlyProvider>,
    )
    expect(html).toContain("Main house")
    expect(html).not.toContain("<button")
    expect(html).not.toContain("<input")
  })
})

describe("HistorySourcesNotice", () => {
  it("is empty without a notice or old keys", () => {
    expect(renderToStaticMarkup(<HistorySourcesNotice answer={answer} />)).toBe("")
  })
  it("shows the notice and what to delete", () => {
    const html = renderToStaticMarkup(<HistorySourcesNotice answer={{ ...answer, notice: "Set the key.", legacyKeys: [{ key: "history.openobserve.url", source: "file" }] }} />)
    expect(html).toContain("Set the key.")
    expect(html).toContain("Delete these keys from the config file: history.openobserve.url.")
  })
  it("words the heading for a notice only, keys only and both", () => {
    const key = [{ key: "history.openobserve.url", source: "file" }]
    const noticeOnly = renderToStaticMarkup(<HistorySourcesNotice answer={{ ...answer, notice: "Set the key." }} />)
    expect(noticeOnly).toContain("History sources setup")
    expect(noticeOnly).not.toContain("moved to Integrations")
    const keysOnly = renderToStaticMarkup(<HistorySourcesNotice answer={{ ...answer, legacyKeys: key }} />)
    expect(keysOnly).toContain("History source settings moved to Integrations")
    const both = renderToStaticMarkup(<HistorySourcesNotice answer={{ ...answer, notice: "Set the key.", legacyKeys: key }} />)
    expect(both).toContain("History sources setup")
    expect(both).not.toContain("moved to Integrations")
  })
})

describe("KeyMapEditor", () => {
  const rows = [{ key: "fs_usage/*", query: "up" }, { key: "", query: "" }]
  it("shows entries with per-entry messages under the field", () => {
    const html = renderToStaticMarkup(<KeyMapEditor id="m" rows={rows} onChange={() => {}} errors={{ 1: { query: "is required" } }} />)
    expect(html).toContain('value="fs_usage/*"')
    expect(html).toContain("is required")
    expect(html).toContain('id="m-1-query-err"')
    expect(html).toContain("Add entry")
    expect(html).toContain("Remove entry 2")
  })
  it("is plain text without controls when read only", () => {
    const html = renderToStaticMarkup(<KeyMapEditor id="m" rows={rows} onChange={() => {}} readOnly />)
    expect(html).toContain("fs_usage/*")
    expect(html).not.toContain("<button")
    expect(html).not.toContain("<input")
  })
})
