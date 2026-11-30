import { useEffect, useState } from 'react'
import type { HostConnection } from '../outpost/connection'
import { connect, explain, reasonOf, type HostInfo } from '../outpost/hosts'

export type HostState =
  | { status: 'connecting' }
  | { status: 'ready'; conn: HostConnection; info: HostInfo }
  | { status: 'error'; reason: string; message: string; retrying: boolean }

// Reasons that reconnecting cannot fix: the person has to do something on the machine.
const FINAL = new Set(['browser_key_changed', 'clock_skew', 'no_identity_token', 'not_yours', 'not_trusted', 'host_key_changed', 'host_key_mismatch', 'handshake_failed', 'approval_required', 'signed_out'])

/** The shared encrypted connection to one machine, reopened when it drops. */
export function useHost(hostId: string): HostState {
  const [state, setState] = useState<HostState>({ status: 'connecting' })
  useEffect(() => {
    let live = true
    let timer: ReturnType<typeof setTimeout> | undefined
    let off: (() => void) | undefined
    let delay = 1000
    let attempts = 0
    const attempt = async () => {
      try {
        const conn = await connect(hostId)
        const info = await conn.call<HostInfo>('host.info')
        if (!live) return
        delay = 1000
        attempts = 0
        setState({ status: 'ready', conn, info })
        off = conn.onClose((reason) => live && failed(reason))
      } catch (e) {
        if (live) failed(reasonOf(e))
      }
    }
    const failed = (reason: string) => {
      // An unexpected error is retried a few times, then left alone: a page that retries
      // forever tells the person nothing.
      attempts++
      const final = FINAL.has(reason) || (reason.startsWith('error: ') && attempts >= 3)
      setState({ status: 'error', reason, message: explain(reason), retrying: !final })
      if (final) return
      timer = setTimeout(attempt, delay)
      delay = Math.min(delay * 2, 15000)
    }
    void attempt()
    return () => {
      live = false
      clearTimeout(timer)
      off?.()
    }
  }, [hostId])
  return state
}
