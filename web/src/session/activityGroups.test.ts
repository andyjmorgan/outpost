import { describe, expect, it } from 'vitest'
import type { ActivityRow } from './activity'
import { groupRollup, groupSections, sidebarSections, statusSections } from './activityGroups'
import type { Group } from './groups'

const row = (id: string, status: string, updatedAt: string, extra: Record<string, unknown> = {}) =>
  ({ hostId: 'h', machine: 'm', title: id, folder: '~', session: { id, status, updatedAt, ...extra } }) as unknown as ActivityRow
const group = (id: string, name: string, updatedAt = '2026-12-01T00:00:00Z'): Group =>
  ({ id, name, revision: 'rev', createdAt: updatedAt, updatedAt })
const ids = (rows: ActivityRow[]) => rows.map((r) => r.session.id)
const none = () => 0

describe('status sections', () => {
  it('splits active, idle and complete, and folds complete', () => {
    const rows = [row('a', 'running', '3'), row('b', 'idle', '2'), row('c', 'idle', '1', { archivedAt: '4' })]
    const sections = statusSections(rows, none)
    expect(sections.map((s) => [s.id, ids(s.rows), !!s.foldedByDefault])).toEqual([
      ['active', ['a'], false], ['idle', ['b'], false], ['complete', ['c'], true],
    ])
  })
})

describe('group sections', () => {
  const work = group('grp_1', 'Work'), home = group('grp_2', 'Home'), old = group('grp_3', 'Old', '2026-11-01T00:00:00Z'), older = group('grp_4', 'Older', '2026-10-01T00:00:00Z')

  it('puts sessions in no group first, then groups where their first session sits, then quiet groups, then Complete', () => {
    // Activity's order: x (running) above y above z.
    const rows = [row('x', 'running', '2026-12-05'), row('y', 'idle', '2026-12-04'), row('z', 'idle', '2026-12-03'), row('done', 'idle', '2026-12-02', { archivedAt: 'later' })]
    const members = { 'h/y': 'grp_2', 'h/z': 'grp_1', 'h/x': 'grp_gone', 'h/done': 'grp_4' }
    const sections = groupSections(rows, [work, home, old, older], members, none)
    expect(sections.map((s) => [s.id, ids(s.rows)])).toEqual([
      ['ungrouped', ['x']],
      ['grp_2', ['y']],
      ['grp_1', ['z']],
      // Older's complete session was active after Old last changed.
      ['grp_4', []],
      ['grp_3', []],
      ['complete', ['done']],
    ])
    expect(sections[0].bare).toBe(true)
    expect(sections.filter((s) => s.foldedByDefault).map((s) => s.id)).toEqual(['grp_4', 'grp_3', 'complete'])
  })

  it('holds a group in place while its running session keeps moving', () => {
    const rows = [row('a', 'running', '2026-12-01'), row('b', 'idle', '2026-12-09')]
    const members = { 'h/a': 'grp_1', 'h/b': 'grp_2' }
    expect(groupSections(rows, [work, home], members, none).map((s) => s.id)).toEqual(['ungrouped', 'grp_1', 'grp_2', 'complete'])
  })

  it('leads each group with pinned sessions', () => {
    const rows = [row('a', 'idle', '3'), row('b', 'idle', '2')]
    const sections = groupSections(rows, [work], { 'h/a': 'grp_1', 'h/b': 'grp_1' }, (r) => (r.session.id === 'b' ? 2 : 0))
    expect(ids(sections[1].rows)).toEqual(['b', 'a'])
  })
})

describe('group roll-up', () => {
  it('counts open pull requests and sessions waiting, and takes the latest activity', () => {
    const rows = [
      row('a', 'idle', '2026-12-01T10:00:00Z', { pullRequests: [{ repo: 'o/r', number: 1, state: 'open', title: '' }, { repo: 'o/r', number: 2, state: 'merged', title: '' }] }),
      row('b', 'waiting', '2026-12-01T11:00:00Z', { pendingRequest: { id: 'r', kind: 'approval' } }),
    ]
    expect(groupRollup(rows)).toEqual({ openPRs: 1, lastActive: '2026-12-01T11:00:00Z', waiting: 1 })
  })
})

describe('sidebar sections', () => {
  const a = group('grp_1', 'A'), b = group('grp_2', 'B'), empty = group('grp_3', 'Empty')
  const rows = [row('x', 'running', '5'), row('y', 'idle', '4'), row('z', 'idle', '3'), row('w', 'idle', '2'), row('done', 'idle', '1', { archivedAt: 'later' })]
  const members = { 'h/y': 'grp_1', 'h/z': 'grp_2', 'h/w': 'grp_2', 'h/done': 'grp_3' }

  it('leaves out Complete and groups with nothing open', () => {
    expect(sidebarSections(rows, [a, b, empty], members, () => false).map((s) => [s.id, ids(s.rows)])).toEqual([
      ['ungrouped', ['x']], ['grp_1', ['y']], ['grp_2', ['z', 'w']],
    ])
  })

  it('limits the rows across open sections, keeping folded groups', () => {
    const folded = (s: { id: string }) => s.id === 'grp_1'
    expect(sidebarSections(rows, [a, b], members, folded, 2).map((s) => [s.id, ids(s.rows)])).toEqual([
      ['ungrouped', ['x']], ['grp_1', ['y']], ['grp_2', ['z']],
    ])
  })
})
