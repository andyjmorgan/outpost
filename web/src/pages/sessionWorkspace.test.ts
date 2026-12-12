import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { lastMachine, readWorkspace, rememberWorkspace, type Workspace } from './sessionWorkspace'

let subject = 'alice'
vi.mock('../auth', () => ({ accountSubject: () => subject }))

const local: Workspace = { origin: 'folder', folder: '/code', worktree: true, base: 'published origin/main', groupId: 'mobile' }
const remote: Workspace = { origin: 'github', repo: 'org/project', base: 'development', worktree: false }
const store = new Map<string, string>()

beforeEach(() => {
  subject = 'alice'
  store.clear()
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => store.get(key) ?? null,
    setItem: (key: string, value: string) => store.set(key, value),
  })
})

afterEach(() => vi.unstubAllGlobals())

describe('remembered session workspaces', () => {
  it('keeps the most recent machine and a workspace per machine for this account', () => {
    expect(lastMachine()).toBeUndefined()
    rememberWorkspace('laptop', local)
    rememberWorkspace('desk', remote)
    expect(lastMachine()).toBe('desk')
    expect(readWorkspace('laptop')).toEqual(local)
    expect(readWorkspace('desk')).toEqual(remote)
    subject = 'bob'
    expect(lastMachine()).toBeUndefined()
    expect(readWorkspace('desk')).toBeUndefined()
  })

  it('can turn off worktrees and clear a group', () => {
    rememberWorkspace('desk', local)
    rememberWorkspace('desk', { origin: 'folder', folder: 'C:\\work', worktree: false })
    expect(readWorkspace('desk')).toEqual({ origin: 'folder', folder: 'C:\\work', worktree: false })
  })

  it('ignores malformed data and incomplete destinations', () => {
    rememberWorkspace('desk', local)
    const key = [...store.keys()].find(k => k.endsWith('/desk'))!
    for (const bad of ['{', 'null', '{"origin":"github"}', '{"origin":"folder","folder":"relative"}']) {
      store.set(key, bad)
      expect(readWorkspace('desk')).toBeUndefined()
    }
  })

  it('still opens and completes a session when storage is unavailable', () => {
    vi.stubGlobal('localStorage', undefined)
    expect(lastMachine()).toBeUndefined()
    expect(readWorkspace('desk')).toBeUndefined()
    expect(() => rememberWorkspace('desk', local)).not.toThrow()
  })
})
