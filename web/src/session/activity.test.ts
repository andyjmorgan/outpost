import { describe, expect, it } from 'vitest'
import { orderRows, sameHosts, sidebarAgents, sidebarAgentGroups, type Activity, type ActivityRow } from './activity'
import { needsYou } from '../outpost/sessions'

const row = (id: string, status: string, updatedAt: string) =>
  ({ hostId: 'h', machine: 'm', title: id, folder: '~', session: { id, status, updatedAt } }) as unknown as ActivityRow
const ids = (rows: ActivityRow[]) => rows.map((r) => r.session.id)

it('lists active sidebar agents before idle agents as their work changes', () => {
  const agent = (name: string, status: string) => {
    const r = row(name, status, '1')
    r.session.agent = { job: 'test', iconUrl: '', revision: '1' }
    return r
  }
  const background = agent('Bravo', 'idle')
  background.session.backgroundTasks = [{ id: 'bg', title: 'Build', kind: 'command' }]
  const archived = agent('Archived', 'running')
  archived.session.archivedAt = '2'
  const rows = [agent('Alpha', 'idle'), agent('Delta', 'waiting'), background, agent('Zulu', 'running'), archived, row('Session', 'running', '1')]
  expect(ids(sidebarAgents(rows))).toEqual(['Bravo', 'Delta', 'Zulu', 'Alpha'])
  background.session.backgroundTasks = []
  expect(ids(sidebarAgents(rows))).toEqual(['Delta', 'Zulu', 'Alpha', 'Bravo'])
})

it('promotes all favorites across hosts without a limit, excluding archived chats', () => {
  const agent = (hostId: string, id: string, day: number) => {
    const r = row(id, 'idle', '1')
    r.hostId = hostId
    r.session.agent = { job: '', iconUrl: '', revision: 'r', favoritedAt: `2026-12-0${day}T08:00:00Z` }
    return r
  }
  const first = agent('a', 'same', 3), second = agent('b', 'same', 3)
  const third = agent('a', 'third', 2), overflow = agent('a', 'fourth', 1)
  const archived = agent('b', 'done', 5)
  archived.session.archivedAt = 'later'
  const { favorites, active, idle } = sidebarAgentGroups([second, overflow, archived, third, first, row('session', 'idle', '1')])
  expect(favorites).toEqual([first, second, third, overflow])
  expect(active).toEqual([])
  expect(idle).toEqual([])
  delete second.session.agent!.favoritedAt
  expect(sidebarAgentGroups([second, third, first, overflow])).toEqual({ favorites: [first, third, overflow], active: [], idle: [second] })
})

it('keeps work, requests, failures and the selected chat above the sidebar disclosure without repeating favorites', () => {
  const agent = (name: string, status = 'idle') => {
    const r = row(name, status, '1')
    r.session.agent = { job: '', iconUrl: '', revision: 'r' }
    return r
  }
  const favorite = agent('Favorite', 'running')
  favorite.session.agent!.favoritedAt = '2026-12-01T00:00:00Z'
  const request = agent('Question')
  request.session.pendingRequest = { id: 'r', kind: 'question', createdAt: '1' }
  const background = agent('Build')
  background.session.backgroundTasks = [{ id: 'bg', title: 'Build', kind: 'command' }]
  const selected = agent('Selected')
  const sameID = { ...selected, hostId: 'other' }
  const working = agent('Working', 'running')
  const archived = agent('Archived', 'running')
  archived.session.archivedAt = '2'
  const rows = [favorite, working, request, background, selected, sameID, agent('Failed', 'failed'), agent('Starting', 'starting'), agent('Waiting', 'waiting'), agent('Idle'), archived]
  const groups = sidebarAgentGroups(rows, 'h/Selected')
  expect(ids(groups.favorites)).toEqual(['Favorite'])
  expect(ids(groups.active)).toEqual(['Build', 'Question', 'Starting', 'Waiting', 'Working', 'Failed', 'Selected'])
  expect(groups.idle).toEqual([rows[9], sameID])
  working.session.status = 'idle'
  expect(sidebarAgentGroups(rows).active).not.toContain(working)
  expect(sidebarAgentGroups(rows, 'h/Working').active).toContain(working)
})

describe('orderRows', () => {
  it('keeps active sessions where they landed as they move', () => {
    const pins = new Map<string, number>()
    expect(ids(orderRows([row('a', 'running', '1'), row('b', 'running', '2'), row('c', 'idle', '3')], pins))).toEqual(['b', 'a', 'c'])
    // a moves and flips to waiting: nothing reorders.
    expect(ids(orderRows([row('a', 'waiting', '9'), row('b', 'running', '2'), row('c', 'idle', '3')], pins))).toEqual(['b', 'a', 'c'])
  })

  it('lands a newly active session on top, then holds it', () => {
    const pins = new Map<string, number>()
    orderRows([row('a', 'running', '1'), row('b', 'running', '2'), row('c', 'idle', '3')], pins)
    expect(ids(orderRows([row('a', 'running', '5'), row('b', 'running', '6'), row('c', 'running', '4')], pins))).toEqual(['c', 'b', 'a'])
    expect(ids(orderRows([row('a', 'running', '9'), row('b', 'running', '6'), row('c', 'running', '4')], pins))).toEqual(['c', 'b', 'a'])
  })

  it('sends a session that stops back among the rest', () => {
    const pins = new Map<string, number>()
    orderRows([row('a', 'running', '1'), row('b', 'running', '2')], pins)
    expect(ids(orderRows([row('a', 'running', '1'), row('b', 'idle', '3'), row('c', 'failed', '0')], pins))).toEqual(['a', 'c', 'b'])
  })
})

describe('needs you', () => {
  it('ranks a session with a request open among the active ones, whatever its status says', () => {
    const asked = { ...row('q', 'idle', '0'), session: { ...row('q', 'idle', '0').session, pendingRequest: { id: 'r', kind: 'question', createdAt: '0' } } } as ActivityRow
    expect(ids(orderRows([row('a', 'idle', '5'), asked, row('b', 'failed', '1')], new Map()))).toEqual(['q', 'b', 'a'])
  })

  it('is any session waiting or with a request open', () => {
    expect(needsYou({ status: 'waiting', pendingRequest: null })).toBe(true)
    expect(needsYou({ status: 'idle', pendingRequest: { id: 'r', kind: 'question', createdAt: '0' } })).toBe(true)
    expect(needsYou({ status: 'idle', pendingRequest: null })).toBe(false)
    expect(needsYou({ status: 'running', pendingRequest: null })).toBe(false)
  })
})

it('publishes a machine again when anything it can do changed', () => {
  const host: Activity['hosts'][number] = {
    hostId: 'h', machine: 'm', gemini: true, geminiModes: ['ask', 'auto'], grok: false, manageAgents: true, favoriteAgents: true,
    deleteAgents: true, manageSchedules: true, pauseSchedules: false, terminal: true, remind: true,
  }
  expect(sameHosts([host], [{ ...host, geminiModes: ['ask', 'auto'] }])).toBe(true)
  // A newer agent that keeps a paused schedule, a CLI installed since, a mode a CLI gained.
  expect(sameHosts([host], [{ ...host, pauseSchedules: true }])).toBe(false)
  expect(sameHosts([host], [{ ...host, grok: true, grokModes: ['ask'] }])).toBe(false)
  expect(sameHosts([host], [{ ...host, geminiModes: ['ask'] }])).toBe(false)
  expect(sameHosts([host], [{ ...host, machine: 'renamed' }])).toBe(false)
  expect(sameHosts([host], [host, host])).toBe(false)
})
