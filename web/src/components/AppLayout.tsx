import { useEffect, useState, type ReactNode } from 'react'
import { NavLink, useLocation } from 'react-router-dom'
import { Activity, Gauge, LogOut, Menu, SlidersHorizontal, Moon, PanelLeftClose, PanelLeftOpen, Server, Sun, X } from 'lucide-react'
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
import { cn, initials } from '../lib'
import { isDev, logout, me } from '../auth'
import { toggleTheme, useTheme } from '../theme'
import { loadPreferences } from '../preferences'
import { PreferencesDialog } from './PreferencesDialog'
import { FloatingTerminals } from '../terminal/FloatingTerminals'
import { useActivity } from '../session/activity'
import { sessionState } from '../session/SessionRow'

export const REPO = 'https://github.com/andyjmorgan/outpost'

type NavItem = { name: string; href: string; icon: typeof Server; color: string }

// Activity has the menu to itself; where the work runs and what it costs sit in the footer.
const ACTIVITY: NavItem = { name: 'Activity', href: '/activity', icon: Activity, color: 'text-accent' }
const FOOTER: NavItem[] = [
  { name: 'Machines', href: '/machines', icon: Server, color: 'text-info' },
  { name: 'Usage', href: '/usage', icon: Gauge, color: 'text-plum' },
]

const ROW = 'flex w-full cursor-pointer items-center gap-3 rounded-md px-3 text-sm font-medium transition-colors'
const ROW_REST = 'text-muted-foreground hover:bg-elevated hover:text-foreground'

const DOT: Record<string, string> = { warning: 'bg-warning', info: 'bg-info', danger: 'bg-danger', success: 'bg-success', accent: 'bg-accent', muted: 'bg-faint-foreground' }

/** Under Activity on a desktop: the ten sessions still in play, each with what its agent is doing. */
function CurrentSessions() {
  const { rows } = useActivity()
  const current = rows.filter((r) => !r.session.archivedAt).slice(0, 10)
  if (current.length === 0) return null
  return (
    <div data-current-sessions className="ml-[19px] hidden border-l border-border pl-2 md:block">
      {current.map((r) => {
        const st = sessionState(r.session)
        return (
          <NavLink
            key={r.hostId + r.session.id}
            to={`/machines/${encodeURIComponent(r.hostId)}/sessions/${r.session.id}`}
            title={`${r.title} · ${st.label} · ${r.machine}`}
            className={({ isActive }) =>
              cn('flex items-center gap-2 rounded-md px-2 py-1 text-xs transition-colors', isActive ? 'bg-elevated text-foreground' : 'text-muted-foreground hover:bg-elevated hover:text-foreground')
            }
          >
            <span aria-label={st.label} className={cn('size-1.5 shrink-0 rounded-full', DOT[st.tone], st.live && 'animate-pulse')} />
            <span className="truncate">{r.title}</span>
          </NavLink>
        )
      })}
    </div>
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

export function AppLayout({ children }: { children: ReactNode }) {
  const fill = /\/sessions\/[^/]+$/.test(useLocation().pathname)
  const [prefsOpen, setPrefsOpen] = useState(false)
  useEffect(() => {
    void loadPreferences()
  }, [])
  const [open, setOpen] = useState(false)
  // Collapsed applies from md up, where the sidebar is a rail of icons; the mobile drawer is always full.
  const [collapsed, toggleCollapsed] = useCollapsed()
  const theme = useTheme()

  return (
    <div className="flex h-dvh overflow-hidden bg-background text-foreground">
      {open && (
        <button aria-label="Close navigation" className="fixed inset-0 z-40 bg-black/60 md:hidden" onClick={() => setOpen(false)} />
      )}
      <aside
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
          <NavLink
            to={ACTIVITY.href}
            onClick={() => setOpen(false)}
            title={collapsed ? ACTIVITY.name : undefined}
            aria-label={ACTIVITY.name}
            className={({ isActive }) => cn(ROW, 'py-2', collapsed && 'md:justify-center md:px-0', isActive || (fill && collapsed) ? 'bg-elevated text-foreground' : ROW_REST)}
          >
            <ACTIVITY.icon className={cn('size-4 shrink-0', ACTIVITY.color)} />
            <span className={cn('truncate', collapsed && 'md:hidden')}>{ACTIVITY.name}</span>
          </NavLink>
          {!collapsed && <CurrentSessions />}
        </nav>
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
            <button
              type="button"
              onClick={() => {
                setOpen(false)
                setPrefsOpen(true)
              }}
              title={collapsed ? 'Preferences' : undefined}
              aria-label="Preferences"
              className={cn(ROW, ROW_REST, 'min-w-0 flex-1 py-1.5', collapsed && 'md:justify-center md:px-0 md:py-2')}
            >
              <SlidersHorizontal className="size-4 shrink-0" />
              <span className={cn('truncate', collapsed && 'md:hidden')}>Preferences</span>
            </button>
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
          <Button variant="ghost" size="icon" className="md:hidden" aria-label="Open navigation" onClick={() => setOpen(true)}>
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
        {fill ? (
          // A session fills the screen: the conversation scrolls, the composer stays put.
          <main className="flex min-h-0 flex-1 flex-col overflow-hidden">{children}</main>
        ) : (
          <main className="flex-1 overflow-y-auto overscroll-contain">
            <div className="mx-auto w-full max-w-[1400px] space-y-4 p-4 md:space-y-6 md:p-6 lg:p-8">{children}</div>
          </main>
        )}
      </div>
      {prefsOpen && <PreferencesDialog onClose={() => setPrefsOpen(false)} />}
      <FloatingTerminals />
    </div>
  )
}
