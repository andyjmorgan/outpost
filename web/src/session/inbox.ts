// Inbox model: the questions named agents filed, and durable agent notifications, review notes
// and fired reminders, across all online machines. Read messages stay visible for 7 days unless
// dismissed; a closed question stays 7 days under the Questions filter.
// Urgent approvals/questions stay in the global NeedsYou banner; unread worker sessions show
// their blue unread spot in Activity.

import { isInboxNoteVisible, isOpenQuestion, type InboxNote, type InboxQuestion } from '../outpost/inbox'
import type { ActivityRow, InboxNoteRow, InboxQuestionRow } from './activity'
import { rowKey } from './rowKey'

export type InboxFilter = 'all' | 'questions' | 'unread'

interface ItemBase {
  /** Unique key across machines. */
  key: string
  hostId: string
  machine: string
  at: string
  /** Linked session when it is currently known on an online machine. */
  session?: ActivityRow
}

export interface InboxNoteItem extends ItemBase {
  kind: 'note'
  unread: boolean
  note: InboxNote
}

/** A decision a named agent asked for. It is never read or unread: it is open until closed. */
export interface InboxQuestionItem extends ItemBase {
  kind: 'question'
  unread: false
  /** It can still be answered: open, or snoozed. */
  open: boolean
  /** Put aside until a time: out of the waiting list, and still answerable. */
  snoozed: boolean
  question: InboxQuestion
}

export type InboxItem = InboxNoteItem | InboxQuestionItem

export const noteItemKey = (hostId: string, id: string) => `note:${hostId}\n${id}`
export const questionItemKey = (hostId: string, id: string) => `question:${hostId}\n${id}`

/** Strips basic markdown syntax so a note's body reads cleanly as a two-line preview in the queue. */
export function previewMarkdown(text: string): string {
  const cleaned = text
    .replace(/```[\s\S]*?```/g, ' ')
    .replace(/!\[[^\]]*\]\([^)]*\)/g, ' ')
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/[`*_>#~]/g, '')
    .replace(/\s+/g, ' ')
    .trim()
  return cleaned.length > 200 ? cleaned.slice(0, 199).trimEnd() + '…' : cleaned
}

/**
 * Builds the Inbox list from durable notes, the questions named agents filed, and live Activity
 * rows (used to link each back to its session). Open questions come first, newest asked first,
 * then notes, newest first, then snoozed questions, then closed ones. Read notes older than 7 days are excluded,
 * and so is the note a question's alert left: the card stands for it.
 */
export function buildInboxItems(
  rows: ActivityRow[],
  notes: InboxNoteRow[],
  questions: InboxQuestionRow[] = [],
  now = Date.now(),
): InboxItem[] {
  const byRowKey = new Map(rows.map((r) => [rowKey(r), r]))
  const linked = (hostId: string, sessionId?: string) => (sessionId ? byRowKey.get(rowKey({ hostId, session: { id: sessionId } })) : undefined)
  const newest = (a: InboxItem, b: InboxItem) => b.at.localeCompare(a.at) || a.key.localeCompare(b.key)
  const noteItems: InboxItem[] = []
  for (const entry of notes) {
    if (entry.note.questionId || !isInboxNoteVisible(entry.note, now)) continue
    noteItems.push({
      kind: 'note',
      key: noteItemKey(entry.hostId, entry.note.id),
      hostId: entry.hostId,
      machine: entry.machine,
      at: entry.note.createdAt,
      unread: !entry.note.readAt,
      note: entry.note,
      session: linked(entry.hostId, entry.note.sessionId),
    })
  }
  const asked: InboxQuestionItem[] = questions.map((entry) => ({
    kind: 'question',
    key: questionItemKey(entry.hostId, entry.question.id),
    hostId: entry.hostId,
    machine: entry.machine,
    at: entry.question.askedAt,
    unread: false,
    open: isOpenQuestion(entry.question),
    snoozed: entry.question.state === 'snoozed',
    question: entry.question,
    session: linked(entry.hostId, entry.question.sessionId),
  }))
  const waiting = asked.filter((q) => q.open && !q.snoozed)
  const aside = asked.filter((q) => q.snoozed)
  return [...waiting.sort(newest), ...noteItems.sort(newest), ...aside.sort(newest), ...asked.filter((q) => !q.open).sort(newest)]
}

/**
 * The counts on the filter tabs and the sidebar icon. `waiting` is what the icon shows: open
 * questions and unread notes together.
 */
export function inboxCounts(notes: InboxNoteRow[], questions: InboxQuestionRow[] = [], now = Date.now()) {
  let total = 0
  let unread = 0
  for (const entry of notes) {
    if (entry.note.questionId || !isInboxNoteVisible(entry.note, now)) continue
    total++
    if (!entry.note.readAt) unread++
  }
  // A snoozed question is put aside: it does not wait on the person until it comes back.
  const open = questions.filter((q) => q.question.state === 'open').length
  return {
    total: total + open,
    unread,
    read: total - unread,
    questions: open,
    waiting: open + unread,
  }
}

/**
 * All is what still matters: open questions and notes. Questions is every question kept, the
 * snoozed and the closed ones too (7 days). Unread is unread notes.
 */
export function filterInboxItems(items: InboxItem[], filter: InboxFilter): InboxItem[] {
  if (filter === 'unread') return items.filter((i) => i.unread)
  if (filter === 'questions') return items.filter((i) => i.kind === 'question')
  return items.filter((i) => i.kind === 'note' || (i.open && !i.snoozed))
}

/** What a queue row says a question offers: "3 options", or "3 questions" for a card of several. */
export function questionSize(q: Pick<InboxQuestion, 'options' | 'questions'>): string {
  const parts = q.questions?.length ?? 0
  if (parts > 0) return `${parts} questions`
  return `${q.options.length} options`
}

/** The word and tone for a question's state. */
export function questionStatus(q: Pick<InboxQuestion, 'state' | 'resolution' | 'delegate'>): { tone: 'warning' | 'muted' | 'success'; label: string } {
  switch (q.state) {
    case 'open':
      // Handed to an agent, it waits on that agent and no longer on the person.
      return q.delegate ? { tone: 'muted', label: `With ${q.delegate.name}` } : { tone: 'warning', label: 'Open' }
    case 'snoozed':
      return { tone: 'muted', label: 'Snoozed' }
    case 'answered':
      return { tone: 'success', label: q.resolution?.by === 'delegate' ? `Answered by ${q.resolution.via || 'a delegate'}` : 'Answered' }
    case 'dropped':
      return { tone: 'muted', label: 'Dropped' }
    case 'withdrawn':
      return { tone: 'muted', label: 'Withdrawn' }
    case 'superseded':
      return { tone: 'muted', label: 'Replaced' }
    default:
      return { tone: 'muted', label: String(q.state) }
  }
}

/** The count on the Inbox icon: the number, or "99+" beyond 99. */
export const inboxBadge = (waiting: number) => (waiting > 99 ? '99+' : String(waiting))

/**
 * What a reply sends back to the session: the note as a Markdown quote, then what the person
 * wrote, so the agent can see which message the answer belongs to.
 */
export function inboxReply(note: string, reply: string): string {
  const said = reply.trim()
  const quoted = note.replace(/\r\n/g, '\n').trim()
  if (!quoted) return said
  const block = quoted.split('\n').map((line) => (line.length ? `> ${line}` : '>')).join('\n')
  return said ? `${block}\n\n${said}` : block
}
