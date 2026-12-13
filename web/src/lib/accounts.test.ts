import { describe, expect, it } from "vitest"
import { dayTime, deleteLabel, lockedLine, menuActions, sessionLine, stateWord, sourceWord, withHead, type AccountUser, type AuthEvent } from "@/lib/accounts"

const alex: AccountUser = { id: "7", username: "alex", source: "local", role: "viewer", disabled: false, mustChangePassword: false, locked: false, readOnly: false, hasPassword: true }
const env: AccountUser = { id: "env:ops", username: "ops", source: "environment", role: "admin", disabled: false, mustChangePassword: false, locked: false, readOnly: true, hasPassword: false }
const at = (h: number, m: number) => new Date(2026, 11, 13, h, m).toISOString()

describe("account rows", () => {
  it("names the lock with its end time", () => {
    expect(lockedLine({ ...alex, locked: true, lockedUntil: at(14, 20) })).toBe("Locked until 14:20")
    expect(lockedLine({ ...alex, locked: true, lockedUntil: at(9, 5) })).toBe("Locked until 09:05")
    expect(lockedLine(alex)).toBeNull()
  })
  it("states disabled before locked, and nothing for an active account", () => {
    expect(stateWord({ ...alex, disabled: true, locked: true, lockedUntil: at(14, 20) })).toEqual({ text: "Disabled", tone: "disabled" })
    expect(stateWord({ ...alex, locked: true, lockedUntil: at(14, 20) })).toEqual({ text: "Locked until 14:20", tone: "locked" })
    expect(stateWord(alex)).toEqual({ text: "Active", tone: "active" })
  })
  it("words the source", () => {
    expect(sourceWord("local")).toBe("Local")
    expect(sourceWord("oidc")).toBe("OIDC")
    expect(sourceWord("environment")).toBe("Environment")
  })
  it("gives an environment user no menu", () => {
    expect(menuActions(env)).toEqual([])
  })
  it("offers the actions that apply to a database user", () => {
    expect(menuActions(alex)).toEqual(["reset", "make-admin", "disable", "revoke", "delete"])
    expect(menuActions({ ...alex, role: "admin" })).toContain("make-viewer")
    expect(menuActions({ ...alex, disabled: true })).toContain("enable")
    expect(menuActions({ ...alex, locked: true, lockedUntil: at(14, 20) })).toContain("unlock")
    expect(menuActions({ ...alex, source: "oidc", hasPassword: false })).not.toContain("reset")
  })
  it("puts the username in the delete button", () => {
    expect(deleteLabel(alex)).toBe("Delete alex")
  })
})

describe("dayTime", () => {
  const now = new Date(2026, 11, 13, 18, 0)
  it("is the clock today and the day with a comma otherwise", () => {
    expect(dayTime(at(8, 12), now)).toBe("08:12")
    expect(dayTime(new Date(2026, 11, 6, 21, 4).toISOString(), now)).toBe("6 Dec, 21:04")
  })
})

describe("sessionLine", () => {
  it("says the browser and the address, when known", () => {
    expect(sessionLine({ id: "a", method: "local", current: false, createdAt: "", lastSeenAt: "", expiresAt: "", remote: "192.0.2.4", userAgent: "Firefox on Linux" })).toBe("Firefox on Linux from 192.0.2.4")
    expect(sessionLine({ id: "a", method: "local", current: false, createdAt: "", lastSeenAt: "", expiresAt: "" })).toBe("Unknown browser")
  })
})

describe("withHead", () => {
  const e = (id: number): AuthEvent => ({ id, at: "", event: "sign_in", outcome: "ok" })
  it("keeps the older pages that are open when the first page is refreshed", () => {
    const open = [e(9), e(8), e(7), e(6), e(5)]
    expect(withHead(open, [e(10), e(9), e(8)]).map((x) => x.id)).toEqual([10, 9, 8, 7, 6, 5])
  })
  it("leaves the list as it is for an empty page", () => {
    expect(withHead([e(2)], [])).toEqual([e(2)])
  })
})
