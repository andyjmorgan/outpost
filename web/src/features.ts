// Feature flags: switches the server reads from OUTPOST_FEATURE_<NAME>=true and serves at
// /api/v1/features. Anything off is hidden. Wrap a control in <Feature flag="..."> or ask
// useFeature("...").
import { createElement, Fragment, useSyncExternalStore, type ReactNode } from 'react'

// client_mux: the relay serves API v2 (one socket for all machines, docs/relay-mux.md), and
// this browser reaches its machines over it (outpost/relay.ts).
// password_signin: a link to Keycloak's own page, for accounts given a password by hand.
// presence: the relay takes presence leases (outpost/presence.ts). Not a switch: every server
// that has the endpoint lists it.
export type FeatureName = 'github' | 'machine_levels' | 'client_mux' | 'password_signin' | 'presence'

let flags: Record<string, boolean> = {}
let loaded = false
let loading: Promise<void> | undefined
const listeners = new Set<() => void>()

// Only a successful load is kept; a failed one is asked again by the next subscriber.
function load() {
  return (loading ??= fetch('/api/v1/features', { cache: 'no-store' })
    .then((r) => {
      if (!r.ok) throw new Error(String(r.status))
      return r.json()
    })
    .then((f: Record<string, boolean>) => {
      flags = f ?? {}
      loaded = true
      listeners.forEach((l) => l())
    })
    .catch(() => {
      loading = undefined
    }))
}

/** Whether a flag is on, once the server has said. False when it cannot be asked. */
export async function featureOn(name: FeatureName): Promise<boolean> {
  // Not for ever: a caller that is connecting to a machine must not hang on this.
  await Promise.race([load(), new Promise((r) => setTimeout(r, 3000))])
  return flags[name] === true
}

/** The server's switches, for code outside a component. Undefined when they could not be read. */
export async function features(): Promise<Partial<Record<FeatureName, boolean>> | undefined> {
  await load()
  return loaded ? flags : undefined
}

export function useFeature(name: FeatureName): boolean {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l)
      void load()
      return () => listeners.delete(l)
    },
    () => flags[name] === true,
  )
}

/** Renders children only while the flag is on. */
export function Feature({ flag, children }: { flag: FeatureName; children: ReactNode }) {
  return useFeature(flag) ? createElement(Fragment, null, children) : null
}
