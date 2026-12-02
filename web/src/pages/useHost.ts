import { useEffect, useState } from 'react'
import { RpcError, type HostConnection } from '../outpost/connection'
import { reportShapes } from '../outpost/shapes'
import { connect, explain, FINAL, reasonOf, recover, whenBack, type HostInfo } from '../outpost/hosts'

export type HostState =
  | { status: 'connecting' }
  | { status: 'ready'; conn: HostConnection; info: HostInfo }
  | { status: 'error'; reason: string; message: string; retrying: boolean }

/**
 * The shared encrypted connection to one machine. When it drops, or cannot be made, the
 * reconnecting is done in one place for the whole app (hosts.ts: a toast, five tries with a
 * growing wait); this hook waits for that to succeed and picks the connection up again.
 */
export function useHost(hostId: string): HostState {
  const [state, setState] = useState<HostState>({ status: 'connecting' })
  useEffect(() => {
    let live = true
    let off: (() => void) | undefined
    const attempt = async () => {
      try {
        const conn = await connect(hostId)
        const info = (await conn.call('host.info')) as HostInfo
        if (!live) return
        setState({ status: 'ready', conn, info })
        void reportShapes(hostId, conn, info.host.agentVersion)
        off?.()
        off = conn.onClose((reason) => live && failed(reason, true))
      } catch (e) {
        if (!live) return
        // The machine answered and refused: connecting again would get the same answer.
        if (e instanceof RpcError) setState({ status: 'error', reason: reasonOf(e), message: e.message, retrying: false })
        else failed(reasonOf(e), false)
      }
    }
    // dropped: an open connection closed, which hosts.ts is already recovering from.
    const failed = (reason: string, dropped: boolean) => {
      const final = FINAL.has(reason)
      setState({ status: 'error', reason, message: explain(reason), retrying: !final })
      if (!final && !dropped) recover(hostId)
    }
    const stop = whenBack(hostId, () => live && void attempt())
    void attempt()
    return () => {
      live = false
      stop()
      off?.()
    }
  }, [hostId])
  return state
}
