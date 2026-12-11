import { describe, expect, it } from 'vitest'
import { HARNESSES } from '../outpost/hosts'
import { agentOptions, shownAgent } from './PreferencesPage'

describe('the default agent', () => {
  it('offers the most headroom, then every harness, Grok, OpenCode and Pi only with their switches on', () => {
    expect(agentOptions(true, true, true)).toEqual([
      ['lowest-usage', 'Most headroom'],
      ['claude', 'Claude Code'],
      ['codex', 'Codex'],
      ['antigravity', 'Gemini'],
      ['grok', 'Grok'],
      ['opencode', 'OpenCode'],
      ['pi', 'Pi'],
    ])
    expect(agentOptions(false).map(([id]) => id)).toEqual(['lowest-usage', 'claude', 'codex', 'antigravity'])
    expect(agentOptions(true, true).map(([id]) => id)).toEqual(['lowest-usage', 'claude', 'codex', 'antigravity', 'grok', 'opencode'])
    expect(agentOptions(true, true, true).map(([id]) => id)).toEqual(['lowest-usage', ...HARNESSES])
  })

  it('shows what was saved, Claude Code when nothing was, and the most headroom for one not offered', () => {
    expect(shownAgent(undefined, agentOptions(false))).toBe('claude')
    expect(shownAgent('antigravity', agentOptions(false))).toBe('antigravity')
    expect(shownAgent('grok', agentOptions(true, true))).toBe('grok')
    expect(shownAgent('grok', agentOptions(false))).toBe('lowest-usage')
    expect(shownAgent('opencode', agentOptions(true, false))).toBe('lowest-usage')
    expect(shownAgent('opencode', agentOptions(false, true))).toBe('opencode')
    expect(shownAgent('pi', agentOptions(true, true))).toBe('lowest-usage')
    expect(shownAgent('pi', agentOptions(false, false, true))).toBe('pi')
  })
})
