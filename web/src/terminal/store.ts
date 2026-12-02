// The terminals open in this browser, kept outside any page so they stay up while you move
// around the app. One window per machine, a tab per shell in it. A window is either docked,
// filling the main area at its own address, or detached, floating over whatever page is open.

import type { TerminalOpenParams } from '@wire/hostWire'
import { useSyncExternalStore } from 'react'

export interface Shell {
  id: string
  /** What the tab says: "shell", or the tmux session it is attached to. */
  title: string
  /** Run instead of the login shell (tmux attach). */
  command?: TerminalOpenParams['command']
  cwd?: string
}

export interface MachineTerminals {
  hostId: string
  machine: string
  shells: Shell[]
  active: string
  mode: 'docked' | 'floating'
  /** A floating window put away; it is brought back from the sidebar. */
  hidden: boolean
}

let windows: MachineTerminals[] = []
const listeners = new Set<() => void>()
const set = (next: MachineTerminals[]) => {
  windows = next
  listeners.forEach((l) => l())
}

export function useTerminals(): MachineTerminals[] {
  return useSyncExternalStore(
    (fn) => (listeners.add(fn), () => listeners.delete(fn)),
    () => windows,
  )
}

/** Where a machine's terminal sits when it is docked. */
export const terminalPath = (hostId: string) => `/terminals/${encodeURIComponent(hostId)}`

const attachOf = (s: Pick<Shell, 'command'>) => s.command?.join(' ')

export const tmuxShell = (title: string): Omit<Shell, 'id'> => ({ title, command: ['tmux', 'attach-session', '-t', title] })

/**
 * Opens a shell on a machine, or shows the one already open for the same tmux session. Returns
 * the address to go to when the window is docked, and nothing when it floats.
 */
export function openShell(hostId: string, machine: string, shell: Omit<Shell, 'id'>): string | undefined {
  const win = windows.find((w) => w.hostId === hostId)
  const same = win?.shells.find((s) => s.command && attachOf(s) === attachOf(shell))
  if (win && same) set(windows.map((w) => (w === win ? { ...w, active: same.id, hidden: false } : w)))
  else {
    const added: Shell = { ...shell, id: 'term-' + crypto.randomUUID() }
    if (win) set(windows.map((w) => (w === win ? { ...w, shells: [...w.shells, added], active: added.id, hidden: false } : w)))
    else set([...windows, { hostId, machine, shells: [added], active: added.id, mode: 'docked', hidden: false }])
  }
  return (win?.mode ?? 'docked') === 'docked' ? terminalPath(hostId) : undefined
}

export function closeShell(hostId: string, id: string) {
  set(
    windows
      .map((w) => {
        if (w.hostId !== hostId) return w
        const shells = w.shells.filter((s) => s.id !== id)
        return { ...w, shells, active: w.active === id ? (shells[shells.length - 1]?.id ?? '') : w.active }
      })
      .filter((w) => w.shells.length > 0),
  )
}

export const closeWindow = (hostId: string) => set(windows.filter((w) => w.hostId !== hostId))
export const patchWindow = (hostId: string, patch: Partial<Pick<MachineTerminals, 'active' | 'mode' | 'hidden'>>) => set(windows.map((w) => (w.hostId === hostId ? { ...w, ...patch } : w)))
