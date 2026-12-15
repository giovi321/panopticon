import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { ImportNoticeView } from "@/settings-notice"

describe("ImportNoticeView", () => {
  it("shows the notice text when one is pending", () => {
    const html = renderToStaticMarkup(<ImportNoticeView text="The config file is still read. Set PANOPTICON_DATABASE=/data/x.db and restart." />)
    expect(html).toContain("The config file is still read. Set PANOPTICON_DATABASE=/data/x.db and restart.")
    expect(html).toContain('role="status"')
  })
  it("shows nothing when the text is empty or absent", () => {
    expect(renderToStaticMarkup(<ImportNoticeView text="" />)).toBe("")
    expect(renderToStaticMarkup(<ImportNoticeView text="  " />)).toBe("")
    expect(renderToStaticMarkup(<ImportNoticeView />)).toBe("")
  })
})
