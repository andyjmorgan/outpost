// Account preferences (docs/contract.md, section 10a): kept on the server so they follow you to
// every device. Loaded once, read synchronously after that, and changed one key at a time.

import { useSyncExternalStore } from 'react'
import { api } from './auth'
import type { Harness, Mode } from './outpost/sessions'
import { applyPalette, type Palette } from './theme'

export interface Preferences {
  defaultMode: Mode
  defaultHarness?: Harness | 'lowest-usage'
  /** Fold each run of an agent's steps into one line. On unless turned off. */
  quiet?: boolean
  /** Share the outlines (field names and types, never content) of messages Outpost cannot show. */
  shapeTelemetry?: boolean
  /** Inspect raw CLI messages while a session is open. Off by default. */
  wireDebug?: boolean
  /** The model last chosen for each agent; '' or absent is the agent's own default. */
  defaultModel?: Partial<Record<Harness, string>>
  /** The look: 'outpost' (the default) or 'boring'. */
  palette?: Palette
  /** A message sent while the agent works: steered into its turn (the default), or queued for after. */
  followUp?: 'steer' | 'queue'
  /** The cheeky line under a run while it works ("Hoarding GPUs…"). On unless turned off. */
  workPhrases?: boolean
  /** Outpost MCP: MCP clients the account signs in with may reach its machines. Off unless turned on. */
  mcp?: boolean
  /** With mcp: they may also steer (start, message, answer, stop); otherwise they only read. */
  mcpSteer?: boolean
  /** Set by the server on each change to mcp or mcpSteer, to order them on the machines. */
  mcpRevision?: number
  [key: string]: unknown
}

let current: Preferences = { defaultMode: 'full-access' }
let loading: Promise<void> | null = null
// Whether the account's own preferences have been read, rather than the defaults standing in.
let loaded = false
// Counts changes made in this tab. A read that started before a change is older than it, and is
// dropped rather than let put back what the change replaced.
let changes = 0
const listeners = new Set<() => void>()

const set = (p: Preferences) => {
  current = p
  applyPalette(p.palette === 'boring' ? 'boring' : 'outpost')
  listeners.forEach((l) => l())
}

/** Reads the account's preferences. Until it answers, the defaults stand. */
export function loadPreferences(): Promise<void> {
  const before = changes
  return (loading ??= api('/api/v1/preferences')
    .then(async (res) => {
      if (!res.ok) throw new Error(`the server answered ${res.status}`)
      const read = await res.json()
      if (before === changes) set({ ...current, ...read })
      loaded = true
    })
    .catch(() => {
      loading = null // try again next time something asks
    }))
}

export const getPreferences = () => current

/** The account's preferences once read from the server; null when they could not be. */
export async function loadedPreferences(): Promise<Preferences | null> {
  await loadPreferences()
  return loaded ? current : null
}

/**
 * Reads the account's preferences again, now: for acting on a setting another browser may
 * have changed since this tab read it. Null when they could not be read, or a change in this tab
 * was made while they were on their way.
 */
export async function freshPreferences(): Promise<Preferences | null> {
  try {
    const before = changes
    const res = await api('/api/v1/preferences', { cache: 'no-store' })
    if (!res.ok) return null
    const read = await res.json()
    if (before !== changes) return null // a change in this tab overtook it
    set({ ...current, ...read })
    loaded = true
    return current
  } catch {
    return null
  }
}

/** Changes preferences here at once and on the server; a refusal puts them back. */
export async function savePreferences(patch: Partial<Preferences>): Promise<void> {
  changes++
  const before = current
  set({ ...current, ...patch })
  try {
    const res = await api('/api/v1/preferences', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(patch) })
    if (!res.ok) throw new Error(`the server answered ${res.status}`)
    set({ ...current, ...(await res.json()) })
  } catch (e) {
    set(before)
    throw e
  } finally {
    changes++ // a read that overlapped the save may hold what it replaced
  }
}

export function usePreferences(): Preferences {
  return useSyncExternalStore(
    (fn) => (listeners.add(fn), () => listeners.delete(fn)),
    getPreferences,
  )
}
