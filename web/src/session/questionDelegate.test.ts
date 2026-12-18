import { describe, expect, it } from 'vitest'
import type { ActivityRow } from './activity'
import { canDecide, chosenDelegate, delegateChoices, delegateFromMenu, delegateMenu, handoverMessage } from './questionDelegate'

const row = (hostId: string, machine: string, id: string, title: string, extra: Record<string, unknown> = { agent: { name: title } }) =>
  ({ hostId, machine, title, folder: '', session: { id, ...extra } }) as unknown as ActivityRow

const rows = [
  row('m1', 'build-box', 'agent_sre', 'SRE'),
  row('m2', 'studio-mac', 'agent_navi', 'Navi'),
  row('m1', 'build-box', 'ses_work', 'Fix the build', {}),
  row('m1', 'build-box', 'agent_old', 'Retired', { agent: { name: 'Retired' }, archivedAt: '2026-12-01T00:00:00Z' }),
]

describe('the agent that may decide for you', () => {
  it('is chosen among the named agents on the machines that are online', () => {
    expect(delegateChoices(rows)).toEqual([
      { hostId: 'm2', sessionId: 'agent_navi', name: 'Navi', machine: 'studio-mac' },
      { hostId: 'm1', sessionId: 'agent_sre', name: 'SRE', machine: 'build-box' },
    ])
  })

  it('is named by its machine, never by the preference', () => {
    expect(chosenDelegate({ hostId: 'm2', sessionId: 'agent_navi' }, rows)).toEqual({ hostId: 'm2', sessionId: 'agent_navi', name: 'Navi' })
  })

  it('is nobody when none is chosen, or the one chosen is gone or offline', () => {
    expect(chosenDelegate(undefined, rows)).toBeUndefined()
    expect(chosenDelegate(null, rows)).toBeUndefined()
    expect(chosenDelegate({ hostId: 'm3', sessionId: 'agent_navi' }, rows)).toBeUndefined()
    expect(chosenDelegate({ hostId: 'm1', sessionId: 'agent_old' }, rows)).toBeUndefined()
    expect(chosenDelegate({ hostId: 'm1', sessionId: 'ses_work' }, rows)).toBeUndefined()
  })

  it('is picked from a menu that starts with nobody and keeps a choice whose machine is away', () => {
    expect(delegateMenu(undefined, rows, true)).toEqual({ value: '', options: [['', 'Nobody'], ['m2\nagent_navi', 'Navi'], ['m1\nagent_sre', 'SRE']] })
    expect(delegateMenu({ hostId: 'm2', sessionId: 'agent_navi' }, rows, true).value).toBe('m2\nagent_navi')
    const away = delegateMenu({ hostId: 'm3', sessionId: 'agent_scout' }, rows, true)
    expect(away.value).toBe('m3\nagent_scout')
    expect(away.options.at(-1)).toEqual(['m3\nagent_scout', 'An agent that is not online'])
    expect(delegateMenu({ hostId: 'm3', sessionId: 'agent_scout' }, [], false).options.at(-1)?.[1]).toBe('Loading…')
    // Two agents with one name are told apart by their machines.
    const twins = delegateMenu(undefined, [...rows, row('m3', 'attic-box', 'agent_navi2', 'Navi')], true).options.map(([, label]) => label)
    expect(twins).toEqual(['Nobody', 'Navi on attic-box', 'Navi on studio-mac', 'SRE'])
    expect(delegateFromMenu('m2\nagent_navi')).toEqual({ hostId: 'm2', sessionId: 'agent_navi' })
    expect(delegateFromMenu('')).toBeNull()
  })

  it('never decides its own question', () => {
    const navi = chosenDelegate({ hostId: 'm2', sessionId: 'agent_navi' }, rows)
    expect(canDecide(navi, { sessionId: 'agent_sre' })).toBe(true)
    expect(canDecide(navi, { sessionId: 'agent_navi' })).toBe(false)
    expect(canDecide(undefined, { sessionId: 'agent_sre' })).toBe(false)
  })

  it('is told where the question is and that the answer is its own', () => {
    const text = handoverMessage({ id: 'qst_1', title: 'Retire the old backup target?' }, 'SRE', 'build-box', 'm1')
    expect(text).toContain('"Retire the old backup target?", asked by SRE on build-box')
    expect(text).toContain('question_read (machine m1, id qst_1)')
    expect(text).toContain('recorded as yours, not mine')
    // Nothing in it reads as the machine's own answer block.
    expect(text).not.toContain('<outpost-answer')
  })
})
