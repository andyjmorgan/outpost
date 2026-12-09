import { useEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { NavLink, useLocation, useNavigate } from 'react-router-dom'
import { Activity, Bot, Menu, SlidersHorizontal, PanelLeftClose, PanelLeftOpen, Server, SquareTerminal, Timer, type LucideIcon } from 'lucide-react'
import { Button } from '../ui/components/button'
import { MobileMenuContext } from './PageHeader'
import { cn, DESKTOP, useMedia } from '../lib'
import { loadPreferences } from '../preferences'
import { FloatingTerminals } from '../terminal/FloatingTerminals'
import { isBusyAgent, sidebarAgentGroups, useActivity, type ActivityRow } from '../session/activity'
import { useSessionPeek } from './SessionPeek'
import { openShell, patchWindow, terminalPath, useTerminals, tmuxShell } from '../terminal/store'
import { useTmux, type TmuxSession } from '../terminal/tmux'
import { chatPath } from '../outpost/sessions'
import { useUnreachableHosts } from '../outpost/hosts'
import { SessionIcon } from './HarnessIcon'
import { SidebarUsage } from './SidebarUsage'
import { SidebarDisclosure, useSidebarCollapsed } from './SidebarDisclosure'
import { sessionState } from '../session/SessionRow'
import { NeedsYou } from '../session/NeedsYou'
import { NewSessionButton } from '../pages/NewSessionDialog'
import { SignInWait } from './SignInWait'


const ROW = 'flex w-full cursor-pointer items-center gap-3 rounded-md px-3 text-sm font-medium text-foreground transition-colors hover:bg-elevated/50 aria-[current=page]:bg-elevated'
const ROW_REST = 'text-muted-foreground hover:bg-elevated/50 hover:text-foreground'

const SUB = 'flex cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left text-xs transition-colors'

function SidebarDestination({ title, to, icon: Icon, rail, onOpen }: {
  title: string; to: string; icon: LucideIcon; rail: boolean; onOpen: () => void
}) {
  return (
    <h2 className="min-w-0 flex-1">
      <NavLink to={to} end onClick={onOpen} aria-label={title} title={rail ? title : undefined}
        className={rail ? ({ isActive }) => cn(ROW, 'justify-center px-0 py-2', !isActive && ROW_REST) : 'sidebar-heading flex min-h-7 items-center rounded-md px-2 hover:bg-elevated hover:text-foreground focus-visible:outline-accent aria-[current=page]:bg-elevated aria-[current=page]:text-foreground max-md:min-h-11'}>
        {rail ? <Icon aria-hidden="true" className="size-4" /> : title}
      </NavLink>
    </h2>
  )
}

function CurrentSessions({ rows, collapsed, named = false, onOpen }: { rows: ActivityRow[]; collapsed: boolean; named?: boolean; onOpen: () => void }) {
  if (!rows.length) return null
  return (
    <div data-current-sessions={named ? undefined : true} className={named ? 'sidebar-agents' : 'space-y-px'}>
      {rows.map((r) => (
        <SessionLink key={r.hostId + '/' + r.session.id} row={r} collapsed={collapsed} onOpen={onOpen} />
      ))}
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
        to={chatPath(r.hostId, r.session)}
        aria-label={r.title}
        aria-description={tile ? `${r.machine}, ${st.label}` : attention ? st.label : undefined}
        {...handlers}
        onClick={() => {
          handlers.onClick()
          onOpen()
        }}
        data-state={r.session.status}
        className={({ isActive }) => cn(SUB, 'max-md:py-1.5', tile && 'min-w-0 w-16 flex-col gap-1 px-1 py-1', collapsed && 'md:justify-center md:px-0', isActive ? 'bg-elevated text-foreground' : ROW_REST)}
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

function SidebarNavigation({ desktop, collapsed, onOpen, onNewSession }: {
  desktop: boolean; collapsed: boolean; onOpen: () => void; onNewSession: () => void
}) {
  const { rows } = useActivity()
  const { favorites, others } = sidebarAgentGroups(rows)
  const sessions = rows.filter(({ session }) => !session.agent && !session.archivedAt)
  const [agentsFolded, toggleAgents] = useSidebarCollapsed('outpost-sidebar-agents-collapsed')
  const rail = desktop && collapsed
  return (
    <nav className="flex min-h-0 flex-1 flex-col overflow-hidden" aria-label="Main">
      <div className={cn('flex min-h-14 flex-1 flex-col px-4 py-1', collapsed && 'md:px-2')}>
        {favorites.length > 0 && (
          <div role="group" aria-label="Favorite agents" className={cn('flex shrink-0 justify-center gap-1 py-2', rail && 'flex-col border-b border-border')}>
            {favorites.map((row) => <SessionLink key={row.hostId + '/' + row.session.id} row={row}
              collapsed={rail} tile={!rail} onOpen={onOpen} />)}
          </div>
        )}
        <div className="flex shrink-0 items-center gap-1">
          <SidebarDestination title="Activity" to="/activity" icon={Activity} rail={rail} onOpen={onOpen} />
          {desktop && !collapsed && <NewSessionButton iconOnly onClick={onNewSession} />}
        </div>
        <div className="mt-1 min-h-0 flex-1 overflow-y-auto overscroll-contain">
          <CurrentSessions rows={desktop ? sessions : sessions.slice(0, 10)} collapsed={collapsed} onOpen={onOpen} />
        </div>
      </div>
      <section aria-label="Agents" className={cn('flex min-h-0 flex-col border-t border-border px-4 py-1', collapsed && 'md:px-2')}>
        <div className="flex shrink-0 items-center">
          <SidebarDestination title="Agents" to="/agents" icon={Bot} rail={rail} onOpen={onOpen} />
          {!rail && <SidebarDisclosure title="Agents" folded={agentsFolded} toggle={toggleAgents} />}
        </div>
        {!agentsFolded && <CurrentSessions rows={others} named collapsed={collapsed} onOpen={onOpen} />}
      </section>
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
      {!collapsed && <h2 aria-label="Terminals"><SidebarDisclosure title="Terminals" folded={folded} toggle={toggle} showTitle /></h2>}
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
            className={cn(SUB, 'min-h-8 w-full', collapsed && 'justify-center px-0 py-2', current ? 'bg-elevated text-foreground' : ROW_REST)}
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
            <SquareTerminal className={cn('size-4 shrink-0', win && 'text-accent')} />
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

/** Machines footer link, with a red badge on the icon once reconnect retries have given up. */
function MachinesLink({ collapsed, fill, onOpen }: { collapsed: boolean; fill: boolean; onOpen: () => void }) {
  const unreachable = useUnreachableHosts()
  const count = unreachable.length
  const title = count > 0 ? `${unreachable.map((h) => h.name).join(', ')} offline` : collapsed ? 'Machines' : undefined
  const label = count > 0 ? `Machines (${count} offline)` : 'Machines'
  return (
    <NavLink
      to="/machines" end={fill}
      onClick={onOpen}
      title={title} aria-label={label}
      className={({ isActive }) => cn(SUB, 'min-h-8 w-full gap-3 px-3', collapsed && 'md:justify-center md:px-0', isActive ? 'bg-elevated text-foreground' : ROW_REST)}
    >
      <span className="relative shrink-0">
        <Server className="size-4" />
        {count > 0 && (
          <span
            data-testid="machines-offline-badge"
            aria-hidden
            className="absolute -right-1.5 -top-1.5 grid h-3.5 min-w-3.5 place-items-center rounded-full bg-danger px-[3px] font-mono text-[9px] font-semibold leading-none text-on-accent ring-2 ring-sidebar"
          >
            {count}
          </span>
        )}
      </span>
      <span className={cn('truncate', collapsed && 'md:hidden')}>Machines</span>
    </NavLink>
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
        <button aria-label="Close navigation" className="fixed inset-0 z-40 bg-black/60 md:hidden" onClick={() => setOpen(false)} />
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
        {!rail && <SidebarUsage />}
        <div className={cn('space-y-px border-t border-border px-4 py-2', collapsed && 'md:px-2')}>
          <NavLink
            to="/triggers"
            onClick={() => setOpen(false)}
            title={collapsed ? 'Triggers' : undefined}
            aria-label="Triggers"
            className={({ isActive }) => cn(SUB, 'min-h-8 w-full gap-3 px-3', collapsed && 'md:justify-center md:px-0', isActive ? 'bg-elevated text-foreground' : ROW_REST)}
          >
            <Timer className="size-4 shrink-0" />
            <span className={cn('truncate', collapsed && 'md:hidden')}>Triggers</span>
          </NavLink>
          <MachinesLink collapsed={collapsed} fill={fill} onOpen={() => setOpen(false)} />
          <div className={cn('flex items-center gap-1', collapsed && 'md:flex-col')}>
            <NavLink
              to="/preferences"
              onClick={() => setOpen(false)}
              title={collapsed ? 'Preferences' : undefined}
              aria-label="Preferences"
              className={({ isActive }) => cn(SUB, 'min-h-8 w-full min-w-0 flex-1 gap-3 px-3', collapsed && 'md:justify-center md:px-0 md:py-2', isActive ? 'bg-elevated text-foreground' : ROW_REST)}
            >
              <SlidersHorizontal className="size-4 shrink-0" />
              <span className={cn('truncate', collapsed && 'md:hidden')}>Preferences</span>
            </NavLink>
            <Button
              variant="outline"
              size="iconSm"
              className="hidden shrink-0 text-muted-foreground hover:text-foreground md:inline-flex"
              onClick={toggleCollapsed}
              aria-label={collapsed ? 'Expand navigation' : 'Collapse navigation'}
              aria-expanded={!collapsed}
              title={collapsed ? 'Expand' : 'Collapse'}
            >
              {collapsed ? <PanelLeftOpen /> : <PanelLeftClose />}
            </Button>
          </div>
        </div>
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
