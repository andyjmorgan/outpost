import { useSyncExternalStore } from 'react'

const KEY = 'outpost-theme'
const PALETTE_KEY = 'outpost-palette'
const listeners = new Set<() => void>()
const current = () => (document.documentElement.classList.contains('dark') ? 'dark' : 'light')

/** The look: Outpost's own sage, or Boring (plain black and white). Light/dark is separate. */
export type Palette = 'outpost' | 'boring'
const currentPalette = (): Palette => (document.documentElement.dataset.palette === 'boring' ? 'boring' : 'outpost')

const remember = (key: string, value: string) => {
  try {
    localStorage.setItem(key, value)
  } catch {
    // A private window: the choice lasts for this page only.
  }
}

export type Theme = 'dark' | 'light'

export function toggleTheme() {
  setTheme(current() === 'dark' ? 'light' : 'dark')
}

/** Light or dark, kept in this browser, not the account: a phone and a desk can differ. */
export function setTheme(next: Theme) {
  document.documentElement.classList.toggle('dark', next === 'dark')
  remember(KEY, next)
  listeners.forEach((l) => l())
}

/** Applies a palette. The account preference is the source; the local copy only paints the first frame. */
export function applyPalette(p: Palette) {
  if (p === currentPalette()) return
  if (p === 'boring') document.documentElement.dataset.palette = 'boring'
  else delete document.documentElement.dataset.palette
  remember(PALETTE_KEY, p)
  listeners.forEach((l) => l())
}

const subscribe = (l: () => void) => (listeners.add(l), () => listeners.delete(l))

export function useTheme() {
  return useSyncExternalStore(subscribe, current)
}

export function usePalette() {
  return useSyncExternalStore(subscribe, currentPalette)
}
