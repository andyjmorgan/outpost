import { useEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { NavLink, useLocation, useNavigate } from 'react-router-dom'
import { Activity, Bot, LogOut, Menu, SlidersHorizontal, Moon, PanelLeftClose, PanelLeftOpen, Server, SquareTerminal, Sun, X } from 'lucide-react'
import { Logo } from './Logo'
import { Button } from '../ui/components/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '../ui/components/dropdown-menu'
import { cn, DESKTOP, initials, useMedia } from '../lib'
import { isDev, logout, me } from '../auth'
import { toggleTheme, useTheme } from '../theme'
import { loadPreferences } from '../preferences'
import { FloatingTerminals } from '../terminal/FloatingTerminals'
import { useActivity, type ActivityRow } from '../session/activity'
import { useSessionPeek } from './SessionPeek'
import { openShell, patchWindow, terminalPath, useTerminals, tmuxShell } from '../terminal/store'
import { useTmux, type TmuxSession } from '../terminal/tmux'
import { chatPath } from '../outpost/sessions'
import { SessionIcon } from './HarnessIcon'
import { SidebarUsage } from './SidebarUsage'
import { sessionState } from '../session/SessionRow'
import { NeedsYou } from '../session/NeedsYou'
import { NewSessionButton } from '../pages/NewSessionDialog'


type NavItem = { name: string; href: string; icon: typeof Server; color: string }

const ACTIVITY: NavItem = { name: 'Activity', href: '/activity', icon: Activity, color: 'text-accent' }
const FOOTER: NavItem[] = [
  { name: 'Machines', href: '/machines', icon: Server, color: 'text-info' },
]

const ROW = 'flex w-full cursor-pointer items-center gap-3 rounded-md px-3 text-sm font-medium transition-colors'
const ROW_REST = 'text-muted-foreground hover:bg-elevated hover:text-foreground'

const RING: Record<string, string> = { warning: 'outline outline-1 outline-offset-1 outline-warning', danger: 'outline outline-1 outline-offset-1 outline-danger' }
const SUB = 'flex cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left text-xs transition-colors'
const SUB_REST = 'text-muted-foreground hover:bg-elevated hover:text-foreground'

/**
 * Under Activity in the sidebar: the first ten sessions still in play, in Activity's order. With
 * `named`, under Agents: every named agent, by name. Each agent's mark shows what it is doing.
 */
function CurrentSessions({ collapsed, named = false, onOpen }: { collapsed: boolean; named?: boolean; onOpen: () => void }) {
  const { rows } = useActivity()
  const eligible = rows.filter((r) => !r.session.archivedAt && !!r.session.agent === named)
  const current = named ? eligible.sort((a, b) => a.title.localeCompare(b.title)) : eligible.slice(0, 10)
  if (current.length === 0) return null
  return (
    <div data-current-sessions={named ? undefined : true} className="space-y-px">
      {current.map((r) => (
        <SessionLink key={r.hostId + r.session.id} row={r} collapsed={collapsed} onOpen={onOpen} />
      ))}
    </div>
  )
}

/** One session in the sidebar; resting the mouse on it shows what it is in full. */
function SessionLink({ row: r, collapsed, onOpen }: { row: ActivityRow; collapsed: boolean; onOpen: () => void }) {
  const st = sessionState(r.session, r.stale)
  const { handlers, peek } = useSessionPeek(r)
  return (
    <>
      <NavLink
        to={chatPath(r.hostId, r.session)}
        aria-label={r.title}
        {...handlers}
        onClick={() => {
          handlers.onClick()
          onOpen()
        }}
        data-state={r.session.status}
        className={({ isActive }) => cn(SUB, 'max-md:py-1.5', collapsed && 'md:justify-center md:px-0', isActive ? 'bg-elevated text-foreground' : SUB_REST)}
      >
        <SessionIcon session={r.session} size={r.session.agent ? 'inline' : 'sm'} working={st.live} count={r.session.archivedAt ? 0 : (r.session.backgroundTasks?.length ?? 0)} dim={st.tone === 'muted'} className={cn('size-6 rounded-md bg-transparent', RING[st.tone])} />
        <span className={cn('truncate', collapsed && 'md:hidden')}>{r.title}</span>
      </NavLink>
      {peek}
    </>
  )
}

/** One entry per machine with open shells or discoverable tmux sessions. */
function Terminals({ collapsed, tmux }: { collapsed: boolean; tmux: TmuxSession[] }) {
  const windows = useTerminals()
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const [hint, setHint] = useState<HTMLButtonElement | null>(null)
  const machines = new Map(windows.map((w) => [w.hostId, w.machine]))
  for (const t of tmux) machines.set(t.hostId, t.machine)
  if (!machines.size) return null
  const anchor = collapsed && hint?.isConnected ? hint.getBoundingClientRect() : null
  return (
    <nav aria-label="Terminals" data-terminals onScroll={() => setHint(null)} className={cn('hidden max-h-[30%] shrink-0 overflow-y-auto border-t border-border px-4 py-2 md:block', collapsed && 'md:px-2')}>
      {!collapsed && <h2 className="px-2 pb-1 text-[10px] font-semibold uppercase tracking-widest text-faint-foreground">Terminals</h2>}
      {[...machines].sort((a, b) => a[1].localeCompare(b[1])).map(([hostId, machine]) => {
        const win = windows.find((w) => w.hostId === hostId)
        const showing = win && (win.mode === 'docked' ? pathname === terminalPath(hostId) : !win.hidden)
        return (
          <button key={hostId} type="button" aria-label={machine} aria-current={showing ? 'true' : undefined}
            className={cn(SUB, 'min-h-8 w-full', collapsed && 'justify-center px-0', showing ? 'bg-elevated text-foreground' : SUB_REST)}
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

const COLLAPSED_KEY = 'outpost-sidebar-collapsed'

/** The desktop sidebar's collapsed state, remembered per browser (storage may be unavailable). */
function useCollapsed() {
  const [collapsed, setCollapsed] = useState(() => {
    try {
      return localStorage.getItem(COLLAPSED_KEY) === '1'
    } catch {
      return false
    }
  })
  const toggle = () =>
    setCollapsed((value) => {
      try {
        localStorage.setItem(COLLAPSED_KEY, value ? '0' : '1')
      } catch {
        // A private window: the choice lasts for this page only.
      }
      return !value
    })
  return [collapsed, toggle] as const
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

export function AppLayout({ children, onNewSession }: { children: ReactNode; onNewSession: () => void }) {
  const { pathname } = useLocation()
  const fill = /\/sessions\/[^/]+$|^\/terminals\/|^\/agents\/[^/]+\/[^/]+$/.test(pathname)
  useEffect(() => {
    void loadPreferences()
  }, [])
  const [open, setOpen] = useState(false)
  // Collapsed applies from md up, where the sidebar is a rail of icons; the mobile drawer is always full.
  const [collapsed, toggleCollapsed] = useCollapsed()
  const tmux = useTmux()
  const theme = useTheme()
  useKeyboardViewport()
  // Below md the sidebar is a drawer moved off screen when closed: it must then be out of the tab
  // order and hidden from assistive technology, and opening it puts focus inside it.
  const desktop = useMedia(DESKTOP)
  const stowed = !desktop && !open
  const drawer = useRef<HTMLElement>(null)
  const opener = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (desktop) return
    if (open) drawer.current?.querySelector<HTMLElement>('button, a[href]')?.focus()
    else if (drawer.current?.contains(document.activeElement)) opener.current?.focus()
  }, [open, desktop])
  useEffect(() => {
    if (!open || desktop) return
    const esc = (e: KeyboardEvent) => e.key === 'Escape' && setOpen(false)
    document.addEventListener('keydown', esc)
    return () => document.removeEventListener('keydown', esc)
  }, [open, desktop])

  return (
    <div className={cn('flex h-[var(--app-height,100dvh)] overflow-hidden bg-background text-foreground', IOS && 'fixed inset-x-0 top-[var(--app-top,0px)]')}>
      {open && (
        <button aria-label="Close navigation" className="fixed inset-0 z-40 bg-black/60 md:hidden" onClick={() => setOpen(false)} />
      )}
      <aside
        ref={drawer}
        inert={stowed}
        aria-hidden={stowed || undefined}
        className={cn(
          'fixed inset-y-0 left-0 z-50 flex w-64 flex-col border-r border-border bg-sidebar transition-[transform,width] duration-200 md:relative md:translate-x-0',
          open ? 'translate-x-0' : '-translate-x-full',
          collapsed && 'md:w-16',
        )}
      >
        <div className={cn('flex h-11 items-center justify-between border-b border-border px-4', collapsed && 'md:justify-center md:px-0')}>
          <Logo className={cn(collapsed && 'md:hidden')} />
          {collapsed && <Logo compact className="hidden md:flex" />}
          <Button variant="ghost" size="icon" className="md:hidden" aria-label="Close navigation" onClick={() => setOpen(false)}>
            <X className="size-5" />
          </Button>
        </div>
        <nav className={cn('flex-1 space-y-1 overflow-y-auto p-4', collapsed && 'md:px-2')} aria-label="Main">
          <div className="flex items-center gap-1">
            <NavLink
              to={ACTIVITY.href}
              onClick={() => setOpen(false)}
              title={collapsed ? ACTIVITY.name : undefined}
              aria-label={ACTIVITY.name}
              className={({ isActive }) => cn(ROW, 'min-w-0 flex-1 py-2', collapsed && 'md:justify-center md:px-0', isActive || (collapsed && pathname.includes('/sessions/')) ? 'bg-elevated text-foreground' : ROW_REST)}
            >
              <ACTIVITY.icon className={cn('size-4 shrink-0', ACTIVITY.color)} />
              <span className={cn('truncate', collapsed && 'md:hidden')}>{ACTIVITY.name}</span>
            </NavLink>
            {desktop && !collapsed && <NewSessionButton iconOnly onClick={onNewSession} />}
          </div>
          <CurrentSessions collapsed={collapsed} onOpen={() => setOpen(false)} />
          {collapsed && <div aria-hidden className="mx-2 !my-3 hidden border-t border-border md:block" />}
          <NavLink to="/agents" end onClick={() => setOpen(false)} title={collapsed ? 'Agents' : undefined} aria-label="Agents"
            className={({ isActive }) => cn(ROW, 'py-2', collapsed && 'md:justify-center md:px-0', isActive ? 'bg-elevated text-foreground' : ROW_REST)}>
            <Bot className="size-5 shrink-0 text-accent" />
            <span className={cn('truncate', collapsed && 'md:hidden')}>Agents</span>
          </NavLink>
          <CurrentSessions named collapsed={collapsed} onOpen={() => setOpen(false)} />
        </nav>
        <Terminals collapsed={collapsed} tmux={tmux} />
        <SidebarUsage collapsed={collapsed} />
        <div className={cn('space-y-px border-t border-border px-4 py-2', collapsed && 'md:px-2')}>
          {FOOTER.map((item) => (
            <NavLink
              key={item.href}
              to={item.href}
              onClick={() => setOpen(false)}
              title={collapsed ? item.name : undefined}
              aria-label={item.name}
              className={({ isActive }) => cn(ROW, 'py-1.5', collapsed && 'md:justify-center md:px-0', isActive && !fill ? 'bg-elevated text-foreground' : ROW_REST)}
            >
              <item.icon className={cn('size-4 shrink-0', item.color)} />
              <span className={cn('truncate', collapsed && 'md:hidden')}>{item.name}</span>
            </NavLink>
          ))}
          <div className={cn('flex items-center gap-1', collapsed && 'md:flex-col')}>
            <NavLink
              to="/preferences"
              onClick={() => setOpen(false)}
              title={collapsed ? 'Preferences' : undefined}
              aria-label="Preferences"
              className={({ isActive }) =>
                cn(ROW, 'min-w-0 flex-1 py-1.5', collapsed && 'md:justify-center md:px-0 md:py-2', isActive ? 'bg-elevated text-foreground' : ROW_REST)
              }
            >
              <SlidersHorizontal className="size-4 shrink-0" />
              <span className={cn('truncate', collapsed && 'md:hidden')}>Preferences</span>
            </NavLink>
            <Button
              variant="ghost"
              size="iconSm"
              className="hidden shrink-0 md:inline-flex"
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

      <div className="flex min-w-0 flex-1 flex-col overflow-hidden">
        <header className="flex h-11 shrink-0 items-center gap-1 border-b border-border bg-background px-3 md:px-5">
          <Button ref={opener} variant="ghost" size="icon" className="md:hidden" aria-label="Open navigation" aria-expanded={open} onClick={() => setOpen(true)}>
            <Menu />
          </Button>
          <div className="flex-1" />
          <Button variant="ghost" size="icon" onClick={() => toggleTheme()} aria-label="Toggle theme" title={theme === 'dark' ? 'Light mode' : 'Dark mode'}>
            {theme === 'dark' ? <Sun /> : <Moon />}
          </Button>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="icon" className="rounded-full" aria-label="Account menu">
                <span className="grid size-6 place-items-center rounded-full bg-elevated text-[10px] font-semibold">{initials(me()?.name, me()?.email)}</span>
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuLabel>
                <p className="truncate text-sm font-medium">{me()?.name ?? me()?.email ?? 'Signed in'}</p>
                <p className="mt-1 truncate text-xs text-muted-foreground">{isDev() ? 'Development server, no sign-in' : me()?.email}</p>
              </DropdownMenuLabel>
              {!isDev() && (
                <>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem onSelect={() => logout()}>
                    <LogOut /> Sign out
                  </DropdownMenuItem>
                </>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        </header>
        <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden">
        <NeedsYou />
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
      </div>
    </div>
  )
}
