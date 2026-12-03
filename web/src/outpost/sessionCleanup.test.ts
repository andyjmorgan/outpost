import { describe, expect, it, vi } from 'vitest'
import type { HostConnection } from './connection'
import type { Session } from './sessions'
import { removeSessionWorktree, sessionWorktree } from './sessionCleanup'

const repo = '/home/u/outpost/repos/acme/widget'
const path = repo + '/.claude/worktrees/topic'
const session = { id: 'one', cwd: path, git: { repo, worktree: path, branch: 'topic' }, status: 'idle', backgroundTasks: [] } as unknown as Session

function connection(sessions: Session[], result = { success: true, error: '' }) {
  const call = vi.fn(async (method: string) => {
    if (method === 'sessions.watch') return { sessions, sub: 'cleanup' }
    if (method === 'git.worktreeRemove') return result
    return {}
  })
  return { call, conn: { call } as unknown as HostConnection }
}

describe('session worktree cleanup', () => {
  it('offers the GitHub session checkout, never its shared clone or an ordinary folder', () => {
    expect(sessionWorktree(session)).toEqual({ repo, path })
    expect(sessionWorktree({ ...session, cwd: repo })).toBeUndefined()
    expect(sessionWorktree({ ...session, git: null })).toBeUndefined()
    expect(sessionWorktree({ ...session, git: { repo: path, worktree: path, branch: 'main' } })).toBeUndefined()
    expect(sessionWorktree({ ...session, preparation: {} as Session['preparation'] })).toBeUndefined()
  })

  it('refreshes sessions and removes only the checkout without force', async () => {
    const { call, conn } = connection([session])
    await removeSessionWorktree(conn, session.id)
    expect(call.mock.calls).toEqual([
      ['sessions.watch'],
      ['git.worktreeRemove', { repo, path, allowOutsideHome: true }],
      ['subscription.cancel', { sub: 'cleanup' }],
    ])
  })

  it.each(['starting', 'running', 'waiting'] as const)('refuses a %s session', async (status) => {
    const { call, conn } = connection([{ ...session, status }])
    await expect(removeSessionWorktree(conn, session.id)).rejects.toThrow('Stop the session')
    expect(call).not.toHaveBeenCalledWith('git.worktreeRemove', expect.anything())
    expect(call).toHaveBeenLastCalledWith('subscription.cancel', { sub: 'cleanup' })
  })

  it.each([path, path + '/src'])('keeps a checkout shared with another session in %s', async (cwd) => {
    const { call, conn } = connection([session, { ...session, id: 'fork', cwd }])
    await expect(removeSessionWorktree(conn, session.id)).rejects.toThrow('Another session')
    expect(call).not.toHaveBeenCalledWith('git.worktreeRemove', expect.anything())
  })

  it('keeps a checkout with a background task', async () => {
    const { conn } = connection([{ ...session, backgroundTasks: [{ id: 'task' }] } as Session])
    await expect(removeSessionWorktree(conn, session.id)).rejects.toThrow('background tasks')
  })

  it('reports Git refusals and releases the subscription without deleting the session', async () => {
    const { call, conn } = connection([session], { success: false, error: 'worktree contains modified or untracked files' })
    await expect(removeSessionWorktree(conn, session.id)).rejects.toThrow('modified or untracked')
    expect(call).toHaveBeenLastCalledWith('subscription.cancel', { sub: 'cleanup' })
    expect(call).not.toHaveBeenCalledWith('command', expect.anything())
  })
})
