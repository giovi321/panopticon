import { describe, expect, it, vi } from "vitest"
import { focusBack, syncModal } from "@/components/ui/dialog"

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

const stub = (open: boolean, focusable: { focus: () => void } | null) => {
  const d = { open, showModal: vi.fn(() => void (d.open = true)), close: vi.fn(() => void (d.open = false)), querySelector: vi.fn(() => focusable) }
  return d
}

describe("syncModal", () => {
  it("opens the dialog, then focuses the control marked data-autofocus", () => {
    const focus = vi.fn()
    const d = stub(false, { focus })
    syncModal(d, true)
    expect(d.showModal).toHaveBeenCalledOnce()
    expect(d.querySelector).toHaveBeenCalledWith("[data-autofocus]")
    expect(focus).toHaveBeenCalledOnce()
    expect(d.showModal.mock.invocationCallOrder[0]).toBeLessThan(focus.mock.invocationCallOrder[0])
  })
  it("leaves the browser's focus alone when nothing is marked", () => {
    const d = stub(false, null)
    expect(() => syncModal(d, true)).not.toThrow()
    expect(d.showModal).toHaveBeenCalledOnce()
  })
  it("does not open an open dialog again, and closes it when open ends", () => {
    const focus = vi.fn()
    const d = stub(true, { focus })
    syncModal(d, true)
    expect(d.showModal).not.toHaveBeenCalled()
    expect(focus).not.toHaveBeenCalled()
    syncModal(d, false)
    expect(d.close).toHaveBeenCalledOnce()
  })
})
