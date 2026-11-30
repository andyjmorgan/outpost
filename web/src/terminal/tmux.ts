// The tmux sessions on every online machine this browser may open a terminal on.

import { useEffect, useState } from 'react'
import { connect } from '../outpost/hosts'
import { useActivity } from '../session/activity'

export interface TmuxSession {
  hostId: string
  machine: string
  name: string
  windows: number
  attached: number
}

export function useTmux(): TmuxSession[] {
  const { hosts } = useActivity()
  const [found, setFound] = useState<TmuxSession[]>([])
  const key = hosts
    .filter((h) => h.terminal)
    .map((h) => h.hostId + '\n' + h.machine)
    .join('\n\n')
  useEffect(() => {
    let live = true
    const where = key ? key.split('\n\n').map((k) => k.split('\n')) : []
    const load = async () => {
      const all = await Promise.all(
        where.map(async ([hostId, machine]) => {
          try {
            const r = await (await connect(hostId)).call<{ installed: boolean; sessions: Omit<TmuxSession, 'hostId' | 'machine'>[] | null }>('tmux.list')
            return r.installed ? (r.sessions ?? []).map((s) => ({ ...s, hostId, machine })) : []
          } catch {
            return []
          }
        }),
      )
      if (live) setFound(all.flat())
    }
    void load()
    const t = setInterval(load, 10000)
    return () => {
      live = false
      clearInterval(t)
    }
  }, [key])
  return found
}
