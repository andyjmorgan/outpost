// Sessions waiting on you elsewhere: a strip at the top of every page, and a toast the moment
// one starts waiting. The session open on screen is left out; its own request is held above
// its composer.
//
// A request that comes up while you are using the app is reported to the server as seen
// (outpost/alerts.ts), so your phone stays quiet.
//
// In the desktop app, one that starts waiting while you are at the computer but not in Outpost
// also raises a system notification (desktopNotice.ts). Clicking it opens the session.

import { chatPath, needsYou } from '../outpost/sessions'
import { useEffect, useRef } from 'react'
import { Link, matchPath, useLocation, useNavigate } from 'react-router-dom'
import { ChevronRight } from 'lucide-react'
import { toast } from 'sonner'
import { useActivity, type ActivityRow } from './activity'
import { isDesktop, onDesktopOpen, withdrawDesktopNotice } from '../desktop'
import { notifyNearby } from './desktopNotice'
import { alertSeen, alertSeenOnArrival } from '../outpost/alerts'
import { presence } from '../outpost/presence'
import { onOperatorNotice } from './activity'
import { showOperatorNotice } from './operatorNotice'
import { showAttention } from './attentionBadge'

const keyOf = (r: ActivityRow) => r.hostId + '\n' + r.session.id
const pathOf = (r: ActivityRow) => chatPath(r.hostId, r.session)
const toastId = (key: string) => 'needs-you\n' + key
// One system notification per session: a second request replaces the first.
const noticeId = (r: ActivityRow) => r.hostId + '/' + r.session.id

/** The session on screen, as hostId + '\n' + sessionId. */
function useOpenSession() {
  const path = useLocation().pathname
  const m = matchPath('/machines/:hostId/sessions/:sessionId', path) ?? matchPath('/agents/:hostId/:sessionId', path)
  return m ? m.params.hostId + '\n' + m.params.sessionId : ''
}

export function NeedsYou() {
  const { rows, loaded } = useActivity()
  const open = useOpenSession()
  const navigate = useNavigate()
  const waiting = rows.filter((r) => needsYou(r.session) && !r.session.archivedAt && keyOf(r) !== open)

  // A toast only for a change seen happening: not for what was already waiting when the page
  // opened or a machine came into view, and once per request however often the session flips.
  const seen = useRef<Map<string, string> | null>(null)
  const told = useRef(new Set<string>())
  const toldNearby = useRef(new Set<string>())
  const toldServer = useRef(new Set<string>())
  // The sessions with a system notification up, by key, to take back once answered.
  const noticed = useRef(new Map<string, string>())
  const openNow = useRef(open)
  openNow.current = open
  const rowsNow = useRef(rows)
  rowsNow.current = rows
  // Tells the server the person was shown a request, once per request, so it leaves the phone
  // alone. `arriving`: the request is on screen in a window they may be on their way to (the
  // session is the one open, and the window is in the tray or was just brought forward).
  const tellSeen = (r: ActivityRow, state: string, arriving: boolean) => {
    const key = keyOf(r)
    if (toldServer.current.has(state + key)) return
    toldServer.current.add(state + key)
    const request = r.session.pendingRequest?.id
    const still = () => seen.current?.get(key) === state
    void (arriving ? alertSeenOnArrival(r.hostId, r.session.id, request, still) : alertSeen(r.hostId, r.session.id, request)).then((said) => {
      // Nobody was here to see it. It may be said yet, if they open the session.
      if (!said) toldServer.current.delete(state + key)
    })
  }
  useEffect(() => {
    if (!loaded) return
    const before = seen.current
    const now = new Map<string, string>()
    for (const r of rows) {
      const key = keyOf(r)
      const s = r.session
      const state = needsYou(s) ? 'waiting\n' + (s.pendingRequest?.id ?? s.updatedAt) : s.status
      now.set(key, state)
      const was = before?.get(key)
      if (!needsYou(s)) {
        if (was?.startsWith('waiting')) toast.dismiss(toastId(key))
        const up = noticed.current.get(key)
        if (up) {
          noticed.current.delete(key)
          void withdrawDesktopNotice(up)
        }
        continue
      }
      if (was === undefined || was === state || s.archivedAt) continue
      // The session on screen shows its own request, above its composer.
      let shown = key === openNow.current
      if (!shown && !told.current.has(state + key)) {
        told.current.add(state + key)
        toast(r.title, {
          id: toastId(key),
          description: `Needs you · ${r.machine}`,
          duration: 8000,
          icon: <span aria-hidden className="size-2 animate-pulse rounded-full bg-warning" />,
          action: { label: 'Open', onClick: () => navigate(pathOf(r)) },
        })
        shown = true
      }
      // Shown just now: if someone is here to see it, the server leaves the phone alone.
      if (shown) tellSeen(r, state, key === openNow.current)
      // The session on screen gets no toast, but its window may be in the tray, so it is not
      // left out here: nothing is shown while the app is in use.
      if (isDesktop && !toldNearby.current.has(state + key)) {
        toldNearby.current.add(state + key)
        const id = noticeId(r)
        void notifyNearby({ id, title: r.title, body: `Needs you · ${r.machine}`, path: pathOf(r) }).then((up) => {
          if (!up) return
          // Answered while the app was being asked: take it straight back.
          if (seen.current?.get(key)?.startsWith('waiting')) noticed.current.set(key, id)
          else void withdrawDesktopNotice(id)
        })
      }
    }
    seen.current = now
  }, [rows, loaded, navigate])
  // Opening the session answers its toast.
  useEffect(() => {
    if (open) toast.dismiss(toastId(open))
  }, [open])
  // And puts its request on screen, however they came to it: the strip, a toast, or a system
  // notification, whose click brings the window forward a moment after.
  useEffect(() => {
    if (!open || !loaded) return
    const r = rowsNow.current.find((x) => keyOf(x) === open)
    const state = seen.current?.get(open)
    if (r && state && needsYou(r.session) && !r.session.archivedAt) tellSeen(r, state, true)
  }, [open, loaded])
  // What is waiting, counted where it shows without Outpost in front: the tab's title, and the
  // tray icon. The session on screen counts: the window may be behind another, or in the tray.
  const waitingCount = rows.filter((r) => needsYou(r.session) && !r.session.archivedAt).length
  useEffect(() => {
    if (loaded) showAttention(waitingCount)
  }, [loaded, waitingCount])
  // Signed out, nothing is waiting on this page.
  useEffect(() => () => showAttention(0), [])
  // A notice a session's agent sent the person itself (notify_operator). One shown as a system
  // notification is kept by the path its click opens: the click is the person seeing it.
  const noted = useRef(new Map<string, { hostId: string; sessionId: string; requestId?: string }>())
  useEffect(
    () =>
      onOperatorNotice((n) => {
        showOperatorNotice(n, {
          active: () => presence().active(),
          desktop: isDesktop,
          session: (hostId, id) => {
            const r = rowsNow.current.find((x) => x.hostId === hostId && x.session.id === id)
            return r && { title: r.title, path: pathOf(r) }
          },
          toast: ({ id, title, text, steer, path }) =>
            toast(title, {
              id: 'notice\n' + id,
              description: text,
              duration: steer ? 12000 : 8000,
              icon: steer ? <span aria-hidden className="size-2 animate-pulse rounded-full bg-warning" /> : undefined,
              action: path ? { label: 'Open', onClick: () => navigate(path) } : undefined,
            }),
          seen: (hostId, sessionId, requestId) => void alertSeen(hostId, sessionId, requestId),
          nearby: (notice, n) =>
            void notifyNearby(notice).then((up) => {
              if (up && n.sessionId) noted.current.set(notice.path, { hostId: n.hostId, sessionId: n.sessionId, requestId: n.requestId })
            }),
        })
      }),
    [navigate],
  )
  // A click on a system notification brings the window forward and comes here for the session.
  useEffect(
    () =>
      isDesktop
        ? onDesktopOpen((path) => {
            const note = noted.current.get(path)
            if (note) {
              noted.current.delete(path)
              void alertSeenOnArrival(note.hostId, note.sessionId, note.requestId, () => true)
            }
            navigate(path)
          })
        : undefined,
    [navigate],
  )

  const first = waiting[0]
  // Toasts drop below the strip rather than cover it.
  const strip = !!first
  useEffect(() => {
    if (!strip) return
    document.documentElement.style.setProperty('--toast-top', '84px')
    return () => void document.documentElement.style.removeProperty('--toast-top')
  }, [strip])
  if (!first) return null
  return (
    <Link
      to={pathOf(first)}
      data-needs-you={waiting.length}
      className="flex h-8 shrink-0 animate-menu-in items-center gap-2 border-b border-warning/20 bg-warning/10 px-3 text-xs transition-colors hover:bg-warning/15 md:px-5"
    >
      <span aria-hidden className="size-1.5 shrink-0 animate-pulse rounded-full bg-warning" />
      <span className="min-w-0 truncate font-semibold">{first.title}</span>
      <span className="min-w-0 shrink-[2] truncate text-muted-foreground">{first.machine}</span>
      <span className="ml-auto flex shrink-0 items-center gap-1 text-warning">
        {waiting.length > 1 && <span className="rounded-full bg-warning/15 px-1.5 py-px text-[10.5px] font-semibold tabular-nums">+{waiting.length - 1}</span>}
        <span className="font-medium">Needs you</span>
        <ChevronRight className="size-3.5" />
      </span>
    </Link>
  )
}
