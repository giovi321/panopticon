import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { ImportResult } from "@/settings-import"
import { skipReason } from "@/lib/config"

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
