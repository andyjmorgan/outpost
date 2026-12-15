// Activity's sections. By status: Active, Idle and Complete. By the person's groups: the sessions
// in no group first, then each group, then Complete. Rows arrive in Activity's order (orderRows),
// which already holds an active session where it landed, so a group's place is the place of its
// first row: a group whose session starts working comes to the top once and then stays put.

import type { ActivityRow } from './activity'
import { needsYou } from '../outpost/sessions'
import { isUnreadWorker } from '../outpost/inbox'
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
 * Sessions in no group, then the groups in the account's order, then Complete. A group with
 * nothing open stays in its place, folded unless the person opened it. A membership naming a
 * group that is gone counts as none.
 */
export function groupSections(rows: ActivityRow[], groups: Group[], members: Readonly<Record<string, string>>, rank: (r: ActivityRow) => number): ActivitySection[] {
  const byId = new Map(groups.map((g) => [g.id, g]))
  const groupOf = (r: ActivityRow) => {
    const id = members[rowKey(r)]
    return id && byId.has(id) ? id : undefined
  }
  const open = rows.filter(live)
  const inGroup = new Map<string, ActivityRow[]>()
  for (const r of open) {
    const id = groupOf(r)
    if (id) inGroup.set(id, [...(inGroup.get(id) ?? []), r])
  }
  return [
    { id: 'ungrouped', label: 'Not in a group', rows: rankFirst(open.filter((r) => !groupOf(r)), rank), bare: true },
    ...groups.map((g) => {
      const mine = inGroup.get(g.id) ?? []
      return { id: g.id, label: g.name, group: g, rows: rankFirst(mine, rank), ...(mine.length === 0 && { foldedByDefault: true }) }
    }),
    { id: 'complete', label: 'Complete', rows: rankFirst(rows.filter((r) => !live(r)), rank), foldedByDefault: true },
  ]
}

/** What a group's heading says: its open pull requests, how many sessions wait on the person, and how many idle workers are unread. */
export function groupRollup(rows: ActivityRow[]): { openPRs: number; waiting: number; unread: number } {
  let openPRs = 0
  let waiting = 0
  let unread = 0
  for (const r of rows) {
    openPRs += (r.session.pullRequests ?? []).filter((pr) => pr.state === 'open').length
    if (needsYou(r.session)) waiting++
    if (isUnreadWorker(r.session)) unread++
  }
  return { openPRs, waiting, unread }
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
