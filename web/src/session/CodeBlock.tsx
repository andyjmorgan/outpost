import { lazy, Suspense, type ComponentType } from 'react'
import { Check, Copy } from 'lucide-react'
import { toast } from 'sonner'
import { useCopy } from '../lib'

type Snippet = { source: string; language: string }

const HighlightedCode = lazy<ComponentType<Snippet>>(() => import('./HighlightedCode').catch(() => ({
  default: ({ source }: Snippet) => source,
})))

export function CodeBlock({ source, language, unfinished = false }: Snippet & { unfinished?: boolean }) {
  const { copied, copy } = useCopy(1500, () => toast.error('Could not copy the code. Select the text to copy it.'))

  return (
    <div className="my-2 min-w-0 rounded-md border border-border bg-code">
      <div className="flex items-center justify-between gap-2 border-b border-border px-3 text-xs text-muted-foreground">
        <span className="min-w-0 truncate font-mono">{language || 'Plain text'}</span>
        <button type="button" aria-label="Copy code" onClick={() => void copy(source)} className="-mr-2 inline-flex min-h-8 shrink-0 cursor-pointer items-center gap-1.5 rounded-md px-2 hover:bg-elevated hover:text-foreground">
          {copied ? <Check className="size-3.5 text-success" /> : <Copy className="size-3.5" />}
          <span aria-live="polite">{copied ? 'Copied' : 'Copy'}</span>
        </button>
      </div>
      <pre className="code-block-body"><code className={language ? `language-${language}` : undefined}>{
        language && !unfinished
          ? <Suspense fallback={source}><HighlightedCode source={source} language={language} /></Suspense>
          : source
      }</code></pre>
    </div>
  )
}
