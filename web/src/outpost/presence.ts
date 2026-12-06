// Whether a person is using this app right now, and telling the server so.
//
// The server holds a phone alert back while someone can see the request in an app. An open
// socket does not show that: a tab left in the background, or the desktop app sitting in the
// tray, stays connected for hours. So each window works out its own state and reports it
// straight to the server as a short lease (PUT /api/v1/presence): `active` while the window is
// showing, focused and has had input lately, `away` otherwise. The lease runs out 45 seconds
// after the server last heard, so a window that crashes, sleeps or goes offline stops counting
// without saying anything.
//
// The desktop app has a state between the two, `nearby`: nobody is in Outpost, but someone is
// at the computer, where the app shows a system notification for a request. The server then
// gives them a moment to open it before it alerts the phone.
//
// In the desktop app the window's own word is not taken for whether it is showing or focused:
// a web view hidden to the tray may go on saying it is visible. The app knows for certain and
// says (desktopEnv).
//
// Machines are not told and take no part. The lease works the same whichever socket the client
// uses, and for a machine the desktop app reaches without the relay.

import { api, me } from '../auth'
import { desktopWindow, isDesktop, onDesktopWindow } from '../desktop'
import { features } from '../features'

/** How long without input before a showing, focused window counts as away. */
export const IDLE_MS = 3 * 60 * 1000
/** How often an active window renews its lease. The server keeps one for 45 seconds. */
export const RENEW_MS = 15 * 1000

const INPUTS = ['pointerdown', 'pointermove', 'keydown', 'wheel', 'touchstart'] as const

/** What the tracker needs of the page, so a test can stand in for it. */
export interface PresenceEnv {
  visible(): boolean
  /** Whether the window has the keyboard: one showing beside the editor someone types in has not. */
  focused(): boolean
  now(): number
  /** Listens for input, and for the window showing, hiding, gaining or losing focus; returns how to stop. */
  listen(onInput: () => void, onWindow: () => void): () => void
  setTimer(fn: () => void, ms: number): unknown
  clearTimer(t: unknown): void
}

export interface Presence {
  active(): boolean
  /**
   * Works it out again now and returns it. Timers stop while a computer sleeps, so on waking
   * the idle time may have run out without anything having said so.
   */
  check(): boolean
  /** Calls fn each time active() changes; returns how to stop. */
  onChange(fn: (active: boolean) => void): () => void
  stop(): void
}

export function trackPresence(env: PresenceEnv): Presence {
  const here = () => env.visible() && env.focused()
  let lastInput = env.now()
  let active = here()
  let timer: unknown
  const listeners = new Set<(active: boolean) => void>()

  const evaluate = () => {
    env.clearTimer(timer)
    const idleFor = env.now() - lastInput
    const next = here() && idleFor < IDLE_MS
    // Look again when the idle time would run out.
    if (next) timer = env.setTimer(evaluate, IDLE_MS - idleFor)
    if (next === active) return
    active = next
    for (const fn of listeners) fn(active)
  }
  const unlisten = env.listen(
    () => {
      lastInput = env.now()
      // While in use there is nothing to change: the timer looks again when it runs out.
      if (!active) evaluate()
    },
    () => {
      // Coming back to the window is itself a sign of someone there.
      if (here()) lastInput = env.now()
      evaluate()
    },
  )
  evaluate()
  return {
    active: () => active,
    check() {
      evaluate()
      return active
    },
    onChange(fn) {
      listeners.add(fn)
      return () => listeners.delete(fn)
    },
    stop() {
      env.clearTimer(timer)
      unlisten()
    },
  }
}

export type PresenceState = 'active' | 'nearby' | 'away'

/** What the reporter needs around it, so a test can stand in for it. */
export interface ReportEnv {
  /** Whether the server takes leases: undefined when it could not be asked (ask again later). */
  supported(): Promise<boolean | undefined>
  /** Tells the server; resolves once it has answered, rejects when it could not be told. */
  send(state: PresenceState): Promise<void>
  /**
   * Whether someone is at this computer and would be shown a system notification, asked while
   * the window is not in use. Only the desktop app can say; absent, a window is active or away.
   */
  nearby?(): Promise<boolean>
  /** Calls fn when the network comes back; returns how to stop. */
  onOnline(fn: () => void): () => void
  setInterval(fn: () => void, ms: number): unknown
  clearInterval(t: unknown): void
}

/** A running report of this window's presence. */
export interface Reporter {
  stop(): void
  /**
   * Resolves once the server has been told everything there was to tell so far. What says a
   * request was seen waits for it: the server only believes that of a window it knows is in use.
   */
  settled(): Promise<void>
}

/**
 * Keeps the server told of this window's presence: on every change, and every RENEW_MS while
 * active or nearby. An away window says so once and then nothing.
 */
export function reportPresence(presence: Presence, env: ReportEnv): Reporter {
  let supported: boolean | undefined
  let want: PresenceState | undefined
  let sending: Promise<void> | undefined
  let renewal: unknown
  let stopped = false
  // What a window not in use last said: nearby is said again each time, away once.
  let idle: PresenceState | undefined

  // One report at a time, in order: an `active` still on its way must not land after the
  // `away` that follows it and leave a lease standing. Only the latest state is sent.
  const flush = async () => {
    while (want && !stopped) {
      if (supported === undefined) supported = await env.supported().catch(() => undefined)
      // An older server: nothing to report to, now or later. One that could not be asked is
      // asked again at the next renewal.
      if (!supported) break
      const state = want
      want = undefined
      // A report that fails is not retried here. An active or nearby one is sent again at the
      // next renewal; an away one is not needed, because the lease it would end runs out.
      await env.send(state).catch(() => {})
    }
  }
  const say = (state: PresenceState) => {
    if (supported === false) return
    want = state
    sending ??= flush().finally(() => (sending = undefined))
  }
  // Not in use: asks whether someone is at the computer all the same. That changes with no
  // event to say so (they stop typing, the screen locks), so it is asked again each renewal.
  const look = async () => {
    const near = await env.nearby!().catch(() => false)
    if (stopped || presence.active()) return
    const next = near ? 'nearby' : 'away'
    if (next === 'nearby' || idle !== 'away') say(next)
    idle = next
  }
  const renew = () => {
    // Works it out again first: after a sleep the idle time may have passed with no timer
    // having fired. If that changes it, the change is reported below, not a renewal.
    if (presence.check()) say('active')
    else if (env.nearby) void look()
  }
  const follow = (active: boolean) => {
    env.clearInterval(renewal)
    renewal = active || env.nearby ? env.setInterval(renew, RENEW_MS) : undefined
    idle = undefined
    if (active) say('active')
    else if (env.nearby) void look()
    else say('away')
  }
  const unchange = presence.onChange(follow)
  const unonline = env.onOnline(renew)
  if (presence.active()) follow(true)
  else if (env.nearby) {
    // A window that opens away has no lease to give up, but may have someone beside it.
    follow(false)
    idle = 'away'
  }
  return {
    stop() {
      stopped = true
      env.clearInterval(renewal)
      unchange()
      unonline()
    },
    settled: async () => {
      while (sending) await sending
    },
  }
}

function pageEnv(): PresenceEnv {
  return {
    visible: () => document.visibilityState === 'visible',
    focused: () => document.hasFocus(),
    now: () => Date.now(),
    listen(onInput, onWindow) {
      for (const e of INPUTS) window.addEventListener(e, onInput, { passive: true, capture: true })
      document.addEventListener('visibilitychange', onWindow)
      window.addEventListener('focus', onWindow)
      window.addEventListener('blur', onWindow)
      window.addEventListener('pageshow', onWindow)
      return () => {
        for (const e of INPUTS) window.removeEventListener(e, onInput, { capture: true })
        document.removeEventListener('visibilitychange', onWindow)
        window.removeEventListener('focus', onWindow)
        window.removeEventListener('blur', onWindow)
        window.removeEventListener('pageshow', onWindow)
      }
    },
    setTimer: (fn, ms) => setTimeout(fn, ms),
    clearTimer: (t) => clearTimeout(t as ReturnType<typeof setTimeout>),
  }
}

/** What the desktop app says of its window. */
export interface WindowWord {
  visible: boolean
  focused: boolean
}

/** How the page hears from the desktop app, so a test can stand in for it. */
export interface ShellEnv {
  /** Asks the app now; null when it cannot answer. */
  ask(): Promise<WindowWord | null>
  /** Calls fn when the app says the window changed; returns how to stop. */
  listen(fn: (w: WindowWord) => void): () => void
}

/**
 * The page as the desktop app sees it: showing and focused only when the app says so, whatever
 * the web view reports. Until the app has answered, the window counts as away, which leaves the
 * phone alerted. Input is still the page's own.
 *
 * The app says when its window changes. In case that is missed, the page also asks whenever the
 * web view notices something itself, and every RENEW_MS.
 */
export function desktopEnv(page: PresenceEnv, shell: ShellEnv): PresenceEnv {
  let word: WindowWord | undefined
  return {
    ...page,
    visible: () => word?.visible === true,
    focused: () => word?.focused === true,
    listen(onInput, onWindow) {
      let stopped = false
      const take = (w: WindowWord | null) => {
        if (!w || stopped) return
        const changed = !word || w.visible !== word.visible || w.focused !== word.focused
        word = { visible: w.visible, focused: w.focused }
        if (changed) onWindow()
      }
      const ask = () => void shell.ask().then(take, () => {})
      const unpage = page.listen(onInput, ask)
      const unshell = shell.listen(take)
      let timer: unknown
      const poll = () => {
        ask()
        timer = page.setTimer(poll, RENEW_MS)
      }
      poll()
      return () => {
        stopped = true
        page.clearTimer(timer)
        unpage()
        unshell()
      }
    },
  }
}

const CLIENT_KEY = 'outpost-presence-client'

/**
 * This window's name for its lease: made up once and kept, so a reload renews the same lease
 * and does not leave the old one standing. A browser tab keeps it for the tab's life; the
 * desktop app, which has one window, for good.
 */
export function clientId(store: Pick<Storage, 'getItem' | 'setItem'> | undefined): string {
  try {
    const kept = store?.getItem(CLIENT_KEY)
    if (kept) return kept
  } catch {
    // Storage is refused (private mode, a full disk): a name for this page load will do.
  }
  const id = crypto.randomUUID()
  try {
    store?.setItem(CLIENT_KEY, id)
  } catch {
    // As above.
  }
  return id
}

function serverEnv(nearby?: () => Promise<boolean>): ReportEnv {
  const kind = isDesktop ? 'desktop' : 'web'
  const client = clientId(isDesktop ? localStorage : sessionStorage)
  return {
    nearby: isDesktop ? nearby : undefined,
    supported: async () => (await features())?.presence === true,
    async send(state) {
      // Signing out hides the page on its way to the identity provider, and asking for a token
      // then would send the page elsewhere. The lease is left to run out.
      if (!me()) throw new Error('signed out')
      const res = await api('/api/v1/presence', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        // seen: this client tells the server which requests it showed (alerts.ts), so the
        // server may wait for that word before it alerts the phone. notices: it shows what a
        // session's agent sends the person itself (session/operatorNotice.ts).
        body: JSON.stringify({ client, kind, state, seen: true, notices: true }),
        // Closing the tab hides it first, and that last `away` must outlive the page.
        keepalive: true,
      })
      if (!res.ok) throw new Error(`the server answered ${res.status}`)
    },
    onOnline(fn) {
      window.addEventListener('online', fn)
      return () => window.removeEventListener('online', fn)
    },
    setInterval: (fn, ms) => setInterval(fn, ms),
    clearInterval: (t) => clearInterval(t as ReturnType<typeof setInterval>),
  }
}

let page: Presence | undefined

/** This page's presence, tracked from the first time it is asked for. */
export function presence(): Presence {
  return (page ??= trackPresence(isDesktop ? desktopEnv(pageEnv(), { ask: desktopWindow, listen: onDesktopWindow }) : pageEnv()))
}

let reporter: Reporter | undefined

/**
 * Starts telling the server of this page's presence. Call once the person is signed in. In
 * the desktop app, `nearby` says whether someone is at the computer and would be shown a
 * system notification (session/desktopNotice.ts).
 */
export function startPresence(nearby?: () => Promise<boolean>) {
  if (reporter || typeof document === 'undefined') return
  reporter = reportPresence(presence(), serverEnv(nearby))
}

/** Resolves once the server knows this page's presence as it is now (Reporter.settled). */
export function presenceSettled(): Promise<void> {
  return reporter?.settled() ?? Promise.resolve()
}
