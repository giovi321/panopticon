import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { ConfirmPanel } from "@/components/confirm-panel"

describe("ConfirmPanel", () => {
  const html = renderToStaticMarkup(
    <ConfirmPanel label="Confirm clearing stored values" confirm="Clear" onConfirm={() => {}} onCancel={() => {}}>
      <p>Clear these?</p>
    </ConfirmPanel>,
  )
  it("is a labelled group that names the action", () => {
    expect(html).toContain('role="group" aria-label="Confirm clearing stored values"')
    expect(html).toContain("Clear these?")
  })
  it("puts focus on Cancel, the safe default, and neither button submits", () => {
    expect(html).toMatch(/<button[^>]*autofocus[^>]*>Cancel/)
    expect(html).not.toMatch(/<button[^>]*autofocus[^>]*>Clear</)
    expect(html).not.toContain('type="submit"')
  })
})
