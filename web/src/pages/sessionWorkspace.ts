import { accountSubject } from '../auth'
import { isAbsolutePath } from '../fabric/host'

// The last successful launch on this device. Remember a destination for each machine,
// never the prompt, permissions, generated branch or worktree directory.
export interface Workspace {
  origin: 'folder' | 'github'
  folder?: string
  repo?: string
  base?: string
  worktree: boolean
  groupId?: string
}

const key = () => 'outpost.sessionWorkspace.' + accountSubject()

export function lastMachine(): string | undefined {
  try {
    return localStorage.getItem(key()) || undefined
  } catch {
    return undefined
  }
}

export function readWorkspace(hostId?: string): Workspace | undefined {
  if (!hostId) return
  try {
    const w = JSON.parse(localStorage.getItem(key() + '/' + hostId) ?? 'null')
    if (w?.origin !== 'folder' && w?.origin !== 'github') return
    const folder = typeof w.folder === 'string' && isAbsolutePath(w.folder) ? w.folder : undefined
    const repo = typeof w.repo === 'string' ? w.repo : undefined
    if (w.origin === 'folder' ? !folder : !repo) return
    return {
      origin: w.origin, folder, repo,
      worktree: w.worktree === true,
      base: typeof w.base === 'string' ? w.base : undefined,
      groupId: typeof w.groupId === 'string' ? w.groupId : undefined,
    }
  } catch {
    return undefined
  }
}

export function rememberWorkspace(hostId: string, workspace: Workspace) {
  try {
    localStorage.setItem(key() + '/' + hostId, JSON.stringify(workspace))
    localStorage.setItem(key(), hostId)
  } catch {
    // A private window or a full store must not interrupt a successful launch.
  }
}
