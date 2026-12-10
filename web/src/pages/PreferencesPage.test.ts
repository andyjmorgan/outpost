import { describe, expect, it } from 'vitest'
import { HARNESSES } from '../outpost/hosts'
import { agentOptions, shownAgent } from './PreferencesPage'

describe('the default agent', () => {
  it('offers every harness and the most headroom, Grok only with its switch on', () => {
    expect(agentOptions(true, true)).toEqual([
      ['claude', 'Claude Code'],
      ['codex', 'Codex'],
      ['antigravity', 'Gemini'],
      ['grok', 'Grok'],
      ['opencode', 'OpenCode'],
      ['lowest-usage', 'Most headroom'],
    ])
    expect(agentOptions(false).map(([id]) => id)).toEqual(['claude', 'codex', 'antigravity', 'lowest-usage'])
    expect(agentOptions(true, true).map(([id]) => id)).toEqual([...HARNESSES, 'lowest-usage'])
  })

  it('shows what was saved, Claude Code when nothing was, and the most headroom for one not offered', () => {
    expect(shownAgent(undefined, agentOptions(false))).toBe('claude')
    expect(shownAgent('antigravity', agentOptions(false))).toBe('antigravity')
    expect(shownAgent('grok', agentOptions(true, true))).toBe('grok')
    expect(shownAgent('grok', agentOptions(false))).toBe('lowest-usage')
    expect(shownAgent('opencode', agentOptions(true, false))).toBe('lowest-usage')
    expect(shownAgent('opencode', agentOptions(false, true))).toBe('opencode')
  })
})
