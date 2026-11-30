import { useSyncExternalStore } from 'react'

const KEY = 'outpost-theme'
const listeners = new Set<() => void>()
const current = () => (document.documentElement.classList.contains('dark') ? 'dark' : 'light')

export function toggleTheme() {
  const next = current() === 'dark' ? 'light' : 'dark'
  document.documentElement.classList.toggle('dark', next === 'dark')
  try {
    localStorage.setItem(KEY, next)
  } catch {
    // A private window: the choice lasts for this page only.
  }
  listeners.forEach((l) => l())
}

export function useTheme() {
  return useSyncExternalStore((l) => (listeners.add(l), () => listeners.delete(l)), current)
}
