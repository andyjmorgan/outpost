// The terminals open in this browser, kept outside any page so they stay up while you move
// around the app. One floating window per machine, a tab per shell in it.

import { useSyncExternalStore } from 'react'

export interface Shell {
  id: string
  /** What the tab says: "shell", or the tmux session it is attached to. */
  title: string
  /** Run instead of the login shell (tmux attach). */
  command?: string[]
  cwd?: string
}

export interface MachineTerminals {
  hostId: string
  machine: string
  shells: Shell[]
  active: string
  minimized: boolean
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

/** Opens a shell on a machine (or shows the one already open for the same tmux session). */
export function openShell(hostId: string, machine: string, shell: Omit<Shell, 'id'>) {
  const win = windows.find((w) => w.hostId === hostId)
  const same = win?.shells.find((s) => s.command && shell.command && s.command.join(' ') === shell.command.join(' '))
  if (win && same) return set(windows.map((w) => (w === win ? { ...w, active: same.id, minimized: false } : w)))
  const added: Shell = { ...shell, id: 'term-' + crypto.randomUUID() }
  if (win) set(windows.map((w) => (w === win ? { ...w, shells: [...w.shells, added], active: added.id, minimized: false } : w)))
  else set([...windows, { hostId, machine, shells: [added], active: added.id, minimized: false }])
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
export const patchWindow = (hostId: string, patch: Partial<Pick<MachineTerminals, 'active' | 'minimized'>>) => set(windows.map((w) => (w.hostId === hostId ? { ...w, ...patch } : w)))
