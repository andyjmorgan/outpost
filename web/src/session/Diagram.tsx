// A Mermaid diagram in an agent's reply, after Fabric's (shared/markdown/MermaidDiagram.tsx):
// the library is fetched on first use, its output is sanitised before it touches the page,
// renders are cached by source and theme, and the source stays one tap away. It differs in
// colour: the diagram is drawn in Outpost's own palette, read from the page's tokens.

import { memo, useEffect, useState } from 'react'
import { usePalette, useTheme } from '../theme'
import { CodeBlock } from './CodeBlock'
import { isStaleBuildError, reload } from '../staleBuild'
import { cleanSvg, refusal, SECURE } from './diagramGuard'

// 'stale': Mermaid could not be fetched because Outpost was updated after this page loaded.
type Result = { status: 'ready'; svg: string } | { status: 'error'; message: string; stale?: boolean }

// Rendered this page load, by theme and source: a block that is unmounted and mounted again
// (a long conversation re-rendering) shows at once and nothing is drawn twice.
const cache = new Map<string, Result>()
let initialised: string | null = null

function hash(text: string) {
  let h = 0x811c9dc5
  for (let i = 0; i < text.length; i++) {
    h ^= text.charCodeAt(i)
    h = Math.imul(h, 0x01000193) >>> 0
  }
  return h.toString(36)
}

/** Mermaid's colours from the page's own tokens, so a diagram belongs to the theme it is in. */
function palette() {
  const css = getComputedStyle(document.documentElement)
  const v = (name: string) => css.getPropertyValue(name).trim()
  return {
    background: v('--card'),
    primaryColor: v('--elevated'),
    primaryTextColor: v('--foreground'),
    primaryBorderColor: v('--border-strong'),
    secondaryColor: v('--accent-subtle'),
    secondaryTextColor: v('--foreground'),
    secondaryBorderColor: v('--accent'),
    tertiaryColor: v('--card'),
    tertiaryTextColor: v('--foreground'),
    tertiaryBorderColor: v('--border'),
    lineColor: v('--muted-foreground'),
    textColor: v('--foreground'),
    mainBkg: v('--elevated'),
    nodeBorder: v('--border-strong'),
    clusterBkg: v('--card'),
    clusterBorder: v('--border'),
    titleColor: v('--foreground'),
    edgeLabelBackground: v('--card'),
    // sequence diagrams
    actorBkg: v('--elevated'),
    actorBorder: v('--border-strong'),
    actorTextColor: v('--foreground'),
    actorLineColor: v('--border-strong'),
    signalColor: v('--muted-foreground'),
    signalTextColor: v('--foreground'),
    labelBoxBkgColor: v('--elevated'),
    labelBoxBorderColor: v('--border-strong'),
    labelTextColor: v('--foreground'),
    loopTextColor: v('--muted-foreground'),
    noteBkgColor: v('--accent-subtle'),
    noteBorderColor: v('--accent'),
    noteTextColor: v('--foreground'),
    activationBkgColor: v('--accent-subtle'),
    activationBorderColor: v('--accent'),
    // state, class, er, gantt, pie
    labelColor: v('--foreground'),
    altBackground: v('--card'),
    classText: v('--foreground'),
    attributeBackgroundColorOdd: v('--card'),
    attributeBackgroundColorEven: v('--elevated'),
    sectionBkgColor: v('--elevated'),
    altSectionBkgColor: v('--card'),
    gridColor: v('--border'),
    taskBkgColor: v('--accent'),
    taskBorderColor: v('--accent-strong'),
    taskTextColor: v('--on-accent'),
    taskTextDarkColor: v('--foreground'),
    doneTaskBkgColor: v('--border-strong'),
    doneTaskBorderColor: v('--border-strong'),
    activeTaskBkgColor: v('--accent-subtle'),
    activeTaskBorderColor: v('--accent'),
    critBkgColor: v('--danger'),
    critBorderColor: v('--danger'),
    todayLineColor: v('--info'),
    pie1: v('--accent'),
    pie2: v('--info'),
    pie3: v('--success'),
    pie4: v('--plum'),
    pie5: v('--warning'),
    pie6: v('--danger'),
    pieStrokeColor: v('--card'),
    pieOuterStrokeColor: v('--border'),
    pieTitleTextColor: v('--foreground'),
    pieSectionTextColor: v('--on-accent'),
    pieLegendTextColor: v('--foreground'),
    fontSize: '13px',
  }
}

async function render(source: string, theme: string, id: string) {
  // Before Mermaid is given it: some of what a diagram can name is fetched while it is laid
  // out, before there is anything to sanitise.
  const refused = refusal(source)
  if (refused) throw new Error(refused)
  const { default: mermaid } = await import('mermaid')
  if (initialised !== theme) {
    mermaid.initialize({
      startOnLoad: false,
      securityLevel: 'strict',
      // What a diagram's own directives and frontmatter may not set: Mermaid's list, and the
      // settings that are written into its stylesheet as CSS. Theme colours stay open.
      secure: [...new Set([...(mermaid.mermaidAPI.defaultConfig.secure ?? []), ...SECURE])],
      theme: 'base',
      themeVariables: palette(),
      fontFamily: 'inherit',
      // Both switches: the unified renderer reads the top one, the old flowchart renderer its
      // own. With HTML labels on, node text comes out as <foreignObject>, which the sanitiser
      // drops, so the nodes would be empty.
      htmlLabels: false,
      flowchart: { htmlLabels: false },
    })
    initialised = theme
  }
  const { svg } = await mermaid.render(id, source)
  return cleanSvg(svg)
}

const explain = (error: unknown) => {
  const message = error instanceof Error ? error.message : String(error)
  // Mermaid's parse errors start with the useful line and go on with a dump of tokens.
  return message.split('\n').slice(0, 2).join(' ').trim() || 'unknown error'
}

export const Diagram = memo(function Diagram({ source }: { source: string }) {
  const theme = useTheme()
  const palette = usePalette()
  const text = source.trim()
  const key = `${theme}/${palette}\n${text}`
  const [done, setDone] = useState<{ key: string; result: Result } | null>(null)
  const [showSource, setShowSource] = useState(false)
  const [big, setBig] = useState(false)
  const cached = cache.get(key)
  // Whatever was drawn last stays up while a new version is on its way, so nothing blanks.
  const state: Result | { status: 'loading' } = done?.key === key ? done.result : (cached ?? done?.result ?? { status: 'loading' })
  const pending = !cached && done?.key !== key

  useEffect(() => {
    if (!pending) return
    let live = true
    const timer = setTimeout(
      () =>
        render(text, `${theme}/${palette}`, `diagram-${hash(key)}`).then(
          (svg) => {
            const result: Result = { status: 'ready', svg }
            cache.set(key, result)
            if (live) setDone({ key, result })
          },
          (e: unknown) => {
            const stale = isStaleBuildError(e)
            const result: Result = { status: 'error', message: explain(e), stale }
            // A failed fetch is not this diagram's fault, so it isn't remembered as its result.
            if (!stale) cache.set(key, result)
            if (live) setDone({ key, result })
          },
        ),
      50,
    )
    return () => {
      live = false
      clearTimeout(timer)
    }
  }, [key, text, theme, palette, pending])

  return (
    <div className="my-2" data-shape-part="diagram">
      {state.status === 'ready' && (
        // The markup is Mermaid's own output in strict mode, sanitised above.
        <button type="button" onClick={() => setBig(true)} aria-label="Open the diagram" className="block w-full cursor-zoom-in overflow-x-auto rounded-md border border-border bg-card p-3 [&_svg]:mx-auto [&_svg]:h-auto [&_svg]:max-w-full" dangerouslySetInnerHTML={{ __html: state.svg }} />
      )}
      {state.status === 'loading' && <div className="rounded-md border border-dashed border-border px-3 py-2 text-xs text-muted-foreground">Drawing the diagram…</div>}
      {(showSource || state.status === 'error') && <CodeBlock language="mermaid" source={source} />}
      {state.status === 'error' && !state.stale && (
        <p className="mt-1 text-xs text-danger" role="alert">
          The diagram did not draw: {state.message}
        </p>
      )}
      {state.status === 'error' && state.stale && (
        <p className="mt-1 text-xs text-muted-foreground" role="status">
          Outpost was updated after this page opened.{' '}
          <button type="button" onClick={reload} className="cursor-pointer text-foreground underline underline-offset-2">
            Reload
          </button>{' '}
          to draw the diagram.
        </p>
      )}
      {state.status === 'ready' && (
        <button type="button" className="mt-1 cursor-pointer text-[11px] text-muted-foreground hover:text-foreground" aria-pressed={showSource} onClick={() => setShowSource((v) => !v)}>
          {showSource ? 'Hide source' : 'Source'}
        </button>
      )}
      {big && state.status === 'ready' && (
        <button type="button" onClick={() => setBig(false)} aria-label="Close the diagram" className="fixed inset-0 z-50 flex cursor-zoom-out items-center justify-center overflow-auto bg-background/95 p-4 [&_svg]:h-auto [&_svg]:max-h-[calc(100dvh-2rem)] [&_svg]:max-w-[calc(100vw-2rem)]" dangerouslySetInnerHTML={{ __html: state.svg }} />
      )}
    </div>
  )
})
