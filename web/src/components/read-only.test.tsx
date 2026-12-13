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

describe("read-only text", () => {
  const html = renderToStaticMarkup(
    <ReadOnlyProvider value>
      <Input id="p" value="TrueNAS" onChange={() => {}} />
      <Input id="q" type="datetime-local" value="2026-12-13T09:30" onChange={() => {}} />
      <Input id="r" type="password" value="hunter2hunter2" onChange={() => {}} />
    </ReadOnlyProvider>,
  )
  it("keeps a capital T in plain text and spaces only a date-time", () => {
    expect(html).toContain(">TrueNAS<")
    expect(html).toContain(">2026-12-13 09:30<")
  })
  it("masks a password and never prints it", () => {
    expect(html).not.toContain("hunter2")
    expect(html).toContain("\u2022\u2022")
  })
})
