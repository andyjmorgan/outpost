// Requests waiting out of view: a strip at the top of every page, and a toast the moment
// one starts waiting. Only a visible request control takes its request out of the strip.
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
import { onOperatorNotice, useActivity, type ActivityRow } from './activity'
import { rowKey } from './rowKey'
import { isDesktop, onDesktopOpen, withdrawDesktopNotice } from '../desktop'
import { notifyNearby } from './desktopNotice'
import { alertSeen, alertSeenOnArrival } from '../outpost/alerts'
import { presence } from '../outpost/presence'
import { describeNotice, showOperatorNotice } from './operatorNotice'
import { rememberNote } from './notes'
import { showAttention } from './attentionBadge'
import { requestIsVisible, requestKey, useVisibleRequests } from './requestVisibility'

const keyOf = (r: ActivityRow) => r.hostId + '\n' + r.session.id
const pathOf = (r: ActivityRow) => chatPath(r.hostId, r.session, r.session.pendingRequest?.id)
const toastId = (key: string) => 'needs-you\n' + key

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
  const visible = useVisibleRequests()
  const shownRequest = (r: ActivityRow) => !!r.session.pendingRequest && visible.has(requestKey(r.hostId, r.session.id, r.session.pendingRequest.id))
  const waiting = rows.filter((r) => needsYou(r.session) && !r.session.archivedAt && !shownRequest(r))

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
    const still = () => seen.current?.get(key) === state && (!arriving || (!!request && requestIsVisible(requestKey(r.hostId, r.session.id, request))))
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
      // The parent may be open while the request is in an unopened sub-agent.
      let shown = shownRequest(r)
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
        // One system notification per session: a second request replaces the first.
        const id = rowKey(r)
        void notifyNearby({ id, title: r.title, body: `Needs you · ${r.machine}`, path: pathOf(r) }).then((up) => {
          if (!up) return
          // Answered while the app was being asked: take it straight back.
          if (seen.current?.get(key)?.startsWith('waiting')) noticed.current.set(key, id)
          else void withdrawDesktopNotice(id)
        })
      }
    }
    seen.current = now
  }, [rows, loaded, navigate, visible])
  // Only an actual request control on screen acknowledges arrival, including on a child canvas.
  useEffect(() => {
    if (!open || !loaded) return
    const r = rowsNow.current.find((x) => keyOf(x) === open)
    const state = seen.current?.get(open)
    if (r && state && shownRequest(r) && !r.session.archivedAt) {
      toast.dismiss(toastId(open))
      tellSeen(r, state, true)
    }
  }, [open, loaded, visible])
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
        const row = n.sessionId ? rowsNow.current.find((x) => x.hostId === n.hostId && x.session.id === n.sessionId) : undefined
        const described = describeNotice(n, row && { title: row.title, path: chatPath(row.hostId, row.session) })
        rememberNote({ id: n.id, title: described.title, body: described.body, steer: described.steer, path: described.path, machine: n.machine, at: n.at })
        showOperatorNotice(n, {
          active: () => presence().active(),
          desktop: isDesktop,
          session: (hostId, id) => {
            const r = rowsNow.current.find((x) => x.hostId === hostId && x.session.id === id)
            return r && { title: r.title, path: chatPath(r.hostId, r.session) }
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
              if (!note.requestId) void alertSeenOnArrival(note.hostId, note.sessionId, undefined, () => true)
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
        {waiting.length > 1 && <span className="text-[11px] font-semibold tabular-nums text-warning">+{waiting.length - 1}</span>}
        <span className="font-medium">Needs you</span>
        <ChevronRight className="size-3.5" />
      </span>
    </Link>
  )
}
