import { expect, it } from 'vitest'
import type { Item, ItemStatus } from '../outpost/sessions'
import { operatorNote } from './operatorNote'

const tool = (body: object, status: ItemStatus = 'completed'): Pick<Item, 'type' | 'status' | 'body'> => ({
  type: 'tool', status, body,
})

it('reads an info note and a steer note, and leaves the queued result off the row', () => {
  const info = operatorNote(tool({
    name: 'mcp__outpost-local__notify_operator', server: 'outpost-local',
    input: { kind: 'info', message: 'Agent v0.1.527 is live' },
    output: 'Notification queued.', isError: false,
  }))
  expect(info).toMatchObject({ kind: 'info', message: 'Agent v0.1.527 is live', label: 'Notified you', reason: '', failed: false, running: false })

  const steer = operatorNote(tool({
    name: 'notify_operator', server: 'outpost-local',
    input: { message: 'Come and look' },
    output: 'Notification queued.',
  }))
  expect(steer).toMatchObject({ kind: 'steer', label: 'Needs you', message: 'Come and look', reason: '' })
})

it('says the call is still sending, or that it did not send, and keeps the reason', () => {
  expect(operatorNote(tool({ name: 'notify_operator', input: { kind: 'info', message: 'Backup finished' } }, 'running'))?.label).toBe('Notifying you')
  const failed = operatorNote(tool({
    name: 'notify_operator',
    input: { kind: 'info', message: 'Backup finished' },
    output: 'nobody to notify: no phone',
    isError: true,
  }, 'failed'))
  expect(failed).toMatchObject({ label: 'Not sent', failed: true, reason: 'nobody to notify: no phone', message: 'Backup finished' })
  expect(operatorNote(tool({ name: 'notify_operator', input: { kind: 'steer' }, isError: true }))?.failed).toBe(true)
})

it('leaves every other tool alone', () => {
  expect(operatorNote(tool({ name: 'Read', input: { file_path: 'a.go' } }))).toBeNull()
  expect(operatorNote(tool({ name: 'mcp__github__list_issues', server: 'github', input: { repo: 'outpost' } }))).toBeNull()
  expect(operatorNote(tool({ name: 'mcp__outpost-local__sessions_list', server: 'outpost-local' }))).toBeNull()
  expect(operatorNote({ type: 'command', status: 'completed', body: { name: 'notify_operator' } })).toBeNull()
})
