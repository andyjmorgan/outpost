import { useEffect, useState } from 'react'
import { HarnessGlyph, type Harness } from '../components/HarnessIcon'
import type { Item } from '../outpost/sessions'
import { subagentModel } from './subagentModel'

export function SubagentIdentity({ item, fallbackRole, harness }: { item?: Item; fallbackRole?: string; harness?: Harness }) {
  const model = subagentModel(item)
  // Codex uses agentType to hold the model for older clients. Claude records a role there.
  const type = item?.body?.childSessionId ? item.body.role : item?.body?.agentType || fallbackRole
  const role = type === 'general-purpose' ? 'General purpose' : typeof type === 'string' ? type : ''

  const provider =
    harness ??
    (/^(claude\b|opus\b|sonnet\b|haiku\b|fable\b|anthropic[./:])/i.test(model)
      ? 'claude'
      : /^(gpt[- ]|o\d+\b|codex\b|openai[./:])/i.test(model)
        ? 'codex'
        : undefined)
  if (!provider && !model && !role) return null
  return (
    <span className="col-start-1 row-start-2 flex min-w-0 items-center gap-1.5 text-xs leading-[18px] text-muted-foreground">
      {provider && <HarnessGlyph harness={provider} px={14} className="shrink-0" />}
      <span className="truncate">
        {model}
        {model && role && ' · '}
        {role}
      </span>
    </span>
  )
}

export function Elapsed({ item }: { item: Item }) {
  const start = Date.parse(item.startedAt ?? '')
  const live = (item.status === 'running' || item.status === 'waiting') && item.body?.activity !== 'idle'
  const [now, setNow] = useState(Date.now)
  const ms = Math.max(0, (live ? now : Date.parse(item.endedAt ?? item.body?.idleAt ?? '')) - start)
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
  const text =
    minutes >= 60
      ? `${Math.floor(minutes / 60)}h ${minutes % 60}m`
      : minutes
        ? `${minutes}m ${seconds % 60}s`
        : `${(Math.floor(ms / 100) / 10).toFixed(1)}s`
  return (
    <time
      dateTime={`PT${ms / 1000}S`}
      title="Elapsed time"
      className="justify-self-end font-mono text-[11.5px] leading-[18px] tabular-nums text-muted-foreground"
    >
      {text}
    </time>
  )
}
