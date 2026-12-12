import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { ImportResult } from "@/settings-import"
import { sectionTitles, skipReason, titleOf } from "@/lib/config"

describe("import result", () => {
  it("gives the reason per skipped key", () => {
    const html = renderToStaticMarkup(
      <ImportResult
        plan={{
          added: ["storage.retention.notices_days"],
          changed: [],
          unchanged: [],
          skipped: ["storage.snapshot.at", "listen", "triage.claudeapi.api_key_env", "stale_after"],
          skippedWhy: { "storage.snapshot.at": "file", listen: "bootstrap", "triage.claudeapi.api_key_env": "config-file setting: name the variable in panopticon.yaml", stale_after: "env" },
          restartPending: [],
          dryRun: true,
        }}
      />,
    )
    expect(html).toContain("storage.snapshot.at")
    expect(html).toContain("Set in the config file")
    expect(html).toContain("Bootstrap setting")
    expect(html).toContain("config-file setting: name the variable in panopticon.yaml")
    expect(html).toContain("Set in the environment")
  })
  it("words the reasons", () => {
    expect(skipReason("file")).toBe("Set in the config file")
    expect(skipReason("env")).toBe("Set in the environment")
    expect(skipReason("bootstrap")).toBe("Bootstrap setting: set in the config file or the environment")
    expect(skipReason("other words")).toBe("other words")
    expect(skipReason(undefined)).toBe("Not imported")
  })
})

describe("import sections", () => {
  const map = sectionTitles([
    { path: "stale_after", section: "general", label: "x", type: "duration", class: "restart", secret: false },
    { path: "storage.retention.notices_days", section: "data", label: "x", type: "int", class: "hot", secret: false },
    { path: "channels", section: "channels", label: "x", type: "list", class: "hot", secret: false },
  ])
  it("names the page of each key and of a list item", () => {
    expect(titleOf(map, "stale_after")).toBe("General")
    expect(titleOf(map, "channels[tg]")).toBe("Channels")
    expect(titleOf(map, "storage.retention.notices_days")).toBe("Data and retention")
  })
  it("shows the page next to each key", () => {
    const html = renderToStaticMarkup(
      <ImportResult plan={{ dryRun: true, added: ["storage.retention.notices_days"], changed: ["stale_after"], unchanged: [], skipped: [], restartPending: [] }} sections={map} />,
    )
    expect(html).toContain("(Data and retention)")
    expect(html).toContain("(General)")
  })
})
