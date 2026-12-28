import { useEffect, useMemo, useRef, useState } from 'react'
import { useTheme } from '../theme'
import { HtmlPreview } from './HtmlPreview'
import { AppBridge, START_HEIGHT, type McpApp } from './mcpApp'

// An MCP App's view, drawn below the call that returned it. Its HTML is a third party's, so it is
// drawn only by HtmlPreview, in the preview frame (web/public/preview-frame.html, served with
// internal/webapp's PreviewFramePolicy): sandboxed without allow-same-origin, so it has an origin
// of its own and reaches none of this page's storage, keys or DOM; no connections; no top-level
// navigation, popups or forms. After the HTML, only the frame's own window is heard, and only
// what AppBridge reads: the view can set its height and nothing else. It calls no tools and
// sends no messages.

export function McpAppView({ app, input, output, title }: { app: McpApp; input: unknown; output: string; title: string }) {
  const [height, setHeight] = useState(START_HEIGHT)
  const theme: 'dark' | 'light' = useTheme() === 'dark' ? 'dark' : 'light'
  // What the view is told, read when it asks: a re-render with the same view starts nothing over.
  const told = useRef({ theme, input, output, structured: app.structured })
  told.current = { theme, input, output, structured: app.structured }
  const html = app.html
  // One bridge per view: a new one only with a new frame, which HtmlPreview makes for new HTML.
  const bridge = useMemo(() => {
    void html
    const { input, output, structured } = told.current
    return new AppBridge({ setHeight, theme: () => told.current.theme, input, output, structured })
  }, [html])
  useEffect(() => bridge.themeChanged(), [bridge, theme])
  return (
    <HtmlPreview
      html={html}
      title={title}
      testId="mcp-app"
      lazy
      style={{ height }}
      className="block h-auto w-full rounded-md border border-border bg-transparent"
      onFrameMessage={(data, post) => bridge.hear(data, post)}
    />
  )
}
