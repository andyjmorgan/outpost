import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Check, Circle, Clock3, GitBranch, LoaderCircle } from 'lucide-react'
import type { WorktreeDraft } from '@wire/hostWire'
import type { HostConnection } from '../outpost/connection'
import { command, refusal, type Preparation } from '../outpost/sessions'
import { Button } from '../ui/components/button'
import { Input, inputClassName } from '../ui/components/input'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { Callout } from '../components/Callout'
import { cn, relativeTime } from '../lib'

export const setupLabels = {
  preparing: 'Preparing worktree', clone: 'Cloning', fetch: 'Fetching', import: 'Importing objects', checkout: 'Checking out files',
  finalizing: 'Starting session', cancelling: 'Cancelling setup', cancelled: 'Draft', failed: 'Setup failed',
}

const elapsed = (ms: number) => {
  const secs = Math.max(0, Math.floor(ms / 1000))
  return secs < 60 ? secs + 's' : Math.floor(secs / 60) + 'm ' + String(secs % 60).padStart(2, '0') + 's'
}

/** The setup this page watched, kept after the host drops it so the canvas can fold it to one line. */
export function useLingeringSetup(p: Preparation | undefined): { setup?: Preparation; ready: boolean } {
  const [seen, setSeen] = useState<Preparation>()
  if (p && p !== seen) setSeen(p)
  if (p) return { setup: p, ready: false }
  return seen && !halted(seen) ? { setup: seen, ready: true } : { ready: false }
}
const halted = (p: Preparation) => p.phase === 'failed' || p.phase === 'cancelled'

type Draft = Pick<WorktreeDraft, 'text' | 'images'>

export function WorktreePreparation({ setup: p, ready = false, sessionId, hostId, conn, canSteer, machine }: {
  setup: Preparation; ready?: boolean; sessionId: string; hostId: string; conn?: HostConnection; canSteer: boolean; machine?: string
}) {
  if (ready) return <p data-testid="worktree-ready" className="flex min-w-0 items-center gap-1.5 text-[11px] leading-4 text-faint-foreground">
    <Check className="size-3 shrink-0 text-success" /><span className="shrink-0">Worktree ready</span><code className="min-w-0 truncate text-muted-foreground">{p.branch}</code>
  </p>
  return <Setup setup={p} sessionId={sessionId} hostId={hostId} conn={conn} canSteer={canSteer} machine={machine} />
}

function Setup({ setup: p, sessionId, hostId, conn, canSteer, machine }: {
  setup: Preparation; sessionId: string; hostId: string; conn?: HostConnection; canSteer: boolean; machine?: string
}) {
  const navigate = useNavigate()
  const [now, setNow] = useState(Date.now)
  const [confirm, setConfirm] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [draft, setDraft] = useState<Draft>()
  const [source, setSource] = useState(p.from)
  const [branch, setBranch] = useState(p.branch)
  const [review, setReview] = useState(false)
  const stopped = halted(p)
  // A GitHub start fetches the chosen branch from GitHub (cloning the repository first, once).
  const upstream = p.github ? p.github + ' ' + p.from : p.from.startsWith('published ') ? p.from.slice(10) : ''
  useEffect(() => {
    if (stopped) return
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [stopped])
  useEffect(() => {
    if (!conn || !stopped) return
    let live = true
    conn.call('session.worktreeDraft', { sessionId }).then((d) => {
      if (live) setDraft((edited) => edited ?? d)
    }, (e) => { if (live) setError(refusal(e)) })
    return () => { live = false }
  }, [conn, sessionId, stopped])

  const act = async (retry: boolean) => {
    if (busy || !canSteer) return
    setBusy(true)
    setError('')
    try {
      await command(hostId, retry ? 'worktree.retry' : 'worktree.cancel', sessionId,
        retry ? { attempt: p.attempt, branch, from: source, text: draft?.text } : { attempt: p.attempt })
      setConfirm(false)
    } catch (e) { setError(refusal(e)) }
    finally { setBusy(false) }
  }
  const last = Date.parse(p.reportedAt)
  const quiet = now - last >= 120_000
  const steps = [...(upstream ? ['Fetch ' + upstream] : []), 'Check out files', 'Start session']
  const active = p.phase === 'finalizing' ? steps.length - 1 : p.phase === 'checkout' ? steps.length - 2 : 0
  const percent = p.total ? Math.floor((p.done ?? 0) * 100 / p.total) : undefined
  const title = p.fetchFailed && !review ? 'Couldn’t fetch ' + upstream : p.phase === 'failed' && !review ? 'Worktree setup failed' : stopped ? 'Worktree draft' : 'Preparing worktree'
  return <section className="mx-auto w-full max-w-md py-2 sm:py-6" aria-label="Worktree setup" data-setup-phase={p.phase}>
    <div className="space-y-5 rounded-xl border border-border bg-card p-5">
      <header className="flex items-center gap-3"><span className="rounded-lg bg-elevated p-2"><GitBranch className="size-5" /></span><div><h1 className="text-xl font-semibold">{title}</h1><p className="text-sm text-muted-foreground">{machine}</p></div></header>
      {!stopped && <p className="flex justify-between gap-2 border-y border-border py-3 text-sm"><span className="shrink-0 text-muted-foreground">New branch</span><code className="break-all">{p.branch}</code></p>}
      {stopped ? <>
        {p.error && !review && <Callout tone="danger">{p.error}</Callout>}
        {p.phase === 'cancelled' && <p className="text-sm text-muted-foreground">Setup cancelled. Your first prompt is saved.</p>}
        <label className="block space-y-1 text-sm">New branch<Input value={branch} disabled={!canSteer || busy} onChange={(e) => setBranch(e.target.value)} /></label>
        <label className="block space-y-1 text-sm">Start from<select aria-label="Start from" className={cn(inputClassName, 'px-1.5')} value={source} disabled={!canSteer || busy} onChange={(e) => { setSource(e.target.value); setReview(true) }}>
          <option value={p.from}>{p.github ? upstream : upstream ? 'Published ' + upstream : p.from || 'HEAD'}</option>{upstream && !p.github && <option value="main">Local main</option>}
        </select></label>
        <label className="block space-y-1 text-sm">First prompt<textarea className={cn(inputClassName, 'h-auto min-h-20 py-2 leading-5 md:h-auto')} value={draft?.text ?? ''} disabled={!canSteer || !draft || busy} onChange={(e) => draft && setDraft({ ...draft, text: e.target.value })} /></label>
        {!!draft?.images?.length && <p className="text-xs text-muted-foreground">{draft.images.length} attached</p>}
        {p.fetchFailed && !review && !p.github && <Button variant="outline" disabled={!canSteer || busy} onClick={() => { setSource('main'); setReview(true) }}>Use local main</Button>}
        <Button className="ml-1" disabled={!canSteer || !draft || !branch.trim() || busy} aria-label={review || p.phase === 'cancelled' ? undefined : p.fetchFailed ? 'Retry fetch' : 'Retry setup'} onClick={() => void act(true)}>{review || p.phase === 'cancelled' ? 'Create' : 'Retry'}</Button>
      </> : <>
        <ol className="space-y-4">
          {steps.map((step, i) => <li key={step} className="flex gap-3">
            {i < active ? <Check className="mt-1 size-4 text-success" /> : i === active && conn ? <LoaderCircle className="mt-1 size-4 animate-spin text-accent" /> : <Circle className="mt-1 size-4 text-faint-foreground" />}
            <div className="min-w-0 flex-1"><div className="flex justify-between gap-2 text-sm font-medium">{step}{i === active && percent !== undefined && <span>{percent}%</span>}</div>
              {i === active && (p.total ? <><progress aria-label={p.operation} value={p.done ?? 0} max={p.total} className="mt-2 h-1.5 w-full accent-current" /><p className="text-xs text-muted-foreground">{p.operation} · {(p.done ?? 0).toLocaleString()} of {p.total.toLocaleString()}</p></> :
                <p className="text-xs text-muted-foreground">{p.phase === 'cancelling' ? 'Cleaning up the unfinished checkout…' : setupLabels[p.phase] + '…'}</p>)}
              {i === 0 && upstream && i < active && p.commit && <p className="text-xs text-muted-foreground">Fetched commit <code>{p.commit.slice(0, 7)}</code></p>}
            </div>
          </li>)}
        </ol>
        <div className="flex items-start gap-2 rounded-lg bg-elevated p-3 text-sm"><Clock3 className="mt-0.5 size-4 shrink-0"/><div>
          <strong>{!conn ? 'Reconnecting…' : elapsed(now - Date.parse(p.startedAt)) + ' elapsed'}</strong>
          <p className="text-xs text-muted-foreground">{!conn ? 'Last report ' + relativeTime(p.reportedAt) : quiet ? 'No Git progress for ' + elapsed(now - last) + '. The host is still preparing the worktree.' : 'You can leave this screen. Setup continues on ' + (machine || 'the host') + '.'}</p>
        </div></div>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <Button variant="ghost" disabled={!canSteer || busy || p.phase === 'finalizing' || p.phase === 'cancelling'} aria-label="Cancel setup" onClick={() => setConfirm(true)}>Cancel…</Button>
          <Button aria-label="View activity" onClick={() => navigate('/activity')}>Activity</Button>
        </div>
      </>}
      {error && !confirm && <Callout tone="danger">{error}</Callout>}
    </div>
    <ConfirmDialog open={confirm && !stopped} title="Cancel worktree setup?" description="Outpost will clean up its unfinished checkout and keep your first prompt as a draft." confirmLabel="Cancel setup" cancelLabel="Keep" busy={busy} error={error} onCancel={() => setConfirm(false)} onConfirm={() => void act(false)} />
  </section>
}
