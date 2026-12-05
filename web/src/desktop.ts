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

export const isDesktop = typeof document !== 'undefined' && document.querySelector('meta[name="outpost-desktop"]') !== null

/** Where the identity provider returns the system browser to. The app passes it on. */
export const DESKTOP_CALLBACK = '/desktop/callback'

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

/** What the app knows about itself and the host agent beside it. */
export interface DesktopSelf {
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
export function desktopSelf(): Promise<DesktopSelf | null> {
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
