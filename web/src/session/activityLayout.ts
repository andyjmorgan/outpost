// How Activity is laid out: rows or cards, grouped by status or by the person's groups, and which
// of its own sections are folded. It is the account's `activity` preference (docs/contract.md,
// section 10a), so it follows the person to every device, with a copy in local storage so the page
// draws at once before the preferences are read. A section is keyed by its id: a status
// (`active`, `idle`, `complete`) or `ungrouped`. A group's fold is kept with the group
// (section 10b); setActivityFolded passes one there.

import { useSyncExternalStore } from 'react'
import { toast } from 'sonner'
import { getPreferences, savePreferences, subscribePreferences } from '../preferences'
import { setGroupFolded } from './groups'

export const GROUP_BYS = ['status', 'groups'] as const
export type GroupBy = (typeof GROUP_BYS)[number]

const VIEWS = ['rows', 'cards'] as const
export type View = (typeof VIEWS)[number]

/** The sections the preference may fold: not groups, which keep their own. */
const SECTIONS = ['active', 'idle', 'complete', 'ungrouped']

const GROUP_BY = 'outpost.activityGroupBy'
const VIEW = 'outpost.activityView'
const FOLDED = 'outpost.activityFolded'

type Folded = Readonly<Record<string, boolean>>
interface Layout { groupBy: GroupBy; view: View; folded: Folded }

const listeners = new Set<() => void>()
let local: Layout | null = null

const groupByOf = (v: unknown): GroupBy | undefined => ((GROUP_BYS as readonly unknown[]).includes(v) ? (v as GroupBy) : undefined)
const viewOf = (v: unknown): View | undefined => ((VIEWS as readonly unknown[]).includes(v) ? (v as View) : undefined)
const foldedOf = (v: unknown): Folded | undefined =>
  v && typeof v === 'object' && !Array.isArray(v)
    ? Object.fromEntries(Object.entries(v).filter(([id, on]) => SECTIONS.includes(id) && typeof on === 'boolean'))
    : undefined

function stored(key: string): string | null {
  try {
    return localStorage.getItem(key)
  } catch {
    return null // Storage is off: the defaults.
  }
}

function readLocal(): Layout {
  if (local) return local
  let folded: Folded | undefined
  try {
    folded = foldedOf(JSON.parse(stored(FOLDED) ?? '{}'))
  } catch {
    folded = undefined
  }
  local = { groupBy: groupByOf(stored(GROUP_BY)) ?? 'status', view: viewOf(stored(VIEW)) ?? 'rows', folded: folded ?? {} }
  return local
}

// The account's choice where it has made one, else this device's copy. Kept until either changes,
// so each read hands React the same objects.
let memo: { account: unknown; local: Layout; out: Layout } | null = null
function layout(): Layout {
  const account = getPreferences().activity
  const here = readLocal()
  if (memo && memo.account === account && memo.local === here) return memo.out
  const a = (account && typeof account === 'object' ? account : {}) as Record<string, unknown>
  const out = { groupBy: groupByOf(a.groupBy) ?? here.groupBy, view: viewOf(a.view) ?? here.view, folded: foldedOf(a.folded) ?? here.folded }
  memo = { account, local: here, out }
  return out
}

function changed() {
  listeners.forEach((fn) => fn())
}

if (typeof window !== 'undefined') {
  window.addEventListener('storage', (e) => {
    if (e.key !== FOLDED && e.key !== GROUP_BY && e.key !== VIEW && e.key !== null) return
    local = null
    changed()
  })
}

function write(key: string, value: string) {
  try {
    localStorage.setItem(key, value)
  } catch {
    // Private browsing or a full quota: the account still has it.
  }
}

/** Changes the layout here at once, keeps a copy on this device, and saves it to the account. */
function save(change: Partial<Layout>) {
  const next = { ...layout(), ...change }
  local = next
  write(GROUP_BY, next.groupBy)
  write(VIEW, next.view)
  write(FOLDED, JSON.stringify(next.folded))
  changed()
  void savePreferences({ activity: { groupBy: next.groupBy, view: next.view, folded: next.folded } }).catch(() => {
    // Offline or refused: this device keeps it, and the next change tries again.
  })
}

export function setActivityGroupBy(groupBy: GroupBy) {
  save({ groupBy })
}

export function setActivityView(view: View) {
  save({ view })
}

/**
 * Says a group was made somewhere other than Activity. While Activity is grouped by status the
 * group is not on show there, so the toast offers to show the groups; it never switches unasked.
 */
export function groupCreatedToast() {
  if (layout().groupBy === 'groups') toast.success('Group created')
  else toast.success('Group created', { action: { label: 'Show groups', onClick: () => setActivityGroupBy('groups') } })
}

/** Folds or opens one section. A section back at its default is forgotten. */
export function setActivityFolded(id: string, fold: boolean, byDefault: boolean) {
  if (id.startsWith('grp_')) {
    void setGroupFolded(id, fold === byDefault ? null : fold).catch((e: Error) => toast.error(e.message))
    return
  }
  const folded: Record<string, boolean> = { ...layout().folded }
  if (fold === byDefault) delete folded[id]
  else folded[id] = fold
  save({ folded })
}

/** Whether a section is folded: a group by its own fold, the rest by `folded`, else by default. */
export function sectionFolded(s: { id: string; group?: { folded?: boolean }; foldedByDefault?: boolean }, folded: Folded): boolean {
  if (s.group) return s.group.folded ?? !!s.foldedByDefault
  return folded[s.id] ?? !!s.foldedByDefault
}

const subscribe = (fn: () => void) => {
  listeners.add(fn)
  const stop = subscribePreferences(fn)
  return () => {
    listeners.delete(fn)
    stop()
  }
}

const EMPTY: Folded = {}

export function useActivityGroupBy(): GroupBy {
  return useSyncExternalStore(subscribe, () => layout().groupBy, () => 'status' as GroupBy)
}

export function useActivityFolded(): Folded {
  return useSyncExternalStore(subscribe, () => layout().folded, () => EMPTY)
}

export function useActivityView(): View {
  return useSyncExternalStore(subscribe, () => layout().view, () => 'rows' as View)
}
