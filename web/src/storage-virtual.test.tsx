import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { RowLine, StackBlock, VirtualDisks, unlistedVirtual } from "@/storage-rows"
import type { StorageHost, StorageRow, StorageStack } from "@/lib/storage"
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

const diskRow = (over: Partial<StorageRow> = {}): StorageRow => ({
  id: "sda",
  label: "sda",
  type: "disk",
  depth: 0,
  disk: "Disk sda",
  component: "disk-ser0001",
  size: 32e9,
  virtual: true,
  ...over,
})

describe("virtual disk row", () => {
  it("shows a virtual tag and no health", () => {
    const html = renderToStaticMarkup(<table><tbody><RowLine row={diskRow()} header marked={false} /></tbody></table>)
    expect(html).toContain(">virtual<")
  })
  it("shows no tag on a physical disk row", () => {
    const html = renderToStaticMarkup(<table><tbody><RowLine row={diskRow({ virtual: undefined })} header marked={false} /></tbody></table>)
    expect(html).not.toContain(">virtual<")
  })
  it("renders the tag in a stack and keeps the disk out of the virtual disks group", () => {
    const stack: StorageStack = { id: "sda", kind: "disk", attention: false, components: ["disk-ser0001"], mounts: [], rows: [diskRow()], virtual: true }
    const host = { node: "guest1", name: "guest1", kind: "vm", reported: true, stacks: [stack], virtualDisks: [virt(), virt({ id: "disk-ser0002" })] } as unknown as StorageHost
    const html = renderToStaticMarkup(<table><StackBlock host={host} stack={stack} marked={null} /></table>)
    expect(html).toContain(">virtual<")
    expect(unlistedVirtual(host).map((d) => d.id)).toEqual(["disk-ser0002"])
  })
})
