import { useEffect, useState } from 'react'
import { cn } from '../lib'
import { resetsIn } from '../session/Limits'
import { useAccounts, type Account } from '../session/usage'
import { HarnessIcon } from './HarnessIcon'

// Your limits, where they are always in view: a meter per limit in the open sidebar, and one
// wheel per account, showing its tightest limit, when the sidebar is a rail.

const NAME = { claude: 'Claude Code', codex: 'Codex' }
const clamp = (p: number) => Math.max(0, Math.min(100, p))
const bar = (p: number) => (p >= 90 ? 'bg-danger' : p >= 75 ? 'bg-warning' : 'bg-accent')
const ink = (p: number) => (p >= 90 ? 'text-danger' : p >= 75 ? 'text-warning' : 'text-accent')

// One ring per limit, the first outermost, so a session limit and a weekly one read together.
const RINGS = [13, 9.5, 6]

function Wheel({ account, now }: { account: Account; now: number }) {
  const limits = account.usage.limits.slice(0, RINGS.length)
  const worst = clamp(Math.max(...account.usage.limits.map((l) => l.usedPercent)))
  const said = account.usage.limits.map((l) => `${l.label} ${Math.round(clamp(l.usedPercent))}%${resetsIn(l.resetsAt, now) ? ', ' + resetsIn(l.resetsAt, now) : ''}`).join('\n')
  return (
    <span data-testid="usage-wheel" role="meter" aria-label={`${NAME[account.harness]} usage`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(worst)} title={`${NAME[account.harness]}\n${said}`} className="relative grid size-9 place-items-center">
      <svg viewBox="0 0 32 32" className="absolute inset-0 -rotate-90">
        {limits.map((l, i) => {
          const c = 2 * Math.PI * RINGS[i]
          const p = clamp(l.usedPercent)
          return (
            <g key={l.id} data-ring={l.id}>
              <circle cx="16" cy="16" r={RINGS[i]} fill="none" strokeWidth="2.25" className="stroke-border" />
              <circle cx="16" cy="16" r={RINGS[i]} fill="none" strokeWidth="2.25" strokeLinecap="round" stroke="currentColor" strokeDasharray={`${(p / 100) * c} ${c}`} className={ink(p)} />
            </g>
          )
        })}
      </svg>
    </span>
  )
}

export function SidebarUsage({ collapsed }: { collapsed: boolean }) {
  const accounts = useAccounts()
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 60000)
    return () => clearInterval(t)
  }, [])
  if (!accounts || accounts.length === 0) return null
  const several = (a: Account) => accounts.filter((b) => b.harness === a.harness).length > 1
  return (
    <section aria-label="Usage" className={cn('border-t border-border px-4 py-2.5', collapsed && 'md:px-2')}>
      <div className={cn('hidden flex-col items-center gap-2', collapsed && 'md:flex')}>
        {accounts.map((a) => (
          <div key={a.key} className="flex flex-col items-center gap-1">
            <Wheel account={a} now={now} />
            <HarnessIcon harness={a.harness} size="sm" className="!size-4 !bg-transparent" />
          </div>
        ))}
      </div>
      <div className={cn('space-y-2.5', collapsed && 'md:hidden')}>
        {accounts.map((a) => (
          <div key={a.key} data-testid="usage-card" className="flex gap-2.5 px-1">
            <HarnessIcon harness={a.harness} size="sm" className="mt-0.5" />
            <ul className="min-w-0 flex-1 space-y-1.5" title={[a.usage.plan, several(a) ? a.machines.join(', ') : ''].filter(Boolean).join(' · ') || undefined}>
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
        ))}
      </div>
    </section>
  )
}
