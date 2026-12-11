// The real sidebar navigation, with a controllable activity feed for browser checks.
import { useSyncExternalStore } from 'react'
import { createRoot } from 'react-dom/client'
import { MemoryRouter } from 'react-router-dom'
import { PanelLeftClose, PanelLeftOpen } from 'lucide-react'
import { SidebarNavigation } from '../src/components/AppLayout'
import { useSidebarCollapsed } from '../src/components/SidebarDisclosure'
import { Button } from '../src/ui/components/button'
import { cn, DESKTOP, useMedia } from '../src/lib'
import type { Activity, ActivityRow } from '../src/session/activity'
import type { Session } from '../src/outpost/sessions'
import '../src/index.css'

export { isBusyAgent, sidebarAgentGroups } from '../src/session/activity'

const row = (title: string, status = 'idle', favorite?: number, named = true): ActivityRow => ({
  hostId: 'fixture', machine: 'Build machine', title, folder: '~/outpost',
  session: {
    id: title, title, harness: 'codex', status, cwd: '/source/outpost',
    createdAt: new Date().toISOString(), updatedAt: new Date().toISOString(),
    agent: named ? { job: 'Checks the current build', iconUrl: '', revision: '1',
      favoritedAt: favorite ? `2026-12-0${favorite}T00:00:00Z` : undefined } : undefined,
  } as Session,
})
const initialRows = [
  row('SRE', 'running', 5), row('Navi', 'idle', 4), row('DevOps', 'running', 3), row('Builds', 'idle', 2), row('Reports', 'idle', 1),
  row('LLMOps', 'waiting'), row('Flywheel', 'running'), row('Competitive-Analysis'), row('Librarian'), row('Morning Report'),
  ...['bug in windows', 'Design: Activity groups', 'Seal identifying strings', 'Pi support', 'looking at this session'].map(name => row(name, 'idle', undefined, false)),
]
let activity: Activity = {
  loaded: true, rows: initialRows, machines: { total: 1, online: 1, unreachable: 0 }, hosts: [],
}
const listeners = new Set<() => void>()
export function useActivity() {
  return useSyncExternalStore(fn => { listeners.add(fn); return () => { listeners.delete(fn) } }, () => activity)
}
const publish = (rows: ActivityRow[]) => {
  activity = { ...activity, rows }
  listeners.forEach(fn => fn())
}
declare global {
  interface Window {
    sidebarFixture: {
      update: (name: string, patch: Partial<Session>) => void
      overflow: () => void
      reset: () => void
    }
  }
}
window.sidebarFixture = {
  update: (name, patch) => publish(activity.rows.map(r => r.title === name ? { ...r, session: { ...r.session, ...patch } } : r)),
  overflow: () => publish([...initialRows, ...Array.from({ length: 20 }, (_, i) => row(`Idle ${String(i).padStart(2, '0')}`))]),
  reset: () => publish(initialRows),
}

function Fixture() {
  const desktop = useMedia(DESKTOP)
  const [collapsed, toggle] = useSidebarCollapsed('outpost-sidebar-collapsed')
  const rail = desktop && collapsed
  return (
    <aside id="app-navigation" className={cn('flex h-dvh w-64 flex-col border-r border-border bg-sidebar', rail && 'w-16')}>
      <SidebarNavigation desktop={desktop} collapsed={collapsed} onOpen={() => {}} onNewSession={() => {}} />
      <div className="flex shrink-0 justify-end border-t border-border p-3">
        <Button size="iconSm" variant="outline" onClick={toggle} aria-label={rail ? 'Expand navigation' : 'Collapse navigation'}>
          {rail ? <PanelLeftOpen /> : <PanelLeftClose />}
        </Button>
      </div>
    </aside>
  )
}

createRoot(document.getElementById('root')!).render(<MemoryRouter><Fixture /></MemoryRouter>)
