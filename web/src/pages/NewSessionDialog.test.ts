import { describe, expect, it } from 'vitest'
import { defaultSessionBranch, validBranch, worktreePath } from './NewSessionDialog'

describe('NewSessionDialog branch defaults', () => {
  it('uses an agent-neutral outpost/ prefix and places the leaf in .claude/worktrees', () => {
    const branch = defaultSessionBranch('8d50aa')
    expect(branch).toBe('outpost/session-8d50aa')
    expect(validBranch(branch)).toBe(true)
    expect(worktreePath('/home/u/repo/', branch)).toBe('/home/u/repo/.claude/worktrees/session-8d50aa')
  })
})
