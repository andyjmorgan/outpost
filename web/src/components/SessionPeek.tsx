import { useEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { Clock, Cpu, FolderGit2, FolderOpen, GitBranch, Layers, Server, Users } from 'lucide-react'
import { SessionIcon } from './HarnessIcon'
import { cn, relativeTime } from '../lib'
import type { ActivityRow } from '../session/activity'
import { sessionState, TEXT_TONE } from '../session/SessionRow'

const CARD_W = 288

function Line({ icon, children, mono }: { icon: ReactNode; children: ReactNode; mono?: boolean }) {
  return (
    <div className="flex min-w-0 items-center gap-2 text-muted-foreground [&>svg]:size-3.5 [&>svg]:shrink-0">
      {icon}
      <span className={cn('min-w-0 truncate', mono && 'font-mono text-[11px]')}>{children}</span>
    </div>
  )
}

/** What a sidebar row is, in full: shown beside it while the mouse rests on it. */
function Card({ row }: { row: ActivityRow }) {
  const s = row.session
  const st = sessionState(s, row.stale)
  const branch = s.git?.branch || s.preparation?.branch
  const model = [s.model, s.effort].filter(Boolean).join(' · ')
  const background = s.backgroundTasks ?? []
  const agents = background.filter((task) => task.kind === 'subagent').length
  const tasks = background.length - agents
  return (
    <>
      <div className="flex items-start gap-2.5">
        <SessionIcon session={s} size="sm" working={st.live} dim={st.tone === 'muted'} className="mt-0.5 bg-transparent" />
        <div className="min-w-0 flex-1">
          <p className="line-clamp-2 text-sm font-medium leading-5 text-foreground [overflow-wrap:anywhere]">{row.title}</p>
          {s.agent?.job && <p className="truncate text-xs text-muted-foreground">{s.agent.job}</p>}
        </div>
        <span className={cn('shrink-0 text-[11px] font-medium', TEXT_TONE[st.tone])}>{st.label}</span>
      </div>
      <div className="mt-2.5 space-y-1.5 border-t border-border pt-2.5 text-xs">
        <Line icon={<Server />}>{row.machine}</Line>
        {branch && <Line icon={s.git?.worktree ? <FolderGit2 /> : <GitBranch />} mono>{branch}</Line>}
        <Line icon={<FolderOpen />} mono>{row.folder}</Line>
        {model && <Line icon={<Cpu />}>{model}</Line>}
        {agents > 0 && <Line icon={<Users />}>{agents === 1 ? '1 sub-agent' : `${agents} sub-agents`} in background</Line>}
        {tasks > 0 && <Line icon={<Layers />}>{tasks === 1 ? '1 background task' : `${tasks} background tasks`}</Line>}
        <Line icon={<Clock />}>Active {relativeTime(s.updatedAt)}</Line>
      </div>
    </>
  )
}

/**
 * Hover handlers for a sidebar row and the card they open beside it. Only for a mouse or
 * trackpad: a finger has no hover, and a tap already opens the session.
 */
export function useSessionPeek(row: ActivityRow) {
  const [at, setAt] = useState<{ top: number; left: number } | null>(null)
  const timer = useRef<number>(undefined)
  const card = useRef<HTMLDivElement>(null)
  useEffect(() => () => clearTimeout(timer.current), [])
  useEffect(() => {
    if (!at) return
    const hide = () => setAt(null)
    window.addEventListener('scroll', hide, true)
    window.addEventListener('blur', hide)
    return () => {
      window.removeEventListener('scroll', hide, true)
      window.removeEventListener('blur', hide)
    }
  }, [at])
  // Kept inside the window once its real height is known.
  useEffect(() => {
    const el = card.current
    if (!at || !el) return
    const top = Math.max(8, Math.min(at.top, window.innerHeight - el.offsetHeight - 8))
    if (top !== at.top) setAt({ ...at, top })
  }, [at])

  const handlers = {
    // By the pointer, not by a media query: an iPad with a trackpad reports no hover, yet its
    // trackpad moves a pointer of the mouse kind.
    onPointerEnter: (e: React.PointerEvent<HTMLElement>) => {
      if (e.pointerType !== 'mouse') return
      const r = e.currentTarget.getBoundingClientRect()
      clearTimeout(timer.current)
      timer.current = window.setTimeout(() => setAt({ top: r.top - 6, left: Math.min(r.right + 8, window.innerWidth - CARD_W - 8) }), 350)
    },
    onPointerLeave: () => {
      clearTimeout(timer.current)
      setAt(null)
    },
    onClick: () => {
      clearTimeout(timer.current)
      setAt(null)
    },
  }
  const peek = at
    ? createPortal(
        <div
          ref={card}
          role="tooltip"
          style={{ top: at.top, left: at.left, width: CARD_W }}
          className="pointer-events-none fixed z-[70] rounded-lg border border-border bg-card p-3 text-foreground shadow-lg motion-safe:animate-[menu-in_120ms_ease-out]"
        >
          <Card row={row} />
        </div>,
        document.body,
      )
    : null
  return { handlers, peek }
}
