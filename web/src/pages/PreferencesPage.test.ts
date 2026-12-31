import { describe, expect, it } from 'vitest'
import { HARNESSES } from '../outpost/hosts'
import { agentOptions, shownAgent } from './PreferencesPage'

describe('the default agent', () => {
  it('offers the most headroom, then every harness', () => {
    expect(agentOptions()).toEqual([
      ['lowest-usage', 'Most headroom'],
      ['claude', 'Claude Code'],
      ['codex', 'Codex'],
      ['antigravity', 'Gemini'],
      ['grok', 'Grok'],
      ['opencode', 'OpenCode'],
      ['pi', 'Pi'],
    ])
    expect(agentOptions().map(([id]) => id)).toEqual(['lowest-usage', ...HARNESSES])
  })

  it('shows what was saved, Claude Code when nothing was, and the most headroom for one it does not know', () => {
    expect(shownAgent(undefined, agentOptions())).toBe('claude')
    expect(shownAgent('antigravity', agentOptions())).toBe('antigravity')
    expect(shownAgent('grok', agentOptions())).toBe('grok')
    expect(shownAgent('pi', agentOptions())).toBe('pi')
    expect(shownAgent('a-newer-one' as never, agentOptions())).toBe('lowest-usage')
  })
})
