// The page tests/mcp-app.mjs drives: the real McpAppView, in a page that keeps a secret where the
// client keeps its own (localStorage), showing whatever view the test hands it.
import { createRoot } from 'react-dom/client'
import '../src/index.css'
import { McpAppView } from '../src/session/McpAppView'

localStorage.setItem('oidc.user:secret', 'the-token')
const root = createRoot(document.getElementById('root')!)
;(window as unknown as { show: (html: string) => void }).show = (html) =>
  root.render(<McpAppView key={html} app={{ uri: 'ui://probe/chart', html, structured: { points: [1, 2, 3] } }} input={{ range: 'week' }} output="Chart shown." title="probe · show_chart" />)
