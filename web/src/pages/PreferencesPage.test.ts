import { describe, expect, it } from 'vitest'
import { HARNESSES } from '../outpost/hosts'
import { agentOptions, shownAgent } from './PreferencesPage'

describe('the default agent', () => {
  it('offers the most headroom, then every harness, OpenCode and Pi only with their switches on', () => {
    expect(agentOptions(true, true)).toEqual([
      ['lowest-usage', 'Most headroom'],
      ['claude', 'Claude Code'],
      ['codex', 'Codex'],
      ['antigravity', 'Gemini'],
      ['grok', 'Grok'],
      ['opencode', 'OpenCode'],
      ['pi', 'Pi'],
    ])
    expect(agentOptions().map(([id]) => id)).toEqual(['lowest-usage', 'claude', 'codex', 'antigravity', 'grok'])
    expect(agentOptions(true).map(([id]) => id)).toEqual(['lowest-usage', 'claude', 'codex', 'antigravity', 'grok', 'opencode'])
    expect(agentOptions(true, true).map(([id]) => id)).toEqual(['lowest-usage', ...HARNESSES])
  })

  it('shows what was saved, Claude Code when nothing was, and the most headroom for one not offered', () => {
    expect(shownAgent(undefined, agentOptions())).toBe('claude')
    expect(shownAgent('antigravity', agentOptions())).toBe('antigravity')
    expect(shownAgent('grok', agentOptions())).toBe('grok')
    expect(shownAgent('opencode', agentOptions(false))).toBe('lowest-usage')
    expect(shownAgent('opencode', agentOptions(true))).toBe('opencode')
    expect(shownAgent('pi', agentOptions(true))).toBe('lowest-usage')
    expect(shownAgent('pi', agentOptions(false, true))).toBe('pi')
  })
})
