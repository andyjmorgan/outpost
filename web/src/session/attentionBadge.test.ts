import { describe, expect, it } from 'vitest'
import { badgeTitle } from './attentionBadge'

describe('the tab title', () => {
  it('counts the sessions waiting', () => {
    expect(badgeTitle(0)).toBe('Outpost')
    expect(badgeTitle(1)).toBe('(1) Outpost')
    expect(badgeTitle(12)).toBe('(12) Outpost')
  })
})
