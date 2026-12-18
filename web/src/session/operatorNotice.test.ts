import { describe, expect, it } from 'vitest'
import { showOperatorNotice, type NoticeEnv, type OperatorNotice } from './operatorNotice'

function fake(over: Partial<NoticeEnv> = {}) {
  const did: string[] = []
  const env: NoticeEnv = {
    active: () => true,
    desktop: false,
    session: (_host, id) => (id === 'ses_1' ? { title: 'Fix the build', path: '/m/box/s/ses_1' } : undefined),
    toast: (n) => did.push(`toast ${n.title} | ${n.text} | ${n.steer ? 'steer' : 'info'} | ${n.path ?? '-'}`),
    seen: (host, session, request) => did.push(`seen ${host} ${session} ${request ?? '-'}`),
    nearby: (n) => did.push(`nearby ${n.id} | ${n.title} | ${n.body} | ${n.path}`),
    ...over,
  }
  return { env, did }
}

const notice = (over: Partial<OperatorNotice> = {}): OperatorNotice => ({
  id: 'n1', kind: 'steer', at: '2026-12-05T00:00:00Z', hostId: 'box', machine: 'studio', sessionId: 'ses_1', message: 'Which branch?', ...over,
})

describe('a notice from a session\'s agent', () => {
  it('is a toast in an app in use, and the server is told it was shown', () => {
    const { env, did } = fake()
    expect(showOperatorNotice(notice({ requestId: 'req_1' }), env)).toBe('app')
    expect(did).toEqual(['toast Fix the build | Which branch? · studio | steer | /m/box/s/ses_1?request=req_1', 'seen box ses_1 req_1'])
  })

  it('is a toast for an info notice too', () => {
    const { env, did } = fake()
    showOperatorNotice(notice({ kind: 'info', message: 'Nightly job finished.' }), env)
    expect(did).toEqual(['toast Fix the build | Nightly job finished. · studio | info | /m/box/s/ses_1', 'seen box ses_1 -'])
  })

  it('opens a question on its card in Inbox, not in the chat', () => {
    const { env, did } = fake()
    showOperatorNotice(notice({ id: 'qst_1', questionId: 'qst_1', message: 'Merge the release branch?' }), env)
    expect(did).toEqual(['toast Fix the build | Merge the release branch? · studio | steer | /inbox?question=box%2Fqst_1', 'seen box ses_1 -'])
  })

  it('words a reminder itself, with the session it is about', () => {
    const { env, did } = fake({ active: () => false, desktop: true })
    showOperatorNotice(notice({ message: undefined, reason: 'reminder' }), env)
    expect(did).toEqual(['nearby notice/n1 | Fix the build | Reminder · studio | /m/box/s/ses_1'])
  })

  it('has words of its own when the agent gave none', () => {
    const { env, did } = fake()
    showOperatorNotice(notice({ message: undefined }), env)
    showOperatorNotice(notice({ message: undefined, kind: 'info' }), env)
    expect(did.filter((d) => d.startsWith('toast')).map((d) => d.split(' | ')[1])).toEqual(['Needs your attention · studio', 'Sent you a note · studio'])
  })

  it('names no session it cannot find, and tells the server nothing without one', () => {
    const { env, did } = fake()
    showOperatorNotice(notice({ sessionId: undefined }), env)
    showOperatorNotice(notice({ sessionId: 'ses_unknown' }), env)
    expect(did).toEqual(['toast Your agent | Which branch? · studio | steer | -', 'toast Your agent | Which branch? · studio | steer | -', 'seen box ses_unknown -'])
  })

  it('goes to the computer from the desktop app when nobody is in it, if it needs them', () => {
    const { env, did } = fake({ active: () => false, desktop: true })
    expect(showOperatorNotice(notice(), env)).toBe('computer')
    expect(showOperatorNotice(notice({ kind: 'info' }), env)).toBe(null)
    expect(did).toEqual(['nearby notice/n1 | Fix the build | Which branch? · studio | /m/box/s/ses_1'])
  })

  it('shows nothing in a browser tab nobody is using: the phone has it', () => {
    const { env, did } = fake({ active: () => false })
    expect(showOperatorNotice(notice(), env)).toBe(null)
    expect(did).toEqual([])
  })
})
