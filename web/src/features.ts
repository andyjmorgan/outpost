// Feature flags: switches the server serves at /api/v1/features. Anything off is hidden. Wrap a
// control in <Feature flag="..."> or ask useFeature("...").
//
// A switch is set for everyone in the server's environment (OUTPOST_FEATURE_<NAME>), or is
// per-user: each person opts in or out under Preferences → Labs (/api/v1/features/options). Once
// signed in, the list is asked for with the sign-in, so it is this person's.
import { createElement, Fragment, useSyncExternalStore, type ReactNode } from 'react'
import { api, hasSession } from './auth'

// password_signin: a link to Keycloak's own page, for accounts given a password by hand.
// presence: the relay takes presence leases (outpost/presence.ts). Not a switch: every server
// that has the endpoint lists it.
// inbox: unified Inbox for unread worker sessions and durable agent notes (Labs).
// claude_artifacts: a call that made a Claude artifact drawn as the artifact, its preview and the
// session's Artifacts tab (Labs).
// mcp_apps: draw an MCP tool's view below the call, in the sandboxed frame, where it may call its
// own server's tools and propose a message (Labs).
// cli_auto_update: a machine's Update CLIs when idle setting in its Software list (Labs).
export type FeatureName = 'agent_migration' | 'claude_artifacts' | 'cli_auto_update' | 'inbox' | 'github' | 'mcp_apps' | 'opencode' | 'pi' | 'password_signin' | 'presence'

/** A per-user switch, as Preferences offers it. */
export interface FeatureOption {
  name: string
  label: string
  description?: string
  perUser: boolean
  enabledByDefault: boolean
  /** The apps read it when they start: a change shows after a reload. */
  reload?: boolean
  on: boolean
  /** What this person chose; absent while it is left at the default. */
  choice?: boolean
}

let flags: Record<string, boolean> = {}
let loaded = false
// True once the server answered or could not be asked: until then nothing is known to be off.
let settled = false
let loading: Promise<void> | undefined
const listeners = new Set<() => void>()

// Only a successful load is kept; a failed one is asked again by the next subscriber.
function load() {
  return (loading ??= (hasSession() ? api('/api/v1/features', { cache: 'no-store' }) : fetch('/api/v1/features', { cache: 'no-store' }))
    .then((r) => {
      if (!r.ok) throw new Error(String(r.status))
      return r.json()
    })
    .then((f: Record<string, boolean>) => {
      flags = f ?? {}
      loaded = true
      settled = true
      listeners.forEach((l) => l())
    })
    .catch(() => {
      loading = undefined
      settled = true
      listeners.forEach((l) => l())
    }))
}

/** Asks the server again, so a changed choice shows without a reload. */
export function refreshFeatures(): Promise<void> {
  loading = undefined
  return load()
}

/** The server's switches, for code outside a component. Undefined when they could not be read. */
export async function features(): Promise<Partial<Record<FeatureName, boolean>> | undefined> {
  await load()
  return loaded ? flags : undefined
}

export function useFeature(name: FeatureName): boolean {
  const on = () => flags[name] === true
  return useSyncExternalStore(
    (l) => {
      listeners.add(l)
      void load()
      return () => listeners.delete(l)
    },
    on,
    // Rendered outside a browser (tests): what is known, which before a load is off.
    on,
  )
}

/** False until the switches were read (or could not be): a page must not turn away before then. */
export function useFeaturesSettled(): boolean {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l)
      void load()
      return () => listeners.delete(l)
    },
    () => settled,
  )
}

/** Renders children only while the flag is on. */
export function Feature({ flag, children }: { flag: FeatureName; children: ReactNode }) {
  return useFeature(flag) ? createElement(Fragment, null, children) : null
}

/** The switches this person may opt in or out of. */
export async function featureOptions(): Promise<FeatureOption[]> {
  const r = await api('/api/v1/features/options')
  if (!r.ok) throw new Error(String(r.status))
  return ((await r.json()) as { features: FeatureOption[] }).features ?? []
}

/** Opts in (true), out (false) or back to the default (null), then refreshes the flags. */
export async function setFeatureOption(name: string, on: boolean | null): Promise<FeatureOption[]> {
  const r = await api('/api/v1/features/options/' + encodeURIComponent(name), {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ on }),
  })
  if (!r.ok) throw new Error(String(r.status))
  const out = ((await r.json()) as { features: FeatureOption[] }).features ?? []
  await refreshFeatures()
  return out
}
