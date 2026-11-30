import { useEffect, useState } from 'react'
import { SquareTerminal } from 'lucide-react'
import type { HostConnection } from '../outpost/connection'
import { relativeTime } from '../lib'
import { openShell } from '../terminal/store'

// The tmux sessions on a machine. Each opens in the floating terminal, attached. Desktop only,
// like the terminal itself.

interface TmuxSession {
  name: string
  windows: number
  attached: number
  activity: string
}

export function Tmux({ conn, hostId, machine }: { conn: HostConnection; hostId: string; machine: string }) {
  const [sessions, setSessions] = useState<TmuxSession[] | null>(null)
  useEffect(() => {
    let live = true
    const load = () =>
      conn.call<{ installed: boolean; sessions: TmuxSession[] }>('tmux.list').then(
        (r) => live && setSessions(r.installed ? (r.sessions ?? []) : null),
        () => {},
      )
    void load()
    const t = setInterval(load, 10000)
    return () => {
      live = false
      clearInterval(t)
    }
  }, [conn])
  if (!sessions || sessions.length === 0) return null
  return (
    <section aria-label="tmux sessions" className="hidden overflow-hidden rounded-lg border border-border bg-card md:block">
      <ul className="divide-y divide-border">
        {sessions.map((s) => (
          <li key={s.name}>
            <button
              type="button"
              onClick={() => openShell(hostId, machine, { title: s.name, command: ['tmux', 'attach-session', '-t', s.name] })}
              className="flex w-full cursor-pointer items-center gap-2.5 px-4 py-2 text-left hover:bg-elevated/70"
            >
              <SquareTerminal className="size-3.5 shrink-0 text-muted-foreground" />
              <span className="min-w-0 flex-1 truncate font-mono text-xs font-medium">{s.name}</span>
              <span className="shrink-0 text-[11.5px] text-muted-foreground">
                {s.windows} {s.windows === 1 ? 'window' : 'windows'}
                {s.attached > 0 && ' · attached'}
              </span>
              <span className="w-24 shrink-0 text-right font-mono text-[11px] text-faint-foreground">{relativeTime(s.activity)}</span>
            </button>
          </li>
        ))}
      </ul>
    </section>
  )
}
