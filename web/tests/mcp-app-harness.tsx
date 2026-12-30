// The page tests/mcp-app.mjs drives: the real McpAppView, in a page that keeps a secret where the
// client keeps its own (localStorage), showing whatever view the test hands it. show: a view
// the page can do nothing for. host: a view the tool only names, read from a stand-in machine
// that also runs its tool calls and takes the messages the person agreed to.
import { createRoot } from 'react-dom/client'
import '../src/index.css'
import { McpAppHostContext, McpAppView } from '../src/session/McpAppView'
import type { McpAppHost } from '../src/session/mcpApp'

localStorage.setItem('oidc.user:secret', 'the-token')
const root = createRoot(document.getElementById('root')!)
const w = window as unknown as {
  show: (html: string) => void
  host: (html: string, o?: { structured?: unknown; input?: unknown; output?: string; tools?: Record<string, unknown> }) => void
  machine: { reads: [string, string][]; calls: [string, string, unknown][]; sent: string[] }
}
w.machine = { reads: [], calls: [], sent: [] }
w.show = (html) =>
  root.render(<McpAppView key={html} app={{ uri: 'ui://probe/chart', html, structured: { points: [1, 2, 3] } }} input={{ range: 'week' }} output="Chart shown." title="probe · show_chart" />)
w.host = (html, o = {}) => {
  const host: McpAppHost = {
    view: async (server, uri) => {
      w.machine.reads.push([server, uri])
      return { html }
    },
    call: async (server, tool, args) => {
      w.machine.calls.push([server, tool, args])
      const made = o.tools?.[tool]
      if (made === undefined) return { content: [{ type: 'text', text: `No tool ${tool}` }], isError: true }
      return { content: [{ type: 'text', text: 'ok' }], structuredContent: made, isError: false }
    },
    send: async (text) => {
      w.machine.sent.push(text)
    },
  }
  root.render(
    <McpAppHostContext.Provider value={host}>
      <McpAppView key={html} app={{ uri: 'ui://probe/chart', server: 'probe', structured: o.structured ?? { points: [1, 2, 3] } }} input={o.input ?? { range: 'week' }} output={o.output ?? 'Chart shown.'} title="probe · show_chart" />
    </McpAppHostContext.Provider>,
  )
}
