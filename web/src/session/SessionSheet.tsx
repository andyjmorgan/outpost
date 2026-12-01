import { useEffect, useRef, useState, type ReactNode } from 'react'
import * as DialogPrimitive from '@radix-ui/react-dialog'
import { X } from 'lucide-react'
import { Button } from '../ui/components/button'
import { cn } from '../lib'
import type { HostConnection } from '../outpost/connection'
import type { Session, SessionDetails } from '../outpost/sessions'

// A session's details: what fills its context, which tool servers it has, and what it has used.
// Like the folder browser, it fills a phone's screen and slides in from the right on desktop.
// The details are asked of the machine when it opens; nothing here reaches the model.

const k = (n: number) => (n >= 1_000_000 ? `${(n / 1_000_000).toFixed(n >= 10_000_000 ? 0 : 1)}M` : n >= 1000 ? `${(n / 1000).toFixed(n >= 100_000 ? 0 : 1)}k` : String(n))

// One tint per slice of the window, in the order the slices come.
const TINTS = ['bg-accent', 'bg-info', 'bg-plum', 'bg-success', 'bg-warning', 'bg-danger']

const SERVER: Record<string, { label: string; tone: string }> = {
  connected: { label: 'Connected', tone: 'text-success' },
  connecting: { label: 'Connecting', tone: 'text-info' },
  needs_auth: { label: 'Needs sign-in', tone: 'text-warning' },
  failed: { label: 'Failed', tone: 'text-danger' },
  disabled: { label: 'Off', tone: 'text-faint-foreground' },
}

function Section({ title, aside, children }: { title: string; aside?: ReactNode; children: ReactNode }) {
  return (
    <section className="px-4 py-3">
      <div className="mb-2 flex items-baseline justify-between gap-3">
        <h3 className="text-xs font-medium text-muted-foreground">{title}</h3>
        {aside && <span className="font-mono text-[11px] text-faint-foreground">{aside}</span>}
      </div>
      {children}
    </section>
  )
}

/**
 * onCompact, when given, offers to summarise the conversation so far to free the window. It is
 * left out when this browser may not steer the session.
 */
export function SessionSheet({ conn, session, onClose, onCompact, inline, shown = true, passive = false }: { conn: HostConnection | undefined; session: Session; onClose: () => void; onCompact?: () => Promise<void>; inline?: boolean; shown?: boolean; passive?: boolean }) {
  const [compacting, setCompacting] = useState(false)
  const busy = session.status === 'running' || session.status === 'starting' || session.status === 'waiting'
  const compact = async () => {
    if (!onCompact) return
    setCompacting(true)
    try {
      await onCompact()
      if (!inline) onClose()
    } catch {
      // Already reported by the caller; the sheet stays open to try again.
    } finally {
      setCompacting(false)
    }
  }
  const [details, setDetails] = useState<SessionDetails | null>(null)
  const [failed, setFailed] = useState(false)
  // Shown unasked in the side pane, the details start nothing: a session whose agent is not
  // running says so, and is started only when asked to (wake). The sheet is asked for, so it may.
  // passive: the machine can be asked without starting anything. An older one cannot, so the pane
  // waits to be asked there.
  // A click asks once to start the session to look; the refreshes after it stay passive.
  const [wake, setWake] = useState(0)
  const forced = useRef(false)
  const [asking, setAsking] = useState(false)
  // An older machine starts the session to answer whatever it is asked: there, only a click asks,
  // and the button is back whenever nothing is shown and nothing is on its way.
  // Once this page has seen the session at work over this connection, its process is up: asking
  // an older machine then starts nothing, so it is asked between turns like any other. A new
  // connection (the machine may have restarted) or a failure puts the click back in charge.
  const [awakeOn, setAwakeOn] = useState<HostConnection | null>(null)
  if (busy && conn && awakeOn !== conn) setAwakeOn(conn)
  if (session.status === 'failed' && awakeOn) setAwakeOn(null)
  const legacy = !!inline && !passive && (!conn || awakeOn !== conn)
  const held = legacy && details === null && !asking
  // In the side pane it stays mounted, so it is asked again between turns: once as a turn starts,
  // then when it ends and as its context is reported (a moment after). Not during a turn: the
  // context moves with every step, and each ask is work for the machine.
  const working = !!session.activeTurnId || busy
  const turnKey = !inline ? '' : working ? `turn|${session.activeTurnId ?? ''}` : `${session.status}|${session.contextUsage?.used ?? ''}`
  useEffect(() => {
    if (!conn || !shown || (legacy && !forced.current)) return
    let live = true
    const force = forced.current
    forced.current = false
    setAsking(true)
    setFailed(false)
    conn.call<SessionDetails>('session.inspect', { sessionId: session.id, ifRunning: !!inline && !force }, 60000).then(
      (d) => live && setDetails(d),
      () => live && setFailed(true),
    ).finally(() => live && setAsking(false))
    return () => {
      live = false
      setAsking(false)
    }
  }, [conn, session.id, turnKey, shown, wake, legacy])

  const compactButton = onCompact && (
    // Pinned below everything else, apart from what is only read.
    <div className="flex shrink-0 items-center justify-end border-t border-border px-4 pt-3 pb-[max(0.75rem,env(safe-area-inset-bottom))]">
      <Button variant="outline" size="sm" data-testid="compact" disabled={busy || compacting || !conn} onClick={() => void compact()}>
        {compacting ? 'Compacting…' : 'Compact'}
      </Button>
    </div>
  )
  const c = details?.context
  const used = c?.parts.filter((p) => p.kind === 'used') ?? []
  const reserved = c?.parts.filter((p) => p.kind === 'reserved') ?? []
  const deferred = c?.parts.filter((p) => p.kind === 'deferred') ?? []
  const percent = c && c.window > 0 ? Math.min(100, Math.round((100 * c.used) / c.window)) : null
  const body = (
    <>
          <div className={cn('min-h-0 flex-1 divide-y divide-border overflow-y-auto overscroll-contain', !compactButton && 'pb-[env(safe-area-inset-bottom)]')}>
            {legacy && details && (
              // An older machine is asked only on a click; this is that click, again.
              <div className="flex justify-end px-4 pt-2">
                <Button
                  variant="ghost"
                  size="sm"
                  data-testid="inspect-refresh"
                  disabled={asking}
                  onClick={() => {
                    forced.current = true
                    setWake((n) => n + 1)
                  }}
                >
                  {asking ? 'Asking…' : 'Refresh'}
                </Button>
              </div>
            )}
            {held && (
              <Section title="Details">
                <div className="flex items-center justify-between gap-3">
                  <p className="text-xs text-faint-foreground">Looking may start the session on this machine.</p>
                  <Button variant="outline" size="sm" data-testid="inspect-wake" onClick={() => {
                    forced.current = true
                    setWake((n) => n + 1)
                  }}>
                    Inspect
                  </Button>
                </div>
              </Section>
            )}
            {!details && !held && (
              <p className="px-4 py-3 text-xs text-muted-foreground" role="status">
                {failed ? 'The machine could not be asked for this session’s details.' : !conn ? 'Waiting for the machine…' : 'Asking the machine…'}
              </p>
            )}

            {c && (
              <Section title="Context" aside={`${k(c.used)} of ${k(c.window)}${percent !== null ? ` · ${percent}%` : ''}`}>
                {used.length > 0 && (
                  // What is in the window, to scale; the empty remainder is the room left.
                  <div className="mb-2.5 flex h-1.5 overflow-hidden rounded-full bg-border" role="img" aria-label={`${percent}% of the context window is used`}>
                    {used.map((p, n) => (
                      <span key={p.name} className={cn('h-full', TINTS[n % TINTS.length])} style={{ width: `${(100 * p.tokens) / c.window}%`, minWidth: p.tokens > 0 ? 1 : 0 }} />
                    ))}
                  </div>
                )}
                <ul className="space-y-1 text-[13px]" data-testid="context-parts">
                  {used.map((p, n) => (
                    <li key={p.name} className="flex items-center gap-2">
                      <span className={cn('size-1.5 shrink-0 rounded-full', TINTS[n % TINTS.length])} />
                      <span className="min-w-0 flex-1 truncate">{p.name}</span>
                      <span className="shrink-0 font-mono text-xs text-muted-foreground">{k(p.tokens)}</span>
                    </li>
                  ))}
                  {reserved.map((p) => (
                    <li key={p.name} className="flex items-center gap-2 text-muted-foreground">
                      <span className="size-1.5 shrink-0 rounded-full border border-border-strong" />
                      <span className="min-w-0 flex-1 truncate">{p.name}, held back</span>
                      <span className="shrink-0 font-mono text-xs">{k(p.tokens)}</span>
                    </li>
                  ))}
                  {deferred.map((p) => (
                    <li key={p.name} className="flex items-center gap-2 text-faint-foreground">
                      <span className="size-1.5 shrink-0" />
                      <span className="min-w-0 flex-1 truncate">{p.name}, loaded when needed</span>
                      <span className="shrink-0 font-mono text-xs">{k(p.tokens)}</span>
                    </li>
                  ))}
                </ul>
                {(c.autoCompactAt ?? 0) > 0 && <p className="mt-2 text-[11.5px] text-faint-foreground">Summarises itself at {k(c.autoCompactAt!)}.</p>}
                {c.memoryFiles.length > 0 && (
                  <ul className="mt-2 space-y-0.5">
                    {c.memoryFiles.map((f) => (
                      <li key={f.path} className="flex items-baseline gap-2 font-mono text-[11.5px] text-muted-foreground">
                        <span className="min-w-0 flex-1 truncate" title={f.path}>
                          {f.path}
                        </span>
                        <span className="shrink-0 text-faint-foreground">{k(f.tokens)}</span>
                      </li>
                    ))}
                  </ul>
                )}
                {c.mcpTools + c.skills + c.commands > 0 && (
                  <p className="mt-2 text-[11.5px] text-faint-foreground">
                    {[c.mcpTools ? `${c.mcpTools} tools from servers` : '', c.skills ? `${c.skills} skills` : '', c.commands ? `${c.commands} commands` : ''].filter(Boolean).join(' · ')}
                  </p>
                )}
              </Section>
            )}

            {details?.dormant && (
              <Section title="Tool servers">
                <div className="flex items-center justify-between gap-3">
                  <p className="text-xs text-faint-foreground">The session is not running, so its tool servers are not known yet.</p>
                  <Button variant="outline" size="sm" data-testid="inspect-wake" onClick={() => {
                    forced.current = true
                    setWake((n) => n + 1)
                  }}>
                    Start and inspect
                  </Button>
                </div>
              </Section>
            )}

            {details && !details.dormant && (
              <Section title="Tool servers" aside={details.mcpServers.length ? `${details.mcpServers.filter((s) => s.status === 'connected').length} of ${details.mcpServers.length} connected` : undefined}>
                {details.mcpServers.length === 0 ? (
                  <p className="text-xs text-faint-foreground">None.</p>
                ) : (
                  <ul className="space-y-1 text-[13px]" data-testid="mcp-servers">
                    {details.mcpServers.map((s) => {
                      const st = SERVER[s.status] ?? { label: s.status, tone: 'text-muted-foreground' }
                      return (
                        <li key={s.name}>
                          <div className="flex items-center gap-2">
                            <span className={cn('size-1.5 shrink-0 rounded-full bg-current', st.tone)} />
                            <span className="min-w-0 flex-1 truncate">{s.name}</span>
                            <span className={cn('shrink-0 text-xs', s.status === 'connected' ? 'font-mono text-muted-foreground' : st.tone)}>
                              {s.status === 'connected' ? `${s.tools} ${s.tools === 1 ? 'tool' : 'tools'}` : st.label}
                            </span>
                          </div>
                          {s.error && <p className="ml-3.5 break-words text-[11.5px] text-danger">{s.error}</p>}
                        </li>
                      )
                    })}
                  </ul>
                )}
              </Section>
            )}

            {details?.total && (
              <Section title="Tokens">
                <dl className="space-y-1 text-[13px]">
                  {details.lastTurn && (
                    <div className="flex items-baseline justify-between gap-3">
                      <dt>Last turn</dt>
                      <dd className="font-mono text-xs text-muted-foreground">
                        {k(details.lastTurn.input + details.lastTurn.cacheRead + details.lastTurn.cacheWrite)} in · {k(details.lastTurn.output)} out
                      </dd>
                    </div>
                  )}
                  <div className="flex items-baseline justify-between gap-3">
                    <dt>This session</dt>
                    <dd className="font-mono text-xs text-muted-foreground">
                      {k(details.total.input + details.total.cacheRead + details.total.cacheWrite)} in · {k(details.total.output)} out
                    </dd>
                  </div>
                </dl>
              </Section>
            )}

          </div>
          {compactButton}
    </>
  )
  if (inline) return <div data-testid="session-details" className="flex min-h-0 flex-1 flex-col">{body}</div>
  return (
    <DialogPrimitive.Root open onOpenChange={(open) => !open && onClose()}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="fixed inset-0 z-[60] bg-black/60 data-[state=open]:animate-[overlay-in_150ms_ease-out]" />
        <DialogPrimitive.Content
          aria-describedby={undefined}
          onOpenAutoFocus={(e) => e.preventDefault()}
          data-testid="session-sheet"
          className="fixed inset-0 z-[60] flex flex-col bg-card text-foreground shadow-2xl outline-none sm:left-auto sm:w-full sm:max-w-xl sm:border-l sm:border-border motion-safe:data-[state=open]:animate-[panel-in_200ms_ease-out]"
        >
          <div className="flex shrink-0 items-center justify-between gap-3 border-b border-border py-2 pl-4 pr-2">
            <DialogPrimitive.Title className="text-sm font-semibold">Session details</DialogPrimitive.Title>
            <Button variant="ghost" size="iconSm" aria-label="Close" onClick={onClose}>
              <X />
            </Button>
          </div>
          {body}
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  )
}
