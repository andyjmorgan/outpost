import { useState } from 'react'
import { ChevronRight } from 'lucide-react'
import { cn } from '../lib'

/** JSON laid out as a tree: one key per line, objects and arrays fold. */
export function JsonTree({ value, className }: { value: unknown; className?: string }) {
  return (
    <div className={cn('overflow-x-auto rounded-md bg-code p-2 font-mono text-[11px] leading-[18px] text-code-foreground', className)}>
      <Node value={value} depth={0} />
    </div>
  )
}

function Leaf({ value }: { value: unknown }) {
  if (typeof value === 'string') return <span className="text-success">"{value}"</span>
  if (typeof value === 'number') return <span className="text-info">{value}</span>
  if (typeof value === 'boolean') return <span className="text-plum">{String(value)}</span>
  return <span className="text-faint-foreground">null</span>
}

function Node({ name, value, depth, last = true }: { name?: string; value: unknown; depth: number; last?: boolean }) {
  const branch = value !== null && typeof value === 'object'
  const [open, setOpen] = useState(depth < 2)
  const key = name !== undefined && (
    <>
      <span className="text-foreground">{name}</span>
      <span className="text-faint-foreground">:&nbsp;</span>
    </>
  )
  const comma = !last && <span className="text-faint-foreground">,</span>
  if (!branch) {
    return (
      <div className="whitespace-nowrap pl-4">
        {key}
        <Leaf value={value} />
        {comma}
      </div>
    )
  }
  const arr = Array.isArray(value)
  const entries: [string | undefined, unknown][] = arr ? value.map((v) => [undefined, v]) : Object.entries(value as object)
  const [l, r] = arr ? ['[', ']'] : ['{', '}']
  if (entries.length === 0) {
    return (
      <div className="whitespace-nowrap pl-4">
        {key}
        <span className="text-faint-foreground">{l + r}</span>
        {comma}
      </div>
    )
  }
  return (
    <div>
      <button type="button" aria-expanded={open} onClick={() => setOpen((o) => !o)} className="flex cursor-pointer items-center whitespace-nowrap text-left">
        <ChevronRight className={cn('size-4 shrink-0 p-0.5 text-faint-foreground transition-transform', open && 'rotate-90')} />
        {key}
        <span className="text-faint-foreground">{l}</span>
        {!open && (
          <>
            <span className="px-1 text-faint-foreground">{arr ? `${entries.length} items` : `${entries.length} keys`}</span>
            <span className="text-faint-foreground">{r}</span>
            {comma}
          </>
        )}
      </button>
      {open && (
        <>
          <div className="ml-[7px] border-l border-border pl-2">
            {entries.map(([k, v], i) => (
              <Node key={k ?? i} name={k} value={v} depth={depth + 1} last={i === entries.length - 1} />
            ))}
          </div>
          <div className="pl-4 text-faint-foreground">
            {r}
            {comma}
          </div>
        </>
      )}
    </div>
  )
}
