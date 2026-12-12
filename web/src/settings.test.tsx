import { describe, expect, it } from "vitest"
import { holdsConfig } from "@/settings"

describe("Import YAML sections", () => {
  it("applies to the sections that hold configuration only", () => {
    for (const slug of ["general", "data", "probes", "integrations"]) expect(holdsConfig(slug)).toBe(true)
    for (const slug of ["about", "mcp", "mcp-activity", "settings-activity", "dashboard"]) expect(holdsConfig(slug)).toBe(false)
  })
})
