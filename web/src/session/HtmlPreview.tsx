import { useLayoutEffect, useRef, type CSSProperties } from 'react'
import { cn } from '../lib'

// HTML an agent wrote, drawn as a page. It is never put into this page: it goes into a frame
// (web/public/preview-frame.html) that the server sandboxes with a policy of its own
// (internal/webapp, PreviewFramePolicy), so the HTML runs with an origin of its own and reaches
// none of this page's storage, keys or DOM, and makes no connections. The frame is told nothing
// but the HTML, and the only thing heard from it is that it is ready for it, unless the caller
// listens on (an MCP App's view, McpAppView.tsx): then what the frame's own window says next is
// handed to onFrameMessage, which must treat it as hostile.

/** Where the frame lives: a path of this origin, so the client's own policy lets it be framed. */
export const PREVIEW_FRAME = '/preview-frame.html'

/** Posts to the frame, and only to it. */
export type FramePost = (message: unknown) => void

export function HtmlPreview({
  html,
  title,
  className,
  style,
  testId = 'html-preview',
  lazy = false,
  onFrameMessage,
}: {
  html: string
  title: string
  className?: string
  style?: CSSProperties
  testId?: string
  lazy?: boolean
  /** What the frame's own window says once it has the HTML. Absent: nothing more is heard. */
  onFrameMessage?: (data: unknown, post: FramePost) => void
}) {
  const frame = useRef<HTMLIFrameElement>(null)
  const listener = useRef(onFrameMessage)
  listener.current = onFrameMessage
  // Before the browser can run anything in the frame: a frame it has cached may be ready at once,
  // and a listener added after paint would miss it and leave the preview blank.
  useLayoutEffect(() => {
    let written = false
    const post: FramePost = (m) => frame.current?.contentWindow?.postMessage(m, '*')
    const hear = (e: MessageEvent) => {
      const target = frame.current?.contentWindow
      // The frame's origin is opaque, so there is no origin to name; it is this one frame.
      if (!target || e.source !== target) return
      if (written) {
        // Only a caller that listens on hears anything after the HTML, and only from an opaque origin.
        if (e.origin === 'null') listener.current?.(e.data, post)
        return
      }
      if (e.data?.outpostPreview !== 'ready') return
      // Once: the page written into the frame could say "ready" again, and gets nothing for it.
      written = true
      if (!listener.current) removeEventListener('message', hear)
      target.postMessage({ outpostPreview: 'html', html }, '*')
    }
    addEventListener('message', hear)
    return () => removeEventListener('message', hear)
  }, [html])
  return (
    <iframe
      // A new document for new HTML: the frame takes its HTML once.
      key={html}
      ref={frame}
      data-testid={testId}
      title={title}
      src={PREVIEW_FRAME}
      sandbox="allow-scripts"
      referrerPolicy="no-referrer"
      loading={lazy ? 'lazy' : undefined}
      style={style}
      className={cn('size-full border-0 bg-white', className)}
    />
  )
}
