// Telling the server that the person was shown a request.
//
// While someone is using an app, the server holds a request's phone alert for a few seconds
// (docs/contract.md, "Alerts seen in an app"). The app that shows the request says so, and the
// phone stays quiet. An app nobody is looking at says nothing, so the phone is alerted.

import { api, me } from '../auth'
import { features } from '../features'
import { presence } from './presence'

/** What reporting needs around it, so a test can stand in for it. */
export interface SeenEnv {
  /** Whether the person is using this page right now. */
  active(): boolean
  /** Whether the server takes presence at all; an older one has nothing to tell. */
  supported(): Promise<boolean>
  send(body: { host: string; session: string; request?: string }): Promise<void>
}

const appEnv: SeenEnv = {
  active: () => presence().active(),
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
    // They may have left while the server was asked.
    if (!env.active()) return false
    await env.send(request ? { host, session, request } : { host, session })
    return true
  } catch {
    return false
  }
}
