import { useEffect, useRef, useState } from 'react'
import { Gauge, TriangleAlert } from 'lucide-react'
import { cn } from '../lib'
import { quotaGroups, type Limit } from '../outpost/catalog'
import { resetsIn } from '../session/Limits'
import { useAccounts, type Account } from '../session/usage'
import { Dialog, DialogBody, DialogContent, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { HarnessGlyph, harnessName } from './HarnessIcon'
import { SidebarControl, sidebarControl, sidebarIcon } from './SidebarControl'

const clamp = (p: number) => Math.max(0, Math.min(100, p))
const bar = (p: number) => (p >= 90 ? 'bg-danger' : p >= 75 ? 'bg-warning' : 'bg-accent')
function accountLabel(a: Account) {
  return [harnessName(a.harness), ...a.machines].join(' · ')
}

function when(resetsAt: string, now: number): string {
  const at = new Date(resetsAt)
  const time = at.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
  return at.toDateString() === new Date(now).toDateString() ? time : `${at.toLocaleDateString([], { weekday: 'short', day: 'numeric', month: 'short' })}, ${time}`
}

function LimitBar({ limit, now }: { limit: Limit; now: number }) {
  const p = clamp(limit.usedPercent)
  const reset = resetsIn(limit.resetsAt, now)
  return <li title={reset || undefined}>
    <div className="flex items-baseline justify-between gap-2 text-xs">
      <span className="min-w-0 truncate text-muted-foreground">{limit.label}</span>
      <span className="shrink-0 font-mono tabular-nums">{Math.round(p)}%</span>
    </div>
    <div role="meter" aria-label={limit.label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(p)}
      className="my-1 h-1 overflow-hidden rounded-full bg-border">
      <div className={cn('h-full rounded-full', bar(p))} style={{ width: `${p}%` }} />
    </div>
    {reset && limit.resetsAt && <div className="flex items-baseline justify-between gap-3 text-[13px]">
      <span className="font-medium">{reset.replace(/^r/, 'R')}</span>
      <span className="font-mono text-xs text-muted-foreground">{when(limit.resetsAt, now)}</span>
    </div>}
  </li>
}

function UsageDetails({ a, now }: { a: Account; now: number }) {
  return <section aria-label={accountLabel(a)} data-testid="usage-detail" className="scroll-mt-4 space-y-3">
    <div className="flex items-center gap-2.5">
      <HarnessGlyph harness={a.harness} px={28} />
      <div className="min-w-0">
        <h3 className="text-sm font-semibold">{harnessName(a.harness)}</h3>
        {a.usage.plan && <p className="break-words text-xs text-muted-foreground">{a.usage.plan}</p>}
      </div>
    </div>
    {quotaGroups(a.usage.limits).map(({ name, windows }) => <div key={name}>
      {name && <h4 className="mb-1.5 text-xs font-medium">{name}</h4>}
      <ul className="space-y-3">{windows.map(l => <LimitBar key={l.id} limit={l} now={now} />)}</ul>
    </div>)}
  </section>
}

export function SidebarUsage({ rail = false }: { rail?: boolean }) {
  const accounts = useAccounts()
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 60000)
    return () => clearInterval(timer)
  }, [])
  const [open, setOpen] = useState(false)
  const trigger = useRef<HTMLButtonElement>(null)
  const worst = Math.max(0, ...(accounts ?? []).flatMap(a => a.usage.limits.map(l => clamp(l.usedPercent))))
  const warning = worst >= 90 ? 'Limit nearly exhausted' : worst >= 75 ? 'Approaching a limit' : undefined
  return <>
    <SidebarControl label={warning ? `Usage: ${warning}` : 'Usage'} rail={rail}>
      <button ref={trigger} type="button" aria-label="Usage" aria-description={warning}
        aria-haspopup="dialog" onClick={() => setOpen(true)} className={sidebarControl}>
        <span className={sidebarIcon}>
          <Gauge aria-hidden="true" className="size-4" />
          {warning && <TriangleAlert aria-hidden="true" data-testid="usage-warning"
            className={cn('absolute -right-0.5 -top-0.5 size-3 bg-sidebar', worst >= 90 ? 'text-danger' : 'text-warning')} />}
        </span>
      </button>
    </SidebarControl>
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent className="max-w-md" aria-describedby={undefined}
        onCloseAutoFocus={e => { e.preventDefault(); trigger.current?.focus() }}>
        <DialogHeader><DialogTitle>Usage</DialogTitle></DialogHeader>
        <DialogBody>
          {accounts?.length ? accounts.map(a => <UsageDetails key={a.key} a={a} now={now} />)
            : <p className="text-xs text-muted-foreground">{accounts === null ? 'Loading usage…' : 'No usage available.'}</p>}
        </DialogBody>
      </DialogContent>
    </Dialog>
  </>
}
