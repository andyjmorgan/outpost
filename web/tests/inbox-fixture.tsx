// The real Inbox page, its sidebar icon and the two chat rows a question leaves, over a
// controllable feed: questions, notes and what was sent back to the machine.
import { useSyncExternalStore } from 'react'
import { createRoot } from 'react-dom/client'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { Toaster } from 'sonner'
import { SidebarFooter } from '../src/components/AppLayout'
import { InboxPage } from '../src/pages/InboxPage'
import { QuestionDelegate } from '../src/pages/PreferencesPage'
import { Conversation } from '../src/session/Conversation'
import { SessionSenders } from '../src/session/senders'
import type { Activity, ActivityRow } from '../src/session/activity'
import type { InboxNote, InboxQuestion, QuestionAnswer } from '../src/outpost/inbox'
import type { Item, Session } from '../src/outpost/sessions'
import type { Account } from '../src/session/usage'
import '../src/index.css'

export { isBusyAgent, sidebarAgentGroups } from '../src/session/activity'
export { chatPath, refusal } from '../src/outpost/sessions'

// The fixture's page is plain http, where a browser offers no randomUUID: the app runs on https.
if (!crypto.randomUUID) crypto.randomUUID = () => '00000000-0000-4000-8000-' + String(Date.now()).padStart(12, '0').slice(-12) as ReturnType<Crypto['randomUUID']>

const ago = (minutes: number) => new Date(Date.now() - minutes * 60000).toISOString()
const agent = (title: string): ActivityRow => ({
  hostId: 'fixture', machine: 'build-box', title, folder: '~/agents',
  session: { id: title, title, harness: 'claude', status: 'idle', cwd: '/agents', createdAt: ago(900), updatedAt: ago(5),
    agent: { job: 'Fixture agent', iconUrl: '', revision: '1' } } as Session,
})

const question = (over: Partial<InboxQuestion> & Pick<InboxQuestion, 'id' | 'title' | 'sessionId'>): InboxQuestion => ({
  key: over.id, state: 'open', revision: 1, freeText: true, options: [], askedAt: ago(30), updatedAt: ago(30), agentName: over.sessionId, ...over,
} as InboxQuestion)

const first = (): InboxQuestion[] => [
  question({
    id: 'qst_evals', sessionId: 'LLMOps', title: 'Move nightly evals to the 4-bit build?', askedAt: ago(42), recommended: 'switch',
    askAgainAt: new Date(Date.now() + 5 * 86400000).toISOString(),
    body: 'The 4-bit build of the summariser has run in shadow for three nights. Its scores are within noise of the 8-bit build, and it frees **11 GB** of VRAM.',
    options: [
      { id: 'switch', label: 'Switch tonight', description: 'Keep the 8-bit build on disk until 25 Dec.' },
      { id: 'shadow', label: 'Shadow for another week', description: 'Decide on 25 Dec with ten nights of data.' },
      { id: 'stay', label: 'Stay on 8-bit', description: 'Delete the 4-bit build.' },
    ],
  }),
  question({
    id: 'qst_backup', sessionId: 'SRE', title: 'Two things about the backup move', askedAt: ago(95),
    body: 'The new backup target is ready. Two decisions belong together.',
    questions: [
      { id: 'when', header: 'When', text: 'When should the first full backup run?', freeText: true, recommended: 'night',
        options: [{ id: 'night', label: 'Tonight at 02:00' }, { id: 'weekend', label: 'Saturday' }] },
      { id: 'old', header: 'Old target', text: 'What happens to the old target?', freeText: true,
        options: [{ id: 'keep', label: 'Keep it until 1 Feb' }, { id: 'retire', label: 'Retire it now' }] },
    ],
  }),
  question({
    id: 'qst_done', sessionId: 'SRE', title: 'Renew the wildcard certificate?', askedAt: ago(600), state: 'answered', closedAt: ago(500), revision: 2,
    options: [{ id: 'renew', label: 'Renew now' }, { id: 'wait', label: 'Wait a week' }],
    resolution: { by: 'operator', at: ago(500), option: { id: 'renew', label: 'Renew now' }, text: 'Use the DNS challenge.' },
  }),
]
const note = (id: string, title: string, minutes: number, over: Partial<InboxNote> = {}): InboxNote =>
  ({ id, kind: 'info', title, body: `${title}. Nothing needs you.`, createdAt: ago(minutes), sessionId: 'SRE', ...over }) as InboxNote
const firstNotes = (): InboxNote[] => [
  note('note_1', 'Nightly backup finished', 20),
  note('note_2', 'Disk cleanup freed 40 GB', 300, { readAt: ago(200) }),
  // The note a question's alert leaves, for apps without cards: never drawn beside the card.
  note('qst_evals', 'Move nightly evals to the 4-bit build?', 42, { kind: 'steer', questionId: 'qst_evals', sessionId: 'LLMOps' }),
]

const rows = [agent('LLMOps'), agent('SRE'), agent('Navi')]
let questions = first()
let notes = firstNotes()
let canAnswer = true
const sent: { op: string; id: string; revision?: number; answer?: QuestionAnswer; until?: string | null; to?: { hostId: string; sessionId: string; name: string } | null }[] = []
let refuse: string | undefined
// The agent chosen in Preferences to decide for the person, and what the page told it.
let prefs: { questionDelegate?: { hostId: string; sessionId: string } | null } = {}
const told: { hostId: string; op: string; sessionId: string; text: string; delivery: string }[] = []
let refuseTelling = false

const snapshot = (): Activity => ({
  loaded: true, rows,
  notes: notes.map((n) => ({ hostId: 'fixture', machine: 'build-box', note: n })),
  questions: questions.map((q) => ({ hostId: 'fixture', machine: 'build-box', question: q })),
  machines: { total: 1, online: 1, unreachable: 0 },
  hosts: [{ hostId: 'fixture', machine: 'build-box', inbox: true, answerQuestions: canAnswer, snoozeQuestions: canAnswer, delegateQuestions: canAnswer } as Activity['hosts'][number]],
})
let activity = snapshot()
const listeners = new Set<() => void>()
const publish = () => {
  activity = snapshot()
  listeners.forEach((fn) => fn())
}
export function useActivity() {
  return useSyncExternalStore((fn) => { listeners.add(fn); return () => { listeners.delete(fn) } }, () => activity)
}
export function usePreferences() {
  return useSyncExternalStore((fn) => { listeners.add(fn); return () => { listeners.delete(fn) } }, () => prefs)
}

// What the page sends to the machine, kept for the checks; the machine's side is acted out here.
const close = (q: InboxQuestion, state: 'answered' | 'dropped', answer?: QuestionAnswer) => {
  if (refuse) {
    const reason = refuse
    refuse = undefined
    throw Object.assign(new Error('conflict'), { code: 409, data: { reason } })
  }
  sent.push({ op: state === 'answered' ? 'question.answer' : 'question.drop', id: q.id, revision: q.revision, ...(answer ? { answer } : {}) })
  const label = (options: InboxQuestion['options'], id?: string) => options.find((o) => o.id === id)
  const resolution = {
    by: 'operator', at: new Date().toISOString(), text: answer?.text,
    option: answer?.option ? { id: answer.option, label: label(q.options, answer.option)?.label ?? '' } : undefined,
    answers: answer?.answers?.map((a) => {
      const part = q.questions?.find((p) => p.id === a.id)
      return { id: a.id, text: a.text, option: a.option ? { id: a.option, label: label(part?.options ?? [], a.option)?.label ?? '' } : undefined }
    }),
  }
  questions = questions.map((x) => (x.id === q.id ? ({ ...x, state, revision: x.revision + 1, closedAt: resolution.at, updatedAt: resolution.at, resolution } as InboxQuestion) : x))
  notes = notes.filter((n) => n.questionId !== q.id)
  publish()
}
export const answerQuestion = async (_host: string, q: InboxQuestion, answer: QuestionAnswer) => close(q, 'answered', answer)
export const snoozeQuestion = async (_host: string, q: InboxQuestion, until: Date | null) => {
  sent.push({ op: 'question.snooze', id: q.id, until: until ? until.toISOString() : null })
  questions = questions.map((x) => (x.id === q.id ? ({ ...x, state: until ? 'snoozed' : 'open', snoozedUntil: until?.toISOString(), updatedAt: new Date().toISOString() } as InboxQuestion) : x))
  notes = until ? notes.filter((n) => n.questionId !== q.id) : notes
  publish()
}
export const delegateQuestion = async (_host: string, q: InboxQuestion, to: { hostId: string; sessionId: string; name: string } | null) => {
  sent.push({ op: 'question.delegate', id: q.id, to })
  const at = new Date().toISOString()
  questions = questions.map((x) => (x.id === q.id ? ({ ...x, delegate: to ? { ...to, at } : undefined, updatedAt: at } as InboxQuestion) : x))
  publish()
}
// The page's own message to a session: here, the nudge to the agent a question was handed to.
export const command = async (hostId: string, op: string, sessionId: string, args: { text: string; delivery: string }) => {
  if (refuseTelling) {
    refuseTelling = false
    throw new Error('the machine is offline')
  }
  told.push({ hostId, op, sessionId, text: args.text, delivery: args.delivery })
}
export const dropQuestion = async (_host: string, q: InboxQuestion) => close(q, 'dropped')
export const updateInboxNote = async (_host: string, id: string, action: string) => {
  notes = action === 'dismiss' ? notes.filter((n) => n.id !== id) : notes.map((n) => (n.id === id ? { ...n, readAt: action === 'read' ? new Date().toISOString() : undefined } : n))
  publish()
}
export const markAllNotesRead = async () => {
  notes = notes.map((n) => ({ ...n, readAt: n.readAt ?? new Date().toISOString() }))
  publish()
}

const conn = {
  call: async (method: string, params: { id?: string }) => {
    if (method !== 'questions.read') throw new Error('not in the fixture: ' + method)
    const q = questions.find((x) => x.id === params.id)!
    if (q.delegate) return { ...q, history: [
      { seq: 1, type: 'filed', at: q.askedAt, actorKind: 'agent' },
      { seq: 2, type: 'alerted', at: q.askedAt, actorKind: 'host' },
      { seq: 3, type: 'handed_over', at: q.delegate.at, actorKind: 'user', actorName: 'Work laptop', detail: 'to ' + q.delegate.name },
    ] }
    return { ...q, history: [
      { seq: 1, type: 'filed', at: q.askedAt, actorKind: 'agent' },
      { seq: 2, type: q.state, at: q.closedAt ?? q.askedAt, actorKind: 'user', actorName: 'Work laptop', detail: q.resolution?.option?.label },
      { seq: 3, type: 'delivered', at: q.closedAt ?? q.askedAt, actorKind: 'host' },
    ] }
  },
}
export function useHost() {
  return { status: 'ready', conn, info: { host: { home: '/home/fixture' } } }
}

const accounts: Account[] = []
export function useAccounts() { return accounts }

declare global {
  interface Window {
    inboxFixture: {
      sent: () => typeof sent
      forget: () => void
      reset: () => void
      readOnly: () => void
      refuseNext: (reason: string) => void
      many: (count: number) => void
      choose: (agent: string | null) => void
      chosen: () => typeof prefs.questionDelegate
      told: () => typeof told
      refuseTelling: () => void
    }
  }
}
window.inboxFixture = {
  sent: () => sent,
  forget: () => { sent.length = 0 },
  reset: () => { questions = first(); notes = firstNotes(); canAnswer = true; sent.length = 0; told.length = 0; prefs = {}; refuseTelling = false; publish() },
  choose: (agent) => { prefs = { questionDelegate: agent ? { hostId: 'fixture', sessionId: agent } : null }; publish() },
  chosen: () => prefs.questionDelegate,
  told: () => told,
  refuseTelling: () => { refuseTelling = true },
  readOnly: () => { canAnswer = false; publish() },
  refuseNext: (reason) => { refuse = reason },
  many: (count) => {
    questions = Array.from({ length: count }, (_, n) => question({ id: `qst_${n}`, sessionId: 'SRE', title: `Question ${n}`, options: [{ id: 'a', label: 'Yes' }, { id: 'b', label: 'No' }] }))
    publish()
  },
}

// The asker's chat: the question as it was filed, then the answer as the agent was told.
const item = (n: number, type: Item['type'], body: Item['body']): Item =>
  ({ id: `i${n}`, sessionId: 'LLMOps', turnId: n < 4 ? 't1' : 't2', parentItemId: null, ordinal: n, type, status: 'completed', body, startedAt: '2026-12-18T07:02:00Z' }) as Item
const chat: Item[] = [
  item(1, 'command', { command: 'evals compare --nights 3', output: 'ok', exitCode: 0 }),
  item(2, 'tool', {
    name: 'mcp__outpost-local__question_ask', server: 'outpost-local', output: '{"id":"qst_evals","created":true}',
    input: { key: 'four-bit', title: 'Move nightly evals to the 4-bit build?', recommended: 'switch', askAgainAfter: '2026-12-20T09:00:00',
      options: [{ id: 'switch', label: 'Switch tonight' }, { id: 'shadow', label: 'Shadow for another week' }, { id: 'stay', label: 'Stay on 8-bit' }] },
  }),
  item(3, 'assistant_message', { text: 'I have asked in your Inbox and will carry on with tonight\'s run on the 8-bit build.' }),
  item(4, 'user_message', {
    text: '<outpost-answer question="qst_evals" key="four-bit" outcome="answered" by="operator">\nQuestion: Move nightly evals to the 4-bit build?\n\nYour note to yourself when you asked:\nSwitch: point evals/nightly.yaml at the 4-bit build.\n\nOptions:\n- switch: Switch tonight (recommended, chosen)\n- shadow: Shadow for another week\n- stay: Stay on 8-bit\n\nChosen: switch (Switch tonight)\nThe person\'s note: Keep the 8-bit build until the new year.\n</outpost-answer>',
    origin: { kind: 'question', outcome: 'answered', questionId: 'qst_evals', key: 'four-bit', title: 'Move nightly evals to the 4-bit build?', by: 'operator',
      option: { id: 'switch', label: 'Switch tonight' }, text: 'Keep the 8-bit build until the new year.' },
  }),
  item(5, 'assistant_message', { text: 'Switched. Tonight\'s evals use the 4-bit build.' }),
  item(6, 'user_message', {
    text: '<outpost-answer question="qst_brief" outcome="dropped" by="operator">\nQuestion: Keep the Saturday briefing?\n\nDropped: nobody will answer this question. Stop waiting for it.\n</outpost-answer>',
    origin: { kind: 'question', outcome: 'dropped', questionId: 'qst_brief', title: 'Keep the Saturday briefing?', by: 'operator' },
  }),
]

function Chat() {
  return (
    <SessionSenders rows={rows}>
      <div role="region" aria-label="Conversation" className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto max-w-3xl space-y-3 px-8 py-6">
          <Conversation items={chat} turns={new Map()} requests={new Map()} canSteer onAnswer={() => {}} quiet onQueued={() => {}} />
        </div>
      </div>
    </SessionSenders>
  )
}

// The Preferences row that chooses the agent, saving into the fixture's own preferences.
function Choosing() {
  const { questionDelegate } = usePreferences()
  return (
    <div className="mx-auto w-full max-w-2xl space-y-6 p-8">
      <QuestionDelegate choice={questionDelegate} save={(patch) => { prefs = { ...prefs, ...patch } as typeof prefs; publish() }} />
    </div>
  )
}

function Fixture() {
  return (
    <div className="flex h-dvh bg-background text-foreground">
      <aside id="app-navigation" className="flex w-64 shrink-0 flex-col justify-end border-r border-border bg-sidebar">
        <SidebarFooter fill onOpen={() => {}} />
      </aside>
      <main className="flex min-w-0 flex-1 flex-col">
        <Routes>
          <Route path="/inbox" element={<InboxPage />} />
          <Route path="/chat" element={<Chat />} />
          <Route path="/preferences" element={<Choosing />} />
          <Route path="*" element={<p data-elsewhere>Elsewhere</p>} />
        </Routes>
      </main>
      <Toaster position="top-center" />
    </div>
  )
}

const start = new URLSearchParams(location.search).get('at') ?? '/inbox'
createRoot(document.getElementById('root')!).render(<MemoryRouter initialEntries={[start]}><Fixture /></MemoryRouter>)
