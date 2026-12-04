import { describe, expect, it } from 'vitest'
import type { Item } from '../outpost/sessions'
import { rankTools } from './rankTools'

const KINDS = ['command', 'file_change', 'web_search', 'tool']
const keyOf = (i: Item) => (KINDS.includes(i.type) ? i.type : null)

const step = (type: string, status = 'completed') => ({ id: Math.random().toString(36), type, status }) as unknown as Item

describe('rankTools', () => {
  it('orders tools by use, most used first, and keeps three', () => {
    const items = [step('tool'), step('command'), step('command'), step('file_change'), step('web_search'), step('web_search'), step('web_search')]
    expect(rankTools(items, keyOf).map((t) => [t.key, t.count])).toEqual([
      ['web_search', 3],
      ['command', 2],
      ['tool', 1],
    ])
  })

  it('breaks a tie in favour of the tool used first', () => {
    expect(rankTools([step('file_change'), step('command'), step('command'), step('file_change')], keyOf).map((t) => t.key)).toEqual(['file_change', 'command'])
  })

  it('ignores thinking, plans and approvals', () => {
    expect(rankTools([step('reasoning'), step('plan'), step('request')], keyOf)).toEqual([])
  })

  it('keeps the five most-used tools in a run summary regardless of failure', () => {
    const items = ['read', 'search', 'edit', 'git', 'go', 'shell'].map(kind => step(kind))
    items.push(step('shell', 'failed'))
    expect(rankTools(items, item => item.type, 5).map(tool => tool.key)).toEqual(['shell', 'read', 'search', 'edit', 'git'])
  })
})
