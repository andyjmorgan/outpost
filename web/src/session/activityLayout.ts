// How Activity is laid out on this device: how its rows are grouped and which sections are
// folded. Kept in local storage only, never in the account's preferences (docs/contract.md,
// section 10a), and shared between this browser's tabs. A section is keyed by its id
// (activityGroups.ts): `repo:<owner/name>`, `machine:<hostId>`, or a status (`active`, `idle`,
// `complete`), never by a name the person typed.

import { useSyncExternalStore } from 'react'
import { GROUP_BYS, type GroupBy } from './activityGroups'

const GROUP_BY = 'outpost.activityGroupBy'
const FOLDED = 'outpost.activityFolded'

type Folded = Readonly<Record<string, boolean>>
const EMPTY: Folded = {}
const listeners = new Set<() => void>()
let folded: Folded | null = null
let groupBy: GroupBy | null = null

function readFolded(): Folded {
  if (folded) return folded
  try {
    const stored: unknown = JSON.parse(localStorage.getItem(FOLDED) ?? '{}')
    folded = stored && typeof stored === 'object' && !Array.isArray(stored)
      ? Object.fromEntries(Object.entries(stored).filter(([, v]) => typeof v === 'boolean')) as Folded
      : EMPTY
  } catch {
    folded = EMPTY
  }
  return folded
}

function readGroupBy(): GroupBy {
  if (groupBy) return groupBy
  let stored: string | null = null
  try {
    stored = localStorage.getItem(GROUP_BY)
  } catch {
    // Storage is off: Status, as before.
  }
  groupBy = (GROUP_BYS as readonly string[]).includes(stored ?? '') ? (stored as GroupBy) : 'status'
  return groupBy
}

function changed() {
  listeners.forEach((fn) => fn())
}

if (typeof window !== 'undefined') {
  window.addEventListener('storage', (e) => {
    if (e.key !== FOLDED && e.key !== GROUP_BY && e.key !== null) return
    folded = null
    groupBy = null
    changed()
  })
}

function write(key: string, value: string) {
  try {
    localStorage.setItem(key, value)
  } catch {
    // Private browsing or a full quota: the choice lasts for this page only.
  }
}

export function setActivityGroupBy(by: GroupBy) {
  groupBy = by
  write(GROUP_BY, by)
  changed()
}

/** Folds or opens one section. A section back at its default is forgotten. */
export function setActivityFolded(id: string, fold: boolean, byDefault: boolean) {
  const next: Record<string, boolean> = { ...readFolded() }
  if (fold === byDefault) delete next[id]
  else next[id] = fold
  folded = next
  write(FOLDED, JSON.stringify(next))
  changed()
}

const subscribe = (fn: () => void) => {
  listeners.add(fn)
  return () => void listeners.delete(fn)
}

export function useActivityGroupBy(): GroupBy {
  return useSyncExternalStore(subscribe, readGroupBy, () => 'status' as GroupBy)
}

export function useActivityFolded(): Folded {
  return useSyncExternalStore(subscribe, readFolded, () => EMPTY)
}

/** The same outside React. */
export const activityLayout = () => ({ groupBy: readGroupBy(), folded: readFolded() })
