// Activity's sections. By status: Active, Idle and Complete. By the person's groups: the sessions
// in no group first, then each group, then Complete. Rows arrive in Activity's order (orderRows),
// which already holds an active session where it landed, so a group's place is the place of its
// first row: a group whose session starts working comes to the top once and then stays put.

import type { ActivityRow } from './activity'
import { needsYou } from '../outpost/sessions'
import { rankFirst } from './sessionMarks'
import { rowKey } from './rowKey'
import type { Group } from './groups'

export interface ActivitySection {
  /** `active`, `idle`, `complete`, `ungrouped`, or a group's id. */
  id: string
  label: string
  rows: ActivityRow[]
  /** One of the person's groups. */
  group?: Group
  /** Folded unless the person opened it. */
  foldedByDefault?: boolean
  /** Drawn without a heading. */
  bare?: boolean
}

const live = (r: ActivityRow) => !r.session.archivedAt
const active = (r: ActivityRow) => ['running', 'starting', 'waiting'].includes(r.session.status)

/** Active, Idle, Complete. Pinned rows (rank 2) and fired reminders (1) lead each. */
export function statusSections(rows: ActivityRow[], rank: (r: ActivityRow) => number): ActivitySection[] {
  return [
    { id: 'active', label: 'Active', rows: rankFirst(rows.filter((r) => live(r) && active(r)), rank) },
    { id: 'idle', label: 'Idle', rows: rankFirst(rows.filter((r) => live(r) && !active(r)), rank) },
    { id: 'complete', label: 'Complete', rows: rankFirst(rows.filter((r) => !live(r)), rank), foldedByDefault: true },
  ]
}

/**
 * Sessions in no group, then the groups, then Complete. A group with open sessions sits where its
 * first one does in `rows`; those with none come after, folded, latest active first. A
 * membership naming a group that is gone counts as none.
 */
export function groupSections(rows: ActivityRow[], groups: Group[], members: Readonly<Record<string, string>>, rank: (r: ActivityRow) => number): ActivitySection[] {
  const byId = new Map(groups.map((g) => [g.id, g]))
  const groupOf = (r: ActivityRow) => {
    const id = members[rowKey(r)]
    return id && byId.has(id) ? id : undefined
  }
  const open = rows.filter(live)
  const inGroup = new Map<string, ActivityRow[]>()
  const first = new Map<string, number>()
  open.forEach((r, i) => {
    const id = groupOf(r)
    if (!id) return
    if (!inGroup.has(id)) {
      inGroup.set(id, [])
      first.set(id, i)
    }
    inGroup.get(id)!.push(r)
  })
  // When a group with nothing open was last active: its latest session, or else its own change.
  const lastActive = new Map<string, string>()
  for (const g of groups) lastActive.set(g.id, g.updatedAt)
  for (const r of rows) {
    const id = groupOf(r)
    if (id && r.session.updatedAt > (lastActive.get(id) ?? '')) lastActive.set(id, r.session.updatedAt)
  }
  const busy = groups.filter((g) => inGroup.has(g.id)).sort((a, b) => first.get(a.id)! - first.get(b.id)!)
  const quiet = groups.filter((g) => !inGroup.has(g.id))
    .sort((a, b) => lastActive.get(b.id)!.localeCompare(lastActive.get(a.id)!) || a.id.localeCompare(b.id))
  return [
    { id: 'ungrouped', label: 'Not in a group', rows: rankFirst(open.filter((r) => !groupOf(r)), rank), bare: true },
    ...busy.map((g) => ({ id: g.id, label: g.name, group: g, rows: rankFirst(inGroup.get(g.id)!, rank) })),
    ...quiet.map((g) => ({ id: g.id, label: g.name, group: g, rows: [], foldedByDefault: true })),
    { id: 'complete', label: 'Complete', rows: rankFirst(rows.filter((r) => !live(r)), rank), foldedByDefault: true },
  ]
}

/** What a group's heading says on the right: its open pull requests and when it last moved. */
export function groupRollup(rows: ActivityRow[]): { openPRs: number; lastActive?: string; waiting: number } {
  let openPRs = 0
  let lastActive: string | undefined
  let waiting = 0
  for (const r of rows) {
    openPRs += (r.session.pullRequests ?? []).filter((pr) => pr.state === 'open').length
    const at = r.session.preparation?.reportedAt ?? r.session.updatedAt
    if (!lastActive || at > lastActive) lastActive = at
    if (needsYou(r.session)) waiting++
  }
  return { openPRs, lastActive, waiting }
}

/**
 * The sidebar's Activity list, grouped by the person's groups: open sessions in no group, then
 * each group that has open sessions, in the page's order. Groups with nothing open and Complete
 * are left to the page. With `limit`, at most that many rows show across the open sections
 * (a folded group's rows don't count), for the phone's drawer.
 */
export function sidebarSections(rows: ActivityRow[], groups: Group[], members: Readonly<Record<string, string>>, folded: (s: ActivitySection) => boolean, limit?: number): ActivitySection[] {
  const sections = groupSections(rows, groups, members, () => 0).filter((s) => s.id !== 'complete' && s.rows.length > 0)
  if (limit === undefined) return sections
  let left = limit
  return sections.flatMap((s) => {
    if (s.group && folded(s)) return [s]
    if (left <= 0) return []
    const kept = s.rows.slice(0, left)
    left -= kept.length
    return [{ ...s, rows: kept }]
  })
}
