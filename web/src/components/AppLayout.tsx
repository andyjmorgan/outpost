import { useEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import * as Tooltip from '@radix-ui/react-tooltip'
import { NavLink, useLocation, useMatch, useNavigate } from 'react-router-dom'
import { Activity, ChevronDown, Menu, SlidersHorizontal, PanelLeftClose, PanelLeftOpen, Server, SquareTerminal, Timer, type LucideIcon } from 'lucide-react'
import { Button } from '../ui/components/button'
import { MobileMenuContext } from './PageHeader'
import { cn, DESKTOP, useMedia } from '../lib'
import { loadPreferences } from '../preferences'
import { FloatingTerminals } from '../terminal/FloatingTerminals'
import { isBusyAgent, sidebarAgentGroups, useActivity, type ActivityRow } from '../session/activity'
import { rowKey } from '../session/rowKey'
import { useSessionPeek } from './SessionPeek'
import { openShell, patchWindow, terminalPath, useTerminals, tmuxShell } from '../terminal/store'
import { useTmux, type TmuxSession } from '../terminal/tmux'
import { chatPath } from '../outpost/sessions'
import { useUnreachableHosts } from '../outpost/hosts'
import { SessionIcon } from './HarnessIcon'
import { CountBadge } from './CountBadge'
import { SidebarUsage } from './SidebarUsage'
import { SidebarControl, sidebarControl, sidebarIcon } from './SidebarControl'
import { SidebarDisclosure, useSidebarCollapsed } from './SidebarDisclosure'
import { sessionState } from '../session/SessionRow'
import { NeedsYou } from '../session/NeedsYou'
import { NewSessionButton } from '../pages/NewSessionDialog'
import { SignInWait } from './SignInWait'
import { useFeature } from '../features'
import { useGroups } from '../session/groups'
import { groupRollup, sidebarSections } from '../session/activityGroups'
import { setActivityFolded, useActivityFolded, useActivityGroupBy } from '../session/activityLayout'


const ROW = 'flex w-full cursor-pointer items-center gap-3 rounded-md px-3 text-sm font-medium text-foreground transition-colors hover:bg-elevated/50 aria-[current=page]:bg-elevated'
const ROW_REST = 'text-muted-foreground hover:bg-elevated/50 hover:text-foreground'

const SUB = 'flex cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left text-xs transition-colors'

function SidebarDestination({ title, to, icon: Icon, rail, onOpen }: {
  title: string; to: string; icon?: LucideIcon; rail: boolean; onOpen: () => void
}) {
  return (
    <h2 className="min-w-0 flex-1">
      <NavLink to={to} end onClick={onOpen} aria-label={title} title={rail ? title : undefined}
        className={rail ? ({ isActive }) => cn(ROW, 'justify-center px-0 py-2', !isActive && ROW_REST) : 'sidebar-heading flex min-h-7 items-center rounded-md px-2 hover:bg-elevated hover:text-foreground aria-[current=page]:bg-elevated aria-[current=page]:text-foreground max-md:min-h-11'}>
        {rail ? Icon && <Icon aria-hidden="true" className="size-4" /> : title}
      </NavLink>
    </h2>
  )
}

function CurrentSessions({ rows, collapsed, named = false, onOpen }: { rows: ActivityRow[]; collapsed: boolean; named?: boolean; onOpen: () => void }) {
  if (!rows.length) return null
  return (
    <div data-current-sessions={named ? undefined : true} className="space-y-px">
      {rows.map((r) => (
        <SessionLink key={rowKey(r)} row={r} collapsed={collapsed} onOpen={onOpen} />
      ))}
    </div>
  )
}

/**
 * The sessions under Activity. While Activity is grouped by the person's groups (the Labs switch
 * on), they are grouped here too: sessions in no group first, then each group with something
 * open, under a heading that folds. Folds are the page's, so a group folds in both places. The
 * icon rail shows them flat.
 */
function ActivitySessions({ rows, rail, collapsed, limit, onOpen }: { rows: ActivityRow[]; rail: boolean; collapsed: boolean; limit?: number; onOpen: () => void }) {
  const groupsOn = useFeature('activity_groups')
  const groupBy = useActivityGroupBy()
  const byGroups = groupsOn && groupBy === 'groups'
  const { groups, members, loaded } = useGroups(byGroups)
  const folded = useActivityFolded()
  if (!byGroups || !loaded || rail) return <CurrentSessions rows={limit === undefined ? rows : rows.slice(0, limit)} collapsed={collapsed} onOpen={onOpen} />
  const isFolded = (id: string, byDefault = false) => folded[id] ?? byDefault
  const sections = sidebarSections(rows, groups, members, (s) => isFolded(s.id, s.foldedByDefault), limit)
  return (
    <div data-sidebar-groups className="space-y-px">
      {sections.map((s) => {
        if (!s.group) return <CurrentSessions key={s.id} rows={s.rows} collapsed={collapsed} onOpen={onOpen} />
        const open = !isFolded(s.id, s.foldedByDefault)
        const waiting = groupRollup(s.rows).waiting
        return (
          <section key={s.id} aria-label={s.label} data-sidebar-group={s.id}>
            <button type="button" aria-expanded={open} onClick={() => setActivityFolded(s.id, open, !!s.foldedByDefault)}
              className="mt-1.5 flex min-h-7 w-full cursor-pointer items-center gap-1.5 rounded-md px-2 text-left text-[11px] font-medium text-muted-foreground hover:bg-elevated hover:text-foreground max-md:min-h-11">
              <span className="truncate">{s.label}</span>
              <span className="font-mono text-faint-foreground">{s.rows.length}</span>
              {!open && waiting > 0 && (
                <span data-group-waiting className="ml-auto flex shrink-0 items-center gap-1 text-warning">
                  <span aria-hidden="true" className="size-1.5 rounded-full bg-warning" />
                  {waiting}<span className="sr-only"> waiting</span>
                </span>
              )}
              {/* Down to open, up to fold, as the sidebar's other disclosures. */}
              <ChevronDown aria-hidden="true" className={cn('size-3 shrink-0', !(!open && waiting > 0) && 'ml-auto', open && 'rotate-180')} />
            </button>
            {open && <CurrentSessions rows={s.rows} collapsed={collapsed} onOpen={onOpen} />}
          </section>
        )
      })}
    </div>
  )
}

/** One session in the sidebar; resting the mouse on it shows what it is in full. */
function SessionLink({ row: r, collapsed, tile = false, onOpen }: { row: ActivityRow; collapsed: boolean; tile?: boolean; onOpen: () => void }) {
  const st = sessionState(r.session, r.stale)
  const busyAgent = !!r.session.agent && isBusyAgent(r.session)
  const attention = st.tone === 'warning' || st.tone === 'danger' ? st.tone : undefined
  const { handlers, peek } = useSessionPeek(r)
  return (
    <>
      <NavLink
        to={chatPath(r.hostId, r.session, r.session.pendingRequest?.id)}
        aria-label={r.title}
        aria-description={tile ? `${r.machine}, ${st.label}` : attention ? st.label : undefined}
        {...handlers}
        onClick={() => {
          handlers.onClick()
          onOpen()
        }}
        data-state={r.session.status}
        className={({ isActive }) => cn(SUB, 'min-h-8 max-md:min-h-11 max-md:py-1.5', tile && 'min-w-0 w-16 flex-col gap-1 px-1 py-1', collapsed && 'md:justify-center md:px-0', isActive ? 'bg-elevated text-foreground' : ROW_REST)}
      >
        <SessionIcon session={r.session} size={tile ? 'lg' : 'inline'} attention={attention}
          working={st.live || busyAgent} workingLabel={busyAgent && st.tone === 'warning' ? st.label : undefined}
          count={r.session.archivedAt ? 0 : (r.session.backgroundTasks?.length ?? 0)}
          dim={!busyAgent && st.tone === 'muted'} className={cn('bg-transparent', !tile && 'size-6')} />
        <span className={cn('max-w-full truncate', collapsed && 'md:hidden')}>{r.title}</span>
      </NavLink>
      {peek}
    </>
  )
}

export function SidebarNavigation({ desktop, collapsed, onOpen, onNewSession }: {
  desktop: boolean; collapsed: boolean; onOpen: () => void; onNewSession: () => void
}) {
  const { rows } = useActivity()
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
  const rail = desktop && collapsed
  return (
    <nav className="flex min-h-0 flex-1 flex-col overflow-hidden" aria-label="Main">
      <section aria-label="Agents" className={cn('flex max-h-1/2 min-h-0 shrink-0 flex-col px-4 py-1', rail && 'md:px-2')}>
        {!rail && <div className="flex shrink-0 items-center">
          <SidebarDestination title="Agents" to="/agents" rail={false} onOpen={onOpen} />
        </div>}
        <div className="-mx-1 min-h-0 overflow-y-auto overscroll-contain px-1 py-1">
          {favorites.length > 0 && (
            <div role="group" aria-label="Favorite agents" className={cn('mx-auto flex w-full max-w-52 flex-wrap justify-center gap-1 py-2', rail && 'max-w-none flex-col flex-nowrap')}>
              {favorites.map((row) => <SessionLink key={rowKey(row)} row={row}
                collapsed={rail} tile={!rail} onOpen={onOpen} />)}
            </div>
          )}
          <CurrentSessions rows={active} named collapsed={rail} onOpen={onOpen} />
          <SidebarDisclosure title="Agents" folded={agentsFolded} toggle={toggleAgents} divider
            label={agentsFolded ? 'Show all agents' : 'Show active agents'} controls="sidebar-idle-agents" />
          <div id="sidebar-idle-agents" hidden={agentsFolded}>
            <CurrentSessions rows={idle} named collapsed={rail} onOpen={onOpen} />
          </div>
        </div>
      </section>
      <div className={cn('flex min-h-14 flex-1 flex-col px-4 py-1', !agentsFolded && 'border-t border-border', rail && 'md:px-2')}>
        <div className="flex shrink-0 items-center gap-1">
          <SidebarDestination title="Activity" to="/activity" icon={Activity} rail={rail} onOpen={onOpen} />
          {desktop && !collapsed && <NewSessionButton iconOnly onClick={onNewSession} />}
        </div>
        <div className="mt-1 min-h-0 flex-1 overflow-y-auto overscroll-contain">
          <ActivitySessions rows={sessions} rail={rail} collapsed={collapsed} limit={desktop ? undefined : 10} onOpen={onOpen} />
        </div>
      </div>
    </nav>
  )
}

/** One entry per machine with open shells or discoverable tmux sessions. */
function Terminals({ collapsed, tmux }: { collapsed: boolean; tmux: TmuxSession[] }) {
  const windows = useTerminals()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const [hint, setHint] = useState<HTMLButtonElement | null>(null)
  const [folded, toggle] = useSidebarCollapsed('outpost-sidebar-terminals-collapsed')
  const machines = new Map(windows.map((w) => [w.hostId, w.machine]))
  for (const t of tmux) machines.set(t.hostId, t.machine)
  if (!machines.size) return null
  const anchor = collapsed && hint?.isConnected ? hint.getBoundingClientRect() : null
  return (
    <nav aria-label="Terminals" data-terminals onScroll={() => setHint(null)} className={cn('hidden max-h-[30%] shrink-0 overflow-y-auto border-t border-border px-4 md:block', collapsed ? 'py-1 md:px-2' : 'py-2')}>
      {!collapsed && <h2 aria-label="Terminals"><SidebarDisclosure title="Terminals" folded={folded} toggle={toggle} showTitle growsUp /></h2>}
      {collapsed && folded && (
        <button type="button" className={cn(ROW, 'justify-center px-0 py-2', ROW_REST)} aria-label="Show Terminals"
          aria-expanded={false} title="Show Terminals" onClick={toggle}>
          <SquareTerminal aria-hidden="true" className="size-4" />
        </button>
      )}
      {!folded && [...machines].sort((a, b) => a[1].localeCompare(b[1])).map(([hostId, machine]) => {
        const win = windows.find((w) => w.hostId === hostId)
        const current = win?.mode === 'docked' && pathname === terminalPath(hostId)
        return (
          <button key={hostId} type="button" aria-label={machine} aria-current={current ? 'page' : undefined}
            className={cn(SUB, 'min-h-8 w-full max-md:min-h-11', collapsed && 'justify-center px-0 py-2', current ? 'bg-elevated text-foreground' : ROW_REST)}
            onPointerEnter={(e) => { if (collapsed && e.pointerType !== 'touch') setHint(e.currentTarget) }}
            onPointerLeave={() => setHint(null)}
            onFocus={(e) => { if (collapsed) setHint(e.currentTarget) }}
            onBlur={() => setHint(null)}
            onKeyDown={(e) => { if (e.key === 'Escape') setHint(null) }}
            onClick={() => {
              setHint(null)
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
            {!collapsed && <span className="truncate">{machine}</span>}
          </button>
        )
      })}
      {anchor && anchor.width > 0 && createPortal(
        <div role="tooltip" className="pointer-events-none fixed z-[70] max-w-xs -translate-y-1/2 break-words rounded-md border border-border bg-card px-2 py-1 text-xs text-foreground shadow-sm"
          style={{ left: anchor.right + 8, top: anchor.top + anchor.height / 2 }}>
          {hint?.getAttribute('aria-label')}
        </div>, document.body)}
    </nav>
  )
}

// The iOS keyboard shrinks the visual viewport and Safari can then pan it to the focused
// field. Position the shell within the layout viewport using both visible bounds.
const IOS = typeof navigator !== 'undefined' && (/iP(hone|ad|od)/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1))

function useKeyboardViewport() {
  useEffect(() => {
    const vv = window.visualViewport
    if (!IOS || !vv) return
    const root = document.documentElement
    const sync = () => {
      // Pinching also changes these bounds. Keep the layout steady while zoomed.
      if (Math.abs(vv.scale - 1) > 0.01) return
      root.style.setProperty('--app-top', `${vv.offsetTop}px`)
      root.style.setProperty('--app-height', `${Math.round(vv.height)}px`)
    }
    sync()
    vv.addEventListener('resize', sync)
    vv.addEventListener('scroll', sync)
    return () => {
      vv.removeEventListener('resize', sync)
      vv.removeEventListener('scroll', sync)
      root.style.removeProperty('--app-top')
      root.style.removeProperty('--app-height')
    }
  }, [])
}

/** Footer destinations use the same icon controls in the drawer and desktop sidebar. */
function FooterLink({ to, name, icon, rail, onOpen, end, hint, label = name }: {
  to: string; name: string; icon: ReactNode; rail: boolean; onOpen: () => void; end?: boolean; hint?: string; label?: string
}) {
  return (
    <SidebarControl label={hint ?? name} rail={rail}>
      <NavLink to={to} end={end} onClick={onOpen} aria-label={label} className={sidebarControl}>
        <span className={sidebarIcon}>{icon}</span>
      </NavLink>
    </SidebarControl>
  )
}

/** Machines footer link, with a red badge on the icon once reconnect retries have given up. */
function MachinesLink({ rail, fill, onOpen }: { rail: boolean; fill: boolean; onOpen: () => void }) {
  const unreachable = useUnreachableHosts()
  const count = unreachable.length
  return (
    <FooterLink to="/machines" end={fill} name="Machines" rail={rail} onOpen={onOpen}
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

export function SidebarFooter({ rail, fill, onOpen, toggleCollapsed }: {
  rail: boolean; fill: boolean; onOpen: () => void; toggleCollapsed: () => void
}) {
  const collapseLabel = rail ? 'Expand navigation' : 'Collapse navigation'
  return (
    <Tooltip.Provider delayDuration={200}>
      <nav aria-label="Utilities" className={cn('flex shrink-0 items-center justify-between border-t border-border px-3 py-1', rail && 'justify-center px-2')}>
        {!rail && <>
          <SidebarUsage />
          <FooterLink to="/triggers" name="Triggers" icon={<Timer aria-hidden="true" className="size-4" />} rail={rail} onOpen={onOpen} />
          <MachinesLink rail={rail} fill={fill} onOpen={onOpen} />
          <FooterLink to="/preferences" name="Preferences" icon={<SlidersHorizontal aria-hidden="true" className="size-4" />} rail={rail} onOpen={onOpen} />
        </>}
        <div className={cn('relative ml-2 hidden md:block', rail && 'ml-0')}>
          {!rail && <span aria-hidden="true" className="absolute left-0 top-1/2 h-4 -translate-x-1 -translate-y-1/2 border-l border-border" />}
          <SidebarControl label={collapseLabel} rail={rail}>
            <button type="button" className={sidebarControl} onClick={toggleCollapsed}
              aria-label={collapseLabel} aria-expanded={!rail} aria-controls="app-navigation">
              <span className={sidebarIcon}>
                {rail ? <PanelLeftOpen aria-hidden="true" className="size-4" /> : <PanelLeftClose aria-hidden="true" className="size-4" />}
              </span>
            </button>
          </SidebarControl>
        </div>
      </nav>
    </Tooltip.Provider>
  )
}

export function AppLayout({ children, onNewSession }: { children: ReactNode; onNewSession: () => void }) {
  const { pathname } = useLocation()
  const fill = /\/sessions\/[^/]+$|^\/terminals\/|^\/agents\/[^/]+\/[^/]+$/.test(pathname)
  useEffect(() => {
    void loadPreferences()
  }, [])
  const [open, setOpen] = useState(false)
  // Collapsed applies from md up, where the sidebar is a rail of icons; the mobile drawer is always full.
  const [collapsed, toggleCollapsed] = useSidebarCollapsed('outpost-sidebar-collapsed')
  const tmux = useTmux()
  useKeyboardViewport()
  // Below md the sidebar is a drawer moved off screen when closed: it must then be out of the tab
  // order and hidden from assistive technology, and opening it puts focus inside it.
  const desktop = useMedia(DESKTOP)
  const rail = desktop && collapsed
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
          'fixed inset-y-0 left-0 z-50 flex w-64 flex-col border-r border-border bg-sidebar transition-[transform,width] duration-200 md:relative md:translate-x-0',
          open ? 'translate-x-0' : '-translate-x-full',
          collapsed && 'md:w-16',
        )}
      >
        <SidebarNavigation desktop={desktop} collapsed={collapsed} onOpen={() => setOpen(false)} onNewSession={onNewSession} />
        <Terminals collapsed={rail} tmux={tmux} />
        <SidebarFooter rail={rail} fill={fill} onOpen={() => setOpen(false)} toggleCollapsed={toggleCollapsed} />
      </aside>

      <MobileMenuContext.Provider value={
        <Button ref={opener} variant="outline" size="icon" className="-my-1.5 -ml-2 size-11 shrink-0 md:hidden" aria-label="Open navigation" aria-controls="app-navigation" aria-expanded={open} onClick={() => setOpen(true)}>
          <Menu className="size-4" />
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
