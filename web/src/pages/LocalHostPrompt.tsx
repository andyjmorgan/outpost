import { useEffect, useRef, useState } from 'react'
import { Button } from '../ui/components/button'
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { cn } from '../lib'
import {
  isDesktop,
  localHostAct,
  localHostJob,
  localMachine,
  onAskLocalHost,
  openLocalHostSignIn,
  type LocalHostJob,
} from '../desktop'

// Not now is remembered on this computer. Add a machine can still ask.
const LATER = 'outpost.local-host-later'

const idle: LocalHostJob = { phase: 'idle' }

/**
 * After sign-in, offers to install the host on this computer when it has none, or to start it
 * when it is installed and not running. A running host is left alone.
 */
export function LocalHostPrompt() {
  const [open, setOpen] = useState(false)
  const [mode, setMode] = useState<'install' | 'start'>('install')
  const [job, setJob] = useState<LocalHostJob>(idle)
  const [busy, setBusy] = useState(false)
  const jobRef = useRef(job)
  jobRef.current = job
  const closed = useRef(false)

  const show = async (asked: boolean) => {
    const [here, current] = await Promise.all([localMachine(), localHostJob()])
    const next = current ?? idle
    const working = next.phase === 'downloading' || next.phase === 'approval' || next.phase === 'installing'
    if (!asked && !working && localStorage.getItem(LATER)) return
    if (here?.running && !working && next.phase !== 'ready') return
    closed.current = false
    setMode(here && next.phase !== 'approval' ? 'start' : 'install')
    setJob(next.phase === 'ready' && !working ? idle : next)
    setOpen(true)
  }

  useEffect(() => {
    if (!isDesktop) return
    let live = true
    const stop = onAskLocalHost(() => {
      if (live) void show(true)
    })
    void (async () => {
      const here = await localMachine()
      if (!live || here?.running || localStorage.getItem(LATER)) return
      const current = await localHostJob()
      if (!live) return
      closed.current = false
      setMode(here ? 'start' : 'install')
      setJob(current ?? idle)
      setOpen(true)
    })()
    return () => {
      live = false
      stop()
    }
  }, [])

  useEffect(() => {
    if (!open || (job.phase !== 'downloading' && job.phase !== 'approval' && job.phase !== 'installing')) return
    const timer = setInterval(() => {
      void localHostJob().then((next) => next && setJob(next))
    }, 800)
    return () => clearInterval(timer)
  }, [open, job.phase])

  if (!isDesktop || !open) return null

  const dismiss = () => {
    if (closed.current) return
    closed.current = true
    const phase = jobRef.current.phase
    if (phase === 'downloading' || phase === 'approval') void localHostAct('cancel').catch(() => {})
    if (phase === 'ready') localStorage.removeItem(LATER)
    else localStorage.setItem(LATER, '1')
    setJob(idle)
    setOpen(false)
  }

  const begin = async () => {
    setBusy(true)
    try {
      setJob(await localHostAct(mode === 'start' ? 'start' : 'install'))
    } catch (e) {
      setJob({ phase: 'error', error: (e as Error).message })
    } finally {
      setBusy(false)
    }
  }

  const openSignIn = async () => {
    setBusy(true)
    try {
      await openLocalHostSignIn()
    } catch (e) {
      setJob((prev) => ({ ...prev, error: (e as Error).message }))
    } finally {
      setBusy(false)
    }
  }

  if (job.phase === 'ready') {
    return (
      <Dialog open onOpenChange={(next) => !next && dismiss()}>
        <DialogContent className="max-w-[440px]">
          <DialogHeader>
            <DialogTitle>This computer is ready</DialogTitle>
            <DialogDescription>The host is installed and will keep running after you close Outpost.</DialogDescription>
          </DialogHeader>
          <DialogBody>
            <Steps step={3} />
            <p className="text-sm leading-6 text-muted-foreground">
              It appears in Machines as This machine. Opening it may ask you to sign in once more, so this app can pair its encryption key with the host. That check often returns without a password while the session is still active.
            </p>
          </DialogBody>
          <DialogFooter>
            <Button variant="primary" onClick={dismiss}>Done</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    )
  }

  if (mode === 'start' && job.phase !== 'approval') {
    const starting = job.phase === 'downloading' || job.phase === 'installing' || busy
    return (
      <Dialog open onOpenChange={(next) => !next && dismiss()}>
        <DialogContent className="max-w-[440px]">
          <DialogHeader>
            <DialogTitle>Start the host on this computer</DialogTitle>
            <DialogDescription>It is installed, and it is not running.</DialogDescription>
          </DialogHeader>
          <DialogBody>
            <p className="text-sm leading-6 text-muted-foreground">
              {starting ? 'Starting the host.' : 'Starting it does not need administrator rights. It keeps running after you close Outpost.'}
            </p>
            {job.error && <p className="text-sm text-danger">{job.error}</p>}
          </DialogBody>
          <DialogFooter>
            <Button variant="ghost" aria-label="Not now" onClick={dismiss}>Later</Button>
            <Button variant="primary" disabled={starting} aria-label={job.phase === 'error' ? 'Try again' : undefined} onClick={() => void begin()}>{job.phase === 'error' ? 'Retry' : starting ? 'Starting…' : 'Start'}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    )
  }

  const step = job.phase === 'approval' || job.phase === 'installing' || (job.phase === 'error' && job.userCode) ? 2 : 1
  const working = job.phase === 'downloading' || job.phase === 'installing' || busy
  return (
    <Dialog open onOpenChange={(next) => !next && dismiss()}>
      <DialogContent className="max-w-[440px]">
        <DialogHeader>
          <DialogTitle>{step === 1 ? 'Install on this computer' : 'Sign in this computer'}</DialogTitle>
          <DialogDescription>
            {step === 1 ? 'Outpost can run agents here, as your user.' : 'The app is signed in. This computer is a new device, so it needs its own approval.'}
          </DialogDescription>
        </DialogHeader>
        <DialogBody>
          <Steps step={step} />
          {step === 2 && job.userCode && (
            <div className="flex flex-col items-center gap-1.5 rounded-lg bg-code px-3 py-3.5">
              <span className="text-[11px] font-medium text-faint-foreground">Confirm this code</span>
              <strong className="font-mono text-[22px] font-medium tracking-[0.12em] text-code-foreground">{job.userCode}</strong>
            </div>
          )}
          <p className="text-sm leading-6 text-muted-foreground">
            {step === 1 && job.phase === 'downloading' && 'Downloading the host for this computer.'}
            {step === 1 && job.phase !== 'downloading' && 'The host stays running when you close the app. No administrator rights are needed. You can skip this and only reach other machines.'}
            {step === 2 && job.phase === 'installing' && 'Starting the host.'}
            {step === 2 && job.phase !== 'installing' && 'Your provider may still have a session, so this can be a confirmation rather than a password. The host keeps its own sign-in, separate from the app.'}
          </p>
          {job.error && <p className="text-sm text-danger">{job.error}</p>}
        </DialogBody>
        <DialogFooter>
          {step === 1 ? (
            <>
              <Button variant="ghost" aria-label="Not now" onClick={dismiss}>Later</Button>
              <Button variant="primary" disabled={working} aria-label={job.phase === 'error' ? 'Try again' : undefined} onClick={() => void begin()}>{job.phase === 'error' ? 'Retry' : working ? 'Installing…' : 'Install'}</Button>
            </>
          ) : (
            <>
              <Button variant="ghost" onClick={dismiss}>Cancel</Button>
              <Button variant="primary" disabled={busy || job.phase === 'installing'} onClick={() => void openSignIn()}>Open the sign-in page</Button>
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function Steps({ step }: { step: 1 | 2 | 3 }) {
  return (
    <ol className="flex gap-3.5 text-[11px] font-medium text-faint-foreground">
      {(['Install', 'Sign in', 'Ready'] as const).map((label, i) => {
        const n = (i + 1) as 1 | 2 | 3
        return (
          <li key={label} className={cn(step === n && 'text-foreground', step > n && 'text-muted-foreground')}>
            {n} · {label}
          </li>
        )
      })}
    </ol>
  )
}
