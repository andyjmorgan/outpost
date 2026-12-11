import type { Session } from '../outpost/sessions'
import { SessionCard, SessionCards } from '../session/SessionCard'
import { PinnedMark, ReminderMark } from '../session/SessionRowMenu'

// Every state an Activity card can be in, from fixed data. Nothing here talks to a machine.

const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString()
const base = (id: string, harness: Session['harness'], status: Session['status'], minutes: number, extra: Partial<Session> = {}): Session =>
  ({ id, harness, status, cwd: '/home/me/source/outpost', createdAt: ago(minutes + 30), updatedAt: ago(minutes), ...extra }) as Session
const outpost = { github: 'andyjmorgan/outpost', root: '/home/me/source/outpost' }
const pr = (number: number, state: 'open' | 'draft' | 'merged' | 'closed' | 'unknown') => ({ repo: 'andyjmorgan/outpost', number, state, title: `Change ${number}` })

const CASES: { title: string; machine: string; session: Session; flagged?: boolean; pinned?: boolean; stale?: boolean }[] = [
  { title: 'Relay reconnect', machine: 'minigpu', session: base('working', 'claude', 'running', 0, { repositories: [outpost], pullRequests: [pr(384, 'open')] }) },
  { title: 'Approve the migration', machine: 'studio-mac', flagged: true, session: base('approval', 'codex', 'waiting', 2, { pendingRequest: { id: 'r', kind: 'approval' }, repositories: [outpost] } as unknown as Partial<Session>) },
  { title: 'Which branch name?', machine: 'build-box', session: base('question', 'opencode', 'waiting', 4, { pendingRequest: { id: 'r', kind: 'question' } } as unknown as Partial<Session>) },
  { title: 'Plan for the iOS drawer', machine: 'macbook', session: base('plan', 'claude', 'waiting', 6, { pendingRequest: { id: 'r', kind: 'plan' } } as unknown as Partial<Session>) },
  { title: 'Nightly flaky tests', machine: 'build-box', session: base('failed', 'pi', 'failed', 40, { repositories: [outpost] }) },
  { title: 'Long refactor', machine: 'minigpu', session: base('limit', 'claude', 'failed', 90, { lastError: { class: 'usage_limit', message: '' } } as unknown as Partial<Session>) },
  { title: 'Watch the deploy', machine: 'minigpu', pinned: true, session: base('tasks', 'codex', 'idle', 12, { backgroundTasks: [{ id: 'a', title: 'kubectl rollout status', kind: 'command' }, { id: 'b', title: 'tail logs', kind: 'command' }] } as unknown as Partial<Session>) },
  { title: 'Desktop updater across repos', machine: 'build-box', session: base('many', 'grok', 'idle', 1440, { repositories: [outpost, { github: 'andyjmorgan/outpost-ios', root: '/x' }, { github: 'andyjmorgan/lab', root: '/y' }], pullRequests: [pr(377, 'merged'), pr(378, 'closed'), pr(379, 'draft')] }) },
  { title: 'Reminder due', machine: 'studio-mac', session: base('remind', 'claude', 'idle', 30, { reminder: { at: new Date(Date.now() + 3_600_000).toISOString() } }) },
  { title: 'Reminder gone off', machine: 'studio-mac', flagged: true, pinned: true, session: base('fired', 'antigravity', 'idle', 120, { reminder: { at: ago(5), firedAt: ago(5) } }) },
  { title: 'New worktree', machine: 'minigpu', session: base('setup', 'claude', 'starting', 0, { preparation: { attempt: '1', branch: 'feat/groups', from: 'main', key: 'k', phase: 'checkout', done: 40, total: 100, reportedAt: ago(0) } } as unknown as Partial<Session>) },
  { title: 'Setup that failed', machine: 'minigpu', session: base('setupfail', 'codex', 'idle', 3, { preparation: { attempt: '1', branch: 'feat/x', from: 'main', key: 'k', phase: 'failed', reportedAt: ago(3) } } as unknown as Partial<Session>) },
  { title: 'On a machine that dropped', machine: 'easternkingdoms', stale: true, session: base('stale', 'claude', 'running', 8, { repositories: [outpost] }) },
  { title: 'Shipped groups', machine: 'minigpu', session: base('done', 'claude', 'idle', 2880, { archivedAt: ago(60), repositories: [outpost], pullRequests: [pr(403, 'merged')] }) },
  { title: 'A title long enough that it cannot possibly fit on one line of a card', machine: 'a-machine-with-a-very-long-hostname.local', session: base('long', 'codex', 'idle', 600, { repositories: [{ github: 'andyjmorgan/a-repository-with-a-long-name', root: '/z' }], pullRequests: [pr(12345, 'unknown')] }) },
  { title: 'Scratch folder', machine: 'macbook', session: base('plain', 'claude', 'idle', 5) },
]

export function SessionCardsGallery() {
  return (
    <SessionCards>
      {CASES.map((c) => (
        <SessionCard
          key={c.session.id}
          session={c.session}
          title={c.title}
          machine={c.machine}
          stale={c.stale}
          onOpen={() => {}}
          flagged={c.flagged}
          marks={(c.pinned || c.session.reminder) && (
            <>
              {c.pinned && <PinnedMark />}
              {c.session.reminder && <ReminderMark reminder={c.session.reminder} withTime />}
            </>
          )}
        />
      ))}
    </SessionCards>
  )
}
