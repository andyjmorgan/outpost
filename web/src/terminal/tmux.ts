// The tmux sessions on every online machine this browser may open a terminal on.

import { useEffect, useState } from 'react'
import { connect } from '../outpost/hosts'
import { useActivity } from '../session/activity'
import { DESKTOP, useMedia, whileVisible } from '../lib'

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
  // The list is drawn only in the desktop sidebar; a phone never shows it, so never asks.
  const desktop = useMedia(DESKTOP)
  const key = hosts
    .filter((h) => desktop && h.terminal)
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
    if (!where.length) {
      setFound((f) => (f.length ? [] : f))
      return
    }
    const stop = whileVisible(() => void load(), 10000)
    return () => {
      live = false
      stop()
    }
  }, [key])
  return found
}
