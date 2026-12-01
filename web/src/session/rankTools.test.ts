import { describe, expect, it } from 'vitest'
import type { Item } from '../outpost/sessions'
import { rankTools } from './rankTools'

const step = (type: string, status = 'completed') => ({ id: Math.random().toString(36), type, status }) as unknown as Item

describe('rankTools', () => {
  it('orders tools by use, most used first, and keeps three', () => {
    const items = [step('tool'), step('command'), step('command'), step('file_change'), step('web_search'), step('web_search'), step('web_search')]
    expect(rankTools(items).map((t) => [t.kind, t.count])).toEqual([
      ['web_search', 3],
      ['command', 2],
      ['tool', 1],
    ])
  })

  it('breaks a tie in favour of the tool used first', () => {
    expect(rankTools([step('file_change'), step('command'), step('command'), step('file_change')]).map((t) => t.kind)).toEqual(['file_change', 'command'])
  })

  it('ignores thinking, plans and approvals', () => {
    expect(rankTools([step('reasoning'), step('plan'), step('request')])).toEqual([])
  })

  it('marks a tool failed once any of its calls failed', () => {
    const [command] = rankTools([step('command', 'failed'), step('command')])
    expect(command).toEqual({ kind: 'command', count: 2, failed: true })
  })
})
