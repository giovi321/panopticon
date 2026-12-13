import { createContext, useContext } from "react"

// Me is GET /api/me: who is signed in, how, and with which role. A server
// with sign-in off answers null, and then nothing is hidden.
export type Me = {
  name: string
  method: "local" | "env" | "oidc" | "basic" | "none" | "token"
  role?: "admin" | "viewer"
  mustChangePassword?: boolean
  canChangePassword?: boolean
  mode?: string
  // Only administrators receive it: forwarded headers arrive from one
  // address and auth.trusted_proxies is empty.
  proxyWarning?: boolean
  groups?: string[]
} | null

export const MeContext = createContext<Me>(null)

export function useMe(): Me {
  return useContext(MeContext)
}

// canWrite is false for a viewer only. The server decides what a request may
// do; the screens hide the buttons a viewer cannot use.
export function canWrite(me: Me): boolean {
  return me?.role !== "viewer"
}

export function useCanWrite(): boolean {
  return canWrite(useContext(MeContext))
}
