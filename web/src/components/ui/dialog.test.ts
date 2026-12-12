import { describe, expect, it, vi } from "vitest"
import { focusBack } from "@/components/ui/dialog"

describe("focusBack", () => {
  it("focuses the element that had focus before the dialog, when it is still on the page", () => {
    const focus = vi.fn()
    focusBack({ isConnected: true, focus })
    expect(focus).toHaveBeenCalledTimes(1)
  })
  it("does nothing for an element that left the page, or no element", () => {
    const focus = vi.fn()
    focusBack({ isConnected: false, focus })
    focusBack(null)
    expect(focus).not.toHaveBeenCalled()
  })
})
