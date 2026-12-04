import { useEffect, useState } from 'react'
import { cn } from '../lib'
import { resetsIn } from '../session/Limits'
import { useAccounts, type Account } from '../session/usage'
import { Dialog, DialogBody, DialogContent, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { HarnessGlyph, harnessNames } from './HarnessIcon'

// Your limits, where they are always in view: a meter per limit in the open sidebar, and one
// wheel per account, showing its tightest limit, when the sidebar is a rail.

function UsageIcon({ harness, px }: { harness: Account['harness']; px: number }) {
  return <span role="img" aria-label={harnessNames[harness]} title={harnessNames[harness]} className="shrink-0">
    <HarnessGlyph harness={harness} px={px} />
  </span>
}

const clamp = (p: number) => Math.max(0, Math.min(100, p))
const bar = (p: number) => (p >= 90 ? 'bg-danger' : p >= 75 ? 'bg-warning' : 'bg-accent')
const ink = (p: number) => (p >= 90 ? 'text-danger' : p >= 75 ? 'text-warning' : 'text-accent')

// One ring per limit, the first outermost, so a session limit and a weekly one read together.
const RINGS = [13.5, 8.5, 3.5]

function Wheel({ account, now }: { account: Account; now: number }) {
  const limits = account.usage.limits.slice(0, RINGS.length)
  const worst = clamp(Math.max(...account.usage.limits.map((l) => l.usedPercent)))
  const said = account.usage.limits.map((l) => `${l.label} ${Math.round(clamp(l.usedPercent))}%${resetsIn(l.resetsAt, now) ? ', ' + resetsIn(l.resetsAt, now) : ''}`).join('\n')
  return (
    <span data-testid="usage-wheel" role="meter" aria-label={`${harnessNames[account.harness]} usage`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(worst)} title={`${harnessNames[account.harness]}\n${said}`} className="relative grid size-6 place-items-center">
      <svg viewBox="0 0 32 32" className="absolute inset-0 -rotate-90">
        {limits.map((l, i) => {
          const c = 2 * Math.PI * RINGS[i]
          const p = clamp(l.usedPercent)
          return (
            <g key={l.id} data-ring={l.id}>
              <circle cx="16" cy="16" r={RINGS[i]} fill="none" strokeWidth="3.25" className="stroke-border" />
              <circle cx="16" cy="16" r={RINGS[i]} fill="none" strokeWidth="3.25" strokeLinecap="round" stroke="currentColor" strokeDasharray={`${(p / 100) * c} ${c}`} className={ink(p)} />
            </g>
          )
        })}
      </svg>
    </span>
  )
}

/** "Tue 14:30", or just the time when it is today. */
function when(resetsAt: string | undefined, now: number): string {
  const at = resetsAt ? new Date(resetsAt) : null
  if (!at || !Number.isFinite(at.getTime()) || at.getTime() <= now) return ''
  const time = at.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
  return at.toDateString() === new Date(now).toDateString() ? time : `${at.toLocaleDateString([], { weekday: 'short', day: 'numeric', month: 'short' })}, ${time}`
}

/** Every limit in full. What matters most here is when each one resets. */
function UsageDialog({ accounts, now, onClose }: { accounts: Account[]; now: number; onClose: () => void }) {
  const several = (a: Account) => accounts.filter((b) => b.harness === a.harness).length > 1
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-md" aria-describedby={undefined}>
        <DialogHeader>
          <DialogTitle>Usage</DialogTitle>
        </DialogHeader>
        <DialogBody>
          <div className="space-y-5">
            {accounts.map((a) => (
              <section key={a.key} aria-label={`${harnessNames[a.harness]} usage`} data-testid="usage-detail">
                <div className="mb-2.5 flex items-center gap-2.5">
                  <UsageIcon harness={a.harness} px={28} />
                  <p className="min-w-0 flex-1 truncate text-sm font-semibold">{harnessNames[a.harness]}</p>
                  <p className="shrink-0 truncate text-xs text-muted-foreground">{[a.usage.plan, several(a) ? a.machines.join(', ') : ''].filter(Boolean).join(' · ')}</p>
                </div>
                <ul className="space-y-3">
                  {a.usage.limits.map((l) => {
                    const p = clamp(l.usedPercent)
                    const reset = resetsIn(l.resetsAt, now)
                    return (
                      <li key={l.id}>
                        <div className="flex items-baseline justify-between gap-3">
                          <span className="min-w-0 truncate text-xs text-muted-foreground">{l.label}</span>
                          <span className="shrink-0 font-mono text-xs tabular-nums">{Math.round(p)}%</span>
                        </div>
                        <div className="my-1 h-1 overflow-hidden rounded-full bg-border">
                          <div className={cn('h-full rounded-full', bar(p))} style={{ width: `${p}%` }} />
                        </div>
                        {reset && (
                          <div className="flex items-baseline justify-between gap-3 text-[13px]">
                            <span className="font-medium">{reset.replace(/^r/, 'R')}</span>
                            <span className="shrink-0 font-mono text-xs text-muted-foreground">{when(l.resetsAt, now)}</span>
                          </div>
                        )}
                      </li>
                    )
                  })}
                </ul>
              </section>
            ))}
          </div>
        </DialogBody>
      </DialogContent>
    </Dialog>
  )
}

export function SidebarUsage({ collapsed }: { collapsed: boolean }) {
  const accounts = useAccounts()
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 60000)
    return () => clearInterval(t)
  }, [])
  const [open, setOpen] = useState(false)
  if (!accounts || accounts.length === 0) return null
  const several = (a: Account) => accounts.filter((b) => b.harness === a.harness).length > 1
  return (
    <section aria-label="Usage" className={cn('border-t border-border px-3 py-1.5', collapsed && 'md:px-1')}>
      <button type="button" aria-label="Usage" aria-haspopup="dialog" onClick={() => setOpen(true)} className="block w-full cursor-pointer rounded-md px-1 py-1 text-left transition-colors hover:bg-elevated">
      <div className={cn('hidden flex-col items-center gap-2', collapsed && 'md:flex')}>
        {accounts.map((a) => (
          <div key={a.key} className="flex flex-col items-center gap-1">
            <Wheel account={a} now={now} />
            <UsageIcon harness={a.harness} px={16} />
          </div>
        ))}
      </div>
      <div className={cn('space-y-2.5', collapsed && 'md:hidden')}>
        {accounts.map((a) => (
          <div key={a.key} data-testid="usage-card" className="flex items-center gap-2.5 px-1">
            <UsageIcon harness={a.harness} px={24} />
            <div className="min-w-0 flex-1" title={a.usage.plan}>
              {several(a) && <p className="mb-1 truncate text-[11px] font-medium">{a.machines.join(', ')}</p>}
              <ul className="space-y-1.5">
                {a.usage.limits.map((l) => {
                  const p = clamp(l.usedPercent)
                  return (
                    <li key={l.id} title={resetsIn(l.resetsAt, now) || undefined}>
                      <div className="flex items-baseline justify-between gap-2 text-[11px] leading-4">
                        <span className="min-w-0 truncate text-muted-foreground">{l.label}</span>
                        <span className="shrink-0 font-mono tabular-nums">{Math.round(p)}%</span>
                      </div>
                      <div className="h-[3px] overflow-hidden rounded-full bg-border" role="meter" aria-label={l.label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(p)}>
                        <div className={cn('h-full rounded-full transition-[width] duration-300', bar(p))} style={{ width: `${p}%` }} />
                      </div>
                    </li>
                  )
                })}
              </ul>
            </div>
          </div>
        ))}
      </div>
      </button>
      {open && <UsageDialog accounts={accounts} now={now} onClose={() => setOpen(false)} />}
    </section>
  )
}
