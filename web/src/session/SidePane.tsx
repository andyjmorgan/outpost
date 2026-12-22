import { useEffect, useLayoutEffect, useRef, useState, type ComponentPropsWithoutRef, type ReactNode } from 'react'
import * as Tooltip from '@radix-ui/react-tooltip'
import { AppWindow, Bug, FileDiff, FolderTree, Gauge, ListTodo, PanelRightClose, PanelRightOpen, SquareTerminal, Workflow } from 'lucide-react'
import { cn } from '../lib'
import { CountBadge } from '../components/CountBadge'

// A desktop session's third column, right of the conversation: its details, its changes, its
// files, what it has running beside the main thread, and a shell in its folder. It folds to a
// rail of icons, its edge drags to any width, and it remembers all of that across sessions.
// A phone keeps its sheets.

export type PaneTab = 'details' | 'changes' | 'files' | 'artifacts' | 'agents' | 'jobs' | 'terminal' | 'debug'

const TABS: { id: PaneTab; name: string; icon: typeof Gauge }[] = [
  { id: 'details', name: 'Details', icon: Gauge },
  { id: 'changes', name: 'Changes', icon: FileDiff },
  { id: 'files', name: 'Files', icon: FolderTree },
  { id: 'artifacts', name: 'Artifacts', icon: AppWindow },
  { id: 'agents', name: 'Agents', icon: Workflow },
  { id: 'jobs', name: 'Background jobs', icon: ListTodo },
  { id: 'terminal', name: 'Terminal', icon: SquareTerminal },
  { id: 'debug', name: 'Debug', icon: Bug },
]

const KEY = 'outpost.sidePane'
const MIN = 280
const DEFAULT = 360
// The conversation keeps at least this much beside the pane; with less, the pane stays folded.
const ROOM = 400

interface State {
  open: boolean
  tab: PaneTab
  width: number
}

function PaneButton({ label, side, ...props }: ComponentPropsWithoutRef<'button'> & { label: string; side: 'bottom' | 'left' }) {
  return (
    <Tooltip.Root>
      <Tooltip.Trigger asChild><button type="button" aria-label={label} {...props} /></Tooltip.Trigger>
      <Tooltip.Portal>
        <Tooltip.Content side={side} sideOffset={6} collisionPadding={8}
          className="z-[70] rounded-md border border-border bg-card px-2 py-1 text-xs text-foreground shadow-sm">
          {label}
        </Tooltip.Content>
      </Tooltip.Portal>
    </Tooltip.Root>
  )
}

function stored(): State {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) ?? '')
    if (typeof v?.open === 'boolean' && TABS.some((t) => t.id === v.tab)) return { open: v.open, tab: v.tab, width: typeof v.width === 'number' ? v.width : DEFAULT }
  } catch {
    // Nothing kept yet, or something unreadable: start open on the details.
  }
  return { open: true, tab: 'details', width: DEFAULT }
}

export function useSidePane() {
  const [state, setState] = useState(stored)
  const put = (next: State) => {
    setState(next)
    try {
      localStorage.setItem(KEY, JSON.stringify(next))
    } catch {
      // Private browsing may refuse; the pane still works for this visit.
    }
  }
  return {
    ...state,
    show: (tab: PaneTab) => put({ ...state, open: true, tab }),
    toggle: () => put({ ...state, open: !state.open }),
    resize: (width: number) => put({ ...state, width }),
  }
}

export function SidePane({
  pane,
  active,
  onFits,
  available,
  badges,
  render,
}: {
  pane: ReturnType<typeof useSidePane>
  /** False on a phone: the pane stays mounted, out of sight, so a shell in it survives a rotation. */
  active: boolean
  /** Hears whether the pane fits beside the conversation; when it does not, it hides. */
  onFits?: (fits: boolean) => void
  /** The tabs this session has: Changes only in a git repository, Files only with the machine. */
  available: PaneTab[]
  badges: Partial<Record<PaneTab, ReactNode>>
  /** A tab's content; `shown` is whether it is the one in view (a terminal fits itself then). */
  render: (tab: PaneTab, shown: boolean) => ReactNode
}) {
  const tabs = TABS.filter((t) => available.includes(t.id))
  const tab = available.includes(pane.tab) ? pane.tab : 'details'
  // How wide the page around the pane is, so the conversation always keeps its room.
  const self = useRef<HTMLElement>(null)
  // Unknown until measured, and nothing is mounted before then: a tab remembered as open must
  // not start (a shell, say) in a pane that turns out not to fit. Measured before first paint.
  const [around, setAround] = useState<number | null>(null)
  useLayoutEffect(() => {
    const parent = self.current?.parentElement
    if (!parent) return
    setAround(parent.clientWidth)
    const ro = new ResizeObserver(() => setAround(parent.clientWidth))
    ro.observe(parent)
    return () => ro.disconnect()
  }, [])
  const widest = () => Math.min(900, (around ?? 0) - ROOM)
  const fits = widest() >= MIN
  const told = useRef(onFits)
  told.current = onFits
  useEffect(() => {
    if (around !== null) told.current?.(fits)
  }, [fits, around])
  const open = active && pane.open && fits
  // Tabs already opened stay mounted, so a folder browsed, a diff unfolded or a shell is still there.
  // A pane that starts folded mounts nothing until a tab is opened: no shell is started unasked.
  const [seen, setSeen] = useState<Set<PaneTab>>(() => new Set())
  if (open && !seen.has(tab)) setSeen(new Set([...seen, tab]))
  // While dragging, the width follows the pointer without being written down each pixel.
  const [dragged, setDragged] = useState<number | null>(null)
  const drag = useRef<{ x: number; width: number } | null>(null)
  const width = Math.max(MIN, Math.min(dragged ?? pane.width, widest()))
  const icon = 'grid size-8 shrink-0 cursor-pointer place-items-center rounded-md text-muted-foreground transition-colors hover:bg-elevated hover:text-foreground'
  const badge = (t: PaneTab) => badges[t] != null && <CountBadge className="right-0 top-0 outline-0">{badges[t]}</CountBadge>

  // Built once for both states: folded, they stay mounted out of sight, so a shell keeps running.
  const panels = tabs
    .filter((t) => seen.has(t.id))
    .map((t) => (
      <div key={t.id} role="tabpanel" aria-label={t.name} hidden={!open || t.id !== tab} className="min-h-0 flex-1 flex-col overflow-hidden [&:not([hidden])]:flex">
        <h2 className="shrink-0 border-b border-border px-4 py-2.5 text-sm font-semibold">{t.name}</h2>
        {render(t.id, open && t.id === tab)}
      </div>
    ))

  // One layout for both states, children always in the same places, so folding never remounts
  // the panels: folded, they stay out of sight with whatever state they had.
  return (
    <aside
      data-testid="side-pane"
      ref={self}
      data-pane={open ? 'open' : 'folded'}
      aria-label="Session pane"
      hidden={!active || !fits}
      style={open ? { width } : undefined}
      className={cn('relative shrink-0 flex-col border-l border-border [&:not([hidden])]:flex', open ? 'bg-card/40' : 'w-12 items-center gap-1 py-2')}
    >
      {open ? (
        // The left edge drags to any width; a double-click puts it back.
        <div
          role="separator"
          aria-orientation="vertical"
          aria-label="Resize the side pane"
          aria-valuenow={width}
          aria-valuemin={MIN}
          aria-valuemax={widest()}
          tabIndex={0}
          title="Drag to resize"
          className="absolute -left-1 inset-y-0 z-10 w-2 cursor-col-resize touch-none after:absolute after:inset-y-0 after:left-1/2 after:w-px after:-translate-x-1/2 after:bg-border-strong after:opacity-0 after:transition-opacity hover:after:opacity-100 focus-visible:outline-none focus-visible:after:opacity-100"
          onPointerDown={(e) => {
            e.preventDefault()
            e.currentTarget.setPointerCapture(e.pointerId)
            drag.current = { x: e.clientX, width }
          }}
          onPointerMove={(e) => drag.current && setDragged(drag.current.width + drag.current.x - e.clientX)}
          onPointerUp={() => {
            if (drag.current && dragged !== null) pane.resize(width)
            drag.current = null
            setDragged(null)
          }}
          onDoubleClick={() => pane.resize(DEFAULT)}
          onKeyDown={(e) => {
            if (e.key === 'ArrowLeft') pane.resize(width + 24)
            else if (e.key === 'ArrowRight') pane.resize(width - 24)
          }}
        />
      ) : null}
      <Tooltip.Provider delayDuration={200}>
        <div className={open ? 'flex shrink-0 items-center gap-1 border-b border-border px-2 py-[11px]' : 'flex flex-col items-center gap-1'}>
          {!open && <>
            <PaneButton className={icon} label="Open the side pane" side="left" aria-expanded={false} onClick={pane.toggle}>
              <PanelRightOpen className="size-4" />
            </PaneButton>
            <div aria-hidden className="my-1 w-6 border-t border-border" />
          </>}
          <div role={open ? 'tablist' : undefined} aria-label={open ? 'Session pane' : undefined}
            className={open ? 'flex min-w-0 flex-1 gap-0.5 overflow-x-auto' : 'flex flex-col gap-1'}>
            {tabs.map(t => (
              <PaneButton key={t.id} label={t.name} side={open ? 'bottom' : 'left'} role={open ? 'tab' : undefined}
                aria-selected={open ? tab === t.id : undefined} onClick={() => pane.show(t.id)}
                className={cn(icon, 'relative', open && 'min-w-7 shrink', open && tab === t.id && 'bg-elevated text-foreground')}>
                <t.icon className="size-4" />
                {badge(t.id)}
              </PaneButton>
            ))}
          </div>
          {open && <PaneButton className={icon} label="Fold the side pane" side="bottom" aria-expanded onClick={pane.toggle}>
            <PanelRightClose className="size-4" />
          </PaneButton>}
        </div>
      </Tooltip.Provider>
      {panels}
    </aside>
  )
}
