import { useEffect, useState } from 'react'
import { ChevronRight } from 'lucide-react'
import { HarnessGlyph } from '../components/HarnessIcon'
import { cn } from '../lib'
import type { Item } from '../outpost/sessions'
import { subagentModel } from './subagentModel'

const states = {
  running: ['Working', 'text-info'],
  waiting: ['Waiting', 'text-warning'],
  completed: ['Completed', 'text-muted-foreground'],
  failed: ['Failed', 'text-danger'],
  interrupted: ['Stopped', 'text-muted-foreground'],
  declined: ['Denied', 'text-muted-foreground'],
} as const

export function SubagentIdentity({ item, fallbackRole }: { item?: Item; fallbackRole?: string }) {
  const model = subagentModel(item)
  // Codex uses agentType to hold the model for older clients. Claude records a role there.
  const type = item?.body?.childSessionId ? '' : item?.body?.agentType || fallbackRole
  const role = type === 'general-purpose' ? 'General purpose' : typeof type === 'string' ? type : ''
  if (!model && !role) return null
  const provider = /^(claude\b|opus\b|sonnet\b|haiku\b|fable\b|anthropic[./:])/i.test(model) ? 'claude'
    : /^(gpt[- ]|o\d+\b|codex\b|openai[./:])/i.test(model) ? 'codex' : undefined
  return (
    <span className="col-start-1 row-start-2 flex min-w-0 items-center gap-1.5 text-xs leading-[18px] text-muted-foreground">
      {provider && <HarnessGlyph harness={provider} px={14} className="shrink-0" />}
      <span className="truncate">{model}{model && role && ' · '}{role}</span>
    </span>
  )
}

function Elapsed({ item }: { item: Item }) {
  const start = Date.parse(item.startedAt ?? '')
  const live = item.status === 'running' || item.status === 'waiting'
  const [now, setNow] = useState(Date.now)
  const ms = Math.max(0, (live ? now : Date.parse(item.endedAt ?? '')) - start)
  const interval = ms < 60_000 ? 100 : 1000
  useEffect(() => {
    if (!live || !Number.isFinite(start)) return
    setNow(Date.now())
    const timer = setInterval(() => setNow(Date.now()), interval)
    return () => clearInterval(timer)
  }, [live, start, interval])
  if (!Number.isFinite(ms)) return null
  const seconds = Math.floor(ms / 1000)
  const minutes = Math.floor(seconds / 60)
  const text = minutes >= 60 ? `${Math.floor(minutes / 60)}h ${minutes % 60}m`
    : minutes ? `${minutes}m ${seconds % 60}s` : `${(Math.floor(ms / 100) / 10).toFixed(1)}s`
  return <time dateTime={`PT${ms / 1000}S`} title="Elapsed time" className="col-start-2 row-start-2 justify-self-end font-mono text-[11.5px] leading-[18px] tabular-nums text-muted-foreground">{text}</time>
}

export function SubagentHeader({ item, activity, expanded }: { item: Item; activity?: string; expanded?: boolean }) {
  const [state, tone] = states[item.status] ?? [item.status, 'text-muted-foreground']
  return (
    <span className="grid w-full grid-cols-[minmax(0,1fr)_auto] items-baseline gap-x-3 gap-y-1">
      <span className="flex min-w-0 items-center gap-1">
        <span className="truncate text-sm font-semibold leading-5">{item.body?.title || 'Sub-agent'}</span>
        {expanded !== undefined && <ChevronRight className={cn('size-3 shrink-0 text-faint-foreground transition-transform', expanded && 'rotate-90')} />}
      </span>
      <span className={cn('justify-self-end text-[13px] font-medium leading-5', tone)}>{state}</span>
      <SubagentIdentity item={item} />
      <Elapsed item={item} />
      {activity && <span className="col-span-2 min-w-0 wrap-anywhere text-pretty text-xs leading-[17px] text-muted-foreground">{activity}</span>}
    </span>
  )
}
