import type { HostConnection } from './connection'
import type { Session } from './sessions'

/** GitHub starts and local worktree starts both record the checkout owned by the session. */
export function sessionWorktree(session: Pick<Session, 'cwd' | 'git' | 'preparation'> | null | undefined) {
  const git = session?.git
  if (!git?.worktree || session?.preparation || git.worktree !== session?.cwd || git.repo === git.worktree) return undefined
  return { repo: git.repo, path: git.worktree }
}

/** Refresh ownership before cleanup, and let Git refuse dirty or locked worktrees. Never force. */
export async function removeSessionWorktree(conn: HostConnection, sessionId: string): Promise<void> {
  const snapshot = await conn.call('sessions.watch')
  try {
    const session = snapshot.sessions.find((s) => s.id === sessionId)
    const worktree = sessionWorktree(session)
    if (!session || !worktree) throw new Error('This session no longer has a worktree of its own.')
    if (!['idle', 'failed'].includes(session.status) || session.backgroundTasks?.length) {
      throw new Error('Stop the session and its background tasks before removing its worktree.')
    }
    if (snapshot.sessions.some((s) => s.id !== sessionId && (s.cwd === worktree.path || s.cwd.startsWith(worktree.path + '/')))) {
      throw new Error('Another session uses this worktree. Keep the folder when deleting this session.')
    }
    const result = await conn.call('git.worktreeRemove', { ...worktree, allowOutsideHome: true })
    if (!result.success) throw new Error(result.error || 'Git could not remove the worktree. Keep the folder or resolve its changes first.')
  } finally {
    await conn.call('subscription.cancel', { sub: snapshot.sub }).catch(() => {})
  }
}
