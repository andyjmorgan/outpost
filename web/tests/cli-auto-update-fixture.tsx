// The real Software list over a stand-in machine whose tools.check and tools.autoUpdate.set
// answers the test controls: Update CLIs when idle, and a failed automatic update.
import { createRoot } from 'react-dom/client'
import { Toaster } from 'sonner'
import type { ToolStatus, ToolsAutoUpdate } from '@wire/hostWire'
import { Software } from '../src/machine/Software'
import type { HostConnection } from '../src/outpost/connection'
import '../src/index.css'

const root = createRoot(document.getElementById('root')!)
export const sets: boolean[] = []
let auto: ToolsAutoUpdate = { enabled: false }

export function connect(tools: ToolStatus[], capabilities: string[]) {
  const conn = {
    async call(method: string, params?: { enabled?: boolean }) {
      if (method === 'tools.check') return { tools, autoUpdate: auto }
      if (method !== 'tools.autoUpdate.set') throw new Error(method)
      sets.push(params?.enabled === true)
      auto = { enabled: params?.enabled === true, changedAt: new Date().toISOString() }
      return auto
    },
  } as HostConnection
  const host = { instanceId: 'one', agentVersion: 'v0.1.900', capabilities, claude: { version: '2.1.340' }, codex: { version: '0.172.0' } }
  root.render(
    <div className="mx-auto max-w-xl p-6">
      <Software conn={conn} info={{ hostId: 'box', clientId: 'browser', scopes: ['admin'], host } as never} />
      <Toaster />
    </div>,
  )
}
