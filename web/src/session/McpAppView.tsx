import { createContext, useContext, useEffect, useMemo, useRef, useState } from 'react'
import { Button } from '../ui/components/button'
import { useTheme } from '../theme'
import { HtmlPreview } from './HtmlPreview'
import { AppBridge, START_HEIGHT, type McpApp, type McpAppHost } from './mcpApp'

// An MCP App's view, drawn below the call it belongs to. Its HTML is a third party's, so it is
// drawn only by HtmlPreview, in the preview frame (web/public/preview-frame.html, served with
// internal/webapp's PreviewFramePolicy): sandboxed without allow-same-origin, so it has an origin
// of its own and reaches none of this page's storage, keys or DOM; no connections; no top-level
// navigation, popups or forms. After the HTML, only the frame's own window is heard, and only
// what AppBridge reads. Through the session's McpAppHost the view may call tools of its own
// server (the machine decides which), and propose a message, which is shown here for the person
// to send or not: a view never speaks to the agent by itself.

/** What the page can do for the views of the session being shown. Absent: views are only shown. */
export const McpAppHostContext = createContext<McpAppHost | undefined>(undefined)

/** A view the tool names is read from the machine once it is near the screen, not before. */
function useNamedView(app: McpApp, host?: McpAppHost) {
  const mark = useRef<HTMLDivElement>(null)
  const [state, setState] = useState<{ html?: string; error?: string }>({})
  const { uri, server } = app
  const read = host?.view
  const named = app.html === undefined
  useEffect(() => {
    if (!named) return
    if (!read || !server) {
      setState({ error: 'This machine cannot read a tool\'s view yet. Update Outpost on it.' })
      return
    }
    let gone = false
    const load = () =>
      read(server, uri).then(
        (v) => !gone && setState({ html: v.html }),
        (e: unknown) => !gone && setState({ error: e instanceof Error ? e.message : 'The view could not be read.' }),
      )
    const el = mark.current
    if (!el || typeof IntersectionObserver === 'undefined') {
      void load()
      return () => { gone = true }
    }
    const seen = new IntersectionObserver((entries) => {
      if (!entries.some((e) => e.isIntersecting)) return
      seen.disconnect()
      void load()
    }, { rootMargin: '400px' })
    seen.observe(el)
    return () => {
      gone = true
      seen.disconnect()
    }
  }, [named, read, server, uri])
  return { mark, html: named ? state.html : app.html, error: named ? state.error : undefined }
}

export function McpAppView({ app, input, output, title }: { app: McpApp; input: unknown; output: string; title: string }) {
  const host = useContext(McpAppHostContext)
  const [height, setHeight] = useState(START_HEIGHT)
  const theme: 'dark' | 'light' = useTheme() === 'dark' ? 'dark' : 'light'
  const { mark, html, error } = useNamedView(app, host)
  // A message the view wants sent, waiting for the person.
  const [proposed, setProposed] = useState<{ text: string; settle: (sent: boolean) => void }>()
  const [sending, setSending] = useState(false)
  // What the view is told, read when it asks: a re-render with the same view starts nothing over.
  const told = useRef({ theme, input, output, structured: app.structured, host, server: app.server })
  told.current = { theme, input, output, structured: app.structured, host, server: app.server }
  const canCall = Boolean(host?.call && app.server)
  const canSend = Boolean(host?.send)
  // One bridge per view: a new one only with a new frame, which HtmlPreview makes for new HTML.
  const bridge = useMemo(() => {
    void html
    const { input, output, structured } = told.current
    return new AppBridge({
      setHeight,
      theme: () => told.current.theme,
      input,
      output,
      structured,
      call: canCall ? (tool, args) => told.current.host!.call!(told.current.server!, tool, args) : undefined,
      message: canSend ? (text) => new Promise<boolean>((settle) => setProposed({ text, settle })) : undefined,
    })
  }, [html, canCall, canSend])
  useEffect(() => bridge.themeChanged(), [bridge, theme])
  // A view that goes away with its question unanswered is told no.
  const pending = useRef(proposed)
  pending.current = proposed
  useEffect(() => () => pending.current?.settle(false), [bridge])

  const decide = async (send: boolean) => {
    if (!proposed) return
    let sent = false
    if (send && told.current.host?.send) {
      setSending(true)
      try {
        await told.current.host.send(proposed.text)
        sent = true
      } catch {
        sent = false
      } finally {
        setSending(false)
      }
    }
    proposed.settle(sent)
    setProposed(undefined)
  }

  if (html === undefined) {
    return (
      <div ref={mark} data-testid="mcp-app-pending" className="text-xs text-muted-foreground" role={error ? 'alert' : 'status'}>
        {error ? `The view could not be shown: ${error}` : 'Loading the view…'}
      </div>
    )
  }
  return (
    <div className="space-y-2">
      <HtmlPreview
        html={html}
        title={title}
        testId="mcp-app"
        lazy
        style={{ height }}
        className="block h-auto w-full rounded-md border border-border bg-transparent"
        onFrameMessage={(data, post) => bridge.hear(data, post)}
      />
      {proposed && (
        <div data-testid="mcp-app-message" className="space-y-2 rounded-md border border-border p-3 text-sm">
          <p className="text-xs text-muted-foreground">This view wants to send a message as you:</p>
          <p className="whitespace-pre-wrap break-words">{proposed.text}</p>
          <div className="flex gap-2">
            <Button variant="primary" disabled={sending} onClick={() => void decide(true)}>Send</Button>
            <Button variant="secondary" disabled={sending} onClick={() => void decide(false)}>Don't send</Button>
          </div>
        </div>
      )}
    </div>
  )
}
