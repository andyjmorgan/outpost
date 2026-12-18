import { describe, expect, it } from 'vitest'
import type { Session } from '../outpost/sessions'
import { INBOX_READ_RETENTION_MS, isInboxNoteVisible, isUnreadWorker } from '../outpost/inbox'
import { buildInboxItems, filterInboxItems, inboxBadge, inboxCounts, inboxReply, previewMarkdown, questionSize, questionStatus } from './inbox'
import type { ActivityRow, InboxNoteRow, InboxQuestionRow } from './activity'
import type { InboxQuestion } from '../outpost/inbox'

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

    const items = buildInboxItems([rUnread, rLinked], notes, [], now)
    const ids = (list: typeof items) => list.map((i) => (i.kind === 'note' ? i.note.id : i.question.id))
    expect(ids(items)).toEqual(['n_unread', 'n_read_recent'])
    expect(items[0].session?.session.id).toBe('w2')
    expect(filterInboxItems(items, 'all')).toHaveLength(2)
    expect(ids(filterInboxItems(items, 'unread'))).toEqual(['n_unread'])

    // Sidebar badge tracks unread notes only; total includes read notes kept for 7 days.
    expect(inboxCounts(notes, [], now)).toEqual({ total: 2, unread: 1, read: 1, questions: 0, waiting: 1 })
  })

  it('puts open questions first, hides the note a question left, and keeps closed questions under Questions', () => {
    const now = Date.parse('2026-12-18T12:00:00Z')
    const question = (id: string, askedAt: string, over: Partial<InboxQuestion> = {}): InboxQuestionRow => ({
      hostId: 'h1',
      machine: 'build-box',
      question: {
        id, sessionId: 'agent', key: id, revision: 1, state: 'open', title: `Question ${id}`, freeText: true, askedAt, updatedAt: askedAt,
        options: [{ id: 'a', label: 'A' }, { id: 'b', label: 'B' }, { id: 'c', label: 'C' }],
        ...over,
      },
    })
    const questions = [
      question('qst_old', '2026-12-16T09:00:00Z'),
      question('qst_new', '2026-12-18T09:00:00Z'),
      question('qst_done', '2026-12-17T09:00:00Z', { state: 'answered', closedAt: '2026-12-17T10:00:00Z', resolution: { by: 'user', at: '2026-12-17T10:00:00Z', option: { id: 'a', label: 'A' } } }),
    ]
    const notes: InboxNoteRow[] = [
      { hostId: 'h1', machine: 'build-box', note: { id: 'n1', sessionId: 'agent', kind: 'info', body: 'Released', createdAt: '2026-12-18T11:00:00Z' } },
      // The note a question's alert leaves for clients that draw no cards.
      { hostId: 'h1', machine: 'build-box', note: { id: 'qst_new', questionId: 'qst_new', sessionId: 'agent', kind: 'steer', title: 'Question qst_new', body: '1. A', createdAt: '2026-12-18T09:00:00Z' } },
    ]
    const agent = { ...row('agent', { agent: { job: 'Ops', iconUrl: '', revision: '1' }, title: 'LLMOps' }), title: 'LLMOps' }
    const items = buildInboxItems([agent], notes, questions, now)
    const ids = (list: typeof items) => list.map((i) => (i.kind === 'note' ? i.note.id : i.question.id))
    expect(ids(items)).toEqual(['qst_new', 'qst_old', 'n1', 'qst_done'])
    expect(items[0].session?.title).toBe('LLMOps')
    expect(ids(filterInboxItems(items, 'all'))).toEqual(['qst_new', 'qst_old', 'n1'])
    expect(ids(filterInboxItems(items, 'questions'))).toEqual(['qst_new', 'qst_old', 'qst_done'])
    expect(ids(filterInboxItems(items, 'unread'))).toEqual(['n1'])
    // The icon counts what waits: open questions and unread notes together.
    expect(inboxCounts(notes, questions, now)).toEqual({ total: 3, unread: 1, read: 0, questions: 2, waiting: 3 })
    expect([0, 7, 99, 100, 999].map(inboxBadge)).toEqual(['0', '7', '99', '99+', '99+'])

    expect(questionSize(questions[0].question)).toBe('3 options')
    expect(questionSize({ options: [], questions: [{ id: 'x', header: 'X', text: 'X?', options: [] }, { id: 'y', header: 'Y', text: 'Y?', options: [] }] })).toBe('2 questions')
    expect(questionStatus(questions[0].question)).toEqual({ tone: 'warning', label: 'Open' })
    expect(questionStatus(questions[2].question).label).toBe('Answered')
    expect(questionStatus({ state: 'answered', resolution: { by: 'delegate', via: 'Outpost MCP', at: '' } }).label).toBe('Answered by Outpost MCP')
    expect(questionStatus({ state: 'superseded' }).label).toBe('Replaced')

    // Snoozed, a question is put aside: out of All and the count, kept under Questions after
    // the open ones, and still one that can be answered.
    const aside = [...questions, question('qst_later', '2026-12-18T10:00:00Z', { state: 'snoozed', snoozedUntil: '2026-12-19T09:00:00Z' })]
    const withAside = buildInboxItems([agent], notes, aside, now)
    expect(ids(withAside)).toEqual(['qst_new', 'qst_old', 'n1', 'qst_later', 'qst_done'])
    expect(ids(filterInboxItems(withAside, 'all'))).toEqual(['qst_new', 'qst_old', 'n1'])
    expect(ids(filterInboxItems(withAside, 'questions'))).toEqual(['qst_new', 'qst_old', 'qst_later', 'qst_done'])
    expect(inboxCounts(notes, aside, now)).toMatchObject({ questions: 2, waiting: 3 })
    const later = withAside.find((i) => i.kind === 'question' && i.question.id === 'qst_later')
    expect(later).toMatchObject({ open: true, snoozed: true })
    expect(questionStatus({ state: 'snoozed' })).toEqual({ tone: 'muted', label: 'Snoozed' })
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
