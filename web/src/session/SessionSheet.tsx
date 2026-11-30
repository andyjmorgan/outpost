import { useEffect, useState, type ReactNode } from 'react'
import * as DialogPrimitive from '@radix-ui/react-dialog'
import { CircleCheck, FolderOpen, ListCollapse, ListTree, Pencil, RotateCcw, Trash2, type LucideIcon } from 'lucide-react'
import { cn } from '../lib'
import type { HostConnection } from '../outpost/connection'
import type { Session, SessionDetails } from '../outpost/sessions'

// The session's sheet: what it is running with (what fills its context, which tool servers it
// has, what it has used) and what can be done to it. It flies up from the bottom like the
// settings do. The details are asked of the machine when it opens; nothing here reaches the
// model.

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

function Action({ icon: Icon, danger, onClick, children }: { icon: LucideIcon; danger?: boolean; onClick: () => void; children: string }) {
  return (
    <button type="button" onClick={onClick} className={cn('flex w-full cursor-pointer items-center gap-2.5 px-4 py-2 text-left text-[13px] hover:bg-elevated', danger && 'text-danger')}>
      <Icon className={cn('size-3.5 shrink-0', !danger && 'text-muted-foreground')} />
      {children}
    </button>
  )
}

export function SessionSheet({
  conn,
  session,
  quiet,
  canSteer,
  onQuiet,
  onFiles,
  onRename,
  onComplete,
  onDelete,
  onClose,
}: {
  conn: HostConnection | undefined
  session: Session
  quiet: boolean
  canSteer: boolean
  onQuiet: () => void
  onFiles: () => void
  onRename: () => void
  onComplete: () => void
  onDelete: () => void
  onClose: () => void
}) {
  const [details, setDetails] = useState<SessionDetails | null>(null)
  const [failed, setFailed] = useState(false)
  useEffect(() => {
    if (!conn) return
    let live = true
    conn.call<SessionDetails>('session.inspect', { sessionId: session.id }, 60000).then(
      (d) => live && setDetails(d),
      () => live && setFailed(true),
    )
    return () => {
      live = false
    }
  }, [conn, session.id])

  const c = details?.context
  const used = c?.parts.filter((p) => p.kind === 'used') ?? []
  const reserved = c?.parts.filter((p) => p.kind === 'reserved') ?? []
  const deferred = c?.parts.filter((p) => p.kind === 'deferred') ?? []
  const percent = c && c.window > 0 ? Math.min(100, Math.round((100 * c.used) / c.window)) : null
  const act = (fn: () => void) => () => {
    onClose()
    fn()
  }
  return (
    <DialogPrimitive.Root open onOpenChange={(open) => !open && onClose()}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="fixed inset-0 z-50 bg-black/30 animate-overlay-in" />
        <DialogPrimitive.Content
          aria-describedby={undefined}
          onOpenAutoFocus={(e) => e.preventDefault()}
          data-testid="session-sheet"
          className="fixed inset-x-0 bottom-0 z-50 mx-auto flex max-h-[85dvh] w-full max-w-3xl flex-col rounded-t-xl border border-b-0 border-border bg-card text-foreground shadow-2xl outline-none motion-safe:animate-[sheet-in_180ms_ease-out]"
        >
          <DialogPrimitive.Close aria-label="Close" className="mx-auto block shrink-0 cursor-pointer px-8 pb-1 pt-2">
            <span className="block h-1 w-8 rounded-full bg-border-strong" />
          </DialogPrimitive.Close>
          <DialogPrimitive.Title className="sr-only">Session details</DialogPrimitive.Title>
          <div className="min-h-0 flex-1 divide-y divide-border overflow-y-auto overscroll-contain pb-[env(safe-area-inset-bottom)]">
            {!details && (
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

            {details && (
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

            <div className="py-1">
              <Action icon={quiet ? ListTree : ListCollapse} onClick={act(onQuiet)}>
                {quiet ? 'Show every step' : 'Fold the steps'}
              </Action>
              <Action icon={FolderOpen} onClick={act(onFiles)}>
                Files
              </Action>
              {canSteer && (
                <>
                  <Action icon={Pencil} onClick={act(onRename)}>
                    Rename
                  </Action>
                  <Action icon={session.archivedAt ? RotateCcw : CircleCheck} onClick={act(onComplete)}>
                    {session.archivedAt ? 'Reopen' : 'Mark complete'}
                  </Action>
                  <Action icon={Trash2} danger onClick={act(onDelete)}>
                    Delete
                  </Action>
                </>
              )}
            </div>
          </div>
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  )
}
