import { clsx, type ClassValue } from 'clsx'
import { twMerge } from 'tailwind-merge'
import { format, formatDistanceToNowStrict, isValid } from 'date-fns'
import { useSyncExternalStore } from 'react'

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}

/** "3 minutes ago" / "in 2 hours" for a timestamp, or an em dash when it's missing. */
export function relativeTime(value?: string | null): string {
  if (!value) return '—'
  const d = new Date(value)
  if (!isValid(d)) return '—'
  return formatDistanceToNowStrict(d, { addSuffix: true })
}

/** A path under the machine's home folder written from ~, as a shell would; others as they are. */
export const tilde = (path: string, home?: string) => (home && (path === home || path.startsWith(home + '/')) ? '~' + path.slice(home.length) : path)

/** A compact absolute timestamp for monospace cells and tooltips. */
export function absoluteTime(value?: string | null): string {
  if (!value) return '—'
  const d = new Date(value)
  return isValid(d) ? format(d, 'yyyy-MM-dd HH:mm:ss') : '—'
}

/** Initials for an avatar: two letters from the name, else the first letter of the email. */
export function initials(name?: string | null, email?: string | null): string {
  if (name?.trim()) {
    return name
      .trim()
      .split(/\s+/)
      .map((part) => part[0])
      .join('')
      .toUpperCase()
      .slice(0, 2)
  }
  return email?.slice(0, 1).toUpperCase() ?? 'U'
}

/**
 * Runs fn now and every ms after, but only while the page is showing: a phone that has put the
 * browser away should not keep asking machines for anything. Coming back runs it at once.
 */
export function whileVisible(fn: () => void, ms: number): () => void {
  let timer: ReturnType<typeof setInterval> | undefined
  const sync = () => {
    clearInterval(timer)
    timer = undefined
    if (document.hidden) return
    fn()
    timer = setInterval(fn, ms)
  }
  sync()
  document.addEventListener('visibilitychange', sync)
  return () => {
    clearInterval(timer)
    document.removeEventListener('visibilitychange', sync)
  }
}

/**
 * An http(s) address, or null. Not URL.parse/URL.canParse: those are missing from the Safari
 * versions still on older iPhones, where calling one throws.
 */
export function webUrl(s: unknown): URL | null {
  if (typeof s !== 'string') return null
  try {
    const u = new URL(s)
    return u.protocol === 'https:' || u.protocol === 'http:' ? u : null
  } catch {
    return null
  }
}

/** Whether a media query matches, kept current. */
export function useMedia(query: string): boolean {
  return useSyncExternalStore(
    (fn) => {
      const m = matchMedia(query)
      m.addEventListener('change', fn)
      return () => m.removeEventListener('change', fn)
    },
    () => matchMedia(query).matches,
  )
}

/** Tailwind's md breakpoint: from here up the layout is the desktop one. */
export const DESKTOP = '(min-width: 48rem)'
