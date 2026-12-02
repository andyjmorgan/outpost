import { memo } from 'react'
import { Fragment, jsx, jsxs } from 'react/jsx-runtime'
import { toJsxRuntime } from 'hast-util-to-jsx-runtime'
import { refractor } from 'refractor'
import mermaid from 'refractor/mermaid'
import tsx from 'refractor/tsx'

refractor.register(mermaid)
refractor.register(tsx)
const languages = new Set(refractor.listLanguages())

export default memo(function HighlightedCode({ source, language }: { source: string; language: string }) {
  const grammar = language.toLowerCase()
  if (!languages.has(grammar)) return source
  try {
    return toJsxRuntime(refractor.highlight(source, grammar), { Fragment, jsx, jsxs })
  } catch {
    // A grammar can run out of stack on deeply nested input. Keep the source readable.
    return source
  }
})
