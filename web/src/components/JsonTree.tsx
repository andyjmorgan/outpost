import { useMemo, useState } from 'react'
import { Check, ChevronRight, Copy } from 'lucide-react'
import { toast } from 'sonner'
import { cn, useCopy } from '../lib'
import { Button } from '../ui/components/button'

const pageSize = 100
const maxParseBytes = 2 * 1024 * 1024
const compactNodeLimit = 40

/**
 * Returns a parsed JSON object or array, whether it arrived already structured or as JSON text.
 * Scalar JSON ("42", "true", "null", "\"ok\"") returns null so plain tool outputs stay text.
 */
export function parseJson(value: unknown): Record<string, unknown> | unknown[] | null {
  if (value !== null && typeof value === 'object') {
    return Array.isArray(value) ? value : (value as Record<string, unknown>)
  }
  if (typeof value !== 'string' || value.length > maxParseBytes) return null
  const trimmed = value.trim()
  if (trimmed.length < 2) return null
  const first = trimmed[0]
  if (first !== '{' && first !== '[') return null
  try {
    const parsed: unknown = JSON.parse(trimmed)
    return parsed !== null && typeof parsed === 'object' ? (parsed as Record<string, unknown> | unknown[]) : null
  } catch {
    return null
  }
}

function countNodes(value: unknown, limit: number): number {
  if (value === null || typeof value !== 'object') return 1
  let total = 1
  const items = Array.isArray(value) ? value : Object.values(value)
  for (let i = 0; i < items.length; i++) {
    total += countNodes(items[i], limit - total)
    if (total > limit) return total
  }
  return total
}

/** JSON laid out as a tree: one key per line, objects and arrays fold. */
export function JsonTree({ value, className }: { value: unknown; className?: string }) {
  const compact = useMemo(() => countNodes(value, compactNodeLimit) <= compactNodeLimit, [value])
  return (
    <div className={cn('overflow-x-auto rounded-md bg-code p-2 font-mono text-[11.5px] leading-[18px] text-code-foreground', className)}>
      <Node value={value} depth={0} compact={compact} />
    </div>
  )
}

/** Readonly JSON viewer for tool inputs and responses, with folding, syntax highlighting, copy and raw text toggle. */
export function JsonBlock({ value, error = false, className }: { value: unknown; error?: boolean; className?: string }) {
  const [raw, setRaw] = useState(false)
  const compact = useMemo(() => countNodes(value, compactNodeLimit) <= compactNodeLimit, [value])
  const formatted = useMemo(() => JSON.stringify(value, null, 2) ?? '', [value])
  const { copied, copy } = useCopy(1500, () => toast.error('Could not copy the JSON. Switch to Raw to select it.'))

  return (
    <div
      data-json-viewer=""
      data-view={raw ? 'raw' : 'tree'}
      className={cn(
        'group relative rounded-md bg-code font-mono text-[11.5px] leading-[18px] text-code-foreground',
        error && 'border border-danger/20',
        className,
      )}
    >
      <div className={cn('list-row-action absolute right-1.5 top-1 z-10 flex items-center gap-0.5 rounded-md bg-code', copied && 'opacity-100!')}>
        <Button
          variant="ghost"
          size="sm"
          aria-pressed={raw}
          aria-label={raw ? 'Show formatted JSON tree' : 'Show raw JSON'}
          onClick={() => setRaw((r) => !r)}
          className="font-sans"
        >
          {raw ? 'Tree' : 'Raw'}
        </Button>
        <Button
          variant="ghost"
          size="iconSm"
          aria-label={copied ? 'Copied JSON' : 'Copy JSON'}
          title={copied ? 'Copied' : 'Copy JSON'}
          onClick={() => void copy(formatted)}
        >
          {copied ? <Check aria-hidden="true" className="text-success" /> : <Copy aria-hidden="true" />}
        </Button>
      </div>
      {raw ? (
        <pre className={cn('max-h-80 overflow-auto whitespace-pre-wrap break-words px-2.5 py-2 text-[11.5px] leading-[1.5]', error && 'text-danger')}>
          {formatted}
        </pre>
      ) : (
        <div className="max-h-80 overflow-auto px-2 py-2">
          <Node value={value} depth={0} compact={compact} />
        </div>
      )}
    </div>
  )
}

function Leaf({ value }: { value: unknown }) {
  if (typeof value === 'string') return <span className="text-success">{JSON.stringify(value)}</span>
  if (typeof value === 'number') return <span className="text-info">{value}</span>
  if (typeof value === 'boolean') return <span className="text-plum">{String(value)}</span>
  return <span className="text-faint-foreground">null</span>
}

function Node({
  name,
  value,
  depth,
  compact,
  parentArray = false,
  last = true,
}: {
  name?: string
  value: unknown
  depth: number
  compact: boolean
  parentArray?: boolean
  last?: boolean
}) {
  const branch = value !== null && typeof value === 'object'
  const arr = branch && Array.isArray(value)
  const object = branch && !arr ? (value as Record<string, unknown>) : null
  const keys = object ? Object.keys(object) : []
  const count = arr ? (value as unknown[]).length : keys.length
  const initialOpen = compact ? depth < 4 : depth === 0 || (depth === 1 && !parentArray && count <= 50)
  const [open, setOpen] = useState(initialOpen)
  const [limit, setLimit] = useState(pageSize)
  const key = name !== undefined && (
    <>
      <span className="font-medium text-foreground">{name}</span>
      <span className="text-faint-foreground">:&nbsp;</span>
    </>
  )
  const comma = !last && <span className="text-faint-foreground">,</span>
  if (!branch) {
    return (
      <div className="whitespace-pre-wrap pl-4 [overflow-wrap:anywhere]">
        {key}
        <Leaf value={value} />
        {comma}
      </div>
    )
  }
  const [l, r] = arr ? ['[', ']'] : ['{', '}']
  if (count === 0) {
    return (
      <div className="whitespace-nowrap pl-4">
        {key}
        <span className="text-faint-foreground">{l + r}</span>
        {comma}
      </div>
    )
  }
  const summary = arr ? (count === 1 ? '1 item' : `${count} items`) : count === 1 ? '1 key' : `${count} keys`
  return (
    <div>
      <button type="button" aria-expanded={open} onClick={() => setOpen((o) => !o)} className="flex cursor-pointer items-center whitespace-nowrap rounded-md pr-1 text-left hover:bg-elevated">
        <ChevronRight className={cn('size-4 shrink-0 p-0.5 text-muted-foreground transition-transform', open && 'rotate-90')} />
        {key}
        <span className="text-faint-foreground">{l}</span>
        {!open && (
          <>
            <span className="px-1 text-faint-foreground">{summary}</span>
            <span className="text-faint-foreground">{r}</span>
            {comma}
          </>
        )}
      </button>
      {open && (
        <>
          <div className="ml-[7px] border-l border-border pl-2">
            {Array.from({ length: Math.min(count, limit) }, (_, i) => (
              <Node
                key={arr ? i : keys[i]}
                name={arr ? undefined : keys[i]}
                value={arr ? (value as unknown[])[i] : object![keys[i]]}
                depth={depth + 1}
                compact={compact}
                parentArray={arr}
                last={i === count - 1}
              />
            ))}
            {count > limit && (
              <button type="button" className="ml-4 cursor-pointer text-accent-strong hover:underline" onClick={() => setLimit(limit + pageSize)}>
                Show {Math.min(count - limit, pageSize)} more
              </button>
            )}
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
