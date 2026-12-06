// Real Activity page, with only its live machine feed replaced for deterministic browser checks.
import { useSyncExternalStore } from 'react'
import { createRoot } from 'react-dom/client'
import { MemoryRouter } from 'react-router-dom'
import { SessionsPage } from '../src/pages/SessionsPage'
import type { Activity, ActivityRow } from '../src/session/activity'
import '../src/index.css'

const row = (id: string, machine: string, title: string, status: 'running' | 'idle', ...repos: string[]): ActivityRow => ({
  hostId: machine, machine, title, folder: '~/source/outpost',
  session: { id, title, harness: 'codex', status, cwd: '/source/outpost', createdAt: new Date().toISOString(), updatedAt: new Date().toISOString(), repositories: repos.map(github => ({ github })) } as ActivityRow['session'],
})
const initialRows = [
  row('a', 'minigpu', 'Add Activity filters', 'running', 'andyjmorgan/outpost'),
  row('b', 'minigpu', 'Update the homepage', 'idle', 'andyjmorgan/homepage'),
  row('c', 'macbook', 'Review the mobile layout', 'idle', 'andyjmorgan/homepage', 'andyjmorgan/outpost'),
  row('d', 'studio', 'Explore a local project', 'idle'),
]
let activity: Activity = {
  loaded: true, rows: initialRows, machines: { total: 3, online: 3, unreachable: 0 },
  hosts: ['minigpu', 'macbook', 'studio'].map(machine => ({ hostId: machine, machine, gemini: false, manageAgents: false, favoriteAgents: false, deleteAgents: false, manageSchedules: false, terminal: false })),
}
const listeners = new Set<() => void>()
export function useActivity() {
  return useSyncExternalStore(fn => { listeners.add(fn); return () => { listeners.delete(fn) } }, () => activity)
}
declare global { interface Window { updateFilterFixture: (mode: 'add' | 'remove') => void } }
window.updateFilterFixture = mode => {
  activity = { ...activity, rows: mode === 'remove' ? [] : [...initialRows, row('e', 'studio', 'New repository discovered live', 'idle', 'andyjmorgan/new-project')] }
  listeners.forEach(fn => fn())
}

createRoot(document.getElementById('root')!).render(
  <MemoryRouter>
    <main className="mx-auto flex max-w-5xl flex-col gap-5 p-4 md:gap-6 md:p-8">
      <SessionsPage onNewSession={() => {}} />
    </main>
  </MemoryRouter>,
)
