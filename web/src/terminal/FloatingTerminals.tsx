import { useEffect, useRef, useState } from 'react'
import { Navigate, useLocation, useNavigate, useParams } from 'react-router-dom'
import { Maximize2, Minimize2, Minus, Plus, SquareTerminal, X } from 'lucide-react'
import { cn, DESKTOP, useMedia } from '../lib'
import { closeShell, closeWindow, openShell, patchWindow, terminalPath, tmuxShell, useTerminals, type MachineTerminals } from './store'
import type { TmuxSession } from './tmux'
import { TerminalView } from './TerminalView'

// A machine's terminal. Docked, it fills the main area at its own address; detached, it is a
// window you can drag and resize over whatever page is open, so the agents stay in reach. Either
// way the shells live here, outside any page, so moving around the app never ends one.
// Desktop only: a phone has no room and no keys for it.

const WIDTH = 820
const HEIGHT = 480

function Window({ win, index, here, sessions }: { win: MachineTerminals; index: number; here: boolean; sessions: string[] }) {
  const navigate = useNavigate()
  const max = win.mode === 'docked'
  const shown = max ? here : !win.hidden
  // Show discovered sessions as tabs. Attach a terminal only when its tab is opened.
  const tabs = [
    ...win.shells.filter((s) => !s.command || !sessions.includes(s.title)).map((s) => ({ key: s.id, title: s.title, shell: s })),
    ...sessions.map((title) => ({ key: 'tmux-' + title, title, shell: win.shells.find((s) => s.command && s.title === title) })),
  ]
  const [pos, setPos] = useState(() => ({ x: Math.max(16, window.innerWidth - WIDTH - 32 - index * 28), y: Math.max(16, window.innerHeight - HEIGHT - 96 - index * 28) }))
  const drag = useRef<{ x: number; y: number; px: number; py: number } | null>(null)
  const panel = useRef<HTMLDivElement>(null)
  // Keep the window reachable when the browser itself is resized.
  useEffect(() => {
    const clamp = () => setPos((p) => ({ x: Math.min(p.x, window.innerWidth - 120), y: Math.min(p.y, window.innerHeight - 56) }))
    window.addEventListener('resize', clamp)
    return () => window.removeEventListener('resize', clamp)
  }, [])
  const button = 'grid size-7 cursor-pointer place-items-center rounded-md text-term-chrome-muted hover:bg-term-hairline hover:text-term-chrome-foreground'
  return (
    <>
      <div
        ref={panel}
        data-testid="floating-terminal"
        data-mode={win.mode}
        className={cn('flex-col overflow-hidden bg-term', shown ? 'flex' : 'hidden', max ? 'absolute inset-0 z-10' : 'fixed z-40 rounded-lg border border-term-hairline shadow-2xl shadow-black/30 dark:shadow-black/50')}
        style={max ? undefined : { left: pos.x, top: pos.y, width: WIDTH, height: HEIGHT, maxWidth: 'calc(100vw - 1.5rem)', maxHeight: 'calc(100vh - 1.5rem)', minWidth: 360, minHeight: 200, resize: 'both' }}
      >
        <header
          className={cn('flex h-9 shrink-0 select-none items-center gap-1 border-b border-term-hairline bg-term-chrome pl-2.5 pr-1 text-term-chrome-foreground', !max && 'cursor-move')}
          onPointerDown={(e) => {
            if (max || (e.target as HTMLElement).closest('button')) return
            drag.current = { x: pos.x, y: pos.y, px: e.clientX, py: e.clientY }
            e.currentTarget.setPointerCapture(e.pointerId)
          }}
          onPointerMove={(e) => {
            const d = drag.current
            if (!d) return
            const width = panel.current?.offsetWidth ?? WIDTH
            setPos({ x: Math.min(Math.max(120 - width, d.x + e.clientX - d.px), window.innerWidth - 120), y: Math.min(Math.max(0, d.y + e.clientY - d.py), window.innerHeight - 56) })
          }}
          onPointerUp={() => (drag.current = null)}
          onPointerCancel={() => (drag.current = null)}
        >
          <SquareTerminal className="size-3.5 shrink-0 text-term-chrome-muted" />
          <span className="mr-1 shrink-0 truncate text-xs font-semibold">{win.machine}</span>
          <div role="tablist" aria-label={`Shells on ${win.machine}`} className="flex min-w-0 flex-1 items-center gap-0.5 overflow-x-auto [scrollbar-width:none]">
            {tabs.map(({ key, title, shell }) => (
              <span key={key} className={cn('flex shrink-0 items-center rounded-md text-[11.5px]', shell?.id === win.active ? 'bg-term-hairline text-term-chrome-foreground' : 'text-term-chrome-muted hover:text-term-chrome-foreground')}>
                <button type="button" role="tab" aria-selected={shell?.id === win.active}
                  onClick={() => shell ? patchWindow(win.hostId, { active: shell.id }) : openShell(win.hostId, win.machine, tmuxShell(title))}
                  className="cursor-pointer px-2 py-1 font-mono">
                  {title}
                </button>
                {shell && (
                  <button type="button" aria-label={`Close ${title}`} onClick={() => closeShell(win.hostId, shell.id)} className="mr-0.5 grid size-4 cursor-pointer place-items-center rounded-md hover:bg-term-hairline">
                    <X className="size-2.5" />
                  </button>
                )}
              </span>
            ))}
            <button type="button" aria-label="New shell" title="New shell" onClick={() => void openShell(win.hostId, win.machine, { title: 'shell' })} className="grid size-6 shrink-0 cursor-pointer place-items-center rounded-md text-term-chrome-muted hover:bg-term-hairline hover:text-term-chrome-foreground">
              <Plus className="size-3" />
            </button>
          </div>
          {max ? (
            <button type="button" className={button} title="Detach" aria-label="Minimize" onClick={() => patchWindow(win.hostId, { mode: 'floating', hidden: false })}>
              <Minimize2 className="size-3.5" />
            </button>
          ) : (
            <>
              <button type="button" className={button} title="Hide" aria-label="Hide" onClick={() => patchWindow(win.hostId, { hidden: true })}>
                <Minus className="size-3.5" />
              </button>
              <button
                type="button"
                className={button}
                title="Dock"
                aria-label="Maximize"
                onClick={() => {
                  patchWindow(win.hostId, { mode: 'docked', hidden: false })
                  navigate(terminalPath(win.hostId))
                }}
              >
                <Maximize2 className="size-3.5" />
              </button>
            </>
          )}
          <button type="button" className={button} title="Close" aria-label="Close the terminal" onClick={() => closeWindow(win.hostId)}>
            <X className="size-3.5" />
          </button>
        </header>
        <div className="flex min-h-0 flex-1 flex-col">
          {win.shells.map((s) => (
            <TerminalView key={s.id} hostId={win.hostId} shell={s} visible={shown && s.id === win.active} onExit={() => closeShell(win.hostId, s.id)} />
          ))}
        </div>
      </div>
    </>
  )
}

/** Every open terminal. Sits in the main area so a docked one can fill it. */
export function FloatingTerminals({ tmux }: { tmux: TmuxSession[] }) {
  const windows = useTerminals()
  const path = decodeURIComponent(useLocation().pathname)
  if (windows.length === 0) return null
  return (
    <div className="hidden md:block">
      {windows.map((w, i) => (
        <Window key={w.hostId} win={w} index={i} here={path === decodeURIComponent(terminalPath(w.hostId))}
          sessions={tmux.filter((t) => t.hostId === w.hostId).map((t) => t.name).sort()} />
      ))}
    </div>
  )
}

/** The address a docked terminal fills. With nothing docked there, it is not a place to be. */
export function TerminalPage() {
  const desktop = useMedia(DESKTOP)
  const { hostId = '' } = useParams()
  const win = useTerminals().find((w) => w.hostId === hostId)
  return desktop && win?.mode === 'docked' ? null : <Navigate to="/activity" replace />
}
