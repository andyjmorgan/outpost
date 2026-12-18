// A notice a session's agent sent the person itself (the notify_operator tool), as it arrives
// from the machine over its encrypted channel.
//
// It follows the rule for any alert. In the app, a toast. At the computer but not in Outpost,
// the desktop app shows a system notification, for a notice that needs them (steer) only.
// Otherwise nothing here: the server alerts the phone.

import type { NoticeReason, OperatorNoticeParams } from '@wire/hostWire'
import type { DesktopNotice } from '../desktop'
import { requestPath } from '../outpost/sessions'

export interface OperatorNotice extends OperatorNoticeParams {
  hostId: string
  machine: string
}

/** What showing one needs around it, so a test can stand in for it. */
export interface NoticeEnv {
  /** Whether the person is using this page right now. */
  active(): boolean
  desktop: boolean
  /** The session's title and where it opens, when this page knows the session. */
  session(hostId: string, sessionId: string): { title: string; path: string } | undefined
  toast(n: { id: string; title: string; text: string; steer: boolean; path?: string }): void
  /** Tells the server the person was shown it (outpost/alerts.ts). */
  seen(hostId: string, sessionId: string, requestId?: string): void
  /** A system notification for the note `n`, if the person is at the computer (desktopNotice.ts). */
  nearby(notice: DesktopNotice, n: OperatorNotice): void
}

/** What a notice Outpost itself sends says (its reason), worded here rather than on the wire. */
const REASONS: Record<NoticeReason, string> = {
  reminder: 'Reminder',
}

/** Where an agent's question opens: its card in Inbox. */
export const questionPath = (hostId: string, questionId: string) =>
  `/inbox?question=${encodeURIComponent(`${hostId}/${questionId}`)}`

/** The words a notice shows: the body on its own, and the line a toast uses. */
export function describeNotice(n: OperatorNotice, session?: { title: string; path: string }) {
  const steer = n.kind === 'steer'
  const title = session?.title ?? 'Your agent'
  // A question is answered on its card in Inbox, not in the asker's chat.
  const path = n.questionId ? questionPath(n.hostId, n.questionId)
    : session ? requestPath(session.path, n.requestId) : undefined
  const words = n.reason ? REASONS[n.reason] : n.message
  const body = words ?? (steer ? 'Needs your attention' : 'Sent you a note')
  return { title, body, text: `${body} · ${n.machine}`, steer, path }
}

/** Shows a notice where the person is. Says where: 'app', 'computer' or nowhere. */
export function showOperatorNotice(n: OperatorNotice, env: NoticeEnv): 'app' | 'computer' | null {
  const session = n.sessionId ? env.session(n.hostId, n.sessionId) : undefined
  const { title, text, steer, path } = describeNotice(n, session)
  if (env.active()) {
    env.toast({ id: n.id, title, text, steer, path })
    // Without a session the server has nothing to match this to, and alerts the phone.
    if (n.sessionId) env.seen(n.hostId, n.sessionId, n.requestId)
    return 'app'
  }
  if (env.desktop && steer) {
    env.nearby({ id: 'notice/' + n.id, title, body: text, path: path ?? '/activity' }, n)
    return 'computer'
  }
  return null
}
