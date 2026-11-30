// What git says about a session's folder, read from the machine: the branch, whether it is a
// linked worktree, and what has changed since the last commit.

import { useEffect, useState } from 'react'
import type { HostConnection } from '../outpost/connection'

export interface ChangedFile {
  path: string
  /** added | modified | deleted | renamed | untracked */
  kind: string
  additions: number
  deletions: number
}

export interface GitState {
  isRepo: boolean
  branch?: string
  worktree?: boolean
  files: ChangedFile[]
  additions: number
  deletions: number
}

const kindOf = (index: string, worktree: string) => {
  const c = (worktree.trim() || index.trim() || '?')[0]
  return { '?': 'untracked', A: 'added', D: 'deleted', R: 'renamed', C: 'added' }[c] ?? 'modified'
}

async function read(conn: HostConnection, cwd: string): Promise<GitState> {
  const args = { cwd, allowOutsideHome: true }
  const status = await conn.call<{ isRepo: boolean; branch?: string; files?: { path: string; index: string; worktree: string }[] }>('git.status', args)
  if (!status.isRepo) return { isRepo: false, files: [], additions: 0, deletions: 0 }
  const [diff, info] = await Promise.all([
    // Against HEAD, so staged and unstaged changes both count.
    conn.call<{ files?: { path: string; additions: number; deletions: number }[] }>('git.diff', { ...args, base: 'HEAD', stat: true, maxBytes: 1 }).catch(() => ({ files: [] })),
    conn.call<{ worktree?: string | null }>('git.info', { path: cwd, allowOutsideHome: true }).catch(() => ({ worktree: null })),
  ])
  const lines = new Map((diff.files ?? []).map((f) => [f.path, f]))
  const files = (status.files ?? []).map((f) => ({ path: f.path, kind: kindOf(f.index, f.worktree), additions: lines.get(f.path)?.additions ?? 0, deletions: lines.get(f.path)?.deletions ?? 0 }))
  return {
    isRepo: true,
    branch: status.branch,
    worktree: !!info.worktree,
    files,
    additions: files.reduce((n, f) => n + f.additions, 0),
    deletions: files.reduce((n, f) => n + f.deletions, 0),
  }
}

/** Git's view of a folder, read again whenever `stamp` changes (a turn ended, a file was edited). */
export function useGit(conn: HostConnection | undefined, cwd: string | undefined, stamp: string): GitState | null {
  const [state, setState] = useState<GitState | null>(null)
  useEffect(() => {
    if (!conn || !cwd) return
    let live = true
    // A turn that edits ten files changes the stamp ten times; one read after it settles.
    const timer = setTimeout(() => {
      read(conn, cwd).then(
        (s) => live && setState(s),
        () => {},
      )
    }, 600)
    return () => {
      live = false
      clearTimeout(timer)
    }
  }, [conn, cwd, stamp])
  return state
}

/** One file's changes against the last commit, as a unified diff. */
export async function fileDiff(conn: HostConnection, cwd: string, path: string): Promise<string> {
  const res = await conn.call<{ diff?: string; truncated?: boolean }>('git.diff', { cwd, allowOutsideHome: true, base: 'HEAD', path, maxBytes: 400_000 })
  return (res.diff ?? '') + (res.truncated ? '\n… the rest is too long to show' : '')
}
