import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { Input, Select } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { ReadOnlyNote, ReadOnlyProvider } from "@/components/read-only"

const form = (ro: boolean) =>
  renderToStaticMarkup(
    <ReadOnlyProvider value={ro}>
      <Input id="a" value="[VALUE] > 90" onChange={() => {}} placeholder="[VALUE] > 90" />
      <Input id="b" value="" onChange={() => {}} placeholder="[VALUE] > 95" />
      <Select id="c" value="warn" onChange={() => {}}>
        <option value="info">Info</option>
        <option value="warn">Warning</option>
      </Select>
      <Switch checked onCheckedChange={() => {}} />
      <ReadOnlyNote />
    </ReadOnlyProvider>,
  )

describe("read-only fields", () => {
  it("shows values as text, 'not set' for empty fields, and no controls", () => {
    const html = form(true)
    expect(html).not.toContain("<input")
    expect(html).not.toContain("<select")
    expect(html).not.toContain("<button")
    expect(html).not.toContain("placeholder")
    expect(html).not.toContain(`disabled=""`)
    expect(html).toContain("[VALUE] &gt; 90")
    expect(html).toMatch(/text-ink-3[^>]*>not set</)
    expect(html).toContain(">Warning<")
    expect(html).toContain(">on<")
    expect(html).toContain("Read only: your account is a viewer")
  })
  it("leaves the controls alone for an administrator", () => {
    const html = form(false)
    expect(html).toContain("<input")
    expect(html).toContain("<select")
    expect(html).toContain('role="switch"')
    expect(html).not.toContain("not set")
  })
})
