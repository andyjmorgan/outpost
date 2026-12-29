import { RepositoryChip, PullRequestChip } from './RepositoryChip'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import * as DialogPrimitive from '@radix-ui/react-dialog'
import { SheetOverlay } from '../ui/components/dialog'
import { Check, Copy, ExternalLink, RotateCcw, Scissors, SquareTerminal, X } from 'lucide-react'
import { toast } from 'sonner'
import { resumeCommand } from '../outpost/resume'
import { Button } from '../ui/components/button'
import { harnessName } from '../components/HarnessIcon'
import { cn, linkTarget } from '../lib'
import { LoopbackSignIn, signInCallbackPort } from './LoopbackSignIn'
import type { HostConnection } from '../outpost/connection'
import type { MCPSignIn, Session, SessionDetails } from '../outpost/sessions'

// A session's workspace, what fills its context, which tool servers it has, and what it has used.
// Like the folder browser, it fills a phone's screen and slides in from the right on desktop.
// The details are asked of the machine when it opens; nothing here reaches the model.

const k = (n: number) => (n >= 1_000_000 ? `${(n / 1_000_000).toFixed(n >= 10_000_000 ? 0 : 1)}M` : n >= 1000 ? `${(n / 1000).toFixed(n >= 100_000 ? 0 : 1)}k` : String(n))

// One tint per slice of the window, in the order the slices come.
const TINTS = ['bg-accent', 'bg-info', 'bg-plum', 'bg-success', 'bg-warning', 'bg-danger']

const SERVER: Record<string, { label: string; tone: string }> = {
  configured: { label: 'Configured', tone: 'text-muted-foreground' },
  connected: { label: 'Connected', tone: 'text-success' },
  connecting: { label: 'Connecting', tone: 'text-info' },
  needs_auth: { label: 'Needs sign-in', tone: 'text-warning' },
  failed: { label: 'Failed', tone: 'text-danger' },
  disabled: { label: 'Off', tone: 'text-faint-foreground' },
}

// The agents given Outpost's tool servers that say nothing of their state: those driven over ACP, and Pi.
const NO_SERVER_STATE = new Set(['antigravity', 'grok', 'opencode', 'pi'])

function Section({ title, aside, children }: { title: string; aside?: ReactNode; children: ReactNode }) {
  return (
    <section className="px-4 py-3">
      <div className="mb-2 flex items-baseline justify-between gap-3">
        <h3 className="text-xs font-semibold text-muted-foreground">{title}</h3>
        {aside && <span className="font-mono text-[11px] text-faint-foreground">{aside}</span>}
      </div>
      {children}
    </section>
  )
}

// A tool server that can be signed in from here: one waiting for it, or one that failed (often
// for want of it), and reached over the network (signIn).
const SIGNABLE = new Set(['needs_auth', 'failed'])
// While a sign-in is open the details are asked again this often, to see the server connect.
const SIGN_IN_POLL = 4000
// and for this long, the time the machine replays the sign-in's callback.
const SIGN_IN_WINDOW = 10 * 60 * 1000

// A sign-in that needed no page is given this long to connect before the row is itself again.
const SETTLE_WINDOW = 60 * 1000

type SignInState = { phase: 'starting' } | { phase: 'reconnecting' } | { phase: 'waiting'; url: string; callback: boolean; since: number } | { phase: 'error'; message: string }

// A sign-in still worth waiting on: its page is open, or it needed none and is connecting.
const live = (st: SignInState): st is Extract<SignInState, { phase: 'waiting' }> =>
  st.phase === 'waiting' && Date.now() - st.since < (st.url ? SIGN_IN_WINDOW : SETTLE_WINDOW)

/**
 * onCompact, when given, offers to summarise the conversation so far to free the window. It is
 * left out when this browser may not steer the session. onSignIn and onReconnect, likewise,
 * start a tool server's sign-in in this pane and connect it again.
 */
export function SessionSheet({ conn, session, workspace, onClose, onCompact, onSignIn, onReconnect, inline, shown = true, passive = false }: {
  conn: HostConnection | undefined
  session: Session
  workspace: { machine: string; os?: string; branch?: string | null; repository?: string }
  onClose: () => void
  onCompact?: () => Promise<void>
  onSignIn?: (server: string) => Promise<MCPSignIn>
  onReconnect?: (server: string) => Promise<void>
  inline?: boolean
  shown?: boolean
  passive?: boolean
}) {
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
  // The agent's own id for the conversation, and the command that reopens it in a terminal there.
  const resume = resumeCommand(session, workspace.os)
  const [copied, setCopied] = useState<'id' | 'resume' | null>(null)
  useEffect(() => {
    if (!copied) return
    const timer = setTimeout(() => setCopied(null), 1500)
    return () => clearTimeout(timer)
  }, [copied])
  const copyAs = async (what: 'id' | 'resume', text: string) => {
    try {
      await navigator.clipboard.writeText(text)
    } catch {
      toast.error('Could not copy. Select the ID to copy it.')
      return
    }
    setCopied(what)
    // Two processes on one conversation: say so while this one may still be running here.
    if (what === 'resume' && !session.archivedAt) toast('Complete this session before resuming it in a terminal.')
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
  const legacy = !!inline && !passive
  const held = legacy && details === null && !asking
  // In the side pane it stays mounted, so it is asked again between turns: once as a turn starts,
  // then when it ends and as its context is reported (a moment after). Not during a turn: the
  // context moves with every step, and each ask is work for the machine.
  const working = !!session.activeTurnId || busy
  const turnKey = !inline || legacy ? '' : working ? `turn|${session.activeTurnId ?? ''}` : `${session.status}|${session.contextUsage?.used ?? ''}`
  useEffect(() => {
    if (!conn || !shown || (legacy && !forced.current)) return
    let live = true
    const force = forced.current
    forced.current = false
    setAsking(true)
    setFailed(false)
    conn.call('session.inspect', { sessionId: session.id, ifRunning: !!inline && !force }, 60000).then(
      (d) => live && setDetails(d),
      () => live && setFailed(true),
    ).finally(() => live && setAsking(false))
    return () => {
      live = false
      setAsking(false)
    }
  }, [conn, session.id, turnKey, shown, wake, legacy])

  const [signIns, setSignIns] = useState<Record<string, SignInState>>({})
  const signIn = async (server: string) => {
    if (!onSignIn) return
    setSignIns((m) => ({ ...m, [server]: { phase: 'starting' } }))
    try {
      const r = await onSignIn(server)
      // No page: the harness signed it in by itself and is connecting it; the looks say when.
      setSignIns((m) => ({ ...m, [server]: { phase: 'waiting', url: r.url, callback: r.callback, since: Date.now() } }))
      setWake((n) => n + 1)
    } catch (e) {
      setSignIns((m) => ({ ...m, [server]: { phase: 'error', message: (e as Error).message || 'The sign-in did not start.' } }))
    }
  }
  const reconnect = async (server: string) => {
    if (!onReconnect) return
    setSignIns((m) => ({ ...m, [server]: { phase: 'reconnecting' } }))
    try {
      await onReconnect(server)
      setSignIns((m) => {
        const next = { ...m }
        delete next[server]
        return next
      })
      setWake((n) => n + 1)
    } catch (e) {
      setSignIns((m) => ({ ...m, [server]: { phase: 'error', message: (e as Error).message || 'It did not reconnect.' } }))
    }
  }
  // A server that has connected is done with its sign-in.
  useEffect(() => {
    if (!details) return
    setSignIns((m) => {
      const done = Object.keys(m).filter((name) => m[name].phase !== 'error' && details.mcpServers.some((s) => s.name === name && s.status === 'connected'))
      if (!done.length) return m
      const next = { ...m }
      for (const name of done) delete next[name]
      return next
    })
  }, [details])
  // While a sign-in is open, look again a while after each look ends, to see it connect.
  const waiting = Object.values(signIns).some(live)
  useEffect(() => {
    if (!waiting || !shown || asking) return
    const t = setTimeout(() => setWake((n) => n + 1), SIGN_IN_POLL)
    return () => clearTimeout(t)
  }, [waiting, shown, asking])

  const compactButton = onCompact && (
    // Pinned below everything else, apart from what is only read.
    <div className="flex shrink-0 items-center justify-end border-t border-border px-4 pt-3 pb-[max(0.75rem,env(safe-area-inset-bottom))]">
      <Button variant="outline" data-testid="compact" disabled={busy || compacting || !conn} onClick={() => void compact()}>
        <Scissors aria-hidden="true" /> {compacting ? 'Compacting…' : 'Compact'}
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
            <Section title="Workspace">
              <dl className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3 gap-y-1.5 text-xs">
                {([
                  ['Machine', workspace.machine],
                  ['Path', session.cwd],
                  ['Branch', workspace.branch],
                  ['Repository', workspace.repository !== session.cwd && workspace.repository],
                ] as const).map(([label, value]) => value && (
                  <div key={label} className="contents">
                    <dt className="text-muted-foreground">{label}</dt>
                    <dd className="font-mono [overflow-wrap:anywhere]">{value}</dd>
                  </div>
                ))}
                {session.nativeId && (
                  <div className="contents">
                    <dt className="text-muted-foreground">{harnessName(session.harness)} ID</dt>
                    <dd className="flex min-w-0 items-center gap-1">
                      <span data-testid="native-id" className="min-w-0 flex-1 truncate font-mono" title={session.nativeId}>{session.nativeId}</span>
                      <Button variant="ghost" size="iconSm" className="-my-1 shrink-0" data-testid="copy-native-id" aria-label={copied === 'id' ? 'Copied' : 'Copy ID'} title="Copy ID" onClick={() => void copyAs('id', session.nativeId!)}>
                        {copied === 'id' ? <Check /> : <Copy />}
                      </Button>
                      {resume && (
                        <Button variant="ghost" size="iconSm" className="-my-1 shrink-0" data-testid="copy-resume" aria-label={copied === 'resume' ? 'Copied' : 'Copy resume command'} title="Copy resume command" onClick={() => void copyAs('resume', resume)}>
                          {copied === 'resume' ? <Check /> : <SquareTerminal />}
                        </Button>
                      )}
                    </dd>
                  </div>
                )}
              </dl>
            </Section>
            {!!session.repositories?.length && (
              <Section title="Repositories">
                <ul className="space-y-3">
                  {session.repositories.map(repo => (
                    <li key={repo.github ?? repo.root}>
                      <RepositoryChip repo={repo} full />
                      {session.pullRequests?.filter(pr => pr.repo.toLowerCase() === repo.github?.toLowerCase()).map(pr => (
                        <a key={pr.number} href={`https://github.com/${pr.repo}/pull/${pr.number}`} target="_blank" rel="noreferrer"
                          className="mt-1 flex items-baseline gap-2 rounded-md py-0.5 pl-3 text-xs hover:bg-elevated">
                          <span className="shrink-0"><PullRequestChip pr={pr} /></span>
                          <span className="min-w-0 break-words">{pr.title}</span>
                        </a>
                      ))}
                    </li>
                  ))}
                </ul>
              </Section>
            )}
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
                  <Button aria-label="Start and inspect" variant="outline" size="sm" data-testid="inspect-wake" onClick={() => {
                    forced.current = true
                    setWake((n) => n + 1)
                  }}>
                    Inspect
                  </Button>
                </div>
              </Section>
            )}

            {details && !details.dormant && (
              <Section title="Tool servers" aside={!NO_SERVER_STATE.has(session.harness) && details.mcpServers.length ? `${details.mcpServers.filter((s) => s.status === 'connected').length} of ${details.mcpServers.length} connected` : undefined}>
                {details.mcpServers.length === 0 ? (
                  <p className="text-xs text-faint-foreground">{NO_SERVER_STATE.has(session.harness) ? `${harnessName(session.harness)} does not report its tool server list.` : 'None.'}</p>
                ) : (
                  <ul className="space-y-1 text-[13px]" data-testid="mcp-servers">
                    {details.mcpServers.map((s) => {
                      const sign = signIns[s.name]
                      // One that needed no page has failed once the harness says so.
                      const pending = !!sign && live(sign) && s.status !== 'connected' && !(!sign.url && s.status === 'failed')
                      const open = pending && !!sign.url
                      const callbackPort = open && sign.callback ? signInCallbackPort(sign.url) : null
                      // Where the sign-in really leads: the server chose its own name.
                      const link = open ? linkTarget(sign.url) : null
                      const st = pending ? { label: open ? 'Waiting for sign-in…' : 'Connecting…', tone: 'text-info' } : SERVER[s.status] ?? { label: s.status, tone: 'text-muted-foreground' }
                      const busyRow = sign?.phase === 'starting' || sign?.phase === 'reconnecting'
                      // Only Claude Code takes these from here.
                      const claude = session.harness === 'claude'
                      const canSign = claude && !!onSignIn && !!s.signIn && SIGNABLE.has(s.status) && !busyRow
                      // Either is offered a plain retry too: a failed one may have been down, not signed
                      // out, and a claude.ai connector signed in on claude.ai connects only when asked.
                      const canRetry = claude && !!onReconnect && SIGNABLE.has(s.status) && !busyRow && !pending
                      return (
                        <li key={s.name}>
                          <div className="flex min-h-7 items-center gap-2">
                            <span className={cn('size-1.5 shrink-0 rounded-full bg-current', st.tone)} />
                            <span className="min-w-0 flex-1 truncate">{s.name}</span>
                            <span className={cn('shrink-0 text-xs', s.status === 'connected' ? 'font-mono text-muted-foreground' : st.tone)}>
                              {s.status === 'connected' ? `${s.tools} ${s.tools === 1 ? 'tool' : 'tools'}` : st.label}
                            </span>
                            {busyRow && <span className="shrink-0 text-xs text-muted-foreground">{sign.phase === 'starting' ? 'Starting…' : 'Reconnecting…'}</span>}
                            {canSign && !pending && (
                              <Button variant="outline" size="sm" data-testid={`mcp-sign-in-${s.name}`} onClick={() => void signIn(s.name)}>
                                Sign in
                              </Button>
                            )}
                            {canRetry && (
                              <Button variant="outline" size="sm" data-testid={`mcp-retry-${s.name}`} onClick={() => void reconnect(s.name)}>
                                Retry
                              </Button>
                            )}
                          </div>
                          {s.error && !pending && <p className="ml-3.5 break-words text-[11.5px] text-danger">{s.error}</p>}
                          {open && (
                            <div className="mt-1 ml-3.5 rounded-lg border border-border bg-card p-2.5 text-xs">
                              <p className="text-muted-foreground">
                                {sign.callback ? 'Finish signing in on the page. Signing in on another device? Paste the localhost address it ends on below.' : 'Finish signing in on the page, then reconnect it here.'}
                              </p>
                              {link && <p data-link-host="" className="mt-2 break-all font-mono text-muted-foreground">{link.host}</p>}
                              <div className="mt-2 flex flex-wrap items-center gap-1.5">
                                {link && !link.hasCredentials && (
                                  <Button asChild size="sm" variant="primary">
                                    <a href={link.href} target="_blank" rel="noreferrer" data-testid={`mcp-sign-in-open-${s.name}`} aria-label="Open sign-in"><ExternalLink />Open</a>
                                  </Button>
                                )}
                                <Button variant="outline" size="iconSm" aria-label="Copy link" title="Copy link" onClick={() => void navigator.clipboard?.writeText(link?.href ?? sign.url)}>
                                  <Copy />
                                </Button>
                                {!sign.callback && onReconnect && (
                                  <Button variant="outline" size="sm" data-testid={`mcp-reconnect-${s.name}`} onClick={() => void reconnect(s.name)}>
                                    Reconnect
                                  </Button>
                                )}
                                {canSign && (
                                  <Button aria-label="Start again" variant="ghost" size="sm" onClick={() => void signIn(s.name)}>
                                    <RotateCcw />Restart
                                  </Button>
                                )}
                              </div>
                              {callbackPort !== null && conn && onSignIn && (
                                <LoopbackSignIn key={sign.url} port={callbackPort} canSteer loopback={async (port, pathAndQuery) =>
                                  (await conn.call('http.loopbackGet', { port, pathAndQuery }, 30000)).status
                                } />
                              )}
                            </div>
                          )}
                          {sign?.phase === 'error' && <p className="ml-3.5 break-words text-[11.5px] text-danger">{sign.message}</p>}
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
        <SheetOverlay />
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
