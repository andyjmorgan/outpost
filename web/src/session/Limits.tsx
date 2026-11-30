// The account's usage limits for one agent on one machine: a thin meter per limit.

import { useEffect, useState } from 'react'
import { readUsage, type Limit, type Usage } from '../outpost/catalog'
import { HarnessIcon } from '../components/HarnessIcon'
import type { Harness } from '../outpost/sessions'
import { cn } from '../lib'

const REFRESH_MS = 5 * 60 * 1000

/** "resets in 2h 14m", "resets in 5d 13h", or nothing once the time has passed. */
export function resetsIn(resetsAt: string | undefined, now: number): string {
  const at = resetsAt ? Date.parse(resetsAt) : NaN
  if (!Number.isFinite(at) || at <= now) return ''
  const mins = Math.max(1, Math.round((at - now) / 60000))
  if (mins < 60) return `resets in ${mins}m`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `resets in ${hours}h${mins % 60 ? ` ${mins % 60}m` : ''}`
  const days = Math.floor(hours / 24)
  return `resets in ${days}d${hours % 24 ? ` ${hours % 24}h` : ''}`
}

const tone = (p: number) => (p >= 90 ? 'bg-danger' : p >= 75 ? 'bg-warning' : 'bg-accent')

/** The meters themselves, from limits already in hand. */
export function LimitMeters({ limits, className }: { limits: Limit[]; className?: string }) {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 60000)
    return () => clearInterval(t)
  }, [])
  if (limits.length === 0) return null
  return (
    <ul className={cn('space-y-2.5', className)} data-testid="usage-limits">
      {limits.map((l) => {
        const percent = Math.max(0, Math.min(100, l.usedPercent))
        const reset = resetsIn(l.resetsAt, now)
        return (
          <li key={l.id} className="space-y-1">
            <div className="flex items-baseline justify-between gap-3 text-xs">
              <span className="min-w-0 truncate font-medium">{l.label}</span>
              <span className="shrink-0 text-muted-foreground">
                {reset && <span className="mr-2">{reset}</span>}
                <span className="font-mono tabular-nums text-foreground">{Math.round(percent)}%</span>
              </span>
            </div>
            <div className="h-1 overflow-hidden rounded-full bg-border" role="meter" aria-label={l.label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(percent)}>
              <div className={cn('h-full rounded-full transition-[width] duration-300', tone(percent))} style={{ width: `${percent}%` }} />
            </div>
          </li>
        )
      })}
    </ul>
  )
}

/** Reads the limits from the machine and keeps them current. Renders nothing without any. */
export function UsageLimits({ hostId, harness, className }: { hostId: string; harness: Harness; className?: string }) {
  const [limits, setLimits] = useState<Limit[]>([])
  useEffect(() => {
    let live = true
    setLimits([])
    const load = () =>
      readUsage(hostId, harness).then(
        (u) => live && setLimits(u.limits),
        () => {}, // keep what is shown
      )
    void load()
    const t = setInterval(load, REFRESH_MS)
    return () => {
      live = false
      clearInterval(t)
    }
  }, [hostId, harness])
  return <LimitMeters limits={limits} className={className} />
}

const NAME: Record<Harness, string> = { claude: 'Claude Code', codex: 'Codex' }

/** One agent's limits as a card: whose they are, the plan, and the meters. Nothing without any. */
export function UsageCard({ hostId, harness }: { hostId: string; harness: Harness }) {
  const [usage, setUsage] = useState<Usage | null>(null)
  useEffect(() => {
    let live = true
    setUsage(null)
    const load = () =>
      readUsage(hostId, harness).then(
        (u) => live && setUsage(u),
        () => {},
      )
    void load()
    const t = setInterval(load, REFRESH_MS)
    return () => {
      live = false
      clearInterval(t)
    }
  }, [hostId, harness])
  if (!usage || usage.limits.length === 0) return null
  return (
    <section aria-label={`${NAME[harness]} usage`} data-testid="usage-card" className="min-w-0 rounded-xl border border-border bg-card px-3 py-2.5">
      <div className="mb-2 flex items-center gap-2">
        <HarnessIcon harness={harness} size="xs" />
        <span className="min-w-0 flex-1 truncate text-xs font-semibold">{NAME[harness]}</span>
        {usage.plan && <span className="shrink-0 text-[11px] text-muted-foreground">{usage.plan}</span>}
      </div>
      <LimitMeters limits={usage.limits} className="space-y-2" />
    </section>
  )
}
