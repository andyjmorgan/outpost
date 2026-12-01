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
  /** A renamed file's previous path, where it is known. */
  oldPath?: string
}

export interface GitState {
  isRepo: boolean
  branch?: string
  /** The repository's top folder: the files' paths are relative to it. */
  root?: string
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
  const status = await conn.call<{ isRepo: boolean; branch?: string; root?: string; files?: { path: string; index: string; worktree: string }[] }>('git.status', args)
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
    root: status.root,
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

const MAX_FILE_BYTES = 262_144

/** A changed file as it is now in the working tree: its text, or a note saying why there is none. */
export async function readWorkingFile(conn: HostConnection, root: string, path: string): Promise<{ text: string; note?: string } | { text?: undefined; note: string }> {
  const r = await conn.call<{ content: string; exists: boolean; size: number; truncated: boolean }>('files.read', { path: `${root.replace(/\/+$/, '')}/${path}`, allowOutsideHome: true, maxBytes: MAX_FILE_BYTES })
  if (!r.exists) return { note: 'This file is not there any more.' }
  if (r.content.includes('\u0000')) return { note: `Not text (${r.size.toLocaleString()} bytes).` }
  return { text: r.content, note: r.truncated ? `Showing the first 256 KiB of ${r.size.toLocaleString()} bytes.` : undefined }
}

/** What one commit changed, against its parent: its files, and each file's diff when it fits. */
export interface CommitChanges {
  files: ChangedFile[]
  additions: number
  deletions: number
  /** Each file's diff, by path, unless the commit's diff was too long to read whole. */
  diffs: Map<string, string> | null
}

const MAX_COMMIT_BYTES = 400_000

/** A path as git writes it in a diff header: C-quoted when it holds odd characters. */
function unquote(raw: string): string {
  const p = raw.replace(/\t$/, '')
  if (!p.startsWith('"')) return p
  const bytes: number[] = []
  const ESC: Record<string, number> = { n: 10, t: 9, r: 13, '"': 34, '\\': 92, a: 7, b: 8, f: 12, v: 11 }
  for (let i = 1; i < p.length - 1; i++) {
    if (p[i] !== '\\') {
      bytes.push(...new TextEncoder().encode(p[i]))
      continue
    }
    const oct = /^[0-7]{3}/.exec(p.slice(i + 1))
    if (oct) {
      bytes.push(parseInt(oct[0], 8))
      i += 3
    } else {
      bytes.push(ESC[p[i + 1]] ?? p.charCodeAt(i + 1))
      i++
    }
  }
  return new TextDecoder().decode(new Uint8Array(bytes))
}

/** A file's part of a diff for the panel: its hunks, or, with none, what its header says changed. */
function body(chunk: string): string {
  // What the header says beyond the paths (a mode change, a rename, a binary file), then the hunks.
  const at = chunk.search(/^@@/m)
  const head = (at < 0 ? chunk : chunk.slice(0, at))
    .split('\n')
    .filter((l) => l && !/^(diff --git|index |--- |\+\+\+ )/.test(l))
  const hunks = at < 0 ? [] : [chunk.slice(at).replace(/\n$/, '')]
  return [...head, ...hunks].join('\n')
}

/** A whole diff cut into its files, each found by the path it has after the change. */
export function splitDiff(diff: string): Map<string, { text: string; kind: string }> {
  const out = new Map<string, { text: string; kind: string }>()
  for (const chunk of diff.split(/^(?=diff --git )/m)) {
    if (!chunk.startsWith('diff --git ')) continue
    const stop = chunk.search(/^(@@|Binary files|GIT binary patch)/m)
    const header = stop < 0 ? chunk : chunk.slice(0, stop)
    const plus = /^\+\+\+ (.*)$/m.exec(header)?.[1]
    const to = plus && plus !== '/dev/null' ? unquote(plus).replace(/^b\//, '') : (() => {
      const renamed = /^rename to (.*)$/m.exec(header)?.[1]
      if (renamed) return unquote(renamed)
      const line = /^diff --git (.*)$/m.exec(header)?.[1] ?? ''
      const quoted = /"b\/(?:[^"\\]|\\.)*"$/.exec(line)?.[0]
      return quoted ? unquote(quoted).replace(/^b\//, '') : / b\/(.*)$/.exec(line)?.[1]
    })()
    if (!to) continue
    const kind = /^new file mode/m.test(header) ? 'added' : /^deleted file mode/m.test(header) ? 'deleted' : /^rename from/m.test(header) ? 'renamed' : 'modified'
    out.set(to, { text: body(chunk), kind })
  }
  return out
}

export async function commitChanges(conn: HostConnection, cwd: string, sha: string): Promise<CommitChanges> {
  const res = await conn.call<{ isRepo: boolean; diff?: string; truncated?: boolean; files?: { path: string; oldPath?: string; additions: number; deletions: number }[] }>('git.diff', {
    cwd,
    allowOutsideHome: true,
    head: sha,
    stat: true,
    maxBytes: MAX_COMMIT_BYTES,
  })
  if (!res.isRepo) throw new Error('not a repository')
  const parts = splitDiff(res.diff ?? '')
  const files = (res.files ?? []).map((f) => ({ path: f.path, oldPath: f.oldPath, kind: f.oldPath ? 'renamed' : parts.get(f.path)?.kind ?? 'modified', additions: f.additions, deletions: f.deletions }))
  return {
    files,
    additions: files.reduce((n, f) => n + f.additions, 0),
    deletions: files.reduce((n, f) => n + f.deletions, 0),
    diffs: res.truncated ? null : new Map([...parts].map(([path, p]) => [path, p.text])),
  }
}

/** One file's changes in one commit, against its parent. */
export async function commitFileDiff(conn: HostConnection, cwd: string, sha: string, path: string): Promise<string> {
  const res = await conn.call<{ diff?: string; truncated?: boolean }>('git.diff', { cwd, allowOutsideHome: true, head: sha, path, maxBytes: MAX_COMMIT_BYTES })
  // One file, so all of it is that file's, whatever its path looks like.
  const text = body(res.diff ?? '')
  return text + (res.truncated ? '\n… the rest is too long to show' : '')
}
