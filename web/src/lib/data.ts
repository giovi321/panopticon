import { useCallback, useEffect, useRef, useState } from "react"
import { LiveMonitor, type Freshness } from "@/lib/freshness"

// liveMonitor is the page's one monitor of the event stream and of fetches.
export const liveMonitor = new LiveMonitor()

// While the stream is down, open a new one this often. The browser retries
// on its own too, but gives up for good on some answers (a proxy's 502, a
// 401) and backs off in some browsers.
const REOPEN_MS = 5000

export class SignedOut extends Error {}

// useJSON fetches url on every tick. Once it has data, a fetch that does not
// reach the server at all (a TypeError) keeps the data on screen without an
// error: the header says Reconnecting, then Offline with the time of the
// figures. An answer with an error status still shows the error. A null url
// fetches nothing (a read the account may not make).
export function useJSON<T>(url: string | null, tick: number): { data: T | null; error: string | null; signedOut: boolean; loaded: boolean } {
  const [data, setData] = useState<T | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [signedOut, setSignedOut] = useState(false)
  const [answered, setAnswered] = useState(false)
  const loaded = useRef(false)
  useEffect(() => {
    if (url === null) return
    let live = true
    fetch(url, { headers: { Accept: "application/json" } })
      .then((r) => {
        if (r.status === 401) throw new SignedOut()
        if (r.ok) return r.json()
        // The server's own message, when it sent one, says more than the status.
        return r.json().then(
          (b: { error?: unknown }) => Promise.reject(new Error(typeof b?.error === "string" && b.error !== "" ? b.error : `${url} answered ${r.status}`)),
          () => Promise.reject(new Error(`${url} answered ${r.status}`)),
        )
      })
      .then((d) => {
        if (!live) return
        liveMonitor.fetched()
        loaded.current = true
        setAnswered(true)
        setData(d as T)
        setError(null)
        setSignedOut(false)
      })
      .catch((e: Error) => {
        if (!live) return
        if (e instanceof SignedOut) setSignedOut(true)
        else if (!(e instanceof TypeError && loaded.current)) setError(e.message)
      })
    return () => {
      live = false
    }
  }, [url, tick])
  return { data, error, signedOut, loaded: answered }
}

// useLive counts changes announced on /api/events, at most one refetch a
// second, plus a refetch every 30 s so staleness shows without new data. It
// reports the stream to the live monitor, which also takes "Retry now".
export function useLive(): { tick: number; connected: boolean } {
  const [tick, setTick] = useState(0)
  const [connected, setConnected] = useState(false)
  const pending = useRef<number | null>(null)
  const bump = useCallback(() => {
    if (pending.current !== null) return
    pending.current = window.setTimeout(() => {
      pending.current = null
      setTick((t) => t + 1)
    }, 1000)
  }, [])
  useEffect(() => {
    let es: EventSource | null = null
    let reopen: number | null = null
    const open = () => {
      if (reopen !== null) window.clearTimeout(reopen)
      reopen = null
      es?.close()
      const s = new EventSource("/api/events")
      es = s
      s.onopen = () => {
        if (reopen !== null) window.clearTimeout(reopen)
        reopen = null
        liveMonitor.opened()
        setConnected(true)
        bump()
      }
      s.onerror = () => {
        liveMonitor.dropped()
        setConnected(false)
        if (reopen === null) reopen = window.setTimeout(open, REOPEN_MS)
      }
      s.addEventListener("change", () => {
        liveMonitor.message()
        bump()
      })
    }
    open()
    liveMonitor.onRetry(() => {
      open()
      setTick((t) => t + 1)
    })
    const every = window.setInterval(() => setTick((t) => t + 1), 30000)
    return () => {
      liveMonitor.onRetry(null)
      es?.close()
      if (reopen !== null) window.clearTimeout(reopen)
      window.clearInterval(every)
    }
  }, [bump])
  return { tick, connected }
}

// useFreshness re-renders every second with the live monitor's state.
export function useFreshness(): Freshness {
  const [f, setF] = useState(() => liveMonitor.snapshot())
  useEffect(() => liveMonitor.watch(setF), [])
  return f
}
