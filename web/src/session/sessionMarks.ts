// Pins and flags on sessions. They are kept on this device only, in local storage, keyed by
// machine and session, and shared between this browser's tabs.

import { useSyncExternalStore } from 'react'

export interface SessionMark {
  pinned?: boolean
  flagged?: boolean
}
export type SessionMarks = Readonly<Record<string, SessionMark>>

const KEY = 'outpost.sessionMarks'
const EMPTY: SessionMarks = {}
const listeners = new Set<() => void>()
let cache: SessionMarks | null = null

export const markKey = (hostId: string, sessionId: string) => `${hostId}/${sessionId}`

function read(): SessionMarks {
  if (cache) return cache
  try {
    const stored: unknown = JSON.parse(localStorage.getItem(KEY) ?? '{}')
    cache = stored && typeof stored === 'object' && !Array.isArray(stored) ? (stored as SessionMarks) : EMPTY
  } catch {
    cache = EMPTY
  }
  return cache
}

function changed() {
  listeners.forEach((fn) => fn())
}

if (typeof window !== 'undefined') {
  window.addEventListener('storage', (e) => {
    if (e.key !== KEY && e.key !== null) return
    cache = null
    changed()
  })
}

/** Pins or unpins, flags or unflags one session. A session with neither is forgotten. */
export function setSessionMark(key: string, change: SessionMark) {
  const current = read()
  const next = { ...current[key], ...change }
  const marks: Record<string, SessionMark> = { ...current }
  if (next.pinned || next.flagged) marks[key] = { ...(next.pinned && { pinned: true }), ...(next.flagged && { flagged: true }) }
  else delete marks[key]
  cache = marks
  try {
    localStorage.setItem(KEY, JSON.stringify(marks))
  } catch {
    // Private browsing or a full quota: the mark lasts for this page only.
  }
  changed()
}

export function useSessionMarks(): SessionMarks {
  return useSyncExternalStore(
    (fn) => {
      listeners.add(fn)
      return () => listeners.delete(fn)
    },
    read,
    () => EMPTY,
  )
}

/** Highest rank first (pinned, say, above the rest), otherwise in the order given. */
export function rankFirst<T>(rows: T[], rank: (row: T) => number): T[] {
  return rows.map((row, i) => ({ row, i, rank: rank(row) })).sort((a, b) => b.rank - a.rank || a.i - b.i).map((r) => r.row)
}
