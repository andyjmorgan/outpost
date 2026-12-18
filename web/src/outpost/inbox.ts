// Durable agent notes and unread state for worker sessions (inbox.watch / inbox.markSession / inbox.updateNote).
// All state lives on each host machine over the end-to-end encrypted channel; nothing is stored on the relay.

import type * as wire from '@wire/hostWire'
import { ChannelClosed, type HostConnection } from './connection'
import { connect } from './hosts'
import { command, type Session } from './sessions'

export type InboxNote = wire.InboxNote
export type InboxNoteAction = wire.InboxNoteAction
/** A decision a named agent asked for, kept on its machine and drawn as a card. */
export type InboxQuestion = wire.Question
export type InboxQuestionOption = wire.QuestionOption

/** What a card's answer says: an option id, or the person's own words, per question. */
export interface QuestionAnswer {
  option?: string
  answers?: { id: string; option?: string; text?: string }[]
  text?: string
}

/** True while a question still waits for the person. */
export const isOpenQuestion = (q: Pick<InboxQuestion, 'state'>) => q.state === 'open' || q.state === 'snoozed'

/** Read Inbox messages stay visible for 7 days before expiring automatically. */
export const INBOX_READ_RETENTION_MS = 7 * 24 * 60 * 60 * 1000

/** True while a note should appear in Inbox: unread, or read within the last 7 days. */
export function isInboxNoteVisible(note: Pick<InboxNote, 'readAt'>, now = Date.now()): boolean {
  if (!note.readAt) return true
  const readAtMs = Date.parse(note.readAt)
  if (!Number.isFinite(readAtMs)) return true
  return now - readAtMs < INBOX_READ_RETENTION_MS
}

/**
 * Whether a session counts as an unread worker: non-named-agent, not completed/archived,
 * currently idle, and holding unseen output (or manually marked unread).
 */
export function isUnreadWorker(s: Pick<Session, 'agent' | 'archivedAt' | 'status' | 'unread'>): boolean {
  return !s.agent && !s.archivedAt && s.status === 'idle' && !!s.unread
}

/**
 * Follows durable agent notes and the questions named agents filed on one machine. Calls back
 * with both sorted lists on every change. A machine from before questions sends none.
 */
export function watchInbox(conn: HostConnection, onChange: (notes: InboxNote[], questions: InboxQuestion[]) => void, onFail?: (e: unknown) => void): () => void {
  const byId = new Map<string, InboxNote>()
  const questions = new Map<string, InboxQuestion>()
  let sub = ''
  let live = true
  let retry: ReturnType<typeof setTimeout> | undefined
  const publish = () => {
    if (!live) return
    const list = [...byId.values()].sort((a, b) => b.createdAt.localeCompare(a.createdAt) || a.id.localeCompare(b.id))
    const asked = [...questions.values()].sort((a, b) => b.askedAt.localeCompare(a.askedAt) || a.id.localeCompare(b.id))
    onChange(list, asked)
  }
  const start = async () => {
    try {
      const res = await conn.call('inbox.watch')
      if (!live) return void conn.call('subscription.cancel', { sub: res.sub }).catch(() => {})
      sub = res.sub
      byId.clear()
      for (const n of res.notes ?? []) byId.set(n.id, n)
      questions.clear()
      for (const q of res.questions ?? []) questions.set(q.id, q)
      publish()
    } catch (e) {
      if (!live || conn.closedReason !== null) return
      sub = ''
      if (onFail) onFail(e)
      else retry = setTimeout(() => void start(), 5000)
    }
  }
  const offEvents = conn.on('inbox.events', (p) => {
    if (p.sub !== sub) return
    for (const e of p.events ?? []) {
      if (e.type === 'note.removed') byId.delete(e.id)
      else if (e.type === 'question.removed') questions.delete(e.id)
      else if (e.question) questions.set(e.question.id, e.question)
      else if (e.note) byId.set(e.note.id, e.note)
    }
    publish()
  })
  const offClosed = conn.on('subscription.closed', (p) => {
    if (p.sub === sub) void start()
  })
  void start()
  return () => {
    live = false
    clearTimeout(retry)
    offEvents()
    offClosed()
    if (sub) conn.call('subscription.cancel', { sub }).catch(() => {})
  }
}

async function callWithRetry<T>(hostId: string, fn: (conn: HostConnection) => Promise<T>): Promise<T> {
  for (let attempt = 0; ; attempt++) {
    try {
      const conn = await connect(hostId)
      return await fn(conn)
    } catch (e) {
      if (!(e instanceof ChannelClosed) || attempt >= 2) throw e
      await new Promise((r) => setTimeout(r, 400 * (attempt + 1)))
    }
  }
}

/** Marks one worker session read (optionally guarded by upToSeq so newer output stays unread). */
export function markSessionRead(hostId: string, sessionId: string, upToSeq?: number): Promise<void> {
  return callWithRetry(hostId, async (conn) => {
    await conn.call('inbox.markSession', { sessionId, unread: false, ...(upToSeq !== undefined && { upToSeq }) })
  })
}

/** Manually marks an idle worker session unread so it appears in Inbox and shows the unread spot. */
export function markSessionUnread(hostId: string, sessionId: string): Promise<void> {
  return callWithRetry(hostId, async (conn) => {
    await conn.call('inbox.markSession', { sessionId, unread: true })
  })
}

/** Marks every unread worker session read on the given hosts. */
export async function markAllSessionsRead(hostIds: string[]): Promise<void> {
  await Promise.allSettled(
    hostIds.map((hostId) =>
      callWithRetry(hostId, async (conn) => {
        await conn.call('inbox.markSession', { unread: false })
      }),
    ),
  )
}

/** Marks one durable note read, unread, or dismissed (deleted). Omit id to apply read/dismiss to all notes on hostId. */
export function updateInboxNote(hostId: string, id: string | undefined, action: InboxNoteAction): Promise<void> {
  return callWithRetry(hostId, async (conn) => {
    await conn.call('inbox.updateNote', { ...(id ? { id } : {}), action })
  })
}

/** Marks all durable notes read across the given hosts. */
export async function markAllNotesRead(hostIds: string[]): Promise<void> {
  await Promise.allSettled(hostIds.map((hostId) => updateInboxNote(hostId, undefined, 'read')))
}

/**
 * Answers a named agent's question. The machine records who answered from this browser's key
 * and tells the agent in its chat. `revision` is the version the person read: the machine
 * refuses an answer to a question that changed since.
 */
export function answerQuestion(hostId: string, q: Pick<InboxQuestion, 'id' | 'sessionId' | 'revision'>, answer: QuestionAnswer): Promise<void> {
  return command(hostId, 'question.answer', q.sessionId, { questionId: q.id, revision: q.revision, ...answer })
}

/**
 * Puts a waiting question aside until a time, when it comes back with one alert; with no time
 * a snoozed one comes back now. The agent is told nothing: nothing was decided.
 */
export function snoozeQuestion(hostId: string, q: Pick<InboxQuestion, 'id' | 'sessionId'>, until: Date | null): Promise<void> {
  return command(hostId, 'question.snooze', q.sessionId, { questionId: q.id, ...(until && { until: until.toISOString() }) })
}

/**
 * Hands a waiting question to another of the person's named agents, or with null takes it
 * back. Only the person's own browser may. The question stays open; that agent may now answer
 * this one question, and its answer is recorded as its own.
 */
export function delegateQuestion(hostId: string, q: Pick<InboxQuestion, 'id' | 'sessionId'>, to: { hostId: string; sessionId: string; name: string } | null): Promise<void> {
  return command(hostId, 'question.delegate', q.sessionId, { questionId: q.id, ...(to && { to }) })
}

/** Closes a question unanswered. The agent is told to stop waiting for it. */
export function dropQuestion(hostId: string, q: Pick<InboxQuestion, 'id' | 'sessionId'>): Promise<void> {
  return command(hostId, 'question.drop', q.sessionId, { questionId: q.id })
}
