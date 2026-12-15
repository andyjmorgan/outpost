import { describe, expect, it } from 'vitest'
import type { Session } from '../outpost/sessions'
import { INBOX_READ_RETENTION_MS, isInboxNoteVisible, isUnreadWorker } from '../outpost/inbox'
import { buildInboxItems, filterInboxItems, inboxCounts, inboxReply, previewMarkdown } from './inbox'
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
  it('treats only idle, non-archived worker sessions with unread as unread workers (for Activity spots)', () => {
    expect(isUnreadWorker(row('w1', { unread: true, status: 'idle' }).session)).toBe(true)
    expect(isUnreadWorker(row('w2', { unread: true, status: 'running' }).session)).toBe(false)
    expect(isUnreadWorker(row('w3', { unread: true, status: 'waiting' }).session)).toBe(false)
    expect(isUnreadWorker(row('w4', { unread: true, status: 'failed' }).session)).toBe(false)
    expect(isUnreadWorker(row('w5', { unread: true, archivedAt: '2026-12-15T10:05:00Z' }).session)).toBe(false)
    expect(isUnreadWorker(row('a1', { unread: true, agent: { job: 'Ops', iconUrl: '', revision: '1' } }).session)).toBe(false)
  })

  it('keeps only notifications in Inbox, retains read messages for 7 days, and excludes settled worker sessions', () => {
    const now = Date.parse('2026-12-15T12:00:00Z')
    const rUnread = row('w1', { unread: true, unreadAt: '2026-12-15T10:05:00Z', lastMessagePreview: 'Done.' })
    const rLinked = row('w2', { unread: false, updatedAt: '2026-12-15T10:02:00Z' })
    const notes: InboxNoteRow[] = [
      {
        hostId: 'h1',
        machine: 'mac-studio',
        note: { id: 'n_unread', sessionId: 'w2', kind: 'info', title: 'Audit', body: 'Check **this** ![img](/tmp/a.png)', createdAt: '2026-12-15T10:08:00Z' },
      },
      {
        hostId: 'h1',
        machine: 'mac-studio',
        note: {
          id: 'n_read_recent',
          sessionId: 'w2',
          kind: 'steer',
          title: 'Recent read',
          body: 'Still within 7 days',
          createdAt: '2026-12-10T10:00:00Z',
          readAt: new Date(now - INBOX_READ_RETENTION_MS + 60_000).toISOString(),
        },
      },
      {
        hostId: 'h1',
        machine: 'mac-studio',
        note: {
          id: 'n_read_expired',
          sessionId: 'w2',
          kind: 'info',
          title: 'Expired read',
          body: 'Older than 7 days since read',
          createdAt: '2026-12-01T10:00:00Z',
          readAt: new Date(now - INBOX_READ_RETENTION_MS - 60_000).toISOString(),
        },
      },
    ]

    expect(isInboxNoteVisible(notes[0].note, now)).toBe(true)
    expect(isInboxNoteVisible(notes[1].note, now)).toBe(true)
    expect(isInboxNoteVisible(notes[2].note, now)).toBe(false)

    const items = buildInboxItems([rUnread, rLinked], notes, now)
    expect(items.map((i) => i.note.id)).toEqual(['n_unread', 'n_read_recent'])
    expect(items[0].session?.session.id).toBe('w2')
    expect(filterInboxItems(items, 'all')).toHaveLength(2)
    expect(filterInboxItems(items, 'unread').map((i) => i.note.id)).toEqual(['n_unread'])

    // Sidebar badge tracks unread notes only; total includes read notes kept for 7 days.
    expect(inboxCounts(notes, now)).toEqual({ total: 2, unread: 1, read: 1 })
  })

  it('strips markdown formatting and image links from note previews', () => {
    expect(previewMarkdown('## Summary\n\nFound **2 issues** in `groups.go`.\n\n![shot](/tmp/x.png)')).toBe('Summary Found 2 issues in groups.go.')
  })

  it('quotes the note ahead of a reply, and keeps blank lines and fences inside the quote', () => {
    expect(inboxReply('Live on web: the Inbox has its own heading.', '  Keep it.  ')).toBe(
      '> Live on web: the Inbox has its own heading.\n\nKeep it.',
    )
    expect(inboxReply('First\n\n```\ncode\n```\n', 'Yes')).toBe('> First\n>\n> ```\n> code\n> ```\n\nYes')
    expect(inboxReply('  \n', 'Only this')).toBe('Only this')
  })
})
