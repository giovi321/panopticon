import { useEffect, useState } from "react"
import { Check, Copy } from "lucide-react"
import { Button } from "@/components/ui/button"

// copyText puts text on the clipboard; over plain HTTP, where the Clipboard
// API is missing, it falls back to a hidden text area.
export async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    // fall through to the text area
  }
  const ta = document.createElement("textarea")
  ta.value = text
  ta.setAttribute("readonly", "")
  ta.style.position = "fixed"
  ta.style.opacity = "0"
  document.body.appendChild(ta)
  ta.select()
  let ok = false
  try {
    ok = document.execCommand("copy")
  } catch {
    ok = false
  }
  ta.remove()
  return ok
}

// CopyButton copies text and says so for two seconds.
export function CopyButton({ text, label = "Copy" }: { text: string; label?: string }) {
  const [done, setDone] = useState<"copied" | "failed" | null>(null)
  useEffect(() => {
    if (!done) return
    const id = window.setTimeout(() => setDone(null), 2000)
    return () => window.clearTimeout(id)
  }, [done])
  return (
    <Button
      type="button"
      variant="outline"
      size="sm"
      onClick={async () => setDone((await copyText(text)) ? "copied" : "failed")}
    >
      {done === "copied" ? <Check aria-hidden /> : <Copy aria-hidden />}
      <span aria-live="polite">{done === "copied" ? "Copied" : done === "failed" ? "Copy failed" : label}</span>
    </Button>
  )
}
