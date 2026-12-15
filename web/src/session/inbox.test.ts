import { describe, expect, it } from 'vitest'
import type { Session } from '../outpost/sessions'
import { isUnreadWorker } from '../outpost/inbox'
import { buildInboxItems, filterInboxItems, inboxCounts, previewMarkdown, sessionItemKey } from './inbox'
import type { ActivityRow, InboxNoteRow } from './activity'

function row(id: string, overrides: Partial<Session> = {}): ActivityRow {
  const session: Session = {
    id,
    harness: 'claude',
    nativeId: null,
    title: `Session ${id}`,
    cwd: '/work/outpost',
    git: null,
    model: null,
    effort: null,
    mode: 'full-access',
    plan: false,
    status: 'idle',
    activeTurnId: null,
    pendingRequest: null,
    backgroundTasks: [],
    lastError: null,
    contextUsage: null,
    external: false,
    createdAt: '2026-12-15T10:00:00Z',
    updatedAt: '2026-12-15T10:00:00Z',
    archivedAt: null,
    ...overrides,
  }
  return { hostId: 'h1', machine: 'mac-studio', session, title: session.title ?? id, folder: '~/outpost' }
}

describe('Inbox model', () => {
  it('treats only idle, non-archived worker sessions with unread as unread workers', () => {
    expect(isUnreadWorker(row('w1', { unread: true, status: 'idle' }).session)).toBe(true)
    expect(isUnreadWorker(row('w2', { unread: true, status: 'running' }).session)).toBe(false)
    expect(isUnreadWorker(row('w3', { unread: true, status: 'waiting' }).session)).toBe(false)
    expect(isUnreadWorker(row('w4', { unread: true, status: 'failed' }).session)).toBe(false)
    expect(isUnreadWorker(row('w5', { unread: true, archivedAt: '2026-12-15T10:05:00Z' }).session)).toBe(false)
    expect(isUnreadWorker(row('a1', { unread: true, agent: { job: 'Ops', iconUrl: '', revision: '1' } }).session)).toBe(false)
  })

  it('merges notes and unread workers newest-first and retains a selected read session', () => {
    const rUnread = row('w1', { unread: true, unreadAt: '2026-12-15T10:05:00Z', lastMessagePreview: 'Done.' })
    const rRead = row('w2', { unread: false, updatedAt: '2026-12-15T10:02:00Z' })
    const rWaiting = row('w3', { status: 'waiting', unread: false })
    const notes: InboxNoteRow[] = [
      {
        hostId: 'h1',
        machine: 'mac-studio',
        note: { id: 'n1', sessionId: 'w2', kind: 'info', title: 'Audit', body: 'Check **this** ![img](/tmp/a.png)', createdAt: '2026-12-15T10:08:00Z' },
      },
    ]

    const items = buildInboxItems([rUnread, rRead, rWaiting], notes, sessionItemKey('h1', 'w2'))
    expect(items.map((i) => `${i.kind}:${i.kind === 'note' ? i.note.id : i.row.session.id}`)).toEqual([
      'note:n1',
      'session:w1',
      'session:w2',
    ])
    expect(filterInboxItems(items, 'notes')).toHaveLength(1)
    expect(filterInboxItems(items, 'unread')).toHaveLength(2)

    const counts = inboxCounts([rUnread, rRead, rWaiting], notes)
    expect(counts).toEqual({ total: 2, notes: 1, unreadNotes: 1, unreadSessions: 1 })
  })

  it('strips markdown formatting and image links from note previews', () => {
    expect(previewMarkdown('## Summary\n\nFound **2 issues** in `groups.go`.\n\n![shot](/tmp/x.png)')).toBe('Summary Found 2 issues in groups.go.')
  })
})
