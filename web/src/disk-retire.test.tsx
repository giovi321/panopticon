import { describe, expect, it } from "vitest"
import { renderToStaticMarkup } from "react-dom/server"
import { ReplacesNote, RetireView, RetiredDrives, type RetireViewProps } from "@/disk-retire"
import { FlatDisks } from "@/storage-rows"
import { diskLabel, deviceOf, type Disk } from "@/lib/disks"
import { replacedByText, replacementChoices, replacesText, retireConfirmText, retireDisk, type RetiredDisk } from "@/lib/disk-retire"
import { physicalView, PHYSICAL_COLUMNS, type StorageHost } from "@/lib/storage"

const disk = (id: string, serial: string, name: string, over: Partial<Disk> = {}): Disk => ({
  id,
  host: "host1",
  hostName: "host1",
  hostState: "up",
  name,
  model: "Model A",
  serial,
  rotation: "7200",
  ssd: false,
  score: 90,
  reasons: [],
  failed: null,
  temperature: null,
  powerOnHours: null,
  wearPercent: null,
  spare: null,
  capacityBytes: 4e12,
  selfTest: null,
  scoreItem: `${id}/disk_health_score`,
  ...over,
})

describe("disk labels", () => {
  it("name the serial first and the device in brackets", () => {
    expect(diskLabel("SER0001", "sda")).toBe("SER0001 (sda)")
    expect(diskLabel("SER0001", "sda", true)).toBe("SER0001 (was sda)")
    expect(diskLabel("", "sda")).toBe("sda")
    expect(diskLabel("SER0001", "")).toBe("SER0001")
    expect(deviceOf("Disk sdf")).toBe("sdf")
  })
  it("reach the physical drive rows, with was for a silent drive", () => {
    const host = { node: "host1", name: "host1", kind: "host", stacks: [], disks: [] } as unknown as StorageHost
    const v = physicalView(host, [
      disk("disk-ser0001", "SER0001", "Disk sda", { label: "SER0001 (sda)" }),
      disk("disk-ser0002", "SER0002", "Disk sdb", { silent: true }),
    ])
    const byKey = Object.fromEntries(v.drives.map((d) => [d.component, d]))
    expect(byKey["disk-ser0001"].label).toBe("SER0001 (sda)")
    expect(byKey["disk-ser0002"].label).toBe("SER0002 (was sdb)")
    expect(byKey["disk-ser0002"].gone).toBe(true)
    const col = PHYSICAL_COLUMNS.find((c) => c.id === "driveplain")!
    expect(col.text(byKey["disk-ser0001"])).toBe("SER0001 (sda)")
  })
  it("reach the flat disk list", () => {
    const host = { node: "host1", name: "host1", kind: "host", stacks: [], disks: [disk("disk-ser0001", "SER0001", "Disk sda")] } as unknown as StorageHost
    expect(renderToStaticMarkup(<FlatDisks host={host} />)).toContain("SER0001 (sda)")
  })
})

describe("replacement picker", () => {
  it("lists the host's other disks by serial, model and size", () => {
    const list = [
      disk("disk-ser0001", "SER0001", "Disk sda"),
      disk("disk-ser0002", "SER0002", "Disk sda", { label: "SER0002 (sda)" }),
      disk("disk-ser0009", "SER0009", "Disk sdc", { host: "host2" }),
    ]
    expect(replacementChoices(list, "host1", "disk-ser0001")).toEqual([{ id: "disk-ser0002", text: "SER0002 (sda) · Model A · 4.0 TB" }])
  })
})

describe("link lines", () => {
  it("say what a disk replaced and what replaced a retired one", () => {
    expect(replacesText({ component: "disk-ser0001", serial: "SER0001", device: "sda", retiredAt: "2026-12-20T09:00:00Z" })).toBe("Replaces SER0001 (retired 2026-12-20)")
    expect(replacedByText({ replacedBy: "disk-ser0002", replacedBySerial: "SER0002", replacedByDevice: "sda" })).toBe("Replaced by SER0002 (sda)")
    expect(replacedByText({})).toBe("")
    const html = renderToStaticMarkup(<ReplacesNote replaces={[{ component: "disk-ser0001", serial: "SER0001", device: "sda", retiredAt: "2026-12-20T09:00:00Z" }]} />)
    expect(html).toContain("Replaces SER0001 (retired 2026-12-20)")
  })
})

const view = (over: Partial<RetireViewProps> = {}) => {
  const p: RetireViewProps = {
    label: "SER0001 (sda)",
    component: "disk-ser0001",
    choices: [{ id: "disk-ser0002", text: "SER0002 (sda) · Model A · 4.0 TB" }],
    step: "idle",
    replacedBy: "",
    note: "",
    busy: false,
    message: "",
    silent: true,
    onStart: () => {},
    onPick: () => {},
    onNote: () => {},
    onNext: () => {},
    onConfirm: () => {},
    onCancel: () => {},
    ...over,
  }
  return renderToStaticMarkup(<RetireView {...p} />)
}

describe("Disk removed action", () => {
  it("starts as one button", () => {
    const html = view()
    expect(html).toContain(">Disk removed</button>")
    expect(html).not.toContain("Replaced by")
  })
  it("asks for the replacement and a note", () => {
    const html = view({ step: "form" })
    expect(html).toContain("Replaced by")
    expect(html).toContain("No replacement")
    expect(html).toContain("SER0002 (sda) · Model A · 4.0 TB")
    expect(html).toContain("Note")
  })
  it("confirms with what happens and the disk in the button", () => {
    const html = view({ step: "confirm", replacedBy: "disk-ser0002" })
    expect(html).toContain("Mark SER0001 (sda) removed</button>")
    expect(html).toContain("replaced by SER0002 (sda)")
    expect(html).toContain("open issues resolve with a note")
    expect(html).toContain(">Cancel</button>")
    expect(retireConfirmText("SER0001 (sda)")).not.toContain("replaced by")
  })
  it("warns that a disk still reporting comes straight back", () => {
    expect(retireConfirmText("SER0001 (sda)", undefined, false)).toContain("still reports")
    expect(retireConfirmText("SER0001 (was sda)", undefined, true)).not.toContain("still reports")
    expect(view({ step: "confirm", silent: false })).toContain("still reports")
  })
})

describe("retireDisk", () => {
  it("posts the replacement and the note, leaving empty fields out", async () => {
    const sent: { url: string; method?: string; body?: string }[] = []
    const f = (async (url: string, init?: RequestInit) => {
      sent.push({ url, method: init?.method, body: init?.body as string | undefined })
      return new Response("{}", { status: 200 })
    }) as unknown as typeof fetch
    expect(await retireDisk(f, "host1", "disk-ser0001", "disk-ser0002", " bay 3 ")).toEqual({ ok: true })
    expect(sent[0]).toEqual({ url: "/api/disks/disk-ser0001/retire", method: "POST", body: '{"host":"host1","replacedBy":"disk-ser0002","note":"bay 3"}' })
    await retireDisk(f, "host1", "disk-ser0001", "", "")
    expect(sent[1].body).toBe('{"host":"host1"}')
  })
  it("gives the server's error", async () => {
    const f = (async () => new Response('{"error":"this needs an admin"}', { status: 403 })) as unknown as typeof fetch
    expect(await retireDisk(f, "host1", "disk-ser0001", "", "")).toEqual({ ok: false, message: "this needs an admin" })
  })
})

describe("retired drives", () => {
  const rec: RetiredDisk = {
    id: 1, node: "host1", component: "disk-ser0001", serial: "SER0001", device: "sda", retiredAt: "2026-12-20T09:00:00Z", retiredBy: "alex",
    replacedBy: "disk-ser0002", replacedBySerial: "SER0002", replacedByDevice: "sda", note: "bay 3", label: "SER0001 (was sda)",
  }
  it("lists a retired drive with was, the date, who and the replacement", () => {
    const html = renderToStaticMarkup(<RetiredDrives list={[rec]} />)
    expect(html).toContain("1 retired drive")
    expect(html).toContain("SER0001 (was sda)")
    expect(html).toContain("retired 2026-12-20 by alex")
    expect(html).toContain("Replaced by SER0002 (sda)")
    expect(html).toContain("bay 3")
  })
  it("leaves out a drive that came back, and shows nothing without any", () => {
    expect(renderToStaticMarkup(<RetiredDrives list={[{ ...rec, returnedAt: "2026-12-21T09:00:00Z" }]} />)).toBe("")
    expect(renderToStaticMarkup(<RetiredDrives list={[]} />)).toBe("")
  })
})
