import { describe, expect, it } from 'vitest'
import { GITHUB_CAPABILITY } from '../outpost/github'
import { canOfferGitHub, defaultSessionBranch, validBranch, worktreePath } from './NewSessionDialog'

describe('NewSessionDialog branch defaults', () => {
  it('uses an agent-neutral outpost/ prefix and places the leaf in .claude/worktrees', () => {
    const branch = defaultSessionBranch('8d50aa')
    expect(branch).toBe('outpost/session-8d50aa')
    expect(validBranch(branch)).toBe(true)
    expect(worktreePath('/home/u/repo/', branch)).toBe('/home/u/repo/.claude/worktrees/session-8d50aa')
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
