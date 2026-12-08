import { expect, it } from 'vitest'
import type { Activity, ActivityRow } from './activity'
import { activityFilterOptions, activityFilterSummary, activityRepositories, emptyActivityFilter, filterActivity, NO_REPOSITORY } from './activityFilters'

const row = (id: string, hostId: string, ...repositories: string[]): ActivityRow => ({
  hostId, machine: `Machine ${hostId}`, title: id, folder: '~/work',
  session: { id, harness: 'codex', status: 'idle', cwd: '/work', createdAt: '', updatedAt: '', repositories: repositories.map(github => ({ github })) } as ActivityRow['session'],
})
const rows = [row('a', 'one', 'org/outpost'), row('b', 'one', 'org/site'), row('c', 'two', 'org/site', 'org/outpost'), row('d', 'three')]
const ids = (result: ActivityRow[]) => result.map(r => r.session.id)

it('matches any selected machine and any selected repository, intersecting the categories', () => {
  expect(ids(filterActivity(rows, emptyActivityFilter()))).toEqual(['a', 'b', 'c', 'd'])
  expect(ids(filterActivity(rows, { machines: ['one', 'three'], repositories: [] }))).toEqual(['a', 'b', 'd'])
  expect(ids(filterActivity(rows, { machines: [], repositories: ['org/outpost', 'org/site'] }))).toEqual(['a', 'b', 'c'])
  expect(ids(filterActivity(rows, { machines: ['two'], repositories: ['org/outpost'] }))).toEqual(['c'])
  expect(filterActivity(rows, { machines: ['three'], repositories: ['org/outpost'] })).toEqual([])
})

it('includes sessions with no confirmed GitHub repository only when requested', () => {
  const local = row('local', 'one')
  local.session.repositories = [{ root: '/work/local' }]
  expect(ids(filterActivity([...rows, local], { machines: [], repositories: [NO_REPOSITORY, 'org/outpost'] }))).toEqual(['a', 'c', 'd', 'local'])
})

it('normalizes and deduplicates repository identities across machines and worktrees', () => {
  const same = row('same', 'two', 'ORG/Outpost', ' org/outpost ', '')
  expect(activityRepositories(same)).toEqual(['org/outpost'])
  const options = activityFilterOptions([...rows, same], [], emptyActivityFilter())
  expect(options.repositories.map(o => o.id)).toEqual(['org/outpost', 'org/site', NO_REPOSITORY])
})

it('never includes named agents or their repositories in Activity', () => {
  const agent = row('agent', 'one', 'org/agent-only')
  agent.session.agent = { job: 'test', iconUrl: '', revision: '1' }
  expect(ids(filterActivity([...rows, agent], emptyActivityFilter()))).toEqual(['a', 'b', 'c', 'd'])
  expect(activityFilterOptions([agent], [], emptyActivityFilter()).repositories).toEqual([])
})

it('offers machines without sessions and retains selected choices after they disappear', () => {
  const hosts = [{ hostId: 'empty', machine: 'Empty' }] as Activity['hosts']
  const options = activityFilterOptions([], hosts, { machines: ['gone'], repositories: ['org/gone', NO_REPOSITORY] })
  expect(options.machines.map(o => o.id)).toEqual(['empty', 'gone'])
  expect(options.repositories.map(o => o.id)).toEqual(['org/gone', NO_REPOSITORY])
})

it('summarizes actual values and disambiguates repositories sharing a name', () => {
  const options = activityFilterOptions([row('a', 'one', 'alpha/outpost', 'beta/outpost', 'alpha/site')], [], emptyActivityFilter())
  expect(activityFilterSummary(['alpha/site', 'alpha/outpost'], options.repositories)).toEqual({ short: 'site +1', full: 'alpha/site, alpha/outpost' })
  expect(activityFilterSummary(['alpha/outpost'], options.repositories).short).toBe('alpha/outpost')
  expect(activityFilterSummary([], options.repositories)).toEqual({ short: '', full: '' })
})

it('keeps only flagged sessions when asked, alongside the other filters', () => {
  const flagged = (r: ActivityRow) => ['a', 'c'].includes(r.session.id)
  expect(ids(filterActivity(rows, { machines: [], repositories: [], flagged: true }, flagged))).toEqual(['a', 'c'])
  expect(ids(filterActivity(rows, { machines: ['two'], repositories: [], flagged: true }, flagged))).toEqual(['c'])
  // Without a way to tell, nothing counts as flagged.
  expect(filterActivity(rows, { machines: [], repositories: [], flagged: true })).toEqual([])
})
