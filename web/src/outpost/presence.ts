// Whether a person is using this app right now.
//
// Phone alerts are held back while someone is using an app, since they see the request there.
// An open socket does not mean that: a tab left in the background, or the desktop app sitting in
// the tray, would hold alerts back for as long as it stayed open. So each client says: in use
// while its window is showing and has had input lately, away otherwise. Machines are told when
// that changes (client.presence, sent from hosts.ts).

/** How long without input before a showing window counts as away. */
export const IDLE_MS = 2 * 60 * 1000

const INPUTS = ['pointerdown', 'pointermove', 'keydown', 'wheel', 'touchstart'] as const

/** What the tracker needs of the page, so a test can stand in for it. */
export interface PresenceEnv {
  visible(): boolean
  now(): number
  /** Listens for input and for the window showing or hiding; returns how to stop. */
  listen(onInput: () => void, onVisibility: () => void): () => void
  setTimer(fn: () => void, ms: number): unknown
  clearTimer(t: unknown): void
}

export interface Presence {
  active(): boolean
  /** Calls fn each time active() changes; returns how to stop. */
  onChange(fn: (active: boolean) => void): () => void
  stop(): void
}

export function trackPresence(env: PresenceEnv): Presence {
  let lastInput = env.now()
  let active = env.visible()
  let timer: unknown
  const listeners = new Set<(active: boolean) => void>()

  const evaluate = () => {
    env.clearTimer(timer)
    const idleFor = env.now() - lastInput
    const next = env.visible() && idleFor < IDLE_MS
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
      if (env.visible()) lastInput = env.now()
      evaluate()
    },
  )
  evaluate()
  return {
    active: () => active,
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

function pageEnv(): PresenceEnv {
  return {
    visible: () => document.visibilityState === 'visible',
    now: () => Date.now(),
    listen(onInput, onVisibility) {
      for (const e of INPUTS) window.addEventListener(e, onInput, { passive: true, capture: true })
      document.addEventListener('visibilitychange', onVisibility)
      window.addEventListener('focus', onVisibility)
      return () => {
        for (const e of INPUTS) window.removeEventListener(e, onInput, { capture: true })
        document.removeEventListener('visibilitychange', onVisibility)
        window.removeEventListener('focus', onVisibility)
      }
    },
    setTimer: (fn, ms) => setTimeout(fn, ms),
    clearTimer: (t) => clearTimeout(t as ReturnType<typeof setTimeout>),
  }
}

let page: Presence | undefined

/** This page's presence, tracked from the first time it is asked for. */
export function presence(): Presence {
  return (page ??= trackPresence(pageEnv()))
}
