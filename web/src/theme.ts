import { useSyncExternalStore } from 'react'

const KEY = 'outpost-theme'
const listeners = new Set<() => void>()
const current = () => (document.documentElement.classList.contains('dark') ? 'dark' : 'light')

export type Theme = 'dark' | 'light'

/** Light or dark, kept in this browser, not the account: a phone and a desk can differ. */
export function setTheme(next: Theme) {
  document.documentElement.classList.toggle('dark', next === 'dark')
  try {
    localStorage.setItem(KEY, next)
  } catch {
    // A private window: the choice lasts for this page only.
  }
  listeners.forEach((l) => l())
}

const subscribe = (l: () => void) => (listeners.add(l), () => listeners.delete(l))

export function useTheme() {
  return useSyncExternalStore(subscribe, current)
}
