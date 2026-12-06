// How many sessions are waiting on the person, shown where they can see it without looking at
// Outpost: in the tab's title in a browser, and as a dot on the tray icon in the desktop app.

import { isDesktop, setDesktopAttention } from '../desktop'

const NAME = 'Outpost'

/** The page's title while `waiting` sessions need the person. */
export const badgeTitle = (waiting: number) => (waiting > 0 ? `(${waiting}) ${NAME}` : NAME)

let shown = -1

/** Shows how many sessions are waiting. Cheap to call with the same number again. */
export function showAttention(waiting: number) {
  if (waiting === shown) return
  shown = waiting
  if (typeof document !== 'undefined') document.title = badgeTitle(waiting)
  if (isDesktop) void setDesktopAttention(waiting)
}
