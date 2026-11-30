import { useEffect, useRef, useState } from 'react'
import { Maximize2, Minimize2, Minus, Plus, SquareTerminal, X } from 'lucide-react'
import { cn } from '../lib'
import { closeShell, closeWindow, openShell, patchWindow, useTerminals, type MachineTerminals } from './store'
import { TerminalView } from './TerminalView'

// The floating terminal, after Fabric's: a window you can drag, resize, maximise, and minimise
// to a tile that carries the machine's name. Desktop only: a phone has no room and no keys for it.

const WIDTH = 820
const HEIGHT = 480

function Window({ win, index }: { win: MachineTerminals; index: number }) {
  const [pos, setPos] = useState(() => ({ x: Math.max(16, window.innerWidth - WIDTH - 32 - index * 28), y: Math.max(16, window.innerHeight - HEIGHT - 96 - index * 28) }))
  const [max, setMax] = useState(false)
  const drag = useRef<{ x: number; y: number; px: number; py: number } | null>(null)
  const panel = useRef<HTMLDivElement>(null)
  // Keep the window reachable when the browser itself is resized.
  useEffect(() => {
    const clamp = () => setPos((p) => ({ x: Math.min(p.x, window.innerWidth - 120), y: Math.min(p.y, window.innerHeight - 56) }))
    window.addEventListener('resize', clamp)
    return () => window.removeEventListener('resize', clamp)
  }, [])
  const button = 'grid size-7 cursor-pointer place-items-center rounded-md text-slate-400 hover:bg-white/10 hover:text-slate-100'
  return (
    <>
      <div
        ref={panel}
        data-testid="floating-terminal"
        className={cn('z-40 flex-col overflow-hidden rounded-lg border border-white/10 bg-[#0b0f13] shadow-2xl shadow-black/50', win.minimized ? 'hidden' : 'flex', max ? 'fixed inset-3' : 'fixed')}
        style={max ? undefined : { left: pos.x, top: pos.y, width: WIDTH, height: HEIGHT, maxWidth: 'calc(100vw - 1.5rem)', maxHeight: 'calc(100vh - 1.5rem)', minWidth: 360, minHeight: 200, resize: 'both' }}
      >
        <header
          className={cn('flex h-9 shrink-0 select-none items-center gap-1 border-b border-white/10 bg-[#111821] pl-2.5 pr-1 text-slate-100', !max && 'cursor-move')}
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
          onDoubleClick={(e) => !(e.target as HTMLElement).closest('button') && setMax((m) => !m)}
        >
          <SquareTerminal className="size-3.5 shrink-0 text-accent" />
          <span className="mr-1 shrink-0 truncate text-xs font-semibold">{win.machine}</span>
          <div role="tablist" aria-label={`Shells on ${win.machine}`} className="flex min-w-0 flex-1 items-center gap-0.5 overflow-x-auto [scrollbar-width:none]">
            {win.shells.map((s) => (
              <span key={s.id} className={cn('flex shrink-0 items-center rounded-md text-[11.5px]', s.id === win.active ? 'bg-white/10 text-slate-100' : 'text-slate-400 hover:text-slate-200')}>
                <button type="button" role="tab" aria-selected={s.id === win.active} onClick={() => patchWindow(win.hostId, { active: s.id })} className="cursor-pointer py-1 pl-2 pr-1 font-mono">
                  {s.title}
                </button>
                <button type="button" aria-label={`Close ${s.title}`} onClick={() => closeShell(win.hostId, s.id)} className="mr-0.5 grid size-4 cursor-pointer place-items-center rounded hover:bg-white/15">
                  <X className="size-2.5" />
                </button>
              </span>
            ))}
            <button type="button" aria-label="New shell" title="New shell" onClick={() => openShell(win.hostId, win.machine, { title: 'shell' })} className="grid size-6 shrink-0 cursor-pointer place-items-center rounded-md text-slate-400 hover:bg-white/10 hover:text-slate-100">
              <Plus className="size-3" />
            </button>
          </div>
          <button type="button" className={button} title="Minimize" aria-label="Minimize" onClick={() => patchWindow(win.hostId, { minimized: true })}>
            <Minus className="size-3.5" />
          </button>
          <button type="button" className={button} title={max ? 'Restore size' : 'Maximize'} aria-label={max ? 'Restore size' : 'Maximize'} onClick={() => setMax((m) => !m)}>
            {max ? <Minimize2 className="size-3.5" /> : <Maximize2 className="size-3.5" />}
          </button>
          <button type="button" className={button} title="Close" aria-label="Close the terminal" onClick={() => closeWindow(win.hostId)}>
            <X className="size-3.5" />
          </button>
        </header>
        <div className="flex min-h-0 flex-1 flex-col">
          {win.shells.map((s) => (
            <TerminalView key={s.id} hostId={win.hostId} shell={s} visible={!win.minimized && s.id === win.active} onExit={() => closeShell(win.hostId, s.id)} />
          ))}
        </div>
      </div>
    </>
  )
}

/** Every open terminal window, and a tile for each one that is minimised. */
export function FloatingTerminals() {
  const windows = useTerminals()
  if (windows.length === 0) return null
  const tiles = windows.filter((w) => w.minimized)
  return (
    <div className="hidden md:block">
      {windows.map((w, i) => (
        <Window key={w.hostId} win={w} index={i} />
      ))}
      {tiles.length > 0 && (
        <div className="fixed bottom-4 right-4 z-40 flex flex-col items-end gap-2">
          {tiles.map((w) => (
            <div key={w.hostId} data-testid="terminal-tile" className="flex items-center overflow-hidden rounded-lg border border-white/10 bg-[#111821] text-slate-100 shadow-2xl shadow-black/50">
              <button type="button" onClick={() => patchWindow(w.hostId, { minimized: false })} title={`Show the terminal on ${w.machine}`} className="flex cursor-pointer items-center gap-2 py-1.5 pl-2.5 pr-2 text-xs font-semibold hover:bg-white/5">
                <SquareTerminal className="size-3.5 text-accent" />
                {w.machine}
                {w.shells.length > 1 && <span className="font-mono text-[11px] font-normal text-slate-400">{w.shells.length}</span>}
              </button>
              <button type="button" aria-label={`Close the terminal on ${w.machine}`} onClick={() => closeWindow(w.hostId)} className="grid size-7 cursor-pointer place-items-center text-slate-400 hover:bg-white/10 hover:text-slate-100">
                <X className="size-3" />
              </button>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
