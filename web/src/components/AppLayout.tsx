import { useEffect, useRef, useState, type ReactNode } from 'react'
import * as Tooltip from '@radix-ui/react-tooltip'
import { NavLink, useLocation, useMatch, useNavigate } from 'react-router-dom'
import { ChevronDown, Inbox, Menu, SlidersHorizontal, Server, SquareTerminal, Timer } from 'lucide-react'
import { Button } from '../ui/components/button'
import { MobileMenuContext } from './PageHeader'
import { cn, DESKTOP, trackKeyboardViewport, useMedia } from '../lib'
import { loadPreferences } from '../preferences'
import { FloatingTerminals } from '../terminal/FloatingTerminals'
import { isBusyAgent, sidebarAgentGroups, useActivity, type ActivityRow } from '../session/activity'
import { rowKey } from '../session/rowKey'
import { useSessionPeek } from './SessionPeek'
import { openShell, patchWindow, terminalPath, useTerminals, tmuxShell } from '../terminal/store'
import { useTmux, type TmuxSession } from '../terminal/tmux'
import { chatPath } from '../outpost/sessions'
import { isUnreadWorker } from '../outpost/inbox'
import { inboxCounts } from '../session/inbox'
import { useUnreachableHosts } from '../outpost/hosts'
import { SessionIcon } from './HarnessIcon'
import { CountBadge } from './CountBadge'
import { SidebarUsage } from './SidebarUsage'
import { SidebarNotes } from './SidebarNotes'
import { SidebarControl, sidebarControl, sidebarIcon } from './SidebarControl'
import { SidebarDisclosure, useSidebarCollapsed } from './SidebarDisclosure'
import { sessionState } from '../session/SessionRow'
import { NeedsYou } from '../session/NeedsYou'
import { NewSessionButton } from '../pages/NewSessionDialog'
import { SignInWait } from './SignInWait'
import { useFeature } from '../features'
import { useGroups } from '../session/groups'
import { groupRollup, sidebarSections } from '../session/activityGroups'
import { sectionFolded, setActivityFolded, useActivityFolded, useActivityGroupBy } from '../session/activityLayout'


const ROW_REST = 'text-muted-foreground hover:bg-elevated/50 hover:text-foreground'

const SUB = 'flex cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left text-xs transition-colors'

function SidebarDestination({ title, to, onOpen }: { title: string; to: string; onOpen: () => void }) {
  return (
    <h2 className="min-w-0 flex-1">
      <NavLink to={to} end onClick={onOpen} aria-label={title}
        className="sidebar-heading flex min-h-7 items-center rounded-md px-2 hover:bg-elevated hover:text-foreground aria-[current=page]:bg-elevated aria-[current=page]:text-foreground max-md:min-h-11">
        {title}
      </NavLink>
    </h2>
  )
}

function CurrentSessions({ rows, named = false, showUnread = false, onOpen }: { rows: ActivityRow[]; named?: boolean; showUnread?: boolean; onOpen: () => void }) {
  if (!rows.length) return null
  return (
    <div data-current-sessions={named ? undefined : true} className="space-y-px">
      {rows.map((r) => (
        <SessionLink key={rowKey(r)} row={r} showUnread={showUnread && !named} onOpen={onOpen} />
      ))}
    </div>
  )
}

/**
 * The sessions under Activity. While Activity is grouped by the person's groups (the Labs switch
 * on), they are grouped here too: sessions in no group first, then each group with something
 * open, under a heading that folds. Folds are the page's, so a group folds in both places.
 * Group by Status keeps the flat list.
 */
function ActivitySessions({ rows, limit, showUnread = false, onOpen }: { rows: ActivityRow[]; limit?: number; showUnread?: boolean; onOpen: () => void }) {
  const groupsOn = useFeature('activity_groups')
  const groupBy = useActivityGroupBy()
  const byGroups = groupsOn && groupBy === 'groups'
  const { groups, members, loaded } = useGroups(byGroups)
  const folded = useActivityFolded()
  if (!byGroups || !loaded) return <CurrentSessions rows={limit === undefined ? rows : rows.slice(0, limit)} showUnread={showUnread} onOpen={onOpen} />
  const sections = sidebarSections(rows, groups, members, (s) => sectionFolded(s, folded), limit)
  return (
    <div data-sidebar-groups className="space-y-px">
      {sections.map((s) => {
        if (!s.group) return <CurrentSessions key={s.id} rows={s.rows} showUnread={showUnread} onOpen={onOpen} />
        const open = !sectionFolded(s, folded)
        const rollup = groupRollup(s.rows)
        const waiting = rollup.waiting
        const unread = showUnread ? rollup.unread : 0
        const hasRollup = !open && (waiting > 0 || unread > 0)
        return (
          <section key={s.id} aria-label={s.label} data-sidebar-group={s.id}>
            <button type="button" aria-expanded={open} onClick={() => setActivityFolded(s.id, open, !!s.foldedByDefault)}
              className="mt-1.5 flex min-h-7 w-full cursor-pointer items-center gap-1.5 rounded-md px-2 text-left text-[11px] font-medium text-muted-foreground hover:bg-elevated hover:text-foreground max-md:min-h-11">
              <span className="truncate">{s.label}</span>
              <span className="font-mono text-faint-foreground">{s.rows.length}</span>
              {hasRollup && (
                <span className="ml-auto flex shrink-0 items-center gap-2">
                  {waiting > 0 && (
                    <span data-group-waiting className="flex shrink-0 items-center gap-1 text-warning">
                      <span aria-hidden="true" className="size-1.5 rounded-full bg-warning" />
                      {waiting}<span className="sr-only"> waiting</span>
                    </span>
                  )}
                  {unread > 0 && (
                    <span data-group-unread className="flex shrink-0 items-center gap-1 text-info">
                      <span aria-hidden="true" className="size-1.5 rounded-full bg-info" />
                      {unread}<span className="sr-only"> unread</span>
                    </span>
                  )}
                </span>
              )}
              {/* Down to open, up to fold, as the sidebar's other disclosures. */}
              <ChevronDown aria-hidden="true" className={cn('size-3 shrink-0', !hasRollup && 'ml-auto', open && 'rotate-180')} />
            </button>
            {open && <CurrentSessions rows={s.rows} showUnread={showUnread} onOpen={onOpen} />}
          </section>
        )
      })}
    </div>
  )
}

/** One session in the sidebar; resting the mouse on it shows what it is in full. */
function SessionLink({ row: r, tile = false, showUnread = false, onOpen }: { row: ActivityRow; tile?: boolean; showUnread?: boolean; onOpen: () => void }) {
  const unread = showUnread && isUnreadWorker(r.session)
  const st = sessionState(r.session, r.stale, unread)
  const busyAgent = !!r.session.agent && isBusyAgent(r.session)
  const attention = st.tone === 'warning' || st.tone === 'danger' ? st.tone : undefined
  const { handlers, peek } = useSessionPeek(r)
  return (
    <>
      <NavLink
        to={chatPath(r.hostId, r.session, r.session.pendingRequest?.id)}
        aria-label={r.title}
        aria-description={tile ? `${r.machine}, ${st.label}` : attention ? st.label : unread ? 'Unread' : undefined}
        {...handlers}
        onClick={() => {
          handlers.onClick()
          onOpen()
        }}
        data-state={r.session.status}
        className={({ isActive }) => cn(SUB, 'min-h-8 max-md:min-h-11 max-md:py-1.5', tile && 'min-w-0 w-16 flex-col gap-1 px-1 py-1', isActive ? 'bg-elevated text-foreground' : unread ? 'font-medium text-foreground hover:bg-elevated/50' : ROW_REST)}
      >
        <SessionIcon session={r.session} size={tile ? 'lg' : 'inline'} attention={attention}
          working={st.live || busyAgent} workingLabel={busyAgent && st.tone === 'warning' ? st.label : undefined}
          count={r.session.archivedAt ? 0 : (r.session.backgroundTasks?.length ?? 0)}
          dim={!busyAgent && !unread && st.tone === 'muted'} className={cn('bg-transparent', !tile && 'size-6')} />
        <span className="max-w-full min-w-0 flex-1 truncate">{r.title}</span>
        {unread && !tile && <span aria-label="Unread" data-unread-spot className="size-1.5 shrink-0 rounded-full bg-info" />}
      </NavLink>
      {peek}
    </>
  )
}

export function SidebarNavigation({ desktop, onOpen, onNewSession }: {
  desktop: boolean; onOpen: () => void; onNewSession: () => void
}) {
  const { rows, notes } = useActivity()
  const inboxOn = useFeature('inbox')
  const inboxUnread = inboxOn ? inboxCounts(notes).unread : 0
  const selected = useMatch('/agents/:hostId/:sessionId')
  const selectedKey = selected ? rowKey({ hostId: selected.params.hostId!, session: { id: selected.params.sessionId! } }) : undefined
  const { favorites, active, idle } = sidebarAgentGroups(rows)
  const sessions = rows.filter(({ session }) => !session.agent && !session.archivedAt)
  const [agentsFolded, toggleAgents] = useSidebarCollapsed('outpost-sidebar-agents-collapsed', true)
  const selectedAgent = rows.find(row => rowKey(row) === selectedKey)
  const selectedIsIdle = idle.some(row => rowKey(row) === selectedKey)
  const revealedSelection = useRef<string | undefined>(undefined)
  useEffect(() => {
    if (!selectedKey) {
      revealedSelection.current = undefined
      return
    }
    // Wait for the agent to load. Reveal it once per selection, so a manual collapse sticks.
    if (!selectedAgent || revealedSelection.current === selectedKey) return
    revealedSelection.current = selectedKey
    if (selectedIsIdle && agentsFolded) toggleAgents()
  }, [selectedKey, selectedAgent, selectedIsIdle, agentsFolded, toggleAgents])
  return (
    <nav className="flex min-h-0 flex-1 flex-col overflow-hidden" aria-label="Main">
      {inboxOn && (
        <div className="shrink-0 border-b border-border px-4 py-2">
          <NavLink
            to="/inbox"
            onClick={onOpen}
            aria-label={inboxUnread > 0 ? `Inbox (${inboxUnread} unread)` : 'Inbox'}
            data-sidebar-inbox
            className={({ isActive }) => cn(
              'flex min-h-8 items-center gap-2 rounded-md px-2 text-[13px] font-medium transition-colors max-md:min-h-11',
              isActive ? 'bg-elevated text-foreground' : 'text-muted-foreground hover:bg-elevated/50 hover:text-foreground',
            )}
          >
            <Inbox aria-hidden="true" className="size-4 shrink-0" />
            <span className="truncate">Inbox</span>
            {inboxUnread > 0 && (
              <span data-inbox-count className="ml-auto inline-flex h-[18px] min-w-[18px] items-center justify-center rounded-full border border-border-strong bg-card px-1.5 font-mono text-[11px] font-semibold text-info">
                {inboxUnread > 99 ? '99+' : inboxUnread}
              </span>
            )}
          </NavLink>
        </div>
      )}
      <section aria-label="Agents" className="flex max-h-1/2 min-h-0 shrink-0 flex-col px-4 py-1">
        <div className="flex shrink-0 items-center">
          <SidebarDestination title="Agents" to="/agents" onOpen={onOpen} />
        </div>
        <div className="-mx-1 min-h-0 overflow-y-auto overscroll-contain px-1 py-1">
          {favorites.length > 0 && (
            <div role="group" aria-label="Favorite agents" className="mx-auto flex w-full max-w-52 flex-wrap justify-center gap-1 py-2">
              {favorites.map((row) => <SessionLink key={rowKey(row)} row={row} tile onOpen={onOpen} />)}
            </div>
          )}
          <CurrentSessions rows={active} named onOpen={onOpen} />
          <SidebarDisclosure title="Agents" folded={agentsFolded} toggle={toggleAgents} divider
            label={agentsFolded ? 'Show all agents' : 'Show active agents'} controls="sidebar-idle-agents" />
          <div id="sidebar-idle-agents" hidden={agentsFolded}>
            <CurrentSessions rows={idle} named onOpen={onOpen} />
          </div>
        </div>
      </section>
      <div className={cn('flex min-h-14 flex-1 flex-col px-4 py-1', !agentsFolded && 'border-t border-border')}>
        <div className="flex shrink-0 items-center gap-1">
          <SidebarDestination title="Activity" to="/activity" onOpen={onOpen} />
          {desktop && <NewSessionButton iconOnly onClick={onNewSession} />}
        </div>
        <div className="mt-1 min-h-0 flex-1 overflow-y-auto overscroll-contain">
          <ActivitySessions rows={sessions} limit={desktop ? undefined : 10} showUnread={inboxOn} onOpen={onOpen} />
        </div>
      </div>
    </nav>
  )
}

/** One entry per machine with open shells or discoverable tmux sessions. */
function Terminals({ tmux }: { tmux: TmuxSession[] }) {
  const windows = useTerminals()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const [folded, toggle] = useSidebarCollapsed('outpost-sidebar-terminals-collapsed')
  const machines = new Map(windows.map((w) => [w.hostId, w.machine]))
  for (const t of tmux) machines.set(t.hostId, t.machine)
  if (!machines.size) return null
  return (
    <nav aria-label="Terminals" data-terminals className="hidden max-h-[30%] shrink-0 overflow-y-auto border-t border-border px-4 py-2 md:block">
      <h2 aria-label="Terminals"><SidebarDisclosure title="Terminals" folded={folded} toggle={toggle} showTitle growsUp /></h2>
      {!folded && [...machines].sort((a, b) => a[1].localeCompare(b[1])).map(([hostId, machine]) => {
        const win = windows.find((w) => w.hostId === hostId)
        const current = win?.mode === 'docked' && pathname === terminalPath(hostId)
        return (
          <button key={hostId} type="button" aria-label={machine} aria-current={current ? 'page' : undefined}
            className={cn(SUB, 'min-h-8 w-full max-md:min-h-11', current ? 'bg-elevated text-foreground' : ROW_REST)}
            onClick={() => {
              if (win) {
                patchWindow(hostId, { hidden: false })
                if (win.mode === 'docked') navigate(terminalPath(hostId))
              } else {
                const session = tmux.find((t) => t.hostId === hostId)
                if (session) {
                  const to = openShell(hostId, machine, tmuxShell(session.name))
                  if (to) navigate(to)
                }
              }
            }}>
            <SquareTerminal className={cn('size-4 shrink-0', win && 'text-foreground')} />
            <span className="truncate">{machine}</span>
          </button>
        )
      })}
    </nav>
  )
}

// The iOS keyboard shrinks the visual viewport and Safari can then pan it to the focused
// field. Position the shell within the layout viewport using both visible bounds.
const IOS = typeof navigator !== 'undefined' && (/iP(hone|ad|od)/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1))

/** Footer destinations use the same icon controls in the drawer and desktop sidebar. */
function FooterLink({ to, name, icon, onOpen, end, hint, label = name }: {
  to: string; name: string; icon: ReactNode; onOpen: () => void; end?: boolean; hint?: string; label?: string
}) {
  return (
    <SidebarControl label={hint ?? name}>
      <NavLink to={to} end={end} onClick={onOpen} aria-label={label} className={sidebarControl}>
        <span className={sidebarIcon}>{icon}</span>
      </NavLink>
    </SidebarControl>
  )
}

/** Machines footer link, with a red badge on the icon once reconnect retries have given up. */
function MachinesLink({ fill, onOpen }: { fill: boolean; onOpen: () => void }) {
  const unreachable = useUnreachableHosts()
  const count = unreachable.length
  return (
    <FooterLink to="/machines" end={fill} name="Machines" onOpen={onOpen}
      hint={count > 0 ? `${unreachable.map((h) => h.name).join(', ')} offline` : undefined}
      label={count > 0 ? `Machines (${count} offline)` : 'Machines'}
      icon={
        <span className="relative shrink-0">
          <Server aria-hidden="true" className="size-4" />
          {count > 0 && (
            <CountBadge tone="danger" ground="sidebar" data-testid="machines-offline-badge" aria-hidden className="-right-1.5 -top-1.5">{count}</CountBadge>
          )}
        </span>
      } />
  )
}

export function SidebarFooter({ fill, onOpen }: { fill: boolean; onOpen: () => void }) {
  const inboxOn = useFeature('inbox')
  return (
    <Tooltip.Provider delayDuration={200}>
      <nav aria-label="Utilities" className="flex shrink-0 items-center justify-between border-t border-border px-3 py-1">
        <SidebarUsage />
        <FooterLink to="/triggers" name="Triggers" icon={<Timer aria-hidden="true" className="size-4" />} onOpen={onOpen} />
        <MachinesLink fill={fill} onOpen={onOpen} />
        <FooterLink to="/preferences" name="Preferences" icon={<SlidersHorizontal aria-hidden="true" className="size-4" />} onOpen={onOpen} />
        {!inboxOn && <SidebarNotes onOpen={onOpen} />}
      </nav>
    </Tooltip.Provider>
  )
}

export function AppLayout({ children, onNewSession }: { children: ReactNode; onNewSession: () => void }) {
  const { pathname } = useLocation()
  const fill = /\/sessions\/[^/]+$|^\/terminals\/|^\/agents\/[^/]+\/[^/]+$|^\/inbox(?:\/|$)/.test(pathname)
  useEffect(() => {
    void loadPreferences()
  }, [])
  const [open, setOpen] = useState(false)
  const tmux = useTmux()
  useEffect(() => IOS ? trackKeyboardViewport(document.documentElement) : undefined, [])
  // Below md the sidebar is a drawer moved off screen when closed: it must then be out of the tab
  // order and hidden from assistive technology, and opening it puts focus inside it.
  const desktop = useMedia(DESKTOP)
  const stowed = !desktop && !open
  const drawer = useRef<HTMLElement>(null)
  const opener = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (desktop || !open) return
    drawer.current?.querySelector<HTMLElement>('button, a[href]')?.focus()
    return () => opener.current?.focus({ preventScroll: true })
  }, [open, desktop])
  useEffect(() => {
    if (!open || desktop) return
    // A dialog over the drawer handles its own Escape (and marks it so); that one stays with it.
    const esc = (e: KeyboardEvent) => e.key === 'Escape' && !e.defaultPrevented && setOpen(false)
    document.addEventListener('keydown', esc)
    return () => document.removeEventListener('keydown', esc)
  }, [open, desktop])

  return (
    <div className={cn('flex h-[var(--app-height,100dvh)] overflow-hidden bg-background text-foreground', IOS && 'fixed inset-x-0 top-[var(--app-top,0px)]')}>
      {open && (
        <button aria-label="Close navigation" className="fixed inset-0 z-40 bg-black/30 md:hidden" onClick={() => setOpen(false)} />
      )}
      <aside
        id="app-navigation"
        ref={drawer}
        inert={stowed}
        aria-hidden={stowed || undefined}
        className={cn(
          'fixed inset-y-0 left-0 z-50 flex w-64 flex-col border-r border-border bg-sidebar transition-transform duration-200 md:relative md:translate-x-0',
          open ? 'translate-x-0' : '-translate-x-full',
        )}
      >
        <SidebarNavigation desktop={desktop} onOpen={() => setOpen(false)} onNewSession={onNewSession} />
        <Terminals tmux={tmux} />
        <SidebarFooter fill={fill} onOpen={() => setOpen(false)} />
      </aside>

      <MobileMenuContext.Provider value={
        <Button ref={opener} variant="outline" size="icon" className="size-8 shrink-0 md:hidden" aria-label="Open navigation" aria-controls="app-navigation" aria-expanded={open} onClick={() => setOpen(true)}>
          <Menu />
        </Button>
      }>
        <div inert={!desktop && open} className="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
          <NeedsYou />
          <SignInWait />
          {fill ? (
            // A session fills the screen: the conversation scrolls, the composer stays put.
            <main className="flex min-h-0 flex-1 flex-col overflow-hidden">{children}</main>
          ) : (
            <main className="flex-1 overflow-y-auto overscroll-contain">
              <div className="mx-auto w-full max-w-[1400px] space-y-4 p-4 md:space-y-6 md:p-6 lg:p-8">{children}</div>
            </main>
          )}
          <FloatingTerminals tmux={tmux} />
        </div>
      </MobileMenuContext.Provider>
    </div>
  )
}
