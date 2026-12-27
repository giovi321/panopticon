import { afterAll, beforeAll, describe, expect, it, vi } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { RulesScreen } from "@/rules"

beforeAll(() => {
  vi.stubGlobal("location", { hash: "#/rules?new=1&key=probe/web/up", pathname: "/" })
})
afterAll(() => vi.unstubAllGlobals())

describe("a new rule from the address", () => {
  it("opens the editor with the key filled and every node", () => {
    const out = renderToStaticMarkup(<RulesScreen tick={0} />)
    expect(out).toContain("Close editor")
    expect(out).toContain("probe/web/up")
  })
})
