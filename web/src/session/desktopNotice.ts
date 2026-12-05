// System notifications from the desktop app, for a session that needs an answer while the
// person is at this computer but not in Outpost: the app is in the tray or behind another
// window. In the app they see the toast; away from the computer the phone has it, and a
// notification nobody saw would only be waiting on their return.
//
// Only for requests that need a decision (an approval, a question). A session that finished or
// failed is in the list when they look.
//
// The phone is alerted as before: showing this holds nothing back.

import { allowDesktopNotices, desktopWindow, isDesktop, showDesktopNotice, type DesktopNotice, type DesktopWindow } from '../desktop'
import { presence } from '../outpost/presence'

/** How lately the keyboard or mouse must have been used, in any app, for someone to be at the computer. */
export const NEARBY_SECONDS = 60

const KEY = 'outpost-desktop-notifications'

/** Whether this computer shows them: on unless switched off in Preferences. Kept on the computer. */
export function desktopNoticesOn(): boolean {
  try {
    return localStorage.getItem(KEY) !== 'off'
  } catch {
    return true
  }
}

export function setDesktopNotices(on: boolean) {
  try {
    if (on) localStorage.removeItem(KEY)
    else localStorage.setItem(KEY, 'off')
  } catch {
    // Storage is refused: the switch lasts as long as the page.
  }
}

/**
 * Whether someone is at this computer and can be shown a notification: the screen is unlocked,
 * the keyboard or mouse was used in the last minute, and the system lets the app notify. Where
 * the system cannot say when it last had input, nobody is taken to be there.
 */
export function nearby(w: DesktopWindow | null): boolean {
  return !!w && !w.locked && w.notifications && typeof w.idleSeconds === 'number' && w.idleSeconds < NEARBY_SECONDS
}

/** What showing one needs around it, so a test can stand in for it. */
export interface NoticeEnv {
  desktop: boolean
  on(): boolean
  /** Whether the person is using Outpost right now. */
  active(): boolean
  window(): Promise<DesktopWindow | null>
  show(n: DesktopNotice): Promise<boolean>
}

const appEnv: NoticeEnv = {
  desktop: isDesktop,
  on: desktopNoticesOn,
  active: () => presence().active(),
  window: desktopWindow,
  show: showDesktopNotice,
}

/** Shows a system notification if the person is at the computer and not in Outpost. Says whether it did. */
export async function notifyNearby(n: DesktopNotice, env: NoticeEnv = appEnv): Promise<boolean> {
  if (!env.desktop || !env.on() || env.active()) return false
  if (!nearby(await env.window())) return false
  // They may have come to the window while the app was asked.
  if (env.active()) return false
  return env.show(n)
}

/** Asks the system for leave to notify, once the person is signed in, unless they switched it off. */
export function startDesktopNotices() {
  if (isDesktop && desktopNoticesOn()) void allowDesktopNotices()
}
