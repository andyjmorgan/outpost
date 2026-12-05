import { useEffect, useRef, useState, type Ref } from 'react'
import { Gauge } from 'lucide-react'
import { cn } from '../lib'
import { quotaGroups, type Limit } from '../outpost/catalog'
import { resetsIn } from '../session/Limits'
import { useAccounts, type Account } from '../session/usage'
import { Button } from '../ui/components/button'
import { Dialog, DialogBody, DialogContent, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { HarnessGlyph, harnessNames } from './HarnessIcon'
import { SidebarDisclosure, useSidebarCollapsed } from './SidebarDisclosure'

const clamp = (p: number) => Math.max(0, Math.min(100, p))
const bar = (p: number) => (p >= 90 ? 'bg-danger' : p >= 75 ? 'bg-warning' : 'bg-accent')
const ink = (p: number) => (p >= 90 ? 'text-danger' : p >= 75 ? 'text-warning' : 'text-accent')
const RINGS = [13.5, 8.5, 3.5]

function accountLabel(a: Account) {
  return [harnessNames[a.harness], ...a.machines].join(' · ')
}

function summaryLimits(a: Account) {
  if (a.harness !== 'antigravity') return a.usage.limits
  return quotaGroups(a.usage.limits).map(({ name, tightest }) => ({
    ...tightest, label: name || tightest.label,
  }))
}

function Wheel({ account, collapsed }: { account: Account; collapsed: boolean }) {
  const limits = summaryLimits(account)
  const worst = Math.max(...limits.map((l) => clamp(l.usedPercent)))
  // Google's bucket IDs identify the pools even when the CLI omits one or changes their order.
  const rings = account.harness === 'antigravity'
    ? [limits.find(l => l.id.startsWith('gemini-')), limits.find(l => l.id.startsWith('3p-')), limits.find(l => !/^(gemini|3p)-/.test(l.id))]
    : limits.slice(0, RINGS.length)
  return (
    <span data-testid="usage-wheel" role="meter" aria-label={`${accountLabel(account)} usage`}
      aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(worst)}
      aria-valuetext={limits.map(l => `${l.label} ${Math.round(clamp(l.usedPercent))}%`).join(', ')}
      className={cn('relative block shrink-0', collapsed ? 'size-6' : 'size-[26px]')}>
      <svg viewBox="0 0 32 32" className="absolute inset-0 -rotate-90" aria-hidden>
        {rings.map((l, i) => {
          if (!l) return null
          const c = 2 * Math.PI * RINGS[i]
          const p = clamp(l.usedPercent)
          return <g key={l.id} data-ring={l.id}>
            <circle cx="16" cy="16" r={RINGS[i]} fill="none" strokeWidth="3.25" className="stroke-border" />
            {p > 0 && <circle cx="16" cy="16" r={RINGS[i]} fill="none" strokeWidth="3.25" strokeLinecap="round" stroke="currentColor" strokeDasharray={`${(p / 100) * c} ${c}`} className={ink(p)} />}
          </g>
        })}
      </svg>
    </span>
  )
}

function when(resetsAt: string, now: number): string {
  const at = new Date(resetsAt)
  const time = at.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
  return at.toDateString() === new Date(now).toDateString() ? time : `${at.toLocaleDateString([], { weekday: 'short', day: 'numeric', month: 'short' })}, ${time}`
}

function LimitBar({ limit, now, details = false }: { limit: Limit; now: number; details?: boolean }) {
  const p = clamp(limit.usedPercent)
  const reset = resetsIn(limit.resetsAt, now)
  return <li title={reset || undefined}>
    <div className={cn('flex items-baseline justify-between gap-2', details ? 'text-xs' : 'text-[11px] leading-4')}>
      <span className="min-w-0 truncate text-muted-foreground">{limit.label}</span>
      <span className="shrink-0 font-mono tabular-nums">{Math.round(p)}%</span>
    </div>
    <div role="meter" aria-label={limit.label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(p)}
      className={cn('overflow-hidden rounded-full bg-border', details ? 'my-1 h-1' : 'h-[3px]')}>
      <div className={cn('h-full rounded-full', bar(p))} style={{ width: `${p}%` }} />
    </div>
    {details && reset && limit.resetsAt && <div className="flex items-baseline justify-between gap-3 text-[13px]">
      <span className="font-medium">{reset.replace(/^r/, 'R')}</span>
      <span className="font-mono text-xs text-muted-foreground">{when(limit.resetsAt, now)}</span>
    </div>}
  </li>
}

function UsageDetails({ a, now, ref }: { a: Account; now: number; ref?: Ref<HTMLElement> }) {
  return <section ref={ref} tabIndex={-1} aria-label={accountLabel(a)} data-testid="usage-detail" className="scroll-mt-4 space-y-3">
    <div className="flex items-center gap-2.5">
      <HarnessGlyph harness={a.harness} px={28} />
      <div className="min-w-0">
        <h3 className="text-sm font-semibold">{harnessNames[a.harness]}</h3>
        <p className="break-words text-xs text-muted-foreground">{[a.usage.plan, ...a.machines].filter(Boolean).join(' · ')}</p>
      </div>
    </div>
    {quotaGroups(a.usage.limits).map(({ name, windows }) => <div key={name}>
      {name && <h4 className="mb-1.5 text-xs font-medium">{name}</h4>}
      <ul className="space-y-3">{windows.map(l => <LimitBar key={l.id} limit={l} now={now} details />)}</ul>
    </div>)}
  </section>
}

export function SidebarUsage({ collapsed }: { collapsed: boolean }) {
  const accounts = useAccounts()
  const [folded, toggle] = useSidebarCollapsed('outpost-sidebar-usage-collapsed')
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 60000)
    return () => clearInterval(timer)
  }, [])
  const [selected, setSelected] = useState<string | null>(null)
  const trigger = useRef<HTMLButtonElement | null>(null)
  const selectedDetail = useRef<HTMLElement>(null)
  function show(button: HTMLButtonElement, key: string) {
    trigger.current = button
    setSelected(key)
  }
  if (!accounts?.length) return null
  const wheels = collapsed || accounts.length > 2
  const overflow = !collapsed && accounts.length > 4
  const visible = overflow ? accounts.slice(0, 3) : accounts
  return <section aria-label="Usage" className={cn('relative shrink-0 border-t border-border px-3 py-1', collapsed && 'max-h-[35%] overflow-y-auto px-1')}>
    {!collapsed && <div className="flex items-center">
      <h2 className="min-w-0 flex-1">
        <button type="button" aria-haspopup="dialog" onClick={e => show(e.currentTarget, 'all')}
          className="sidebar-heading block min-h-6 w-full cursor-pointer rounded-md px-3 py-1 text-left hover:bg-elevated hover:text-foreground focus-visible:outline-accent">
          Usage
        </button>
      </h2>
      <SidebarDisclosure title="Usage" folded={folded} toggle={toggle} />
    </div>}
    {collapsed && folded && (
      <Button variant="ghost" size="icon" className="h-11 w-full text-muted-foreground" aria-label="Usage" title="Usage"
        aria-haspopup="dialog" onClick={e => show(e.currentTarget, 'all')}>
        <Gauge aria-hidden="true" />
      </Button>
    )}
    <div hidden={folded} className={cn('flex', wheels ? 'items-center justify-center gap-2' : 'flex-col gap-1', collapsed && 'flex-col')}>
      {visible.map(a => {
        const label = accountLabel(a)
        return <button key={a.key} type="button" aria-label={`${label} usage`} title={label} aria-haspopup="dialog"
          onClick={e => show(e.currentTarget, a.key)} data-testid={wheels ? 'usage-pair' : 'usage-card'}
          className={cn('group flex min-h-11 min-w-11 cursor-pointer items-center rounded-md hover:bg-elevated focus-visible:outline-accent',
            wheels ? 'justify-center gap-1' : 'w-full gap-2.5 px-2 py-1 text-left', collapsed && 'flex-col-reverse')}>
          <HarnessGlyph harness={a.harness} px={wheels ? collapsed ? 16 : 18 : 24} />
          {wheels ? <>
            <Wheel account={a} collapsed={collapsed} />
            {!collapsed && <span aria-hidden className="pointer-events-none absolute inset-x-1 bottom-full z-10 hidden w-fit max-w-full justify-self-center rounded-md border border-border bg-card px-2 py-1 text-xs group-focus-visible:block">{label}</span>}
          </> : <div className="min-w-0 flex-1">
            {accounts.some(b => b.key !== a.key && b.harness === a.harness) && <p className="mb-1 truncate text-[11px] font-medium">{a.machines.join(', ')}</p>}
            <ul className="space-y-1.5">{summaryLimits(a).map(l => <LimitBar key={l.id} limit={l} now={now} />)}</ul>
          </div>}
        </button>
      })}
      {overflow && <button type="button" aria-label={`Show all ${accounts.length} subscriptions`} aria-haspopup="dialog"
        className="size-11 cursor-pointer rounded-md text-xs font-medium tabular-nums text-muted-foreground hover:bg-elevated"
        onClick={e => show(e.currentTarget, 'all')}>+{accounts.length - visible.length}</button>}
    </div>
    {selected !== null && <Dialog open onOpenChange={open => !open && setSelected(null)}>
      <DialogContent className="max-w-md" aria-describedby={undefined}
        onOpenAutoFocus={e => {
          if (!selectedDetail.current) return
          e.preventDefault()
          selectedDetail.current.focus({ preventScroll: true })
          selectedDetail.current.scrollIntoView({ block: 'start' })
        }}
        onCloseAutoFocus={e => { e.preventDefault(); trigger.current?.focus() }}>
        <DialogHeader><DialogTitle>Usage</DialogTitle></DialogHeader>
        <DialogBody>{accounts.map(a => <UsageDetails key={a.key} a={a} now={now} ref={a.key === selected ? selectedDetail : undefined} />)}</DialogBody>
      </DialogContent>
    </Dialog>}
  </section>
}
