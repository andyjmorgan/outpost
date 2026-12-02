// Feature flags: switches the server reads from OUTPOST_FEATURE_<NAME>=true and serves at
// /api/v1/features. Anything off is hidden. Wrap a control in <Feature flag="..."> or ask
// useFeature("...").
import { createElement, Fragment, useSyncExternalStore, type ReactNode } from 'react'

export type FeatureName = 'github'

let flags: Record<string, boolean> = {}
let loading: Promise<void> | undefined
const listeners = new Set<() => void>()

function load() {
  return (loading ??= fetch('/api/v1/features', { cache: 'no-store' })
    .then((r) => (r.ok ? r.json() : {}))
    .then((f: Record<string, boolean>) => {
      flags = f ?? {}
      listeners.forEach((l) => l())
    })
    .catch(() => {}))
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
