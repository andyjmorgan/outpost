// Inbox model: durable agent notifications, review notes, and fired reminders across all online
// machines, sorted newest-first. Read messages stay visible for 7 days unless dismissed.
// Urgent approvals/questions stay in the global NeedsYou banner; unread worker sessions show
// their blue unread spot in Activity.

import { isInboxNoteVisible, type InboxNote } from '../outpost/inbox'
import type { ActivityRow, InboxNoteRow } from './activity'
import { rowKey } from './rowKey'

export type InboxFilter = 'all' | 'unread'

export interface InboxItem {
  kind: 'note'
  /** Unique key across machines. */
  key: string
  hostId: string
  machine: string
  at: string
  unread: boolean
  note: InboxNote
  /** Linked session when it is currently known on an online machine. */
  session?: ActivityRow
}

export const noteItemKey = (hostId: string, id: string) => `note:${hostId}\n${id}`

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
 * Builds the sorted Inbox list from durable notes and live Activity rows (used to link each note
 * back to its session). Read notes older than 7 days are excluded.
 */
export function buildInboxItems(
  rows: ActivityRow[],
  notes: InboxNoteRow[],
  now = Date.now(),
): InboxItem[] {
  const byRowKey = new Map(rows.map((r) => [rowKey(r), r]))
  const items: InboxItem[] = []

  for (const entry of notes) {
    if (!isInboxNoteVisible(entry.note, now)) continue
    const linked = entry.note.sessionId ? byRowKey.get(rowKey({ hostId: entry.hostId, session: { id: entry.note.sessionId } })) : undefined
    items.push({
      kind: 'note',
      key: noteItemKey(entry.hostId, entry.note.id),
      hostId: entry.hostId,
      machine: entry.machine,
      at: entry.note.createdAt,
      unread: !entry.note.readAt,
      note: entry.note,
      session: linked,
    })
  }

  return items.sort((a, b) => b.at.localeCompare(a.at) || a.key.localeCompare(b.key))
}

/** Counts shown on the Inbox sidebar badge (unread only) and tab headers. */
export function inboxCounts(notes: InboxNoteRow[], now = Date.now()) {
  let total = 0
  let unread = 0
  for (const entry of notes) {
    if (!isInboxNoteVisible(entry.note, now)) continue
    total++
    if (!entry.note.readAt) unread++
  }
  return {
    total,
    unread,
    read: total - unread,
  }
}

export function filterInboxItems(items: InboxItem[], filter: InboxFilter): InboxItem[] {
  if (filter === 'unread') return items.filter((i) => i.unread)
  return items
}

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
