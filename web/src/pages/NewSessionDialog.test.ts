import { describe, expect, it } from 'vitest'
import { GITHUB_CAPABILITY } from '../outpost/github'
import type { HostInfo } from '../outpost/hosts'
import { agentFor, canOfferGitHub, defaultSessionBranch, harnessesOf, validBranch, worktreePath } from './NewSessionDialog'

describe('NewSessionDialog branch defaults', () => {
  it('uses an agent-neutral outpost/ prefix and places the leaf in .claude/worktrees', () => {
    const branch = defaultSessionBranch('8d50aa')
    expect(branch).toBe('outpost/session-8d50aa')
    expect(validBranch(branch)).toBe(true)
    expect(worktreePath('/home/u/repo/', branch)).toBe('/home/u/repo/.claude/worktrees/session-8d50aa')
    expect(worktreePath('C:\\Users\\me\\repo\\', branch)).toBe('C:\\Users\\me\\repo\\.claude\\worktrees\\session-8d50aa')
    expect(worktreePath('\\\\server\\share\\repo', branch)).toBe('\\\\server\\share\\repo\\.claude\\worktrees\\session-8d50aa')
  })
})

describe('canOfferGitHub', () => {
  const caps = [GITHUB_CAPABILITY]

  it('hides GitHub when the account has not connected the integration', () => {
    expect(canOfferGitHub(true, { available: true, connected: false }, caps)).toBe(false)
    expect(canOfferGitHub(true, { available: true, connected: false, needsReconnect: false }, caps)).toBe(false)
  })

  it('hides GitHub when the feature flag, server OAuth app, status, or machine capability is missing', () => {
    expect(canOfferGitHub(false, { available: true, connected: true }, caps)).toBe(false)
    expect(canOfferGitHub(true, null, caps)).toBe(false)
    expect(canOfferGitHub(true, { available: false, connected: true }, caps)).toBe(false)
    expect(canOfferGitHub(true, { available: true, connected: true }, [])).toBe(false)
    expect(canOfferGitHub(true, { available: true, connected: true }, undefined)).toBe(false)
  })

  it('offers GitHub when connected or awaiting reconnect on a capable machine', () => {
    expect(canOfferGitHub(true, { available: true, connected: true }, caps)).toBe(true)
    expect(canOfferGitHub(true, { available: true, connected: false, needsReconnect: true, login: 'octo' }, caps)).toBe(true)
  })
})

describe('harnessesOf', () => {
  const modes = ['full-access', 'auto', 'accept-edits', 'ask'] as const
  const machine = (grok?: { version: string; permissionModes?: typeof modes }) =>
    ({ scopes: [], host: { claude: { version: '2.1.0' }, codex: { version: '0.170.0' }, grok } }) as unknown as HostInfo
  const ids = (info: HostInfo | null, flag: boolean) => harnessesOf(info, flag).map((h) => h.id)

  it('leaves Grok out while its switch is off, whatever the machine reports', () => {
    expect(ids(machine({ version: '2.0.15', permissionModes: modes }), false)).toEqual(['claude', 'codex'])
    expect(harnessesOf(machine({ version: '2.0.15', permissionModes: modes }), false)).toEqual(harnessesOf(machine(), false))
  })

  it('offers Grok with its five modes when the switch is on and the machine can run it', () => {
    const grok = harnessesOf(machine({ version: '2.0.15', permissionModes: modes }), true).find((h) => h.id === 'grok')
    expect(grok).toMatchObject({ name: 'Grok', version: '2.0.15', installed: true, supported: true })
    expect(grok?.modes.map((m) => m.id)).toEqual(['full-access', 'auto', 'accept-edits', 'ask', 'plan'])
  })

  it('leaves out a Grok CLI too old to drive, and a machine without one', () => {
    expect(ids(machine({ version: '2.0.3' }), true)).toEqual(['claude', 'codex'])
    expect(ids(machine(), true)).toEqual(['claude', 'codex'])
    expect(ids(null, true)).toEqual(['claude', 'codex'])
  })
})

describe('agentFor', () => {
  const both = ['claude', 'codex'] as const
  const all = ['claude', 'codex', 'antigravity', 'grok'] as const

  it('starts with the default agent where the machine offers it, Claude Code when there is none', () => {
    expect(agentFor(undefined, 'antigravity', all)).toBe('antigravity')
    expect(agentFor(undefined, 'grok', all)).toBe('grok')
    expect(agentFor(undefined, 'codex', both)).toBe('codex')
    expect(agentFor(undefined, undefined, both)).toBe('claude')
    expect(agentFor(undefined, 'lowest-usage', both)).toBe('lowest-usage')
  })

  it('takes the most headroom on a machine without the default agent', () => {
    expect(agentFor(undefined, 'antigravity', both)).toBe('lowest-usage')
    expect(agentFor(undefined, 'grok', both)).toBe('lowest-usage')
    expect(agentFor(undefined, 'codex', ['claude'])).toBe('lowest-usage')
    expect(agentFor(undefined, undefined, ['codex'])).toBe('lowest-usage')
    // Before the machine answers, or with nothing installed, there is nothing to choose.
    expect(agentFor(undefined, 'antigravity', [])).toBe('lowest-usage')
  })

  it('keeps a pick the machine offers, and otherwise falls back as the default would', () => {
    expect(agentFor('codex', 'antigravity', both)).toBe('codex')
    expect(agentFor('antigravity', 'codex', both)).toBe('codex')
    expect(agentFor('grok', 'antigravity', both)).toBe('lowest-usage')
    expect(agentFor('grok', 'lowest-usage', both)).toBe('lowest-usage')
  })
})
describe('OpenCode sessions', () => {
  it('requires an installed CLI with advertised permission modes', () => {
    const choices = (permissionModes?: ('ask' | 'auto')[], enabled = true) => harnessesOf({
      host: { opencode: { version: '1.19.6', permissionModes } }, scopes: [],
    } as unknown as HostInfo, false, enabled)
    expect(choices(['ask'], false).some(h => h.id === 'opencode')).toBe(false)
    expect(choices().some(h => h.id === 'opencode')).toBe(false)
    expect(choices(['ask', 'auto']).find(h => h.id === 'opencode')?.modes.map(m => m.id)).toEqual(['auto', 'ask', 'plan'])
  })
})
describe('Pi sessions', () => {
  it('requires an installed CLI with advertised permission modes', () => {
    const choices = (permissionModes?: ('ask' | 'auto')[], enabled = true) => harnessesOf({
      host: { pi: { version: '1.9.1', permissionModes } }, scopes: [],
    } as unknown as HostInfo, false, false, enabled)
    expect(choices(['ask'], false).some(h => h.id === 'pi')).toBe(false)
    expect(choices().some(h => h.id === 'pi')).toBe(false)
    expect(choices(['ask', 'auto']).find(h => h.id === 'pi')?.modes.map(m => m.id)).toEqual(['auto', 'ask', 'plan'])
  })
})
