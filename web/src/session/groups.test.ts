import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { api } from '../auth'

vi.mock('../auth', () => ({ api: vi.fn() }))

let changed: (() => void) | undefined
vi.mock('../outpost/relay', () => ({
  onGroupsChanged: (fn: () => void) => {
    changed = fn
    return () => {}
  },
}))

const group = { id: 'grp_1', name: 'Outpost', revision: 'rev_1', createdAt: '', updatedAt: '' }
let members: { groupId: string; hostId: string; sessionId: string }[]
let reads: number
let release: (() => void)[]
/** Reads wait for the test to let them answer, so the test can land changes while one is on its way. */
let holdReads: boolean

beforeEach(() => {
  members = []
  reads = 0
  release = []
  holdReads = false
  vi.mocked(api).mockImplementation(async (path, init) => {
    if (path === '/api/v1/groups' && !init?.method) {
      reads++
      if (holdReads) await new Promise<void>((r) => release.push(r))
      return Response.json({ groups: [group], members })
    }
    if (init?.method === 'PUT') {
      await new Promise<void>((r) => release.push(r))
      return new Response(null, { status: 204 })
    }
    throw new Error('unexpected ' + path)
  })
})

afterEach(() => {
  vi.clearAllMocks()
  vi.resetModules()
  changed = undefined
})

const tick = () => new Promise((r) => setTimeout(r, 0))
async function settle() {
  for (let i = 0; i < 20; i++) await tick()
}

it('reads the groups again when they change elsewhere, once for a burst', async () => {
  const groups = await import('./groups')
  // Nothing shows them yet: a notice reads nothing.
  changed!()
  await settle()
  expect(reads).toBe(0)

  await groups.reloadGroups()
  expect(reads).toBe(1)

  // Navi moves eight sessions into the group through MCP.
  members = Array.from({ length: 8 }, (_, i) => ({ groupId: 'grp_1', hostId: 'box1', sessionId: 'ses_' + i }))
  holdReads = true
  for (let i = 0; i < 8; i++) changed!()
  await settle()
  // One read on its way; the notices that came during it make one more, not seven.
  expect(reads).toBe(2)
  holdReads = false
  release.splice(0).forEach((r) => r())
  await settle()
  expect(reads).toBe(3)
  await settle()
  expect(reads).toBe(3)
})

it('waits for an edit made here before reading a change heard of meanwhile', async () => {
  const groups = await import('./groups')
  await groups.reloadGroups()
  expect(reads).toBe(1)
  const edit = groups.setGroupMember('box1', 'ses_1', 'grp_1')
  await tick()
  changed!()
  await settle()
  // The read would answer with the server as it was before the edit landed, so it waits.
  expect(reads).toBe(1)
  members = [{ groupId: 'grp_1', hostId: 'box1', sessionId: 'ses_1' }]
  release.splice(0).forEach((r) => r())
  await edit
  await settle()
  expect(reads).toBe(2)
})
