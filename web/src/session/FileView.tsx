import { useMemo, useState } from 'react'
import { cn } from '../lib'
import { Button } from '../ui/components/button'
import { Prose } from './controls'

// A file read from the machine, shown as what it is: Markdown as a page, JSON as a tree that
// folds, anything else as text. The source is one tap away for the two that are rendered.

type Json = null | boolean | number | string | Json[] | { [key: string]: Json }

function Scalar({ value }: { value: Json }) {
  if (value === null) return <span className="text-faint-foreground">null</span>
  if (typeof value === 'string') return <span className="break-words text-success-strong">"{value}"</span>
  if (typeof value === 'number') return <span className="text-info-strong">{String(value)}</span>
  return <span className="text-plum">{String(value)}</span>
}

function Node({ name, value, depth }: { name?: string; value: Json; depth: number }) {
  const label = name !== undefined && <span className="text-foreground">{name}: </span>
  if (value === null || typeof value !== 'object')
    return (
      <div className="pl-4">
        {label}
        <Scalar value={value} />
      </div>
    )
  const entries: [string | undefined, Json][] = Array.isArray(value) ? value.map((v) => [undefined, v]) : Object.entries(value)
  const [open, close] = Array.isArray(value) ? ['[', ']'] : ['{', '}']
  if (entries.length === 0)
    return (
      <div className="pl-4">
        {label}
        <span className="text-muted-foreground">
          {open}
          {close}
        </span>
      </div>
    )
  return (
    // The top two levels start open; anything deeper, or very long, waits to be asked for.
    <details open={depth < 2 && entries.length <= 200} className="group/n pl-4">
      <summary className="-ml-4 cursor-pointer list-none marker:hidden [&::-webkit-details-marker]:hidden">
        <span className="inline-block w-4 text-center text-faint-foreground group-open/n:rotate-90">›</span>
        {label}
        <span className="text-muted-foreground">
          {open}
          <span className="group-open/n:hidden">
            {' '}
            {entries.length} {Array.isArray(value) ? (entries.length === 1 ? 'item' : 'items') : entries.length === 1 ? 'key' : 'keys'} {close}
          </span>
        </span>
      </summary>
      {entries.map(([key, v], i) => (
        <Node key={key ?? i} name={key} value={v} depth={depth + 1} />
      ))}
      <div className="text-muted-foreground">{close}</div>
    </details>
  )
}

const kindOf = (path: string) => (/\.(md|markdown|mdx)$/i.test(path) ? 'markdown' : /\.(jsonl?|ndjson|webmanifest)$/i.test(path) || /\.(prettierrc|eslintrc|babelrc)$/i.test(path) ? 'json' : 'text')

export function FileView({ path, text, className }: { path: string; text: string; className?: string }) {
  const kind = kindOf(path)
  const [source, setSource] = useState(false)
  // JSON that does not parse is shown as the text it is. A file of one JSON value per line is a list.
  const parsed = useMemo<{ value: Json } | null>(() => {
    if (kind !== 'json') return null
    try {
      return { value: JSON.parse(text) as Json }
    } catch {
      try {
        const lines = text.split('\n').filter((l) => l.trim())
        return lines.length > 1 ? { value: lines.map((l) => JSON.parse(l) as Json) } : null
      } catch {
        return null
      }
    }
  }, [kind, text])
  const rendered = !source && (kind === 'markdown' || (kind === 'json' && parsed !== null))
  return (
    <div className={cn('relative flex min-h-0 flex-1 flex-col', className)}>
      {(kind === 'markdown' || parsed !== null) && (
        <Button
          size="sm"
          aria-pressed={source}
          onClick={() => setSource((s) => !s)}
          // Opaque, because the file scrolls beneath it.
          className="absolute right-3 top-2 z-10 bg-card"
        >
          {source ? 'Rendered' : 'Source'}
        </Button>
      )}
      {rendered && kind === 'markdown' && (
        <div data-testid="file-preview" data-view="markdown" className="min-h-0 flex-1 overflow-auto p-4 sm:px-6">
          <Prose text={text} className="max-w-3xl" />
        </div>
      )}
      {rendered && kind === 'json' && parsed && (
        <div data-testid="file-preview" data-view="json" className="min-h-0 flex-1 overflow-auto bg-code p-4 font-mono text-xs leading-5 text-code-foreground sm:px-6">
          <div className="-ml-4">
            <Node value={parsed.value} depth={0} />
          </div>
        </div>
      )}
      {!rendered && (
        <pre data-testid="file-preview" data-view="text" className="min-h-0 flex-1 overflow-auto bg-code p-4 font-mono text-xs leading-5 text-code-foreground sm:px-6">
          {text || '(empty)'}
        </pre>
      )}
    </div>
  )
}
