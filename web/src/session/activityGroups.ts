// How Activity arranges its rows into sections that fold. Grouping arranges; filters narrow
// (activityFilters.ts). Every way of grouping ends with the same flat Complete section.

import type { ActivityRow } from './activity'
import { rankFirst } from './sessionMarks'

/** Status is today's Active and Idle; the others are worked out from fields every machine sends. */
export type GroupBy = 'status' | 'repo' | 'machine'
export const GROUP_BYS: readonly GroupBy[] = ['status', 'repo', 'machine']
export const GROUP_BY_LABEL: Record<GroupBy, string> = { status: 'Status', repo: 'Repository', machine: 'Machine' }

export interface ActivitySection {
  /** Unique on the page, and the key its folded state is kept under on this device. */
  id: string
  label: string
  rows: ActivityRow[]
}

const live = (r: ActivityRow) => !r.session.archivedAt
const active = (r: ActivityRow) => r.session.status === 'running' || r.session.status === 'starting' || r.session.status === 'waiting'
const byName = (a: ActivitySection, b: ActivitySection) => a.label.localeCompare(b.label, undefined, { sensitivity: 'base' }) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0)

export const NO_REPOSITORY_SECTION = 'repo:'

/**
 * The first GitHub repository a session worked in, as the machine wrote it, or undefined. A
 * session in two repositories is shown under its first only; the repository filter still
 * matches either.
 */
function firstRepository(r: ActivityRow): string | undefined {
  return r.session.repositories?.map((repo) => repo.github?.trim()).find(Boolean)
}

/**
 * The sections for one way of grouping, in order. `rows` arrive in Activity's order (orderRows:
 * active first and held in place, then by recency) and keep it inside each section; `rank`
 * lifts pinned rows, then those whose reminder went off, to the top of theirs.
 */
export function activitySections(rows: ActivityRow[], by: GroupBy, rank: (r: ActivityRow) => number): ActivitySection[] {
  const open = rows.filter(live)
  const complete: ActivitySection = { id: 'complete', label: 'Complete', rows: rankFirst(rows.filter((r) => !live(r)), rank) }
  if (by === 'status') {
    return [
      { id: 'active', label: 'Active', rows: rankFirst(open.filter(active), rank) },
      { id: 'idle', label: 'Idle', rows: rankFirst(open.filter((r) => !active(r)), rank) },
      complete,
    ]
  }
  const sections = new Map<string, ActivitySection>()
  for (const r of open) {
    let id: string, label: string
    if (by === 'repo') {
      const repo = firstRepository(r)
      id = repo ? 'repo:' + repo.toLowerCase() : NO_REPOSITORY_SECTION
      label = repo ?? 'No GitHub repository'
    } else {
      id = 'machine:' + r.hostId
      label = r.machine
    }
    const s = sections.get(id) ?? { id, label, rows: [] }
    s.rows.push(r)
    sections.set(id, s)
  }
  const none = sections.get(NO_REPOSITORY_SECTION)
  sections.delete(NO_REPOSITORY_SECTION)
  const named = [...sections.values()].sort(byName)
  return [...named, ...(none ? [none] : []), complete].map((s) => ({ ...s, rows: rankFirst(s.rows, rank) }))
}

/** Complete starts folded; everything else starts open. */
export const foldedByDefault = (id: string) => id === 'complete'
