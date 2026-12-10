import { describe, expect, it } from 'vitest'
import { agentStartMode, modesForHarness, resolveMode } from './modes'

describe('modesForHarness', () => {
  it('offers all modes for Claude and all except Plan for Codex', () => {
    expect(modesForHarness('claude').map((m) => m.id)).toEqual(['full-access', 'auto', 'accept-edits', 'ask', 'plan'])
    expect(modesForHarness('codex').map((m) => m.id)).toEqual(['full-access', 'auto', 'accept-edits', 'ask'])
  })

  it('offers all modes including Plan for Gemini when the host supports Ask and Auto', () => {
    expect(modesForHarness('antigravity', ['full-access', 'auto', 'accept-edits', 'ask']).map((m) => m.id)).toEqual([
      'full-access',
      'auto',
      'accept-edits',
      'ask',
      'plan',
    ])
  })

  it('omits Auto for Gemini when the host CLI predates Auto mode', () => {
    expect(modesForHarness('antigravity', ['full-access', 'accept-edits', 'ask']).map((m) => m.id)).toEqual([
      'full-access',
      'accept-edits',
      'ask',
      'plan',
    ])
  })

  it('limits Gemini to Full access on an older host that only advertises full-access', () => {
    expect(modesForHarness('antigravity', ['full-access']).map((m) => m.id)).toEqual(['full-access'])
  })
})

describe('modesForHarness for Grok', () => {
  it('offers all four modes and Plan on a host that can run it', () => {
    const all = ['full-access', 'auto', 'accept-edits', 'ask', 'plan']
    expect(modesForHarness('grok', ['full-access', 'auto', 'accept-edits', 'ask']).map((m) => m.id)).toEqual(all)
    // A session is shown before its machine has said what it runs.
    expect(modesForHarness('grok').map((m) => m.id)).toEqual(all)
  })

  it('follows a host that advertises fewer', () => {
    expect(modesForHarness('grok', ['full-access', 'accept-edits']).map((m) => m.id)).toEqual(['full-access', 'accept-edits'])
  })
})

describe('resolveMode', () => {
  it('inherits every saved default permission mode on a capable Gemini host', () => {
    const gemini = modesForHarness('antigravity', ['full-access', 'auto', 'accept-edits', 'ask'])
    for (const id of ['full-access', 'auto', 'accept-edits', 'ask', 'plan']) {
      expect(resolveMode(gemini, id)?.id).toBe(id)
    }
  })

  it('falls back safely from Plan to Ask on Codex and from unavailable Auto to Ask', () => {
    expect(resolveMode(modesForHarness('codex'), 'plan')?.id).toBe('ask')
    expect(resolveMode(modesForHarness('antigravity', ['full-access', 'accept-edits', 'ask']), 'auto')?.id).toBe('ask')
  })

  it('inherits Full access on a legacy full-access-only host without escalating restricted defaults', () => {
    const legacy = modesForHarness('antigravity', ['full-access'])
    expect(resolveMode(legacy, 'full-access')?.id).toBe('full-access')
    expect(resolveMode(legacy, 'ask')).toBeUndefined()
    expect(resolveMode(legacy, 'accept-edits')).toBeUndefined()
    expect(resolveMode(legacy, 'auto')).toBeUndefined()
  })
})

describe('agentStartMode', () => {
  it('starts a new agent in full access where the machine offers it', () => {
    expect(agentStartMode(modesForHarness('claude'))?.id).toBe('full-access')
    expect(agentStartMode(modesForHarness('codex'))?.id).toBe('full-access')
    expect(agentStartMode(modesForHarness('antigravity', ['full-access', 'accept-edits', 'ask']))?.id).toBe('full-access')
  })

  it('falls back to the most permissive mode on offer', () => {
    expect(agentStartMode(modesForHarness('antigravity', ['auto', 'accept-edits', 'ask']))?.id).toBe('auto')
    expect(agentStartMode(modesForHarness('grok', ['accept-edits', 'ask']))?.id).toBe('accept-edits')
    expect(agentStartMode(modesForHarness('grok', ['ask']))?.id).toBe('ask')
  })

  it('never starts a new agent in Plan', () => {
    expect(agentStartMode(modesForHarness('antigravity', ['ask']))?.plan).toBeFalsy()
  })
})
