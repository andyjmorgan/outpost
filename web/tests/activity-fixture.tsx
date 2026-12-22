// Real Activity page, with only its live machine feed replaced for deterministic browser checks.
import { useSyncExternalStore } from 'react'
import { createRoot } from 'react-dom/client'
import { useState } from 'react'
import { MemoryRouter } from 'react-router-dom'
import { CircleAlert, CircleCheck, Ellipsis, X } from 'lucide-react'
import { Toaster } from 'sonner'
import { useGroupPick, useSessionGroups } from '../src/session/GroupDialogs'
import { reloadGroups } from '../src/session/groups'
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '../src/ui/components/dialog'
import { Row } from '../src/components/SettingsList'
import { MoveToGroup } from '../src/session/SessionRowMenu'
import { Button } from '../src/ui/components/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '../src/ui/components/dropdown-menu'
import { DESKTOP, useMedia } from '../src/lib'
import { SessionsPage } from '../src/pages/SessionsPage'
import type { Activity, ActivityRow } from '../src/session/activity'
import '../src/index.css'

const row = (id: string, machine: string, title: string, status: 'running' | 'idle', ...repos: string[]): ActivityRow => ({
  hostId: machine, machine, title, folder: '~/source/outpost',
  session: { id, title, harness: 'codex', status, cwd: '/source/outpost', createdAt: new Date().toISOString(), updatedAt: new Date().toISOString(), repositories: repos.map(github => ({ github })) } as ActivityRow['session'],
})
const reminded = (r: ActivityRow, reminder: NonNullable<ActivityRow['session']['reminder']>): ActivityRow => ({ ...r, session: { ...r.session, reminder } })
const initialRows = [
  reminded(row('a', 'minigpu', 'Add Activity filters', 'running', 'andyjmorgan/outpost'), { at: new Date(Date.now() + 3_600_000).toISOString() }),
  reminded(row('b', 'minigpu', 'Update the homepage', 'idle', 'andyjmorgan/homepage'), { at: new Date(Date.now() - 60_000).toISOString(), firedAt: new Date().toISOString() }),
  row('c', 'macbook', 'Review the mobile layout', 'idle', 'andyjmorgan/homepage', 'andyjmorgan/outpost'),
  row('d', 'studio', 'Explore a local project', 'idle'),
]
let activity: Activity = {
  loaded: true, rows: initialRows, machines: { total: 3, online: 3, unreachable: 0 },
  hosts: ['minigpu', 'macbook', 'studio'].map(machine => ({ hostId: machine, machine, gemini: false, manageAgents: false, favoriteAgents: false, deleteAgents: false, manageSchedules: false, terminal: false, remind: machine === 'minigpu' })),
}
const listeners = new Set<() => void>()
export function useActivity() {
  return useSyncExternalStore(fn => { listeners.add(fn); return () => { listeners.delete(fn) } }, () => activity)
}
declare global {
  interface Window {
    updateFilterFixture: (mode: 'add' | 'remove') => void
    setActivityMachines: (machines: Activity['machines']) => void
    sessionStarts: number
    setWaiting: (id: string) => void
    openNewSession: (open: boolean) => void
    sessionCreates: number
    reloadGroups: () => Promise<void>
    showSessionMenu: (sessionId: string | null) => void
  }
}
window.sessionStarts = 0
window.updateFilterFixture = mode => {
  activity = { ...activity, rows: mode === 'remove' ? [] : [...initialRows, row('e', 'studio', 'New repository discovered live', 'idle', 'andyjmorgan/new-project')] }
  listeners.forEach(fn => fn())
}
window.setWaiting = id => {
  activity = { ...activity, rows: activity.rows.map(r => r.session.id === id ? { ...r, session: { ...r.session, status: 'waiting', pendingRequest: { id: 'req', kind: 'approval' } } as ActivityRow['session'] } : r) }
  listeners.forEach(fn => fn())
}
window.setActivityMachines = machines => {
  activity = { ...activity, machines }
  listeners.forEach(fn => fn())
}

// A session's own menu as SessionPage builds its grouping part: the real hook and MoveToGroup,
// between Rename and Mark complete. The rest of that page needs a live machine.
function SessionMenu({ sessionId }: { sessionId: string }) {
  const wide = useMedia(DESKTOP)
  const grouping = useSessionGroups(activity.rows.find(r => r.session.id === sessionId)!.hostId, sessionId)
  return (
    <header className="flex items-center justify-between border-b border-border px-4 py-2" data-session-header>
      <span className="text-sm font-semibold">{activity.rows.find(r => r.session.id === sessionId)!.title}</span>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="iconSm" aria-label="Session menu"><Ellipsis /></Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem>Show every step</DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem>Rename</DropdownMenuItem>
          {grouping.groups && <MoveToGroup desktop={wide} groups={grouping.groups} />}
          {grouping.groups && !wide && <DropdownMenuSeparator />}
          <DropdownMenuItem>Mark complete</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {grouping.dialog}
    </header>
  )
}

// New session as NewSessionDialog lays out its group: the real picker hook inside the dialog's
// form beside the prompt, and the name dialog outside that form. The rest of that dialog needs a
// live machine.
function NewSession({ onClose }: { onClose: () => void }) {
  const [prompt, setPrompt] = useState('')
  const groupPick = useGroupPick()
  return (
    <>
      <Dialog open onOpenChange={(open) => !open && (groupPick.dialog ? groupPick.cancelNaming() : onClose())}>
        <DialogContent className="max-w-md" aria-describedby={undefined}>
          <form className="contents" data-group={groupPick.groupId ?? ''} onSubmit={(e) => { e.preventDefault(); window.sessionCreates++ }}>
            <DialogHeader><DialogTitle>New session</DialogTitle></DialogHeader>
            <DialogBody className="space-y-3">
              <div className="divide-y divide-border rounded-xl border border-border">
                <Row label="Machine"><span className="text-[13px] font-medium">minigpu</span></Row>
                <Row label="Group">{groupPick.picker}</Row>
              </div>
              <textarea aria-label="First prompt" rows={3} value={prompt} onChange={(e) => setPrompt(e.target.value)} placeholder="What would you like to work on?" className="block w-full resize-none rounded-lg border border-border bg-elevated p-2.5 text-[13px] leading-5 outline-none placeholder:text-faint-foreground" />
            </DialogBody>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={onClose}>Cancel</Button>
              <Button type="submit" variant="primary">Create</Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
      {groupPick.dialog}
    </>
  )
}
window.sessionCreates = 0
window.reloadGroups = reloadGroups

function Fixture() {
  const [creating, setCreating] = useState(false)
  const [menuFor, setMenuFor] = useState<string | null>(null)
  window.openNewSession = setCreating
  window.showSessionMenu = setMenuFor
  return (
    <MemoryRouter>
      {menuFor && <SessionMenu sessionId={menuFor} />}
      <main className="mx-auto flex max-w-5xl flex-col gap-5 p-4 md:gap-6 md:p-8">
        <SessionsPage onNewSession={() => { window.sessionStarts++ }} />
      </main>
      {creating && <NewSession onClose={() => setCreating(false)} />}
      {/* As main.tsx sets it up. */}
      <Toaster
        position="top-center"
        closeButton
        icons={{ success: <CircleCheck className="size-4 text-success" />, error: <CircleAlert className="size-4 text-danger" />, close: <X className="size-3.5" /> }}
        toastOptions={{
          closeButtonAriaLabel: 'Dismiss',
          classNames: {
            toast: '!rounded-lg !border-border !bg-card !py-2.5 !text-[13px] !text-foreground !shadow-2xl',
            description: '!text-muted-foreground',
            closeButton: '!static !inset-auto !order-1 !ml-auto !size-6 !shrink-0 !transform-none !rounded-lg !border-transparent !bg-transparent !p-0 !text-muted-foreground !shadow-none hover:!border-transparent hover:!bg-elevated hover:!text-foreground',
          },
        }}
      />
    </MemoryRouter>
  )
}

createRoot(document.getElementById('root')!).render(<Fixture />)
