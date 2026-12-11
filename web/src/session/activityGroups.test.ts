import { expect, it } from 'vitest'
import type { ActivityRow } from './activity'
import { activitySections, foldedByDefault } from './activityGroups'

const row = (id: string, hostId: string, opts: { repos?: string[]; status?: string; archived?: boolean } = {}): ActivityRow => ({
  hostId, machine: { one: 'studio-mac', two: 'Build-box', three: 'attic' }[hostId] ?? hostId, title: id, folder: '~/work',
  session: {
    id, harness: 'claude', status: opts.status ?? 'idle', cwd: '/work', createdAt: '', updatedAt: '',
    archivedAt: opts.archived ? '2026-12-01T00:00:00Z' : null,
    repositories: (opts.repos ?? []).map((github) => ({ github })),
  } as unknown as ActivityRow['session'],
})
const none = () => 0
const shape = (s: ReturnType<typeof activitySections>) => s.map((x) => [x.id, x.label, x.rows.map((r) => r.session.id)])

const rows = [
  row('a', 'one', { repos: ['andyjmorgan/outpost'], status: 'running' }),
  row('b', 'two', { repos: ['andyjmorgan/lab'] }),
  row('c', 'one', { repos: ['Zed/zeta', 'andyjmorgan/lab'] }),
  row('d', 'three'),
  row('e', 'two', { repos: ['ANDYJMORGAN/Outpost'] }),
  row('f', 'one', { repos: ['andyjmorgan/outpost'], archived: true }),
]

it('keeps Status as today: Active, Idle, then Complete', () => {
  expect(shape(activitySections(rows, 'status', none))).toEqual([
    ['active', 'Active', ['a']],
    ['idle', 'Idle', ['b', 'c', 'd', 'e']],
    ['complete', 'Complete', ['f']],
  ])
})

it('groups by first GitHub repository, A to Z ignoring case, with no repository last', () => {
  expect(shape(activitySections(rows, 'repo', none))).toEqual([
    ['repo:andyjmorgan/lab', 'andyjmorgan/lab', ['b']],
    ['repo:andyjmorgan/outpost', 'andyjmorgan/outpost', ['a', 'e']],
    ['repo:zed/zeta', 'Zed/zeta', ['c']],
    ['repo:', 'No GitHub repository', ['d']],
    ['complete', 'Complete', ['f']],
  ])
})

it('groups by machine, A to Z by name, keyed by machine id', () => {
  expect(shape(activitySections(rows, 'machine', none))).toEqual([
    ['machine:three', 'attic', ['d']],
    ['machine:two', 'Build-box', ['b', 'e']],
    ['machine:one', 'studio-mac', ['a', 'c']],
    ['complete', 'Complete', ['f']],
  ])
})

it('keeps the order rows arrive in, lifting ranked rows within their section', () => {
  const pinned = (r: ActivityRow) => (r.session.id === 'e' ? 2 : 0)
  expect(shape(activitySections(rows, 'machine', pinned))[1]).toEqual(['machine:two', 'Build-box', ['e', 'b']])
})

it('leaves no section for a machine or repository with no open sessions', () => {
  expect(activitySections([row('x', 'one', { archived: true })], 'repo', none).map((s) => s.id)).toEqual(['complete'])
})

it('folds only Complete by default', () => {
  expect(['active', 'idle', 'repo:x', 'machine:one'].map(foldedByDefault)).toEqual([false, false, false, false])
  expect(foldedByDefault('complete')).toBe(true)
})
