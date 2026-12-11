import { describe, expect, it } from "vitest"
import { bytes, commitURL, isFullSHA, uptime, versionLabel, when } from "@/lib/about"

describe("about formatting", () => {
  it("links only a full commit", () => {
    const sha = "0123456789abcdef0123456789abcdef01234567"
    expect(isFullSHA(sha)).toBe(true)
    expect(commitURL(sha)).toBe(`https://github.com/giovi321/panopticon/commit/${sha}`)
    expect(commitURL("unknown")).toBeNull()
    expect(commitURL("a8b6664")).toBeNull()
  })

  it("sizes in binary units", () => {
    expect(bytes(512)).toBe("512 B")
    expect(bytes(2048)).toBe("2.0 KiB")
    expect(bytes(50_541_363)).toBe("48.2 MiB")
  })

  it("reads uptime as trail time", () => {
    expect(uptime(30.4)).toBe("30 s")
    expect(uptime(5400)).toBe("1 h 30 min")
    expect(uptime(4 * 86400)).toBe("4 d")
  })

  it("leaves an unknown time out", () => {
    expect(when("unknown")).toBeNull()
    expect(when(undefined)).toBeNull()
    expect(when("2026-12-08T10:00:00Z")).toContain("2026")
  })
})

describe("versionLabel", () => {
  it("shows a release as it is", () => expect(versionLabel("v0.1.0")).toBe("v0.1.0"))
  it("shows a build after a release with the commits since it and the commit", () =>
    expect(versionLabel("v0.1.0-3-g1a2b3c4d")).toBe("v0.1.0+3 · sha-1a2b3c4"))
  it("leaves other versions alone", () => {
    expect(versionLabel("sha-4e3a13d")).toBe("sha-4e3a13d")
    expect(versionLabel("dev")).toBe("dev")
  })
})
