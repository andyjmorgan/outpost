// Unified Inbox model: combines durable agent notes and unread idle worker sessions from all
// online machines into one newest-first triage list. Urgent approvals/questions stay in the
// global NeedsYou banner and never enter Inbox.

import { isUnreadWorker, type InboxNote } from '../outpost/inbox'
import type { ActivityRow, InboxNoteRow } from './activity'
import { rowKey } from './rowKey'

export type InboxFilter = 'all' | 'notes' | 'unread'

export type InboxItem =
  | {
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
  | {
      kind: 'session'
      /** Unique key across machines (same namespace as rowKey, prefixed to avoid colliding with notes). */
      key: string
      hostId: string
      machine: string
      at: string
      unread: boolean
      row: ActivityRow
    }

export const noteItemKey = (hostId: string, id: string) => `note:${hostId}\n${id}`
export const sessionItemKey = (hostId: string, sessionId: string) => `session:${hostId}\n${sessionId}`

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
 * Builds the sorted Inbox list from live Activity rows and durable notes.
 * `retainSessionKey` keeps the currently selected session in the list during the current visit
 * even after it auto-marks read, so the triage queue never jumps out from under the user.
 */
export function buildInboxItems(
  rows: ActivityRow[],
  notes: InboxNoteRow[],
  retainSessionKey?: string,
): InboxItem[] {
  const byRowKey = new Map(rows.map((r) => [rowKey(r), r]))
  const items: InboxItem[] = []

  for (const entry of notes) {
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

  for (const r of rows) {
    const key = sessionItemKey(r.hostId, r.session.id)
    const unread = isUnreadWorker(r.session)
    if (!unread && key !== retainSessionKey) continue
    if (r.session.agent || r.session.archivedAt) continue
    items.push({
      kind: 'session',
      key,
      hostId: r.hostId,
      machine: r.machine,
      at: r.session.unreadAt ?? r.session.updatedAt,
      unread,
      row: r,
    })
  }

  return items.sort((a, b) => b.at.localeCompare(a.at) || a.key.localeCompare(b.key))
}

/** Counts shown on the Inbox sidebar badge and tab headers. */
export function inboxCounts(rows: ActivityRow[], notes: InboxNoteRow[]) {
  const unreadSessions = rows.filter((r) => isUnreadWorker(r.session)).length
  const totalNotes = notes.length
  const unreadNotes = notes.filter((n) => !n.note.readAt).length
  // Total items waiting in Inbox (notes stay until dismissed; unread workers stay until seen).
  return {
    total: totalNotes + unreadSessions,
    notes: totalNotes,
    unreadNotes,
    unreadSessions,
  }
}

export function filterInboxItems(items: InboxItem[], filter: InboxFilter): InboxItem[] {
  if (filter === 'notes') return items.filter((i) => i.kind === 'note')
  if (filter === 'unread') return items.filter((i) => i.kind === 'session')
  return items
}
