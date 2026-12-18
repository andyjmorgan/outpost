// Account preferences (docs/contract.md, section 10a): kept on the server so they follow you to
// every device. Loaded once, read synchronously after that, and changed one key at a time.

import { useSyncExternalStore } from 'react'
import { accountSubject, api } from './auth'
import type { Harness, Mode } from './outpost/sessions'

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
  /** A message sent while the agent works: steered into its turn (the default), or queued for after. */
  followUp?: 'steer' | 'queue'
  /** The cheeky line under a run while it works ("Hoarding GPUs…"). On unless turned off. */
  workPhrases?: boolean
  /** Outpost MCP: MCP clients the account signs in with may reach its machines. Off unless turned on. */
  mcp?: boolean
  /**
   * With mcp: they may also steer (start, message, answer, stop), which includes starting
   * sessions in full access; otherwise they only read.
   */
  mcpSteer?: boolean
  /** Set by the server on each change to mcp or mcpSteer, to order them on the machines. */
  mcpRevision?: number
  /** Days after which machines delete completed sessions: 0 (never, the default), 7, 14, 30 or 90. */
  sessionRetentionDays?: number
  /** Set by the server on each change to sessionRetentionDays, to order them on the machines. */
  sessionRetentionRevision?: number
  /**
   * The named agent that may decide a question for you, once you hand it one: its machine and
   * its chat. Never its name, which the server is not shown. Absent or null: nobody.
   */
  questionDelegate?: { hostId: string; sessionId: string } | null
  [key: string]: unknown
}

// What a new session starts in for an account that has chosen nothing: the product's default.
const DEFAULT_MODE: Mode = 'full-access'
// What it starts in when the account's choice could not be read, now or ever in this browser:
// the mode that asks. An account that chose Ask must not get Full access because a read failed.
const SAFE_MODE: Mode = 'ask'
const MODES: readonly Mode[] = ['full-access', 'auto', 'accept-edits', 'ask']
const LAST_MODE = 'outpost-default-mode:'

let current: Preferences = { defaultMode: DEFAULT_MODE }
// Whether the server has answered with the account's preferences since this page loaded.
let loaded = false
// Whether defaultMode is standing in for one that could not be read.
let assumed = false
let loading: Promise<void> | null = null
// Counts changes made in this tab. A read that started before a change is older than it, and is
// dropped rather than let put back what the change replaced.
let changes = 0
const listeners = new Set<() => void>()

const set = (p: Preferences) => {
  current = p
  listeners.forEach((l) => l())
}

/** The default mode last read for this account in this browser, when there is one. */
function lastMode(): Mode | undefined {
  try {
    const sub = accountSubject()
    const kept = sub ? localStorage.getItem(LAST_MODE + sub) : null
    return MODES.find((m) => m === kept)
  } catch {
    return undefined
  }
}

/** Takes what the server answered as the account's preferences, and remembers its default mode. */
const take = (read: Partial<Preferences>, whole: boolean) => {
  const next = { ...current, ...read }
  // A mode that was only standing in gives way to the account's own, or to the product's.
  if (assumed && whole && read.defaultMode === undefined) next.defaultMode = DEFAULT_MODE
  if (whole || read.defaultMode !== undefined) assumed = false
  loaded = true
  set(next)
  try {
    const sub = accountSubject()
    if (sub && !assumed) localStorage.setItem(LAST_MODE + sub, next.defaultMode)
  } catch {
    // No storage here: a failed read falls back to the mode that asks.
  }
}

/**
 * Reads the account's preferences. Until it answers, the defaults stand. When it cannot be
 * read, the default mode is the one last read for this account here, or the one that asks.
 */
export function loadPreferences(): Promise<void> {
  const before = changes
  return (loading ??= api('/api/v1/preferences')
    .then(async (res) => {
      if (!res.ok) throw new Error(`the server answered ${res.status}`)
      const read = await res.json()
      if (before === changes) take(read, true)
    })
    .catch(() => {
      loading = null // try again next time something asks
      if (loaded || assumed) return
      assumed = true
      set({ ...current, defaultMode: lastMode() ?? SAFE_MODE })
    }))
}

export const getPreferences = () => current

const SHAPES = 'outpost-shapes-confirmed:'

/**
 * Whether outlines are shared from this browser: the account's setting, where a person turned
 * it on in this browser. The server saying it is on is not enough to send it anything; the
 * server saying it is off always is.
 */
export function sharesShapes(p: Preferences = current): boolean {
  if (p.shapeTelemetry !== true) return false
  try {
    const sub = accountSubject()
    return !!sub && localStorage.getItem(SHAPES + sub) === '1'
  } catch {
    return false
  }
}

/** Records that a person turned sharing on, or off, here. Only ever called from their own click. */
export function confirmShapes(on: boolean) {
  try {
    const sub = accountSubject()
    if (sub) localStorage.setItem(SHAPES + sub, on ? '1' : '')
  } catch {
    // No storage here: nothing is shared from this browser.
  }
}

/**
 * The mode something new starts in, asked right now: the account's default once it has been
 * read, and until then the one last read for it here, or the one that asks.
 */
export const startMode = (): Mode => (loaded || assumed ? current.defaultMode : (lastMode() ?? SAFE_MODE))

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
    take(read, true)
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
    take(await res.json(), false)
  } catch (e) {
    set(before)
    throw e
  } finally {
    changes++ // a read that overlapped the save may hold what it replaced
  }
}

/** Calls fn whenever the preferences change here; returns how to stop. */
export const subscribePreferences = (fn: () => void) => (listeners.add(fn), () => void listeners.delete(fn))

export function usePreferences(): Preferences {
  return useSyncExternalStore(
    (fn) => (listeners.add(fn), () => listeners.delete(fn)),
    getPreferences,
  )
}
