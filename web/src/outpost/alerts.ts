// Telling the server that the person was shown a request.
//
// While someone is using an app, the server holds a request's phone alert for a few seconds
// (docs/contract.md, "Alerts seen in an app"). The app that shows the request says so, and the
// phone stays quiet. An app nobody is looking at says nothing, so the phone is alerted.

import { api, me } from '../auth'
import { features } from '../features'
import { presence, presenceSettled } from './presence'

/**
 * How long word that a request is on screen waits for the person to come to the window. The
 * server waits 20 seconds after a system notification before it alerts the phone; past that
 * there is nothing left to hold back.
 */
export const COMING_MS = 20_000

/** What reporting needs around it, so a test can stand in for it. */
export interface SeenEnv {
  /** Whether the person is using this page right now. */
  active(): boolean
  /**
   * Resolves once the server knows this page is in use. It believes a request was seen only of
   * a page it knows that of, and a page just come to has not said so yet.
   */
  told(): Promise<void>
  /** Resolves true when the page comes into use, or false after `ms` without that. */
  untilActive(ms: number): Promise<boolean>
  /** Whether the server takes presence at all; an older one has nothing to tell. */
  supported(): Promise<boolean>
  send(body: { host: string; session: string; request?: string }): Promise<void>
}

const appEnv: SeenEnv = {
  active: () => presence().active(),
  told: presenceSettled,
  untilActive: (ms) =>
    new Promise((resolve) => {
      const done = (active: boolean) => {
        clearTimeout(timer)
        stop()
        resolve(active)
      }
      const stop = presence().onChange((active) => active && done(true))
      const timer = setTimeout(() => done(false), ms)
    }),
  supported: async () => (await features())?.presence === true,
  async send(body) {
    if (!me()) return
    await api('/api/v1/alerts/seen', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    })
  },
}

/**
 * Says the person was shown what `session` on machine `host` is asking, if they are using this
 * page. Call it when the request is on screen. Says whether it told the server; a failure is
 * left alone, since the phone is then alerted.
 */
export async function alertSeen(host: string, session: string, request?: string, env: SeenEnv = appEnv): Promise<boolean> {
  if (!env.active()) return false
  try {
    if (!(await env.supported())) return false
    await env.told()
    // They may have left while the server was asked.
    if (!env.active()) return false
    await env.send(request ? { host, session, request } : { host, session })
    return true
  } catch {
    return false
  }
}

/**
 * As alertSeen, for a request that is on screen in a window the person may be on their way to:
 * the session is the one open, or they clicked its system notification, and the window is
 * coming forward. Waits a while for the page to be in use, then says so if `still` holds
 * (the request has not been answered or replaced meanwhile).
 */
export async function alertSeenOnArrival(host: string, session: string, request: string | undefined, still: () => boolean, env: SeenEnv = appEnv): Promise<boolean> {
  if (!env.active() && !(await env.untilActive(COMING_MS))) return false
  if (!still()) return false
  return alertSeen(host, session, request, env)
}
