// The desktop app (desktop/) serves this same client from a fixed loopback address and passes the
// server's paths through to Outpost. It marks the page with <meta name="outpost-desktop">, and
// answers a few paths of its own under /desktop/. Everything else behaves as in a browser.
//
// The differences:
// - Sign-in happens in the system browser, because identity providers such as Google refuse
//   embedded web views. The identity provider sends the system browser back to the app's
//   /desktop/callback, and the app hands the answer on to this window's /auth/callback.
// - The app knows which machine it runs on, from the host agent's state on disk, so the client
//   can mark "This machine" and offer it first.
// - The app knows whether its window is showing and focused, and how long since the keyboard or
//   mouse was used in any app. A web view cannot be relied on for the first and cannot know the
//   second. Presence (outpost/presence.ts) and system notifications (session/desktopNotice.ts)
//   go by what the app says.

export const isDesktop = typeof document !== 'undefined' && document.querySelector('meta[name="outpost-desktop"]') !== null

/** Where the identity provider returns the system browser to. The app passes it on. */
export const DESKTOP_CALLBACK = '/desktop/callback'

/** Where the identity provider returns the system browser to after signing out. The tab closes itself. */
export const DESKTOP_SIGNED_OUT = '/desktop/signed-out'

// The app refuses /desktop/ requests without this header: a web page elsewhere cannot set it
// on a request here without a preflight the app never answers.
const HEADER = { 'X-Outpost-Desktop': '1' }

/** Opens a URL in the system browser. The app allows only the identity provider's addresses. */
export async function openExternal(url: string): Promise<void> {
  const res = await fetch('/desktop/open', {
    method: 'POST',
    headers: { ...HEADER, 'Content-Type': 'application/json' },
    body: JSON.stringify({ url }),
  })
  if (!res.ok) throw new Error(`the app answered ${res.status}`)
}

/** Opens a web page a link points at in the system browser. */
export async function openLink(url: string): Promise<void> {
  const res = await fetch('/desktop/open-link', {
    method: 'POST',
    headers: { ...HEADER, 'Content-Type': 'application/json' },
    body: JSON.stringify({ url }),
  })
  if (!res.ok) throw new Error(`the app answered ${res.status}`)
}

/**
 * Where a link should open in the system browser, or null to leave it to the window: links to
 * another site and links meant for a new window go out. The app's web view drops new windows
 * (WKWebView opens none), and would load another site in place of the client.
 */
export function outsideLink(href: string, target: string, origin: string): string | null {
  let u: URL
  try {
    u = new URL(href, origin)
  } catch {
    return null
  }
  if (u.protocol !== 'https:' && u.protocol !== 'http:') return null
  return u.origin !== origin || target === '_blank' ? u.href : null
}

/** In the desktop app, opens links to other sites and new windows in the system browser. */
export function openLinksOutside(): void {
  if (!isDesktop) return
  const onClick = (e: MouseEvent) => {
    if (e.defaultPrevented || e.button > 1) return
    const a = e.target instanceof Element ? e.target.closest('a[href]') : null
    if (!(a instanceof HTMLAnchorElement) || a.hasAttribute('download')) return
    const url = outsideLink(a.href, a.target, location.origin)
    if (!url) return
    e.preventDefault()
    void openLink(url).catch((err) => console.warn('opening a link:', err))
  }
  document.addEventListener('click', onClick)
  document.addEventListener('auxclick', onClick)
}

/** What the app knows about itself and the host agent beside it. */
interface DesktopSelf {
  version: string
  os: string
  arch: string
  /** The Outpost server the app passes through to (an https origin). Absent from an older app. */
  controlPlane?: string
  /** The host agent's enrolment on this computer. Absent when it is not enrolled. */
  host?: {
    deviceId: string
    name?: string
    /** What the running agent last said it was doing (connected, connecting, …). */
    state?: string
    version?: string
    running: boolean
    /** The running agent's public key (hex), when the app can reach it directly. */
    hostKey?: string
  }
}

/**
 * The key of the host agent on this computer, when it is `hostId` and the app can reach it
 * without the relay (/desktop/host). Asked afresh each time: the agent starts and stops.
 */
export async function localHostKey(hostId: string): Promise<string | undefined> {
  if (!isDesktop) return undefined
  try {
    const res = await fetch('/desktop/self', { headers: HEADER, cache: 'no-store' })
    const host = res.ok ? ((await res.json()) as DesktopSelf).host : undefined
    return host && host.deviceId === hostId && host.running ? host.hostKey : undefined
  } catch {
    return undefined
  }
}

let self: Promise<DesktopSelf | null> | null = null

/** Asks the app about itself, once. Null outside the desktop app or when it cannot answer. */
function desktopSelf(): Promise<DesktopSelf | null> {
  if (!isDesktop) return Promise.resolve(null)
  return (self ??= fetch('/desktop/self', { headers: HEADER, cache: 'no-store' })
    .then((r) => (r.ok ? (r.json() as Promise<DesktopSelf>) : null))
    .catch(() => {
      self = null // try again next time
      return null
    }))
}

/**
 * Where Outpost is served from, for a command run on another computer: this page's origin in a
 * browser. In the desktop app the page's own address is the app's, on this computer only, so it
 * is the server the app says it passes through to, or undefined when it does not say.
 */
export async function controlPlane(): Promise<string | undefined> {
  if (!isDesktop) return location.origin
  try {
    const u = new URL((await desktopSelf())?.controlPlane ?? '')
    return u.protocol === 'https:' ? u.origin : undefined
  } catch {
    return undefined
  }
}

/** The machine this app runs on, by its device id, or undefined. */
export async function thisMachine(): Promise<string | undefined> {
  return (await desktopSelf())?.host?.deviceId
}

/** What the app says of its window and of the person at the computer (desktop/window.go). */
export interface DesktopWindow {
  /** On screen: not hidden to the tray, not minimised. */
  visible: boolean
  /** Also the window with the keyboard. */
  focused: boolean
  /** Seconds since the keyboard or mouse was last used, in any app. Absent where the system cannot say. */
  idleSeconds?: number
  locked: boolean
  /** Whether the app may show system notifications. */
  notifications: boolean
}

/** Asks the app about its window now. Null outside the desktop app or when it cannot answer. */
export async function desktopWindow(): Promise<DesktopWindow | null> {
  if (!isDesktop) return null
  try {
    const res = await fetch('/desktop/window', { headers: HEADER, cache: 'no-store' })
    return res.ok ? ((await res.json()) as DesktopWindow) : null
  } catch {
    return null
  }
}

/** Reads a stream of lines, one JSON object each, calling onLine with each object. Blank lines are skipped. */
export async function readLines(body: ReadableStream<Uint8Array>, onLine: (value: unknown) => void): Promise<void> {
  const reader = body.getReader()
  const decoder = new TextDecoder()
  let rest = ''
  for (;;) {
    const { done, value } = await reader.read()
    if (done) return
    rest += decoder.decode(value, { stream: true })
    const lines = rest.split('\n')
    rest = lines.pop() ?? ''
    for (const line of lines) {
      if (!line.trim()) continue
      try {
        onLine(JSON.parse(line))
      } catch {
        // Not a line this client understands: a newer app's, or a broken one.
      }
    }
  }
}

// What the app says as it happens (desktop/events.go): the window changed, or a notification
// was clicked. One stream for the page, held open and opened again whenever it ends.
const windowListeners = new Set<(w: DesktopWindow) => void>()
const openListeners = new Set<(path: string) => void>()
// A click that came before anything was listening for one (the page was still starting).
let waitingOpen: string | undefined
let listening = false

function heard(value: unknown) {
  const e = value as { window?: DesktopWindow; open?: unknown } | null
  if (e?.window && typeof e.window.visible === 'boolean' && typeof e.window.focused === 'boolean') {
    for (const fn of windowListeners) fn(e.window)
  }
  if (typeof e?.open === 'string' && e.open.startsWith('/') && !e.open.startsWith('//')) {
    if (openListeners.size === 0) waitingOpen = e.open
    for (const fn of openListeners) fn(e.open)
  }
}

function listen() {
  if (listening || !isDesktop) return
  listening = true
  void (async () => {
    for (let wait = 500; ; wait = Math.min(wait * 2, 10_000)) {
      try {
        const res = await fetch('/desktop/events', { headers: HEADER, cache: 'no-store' })
        if (res.ok && res.body) {
          wait = 250
          await readLines(res.body, heard)
        }
      } catch {
        // The app is not answering: try again below.
      }
      await new Promise((r) => setTimeout(r, wait))
    }
  })()
}

/** Calls fn when the app says its window showed, hid, or gained or lost the keyboard; returns how to stop. */
export function onDesktopWindow(fn: (w: DesktopWindow) => void): () => void {
  windowListeners.add(fn)
  listen()
  return () => windowListeners.delete(fn)
}

/** Calls fn with a path of this client when a system notification for it was clicked; returns how to stop. */
export function onDesktopOpen(fn: (path: string) => void): () => void {
  openListeners.add(fn)
  listen()
  if (waitingOpen) {
    const path = waitingOpen
    waitingOpen = undefined
    queueMicrotask(() => fn(path))
  }
  return () => openListeners.delete(fn)
}

/** A system notification the app shows; a click on it opens `path` in the window. */
export interface DesktopNotice {
  /** Names it, so it can be taken back. */
  id: string
  title: string
  body: string
  path: string
}

/** Has the app show a system notification. False when it could not or may not. */
export async function showDesktopNotice(n: DesktopNotice): Promise<boolean> {
  try {
    const res = await fetch('/desktop/notify', { method: 'POST', headers: { ...HEADER, 'Content-Type': 'application/json' }, body: JSON.stringify(n) })
    return res.ok
  } catch {
    return false
  }
}

/** Takes a system notification back, where the system can. */
export async function withdrawDesktopNotice(id: string): Promise<void> {
  await fetch('/desktop/notify?id=' + encodeURIComponent(id), { method: 'DELETE', headers: HEADER }).catch(() => {})
}

/**
 * Asks the system for leave to show notifications, where it wants asking (macOS asks once), and
 * says whether the app has it.
 */
export async function allowDesktopNotices(): Promise<boolean> {
  try {
    const res = await fetch('/desktop/notifications', { method: 'POST', headers: HEADER })
    return res.ok && ((await res.json()) as { allowed?: boolean }).allowed === true
  } catch {
    return false
  }
}

/** Tells the app how many sessions are waiting on the person, for the dot on its tray icon. */
export async function setDesktopAttention(waiting: number): Promise<void> {
  await fetch('/desktop/attention', {
    method: 'POST',
    headers: { ...HEADER, 'Content-Type': 'application/json' },
    body: JSON.stringify({ waiting }),
  }).catch(() => {})
}
