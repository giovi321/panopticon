import { describe, expect, it } from "vitest"
import { RANK, STATE_WORD, type NodeState } from "@/lib/map"
import { RANK as HOST_RANK, STATE_WORD as HOST_WORD } from "@/lib/hosts"

describe("state words", () => {
  it("has an off word for a guest switched off on purpose", () => {
    expect(STATE_WORD.off).toBe("off")
    expect(HOST_WORD.off).toBe("off")
  })

  it("ranks off below every fault and above up", () => {
    const faults: NodeState[] = ["down", "stale", "unknown"]
    for (const f of faults) expect(RANK[f]).toBeLessThan(RANK.off)
    expect(RANK.off).toBeLessThan(RANK.up)
    expect(HOST_RANK.off).toBeLessThan(HOST_RANK.up)
    expect(HOST_RANK.unknown).toBeLessThan(HOST_RANK.off)
  })
})
