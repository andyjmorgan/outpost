import { clsx, type ClassValue } from 'clsx'
import { twMerge } from 'tailwind-merge'
import { addDays, format, formatDistanceToNowStrict, isSameDay, isValid } from 'date-fns'
import { useEffect, useState, useSyncExternalStore } from 'react'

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
export function tilde(path: string, home?: string): string {
  if (!home) return path
  const h = home.replace(/[\\/]+$/, '')
  if (!h) return path
  const win = h.includes('\\') || /^[A-Za-z]:/.test(h)
  const matches = win ? path.slice(0, h.length).toLowerCase() === h.toLowerCase() : path.startsWith(h)
  if (!matches) return path
  const next = path[h.length]
  if (next === undefined || next === '/' || (win && next === '\\')) return '~' + path.slice(h.length)
  return path
}

/**
 * Splits a long path into [head, tail] so CSS can ellipsis the end of head, truncating the middle
 * while keeping the start and the trailing folder name(s) visible. head + tail is always path.
 */
export function splitPathMiddle(path: string, maxTail = 20): [string, string] {
  if (path.length <= maxTail + 6) return [path, '']
  const minSplit = Math.max(6, path.length - maxTail)
  const end = path.replace(/[\\/]+$/, '').length
  for (let i = minSplit; i < end; i++) {
    if (path[i] === '/' || path[i] === '\\') return [path.slice(0, i), path.slice(i)]
  }
  const tailLen = Math.min(maxTail, 16, Math.floor(path.length / 2))
  return [path.slice(0, path.length - tailLen), path.slice(path.length - tailLen)]
}

/** A compact absolute timestamp for monospace cells and tooltips. */
export function absoluteTime(value?: string | null): string {
  if (!value) return '—'
  const d = new Date(value)
  return isValid(d) ? format(d, 'yyyy-MM-dd HH:mm:ss') : '—'
}

const messageTime = (d: Date) => d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })

/** Clock under a message: the time today, and the date as well on any other day. */
export function messageClock(value?: string | null, now = new Date()): { short: string; full: string } | null {
  if (!value) return null
  const d = new Date(value)
  if (!isValid(d)) return null
  const time = messageTime(d)
  if (isSameDay(d, now)) return { short: time, full: d.toLocaleString() }
  const date = d.toLocaleDateString(undefined, d.getFullYear() === now.getFullYear()
    ? { day: 'numeric', month: 'short' }
    : { day: 'numeric', month: 'short', year: 'numeric' })
  return { short: `${date} ${time}`, full: d.toLocaleString() }
}

/** Whether a time falls today or tomorrow by this computer's calendar, for a label that says so. Null for any other day. */
export function nearDay(at: Date, now: Date): 'today' | 'tomorrow' | null {
  return isSameDay(at, now) ? 'today' : isSameDay(at, addDays(now, 1)) ? 'tomorrow' : null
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

/**
 * Where a link really leads, to show before it is opened: the address as the browser parsed it,
 * its host in ASCII with any port (a lookalike in another script reads as xn--…), and whether it
 * carries a username or password. No sign-in link needs one, and it can dress an address up as
 * another site's: https://accounts.google.com@evil.example/ leads to evil.example.
 */
export function linkTarget(s: unknown): { href: string; host: string; hasCredentials: boolean } | null {
  const u = webUrl(s)
  return u && { href: u.href, host: u.host, hasCredentials: u.username !== '' || u.password !== '' }
}

/**
 * Where a link written in content (an agent's reply, a prompt) may lead, read as the browser
 * would from this page: another site, opened in a tab of its own, or a place further down this
 * page (#…). Null for the rest, which is drawn as plain text: an address on this app's own
 * origin (/preferences, //… and ../… included), which would take this tab, or the desktop app's
 * window, somewhere the text chose; and any scheme that is not the web's or mail's.
 */
export function contentLink(href: unknown, here: string = location.href): { href: string; external: boolean } | null {
  if (typeof href !== 'string' || !href.trim()) return null
  if (href.startsWith('#')) return { href, external: false }
  try {
    const u = new URL(href, here)
    if (u.protocol === 'mailto:') return { href: u.href, external: true }
    if (u.protocol !== 'https:' && u.protocol !== 'http:') return null
    return u.origin === new URL(here).origin ? null : { href: u.href, external: true }
  } catch {
    return null
  }
}

/** How long a button that approves something ignores a press after it appears. */
export const ARM_MS = 450

/**
 * A gate that opens ms after it is made: armed() says whether it has, onArmed is told when it
 * does, and cancel calls that off.
 */
export function armAfter(ms: number, onArmed?: () => void): { armed: () => boolean; cancel: () => void } {
  const at = Date.now() + ms
  const timer = setTimeout(() => onArmed?.(), ms)
  return { armed: () => Date.now() >= at, cancel: () => clearTimeout(timer) }
}

/**
 * False for a moment after the component appears, and again each time key changes. An approval
 * that lands where the last one was (the next request, a dialog opening under a second tap)
 * must not take a press meant for what was there before: it is read first.
 */
export function useArmed(key: unknown = null, ms = ARM_MS): boolean {
  const [armedFor, setArmedFor] = useState<{ key: unknown } | null>(null)
  useEffect(() => {
    // Whatever was armed before is not: a key that comes back (a dialog closed and reopened)
    // waits again.
    setArmedFor(null)
    return armAfter(ms, () => setArmedFor({ key })).cancel
  }, [key, ms])
  // Armed for this key only: a change of key is unarmed from its first render, not its effect.
  return armedFor !== null && Object.is(armedFor.key, key)
}

/**
 * Copying text to the clipboard. `copied` is true from a copy that worked until `ms` later, or
 * until `reset`. `onError` is told when the browser refuses; without it a refusal says nothing.
 */
export function useCopy(ms: number, onError?: () => void): { copied: boolean; copy: (text: string) => Promise<void>; reset: () => void } {
  const [copied, setCopied] = useState(false)
  useEffect(() => {
    if (!copied) return
    const timer = setTimeout(() => setCopied(false), ms)
    return () => clearTimeout(timer)
  }, [copied, ms])
  const copy = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text)
      setCopied(true)
    } catch {
      onError?.()
    }
  }
  return { copied, copy, reset: () => setCopied(false) }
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

/** Whether a keypress belongs to something being typed in or to a layer open over the page. */
export function typing(e: KeyboardEvent): boolean {
  const t = e.target instanceof HTMLElement ? e.target : null
  if (t && (t.isContentEditable || t.closest('input, textarea, select'))) return true
  return !!document.querySelector('[role="dialog"], [role="menu"], [role="listbox"]')
}

/** Keep the app shell or a full-screen dialog inside the visible part of the window as
 * the keyboard opens and the browser pans to the focused field. */
export function trackKeyboardViewport(root: HTMLElement | null) {
  const vv = window.visualViewport
  if (!root || !vv) return
  const sync = () => {
    // Pinching also changes these bounds. Keep the layout steady while zoomed.
    if (Math.abs(vv.scale - 1) > 0.01) return
    root.style.setProperty('--app-top', `${vv.offsetTop}px`)
    root.style.setProperty('--app-height', `${Math.round(vv.height)}px`)
  }
  sync()
  vv.addEventListener('resize', sync)
  vv.addEventListener('scroll', sync)
  return () => {
    vv.removeEventListener('resize', sync)
    vv.removeEventListener('scroll', sync)
    root.style.removeProperty('--app-top')
    root.style.removeProperty('--app-height')
  }
}
