import { createRoot } from 'react-dom/client'
import { initAuth } from '../src/auth'
import { Software } from '../src/machine/Software'
import type { HostConnection, Result } from '../src/outpost/connection'

const root = createRoot(document.getElementById('root')!)
const ready = initAuth()
export const updates: boolean[] = []

// Stand in for a host that can restart without ever interrupting the test runner.
export async function connect(instanceId: string, agentVersion: string, result: Result<'host.update'>) {
  await ready
  const conn = {
    async call(method: string, params?: { force?: boolean }) {
      if (method === 'tools.check') return { tools: [] }
      if (method !== 'host.update') throw new Error(method)
      updates.push(params?.force === true)
      return result
    },
  } as HostConnection
  const host = { instanceId, agentVersion, capabilities: ['host.update'] }
  root.render(<Software conn={conn} info={{ hostId: 'box', clientId: 'browser', scopes: ['admin'], host }} />)
}
