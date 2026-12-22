import { useLayoutEffect, useRef } from 'react'
import { cn } from '../lib'

// HTML an agent wrote, drawn as a page. It is never put into this page: it goes into a frame
// (web/public/preview-frame.html) that the server sandboxes with a policy of its own
// (internal/webapp, PreviewFramePolicy), so the HTML runs with an origin of its own and reaches
// none of this page's storage, keys or DOM, and makes no connections. The frame is told nothing
// but the HTML, and the only thing heard from it is that it is ready for it.

/** Where the frame lives: a path of this origin, so the client's own policy lets it be framed. */
export const PREVIEW_FRAME = '/preview-frame.html'

export function HtmlPreview({ html, title, className }: { html: string; title: string; className?: string }) {
  const frame = useRef<HTMLIFrameElement>(null)
  // Before the browser can run anything in the frame: a frame it has cached may be ready at once,
  // and a listener added after paint would miss it and leave the preview blank.
  useLayoutEffect(() => {
    const hear = (e: MessageEvent) => {
      const target = frame.current?.contentWindow
      if (!target || e.source !== target || e.data?.outpostPreview !== 'ready') return
      // Once: the page written into the frame could say "ready" again, and gets nothing for it.
      removeEventListener('message', hear)
      // The frame's origin is opaque, so there is no origin to name; it is this one frame.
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
      data-testid="html-preview"
      title={title}
      src={PREVIEW_FRAME}
      sandbox="allow-scripts"
      referrerPolicy="no-referrer"
      className={cn('size-full border-0 bg-white', className)}
    />
  )
}
