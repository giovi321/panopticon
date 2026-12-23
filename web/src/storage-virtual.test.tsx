import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { VirtualDisks } from "@/storage-rows"
import { physicalDisks, virtualDisks, type AnyDisk, type VirtualDisk } from "@/lib/disks"

const virt = (over: Partial<VirtualDisk> = {}): VirtualDisk => ({
  id: "disk-ser0001",
  host: "guest1",
  hostName: "guest1",
  hostState: "up",
  name: "Disk sda",
  model: "QEMU HARDDISK",
  serial: "SER0001",
  ssd: true,
  capacityBytes: 32e9,
  virtual: true,
  ...over,
})

describe("virtual disks group", () => {
  it("lists the disk with its model and size, without score, temperature or test columns", () => {
    const html = renderToStaticMarkup(<VirtualDisks disks={[virt({ holds: "/srv/data" })]} />)
    expect(html).toContain("Virtual disks")
    expect(html).toContain("SER0001 (sda)")
    expect(html).toContain("QEMU HARDDISK")
    expect(html).toContain("/srv/data")
    expect(html).not.toMatch(/Health|Temp|SMART|score/i)
  })
  it("renders nothing without virtual disks", () => {
    expect(renderToStaticMarkup(<VirtualDisks disks={[]} />)).toBe("")
  })
  it("splits a /api/disks answer into physical and virtual", () => {
    const list = [virt(), { id: "disk-a", host: "guest1", virtual: undefined } as unknown as AnyDisk]
    expect(virtualDisks(list).map((d) => d.id)).toEqual(["disk-ser0001"])
    expect(physicalDisks(list).map((d) => d.id)).toEqual(["disk-a"])
  })
})
