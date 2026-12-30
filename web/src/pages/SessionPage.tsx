import { useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { Link, useLocation, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { ArrowDown, ArrowUp, Bug, ChevronLeft, CircleCheck, CornerDownLeft, Ellipsis, FilePen, FolderGit2, FolderOpen, GitBranch, GitFork, Info, ListCollapse, ListTree, LoaderCircle, Mail, Pencil, Plus, RefreshCw, RotateCcw, Square, Star, Trash2, X } from 'lucide-react'
import { toast } from 'sonner'
import { Button } from '../ui/components/button'
import { MobileMenuContext } from '../components/PageHeader'
import { Callout } from '../components/Callout'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '../ui/components/dropdown-menu'
import { Input } from '../ui/components/input'
import { HarnessIcon, SessionIcon, harnessName } from '../components/HarnessIcon'
import { StatusPill, type Tone } from '../components/StatusPill'
import { chatPath, command, forkPoints, refusal, SessionView, type Answer, type CommandArgs, type Item, type Session, type SessionStatus } from '../outpost/sessions'
import { isUnreadWorker, markSessionRead, markSessionUnread } from '../outpost/inbox'
import { useFeature } from '../features'
import { setAgentFavorite } from '../agents/profiles'
import { canEditAgent, useAgentEditor } from '../agents/useAgentEditor'
import { useActivity } from '../session/activity'
import { useSessionGroups } from '../session/GroupDialogs'
import { MoveToGroup } from '../session/SessionRowMenu'
import { listModels } from '../outpost/catalog'
import { connect } from '../outpost/hosts'
import { accountSubject, useAwaitingSignIn } from '../auth'
import { removeSessionWorktree, sessionWorktree } from '../outpost/sessionCleanup'
import { useAttachments } from '../session/useAttachments'
import { imagesIn } from '../session/attachments'
import { useLingeringSetup, WorktreePreparation } from '../session/WorktreePreparation'
import { Conversation, endsInLiveRun } from '../session/Conversation'
import { McpAppHostContext } from '../session/McpAppView'
import type { McpAppHost } from '../session/mcpApp'
import { SessionSenders } from '../session/senders'
import { ForkDialog } from '../session/ForkDialog'
import { Agents } from '../session/Agents'
import { AgentNavigation, taskCard, type AgentSelection } from '../session/SubagentCard'
import { SubagentCanvas } from '../session/SubagentCanvas'
import { useSessionWork } from '../session/sessionWork'
import { ChangesList, ChangesPanel } from '../session/ChangesPanel'
import { SidePane, useSidePane, type PaneTab } from '../session/SidePane'
import { sessionArtifacts } from '../session/artifactRow'
import { ArtifactPreview, type Previewed } from '../session/ArtifactPreview'
import { ArtifactsPanel } from '../session/ArtifactsPanel'
import { useWireCapture, WireDebug } from '../session/WireDebug'
import { PaneTerminal } from '../session/PaneTerminal'
import { useGit } from '../session/git'
import { effortLabel, modeOf, SessionSettings } from '../session/SessionSettings'
import { FolderPanel } from './FolderPanel'
import { fileActions } from './FileActions'
import { CommandField } from '../session/CommandField'
import { SessionSheet } from '../session/SessionSheet'
import { FailureNote, type Ctx } from '../session/controls'
import { PinnedRequest } from '../session/PinnedRequest'
import { cn, DESKTOP, tilde, useMedia } from '../lib'
import { savePreferences, usePreferences } from '../preferences'
import { useHost } from './useHost'
import { childRoute, offeredRoute, relayStatus } from '../session/subagentRoute'
import { requestTarget } from '../session/requestTarget'
import { RequestLocation } from '../session/requestVisibility'
import { readingKey } from '../session/readingPosition'
import { useConversationReading } from '../session/useConversationReading'

export const SESSION_STATUS: Record<SessionStatus, { tone: Tone; label: string }> = {
  idle: { tone: 'muted', label: 'Idle' },
  starting: { tone: 'info', label: 'Starting' },
  running: { tone: 'accent', label: 'Working' },
  waiting: { tone: 'warning', label: 'Needs you' },
  failed: { tone: 'danger', label: 'Failed' },
}

const leaf = (path: string) => path.replace(/\/+$/, '').split('/').pop() || path
export const sessionTitle = (s: Pick<Session, 'title' | 'cwd' | 'preparation'>) => s.title || s.preparation?.branch || leaf(s.cwd) || 'Untitled session'

// What is being written in each session, kept for as long as the page is open so that going to
// another session and back finds it as it was. A message being sent is held here too, with the
// ids it was sent under: sending the same thing again after a failure is then the same command,
// which the machine carries out once however many times it arrives.
type Composer = { draft: string; reloadId?: string; sending?: { key: string; id: string; messageId: string } }
const composers = new Map<string, Composer>()
const composerOf = (key: string) => {
  let c = composers.get(key)
  if (!c) composers.set(key, (c = { draft: '' }))
  return c
}

/** One page per session: moving to another session starts a fresh one, with nothing carried over. */
export function SessionRoute() {
  const { hostId, sessionId } = useParams() as { hostId: string; sessionId: string }
  return <SessionPage key={hostId + '\n' + sessionId} />
}

// The last context reading seen for each session. A session update can arrive without one (a
// restart, a reconnect, an agent that reports it only after a turn), and the wheel should keep
// showing what was last known rather than vanish.
const CONTEXT_KEY = 'outpost-context'
type ContextUsage = { used: number; window: number }
function lastContext(sessionId: string, now: ContextUsage | null | undefined): ContextUsage | undefined {
  let all: Record<string, ContextUsage & { at: number }> = {}
  try {
    all = JSON.parse(localStorage.getItem(CONTEXT_KEY) ?? '{}')
  } catch {
    // Unreadable or blocked storage: only this page's reading counts.
  }
  if (now && now.window > 0) {
    const was = all[sessionId]
    if (!was || was.used !== now.used || was.window !== now.window) {
      all[sessionId] = { used: now.used, window: now.window, at: Date.now() }
      // Keep the hundred most recent sessions.
      const keep = Object.entries(all).sort((a, b) => b[1].at - a[1].at).slice(0, 100)
      try {
        localStorage.setItem(CONTEXT_KEY, JSON.stringify(Object.fromEntries(keep)))
      } catch {
        // Full or blocked: the reading still shows now.
      }
    }
    return now
  }
  const was = all[sessionId]
  return was && was.window > 0 ? { used: was.used, window: was.window } : undefined
}

function SessionPage() {
  const mobileMenu = useContext(MobileMenuContext)
  const params = useParams() as { hostId?: string; sessionId?: string }
  const hostId = params.hostId ?? ''
  const sessionId = params.sessionId ?? ''
  const inboxOn = useFeature('inbox')
  const appsOn = useFeature('mcp_apps')
  const location = useLocation()
  const [search, setSearch] = useSearchParams()
  const linkedRequest = search.get('request') || undefined
  const composer = composerOf(hostId + '\n' + sessionId)
  const host = useHost(hostId)
  const signingIn = useAwaitingSignIn()
  // The view outlives a connection: when the machine comes back it asks only for what it missed.
  const view = useMemo(() => new SessionView(sessionId), [sessionId])
  const conn = host.status === 'ready' ? host.conn : undefined
  const machine = host.status === 'ready' ? host.info.host : undefined
  const fileOps = fileActions(host.status === 'ready' ? host.info.scopes : undefined, machine?.capabilities)
  const home = machine?.home ?? ''
  useEffect(() => {
    if (conn) view.attach(conn)
    return () => view.dispose()
  }, [conn, view])

  const snap = useSyncExternalStore(view.subscribe, view.getSnapshot)
  const canSteer = host.status === 'ready' && host.info.scopes.includes('steer')
  const online = host.status === 'ready'
  const { session, items } = snap
  const [draft, setDraftState] = useState(composer.draft)
  const setDraft = (text: string) => {
    composer.draft = text
    setDraftState(text)
  }
  const [sending, setSending] = useState(false)
  const [reloading, setReloading] = useState(false)
  // The changes panel: what is uncommitted (true), or one commit a git step made.
  // A commit is read where its command ran, when the agent said so.
  const [changes, setChanges] = useState<boolean | { sha: string; subject?: string; cwd?: string }>(false)
  // The artifacts this session made on claude.ai, and the one whose source is being previewed.
  // Only with Claude artifacts on in Labs; otherwise such a call is an ordinary step.
  const artifactsOn = useFeature('claude_artifacts')
  const artifacts = useMemo(() => (artifactsOn ? sessionArtifacts(items) : []), [items, artifactsOn])
  const [previewed, setPreviewed] = useState<Previewed | null>(null)
  const openCommit = useCallback((sha: string, subject?: string, cwd?: string) => setChanges({ sha, subject, cwd }), [])
  const [files, setFiles] = useState(false)
  // Showing the Changes tab reads the folder again: the terminal may have changed it.
  const [gitNonce, setGitNonce] = useState(0)
  // Read again whenever the session moves: a turn ending, a step finishing.
  const git = useGit(session?.preparation ? undefined : conn, snap.session?.cwd, `${snap.session?.updatedAt ?? ''}:${snap.items.length}:${gitNonce}`)
  const workspace = {
    machine: machine?.hostname || hostId,
    os: machine?.os,
    branch: git ? git.branch : session?.git?.branch,
    repository: git?.isRepo === false ? undefined : git?.mainWorktree || session?.git?.repo || git?.root,
  }
  const [sheet, setSheet] = useState(false)
  // On a desktop the details, changes, files and agents sit in a pane of their own, as long as
  // it fits beside the conversation; otherwise they open as sheets, as on a phone.
  const wide = useMedia(DESKTOP)
  const [paneFits, setPaneFits] = useState(true)
  const desktop = wide && paneFits
  const [selected, setSelected] = useState<AgentSelection | null>(null)
  const side = useSidePane()
  // Once this browser may open a terminal here, the tab stays through a dropped connection: its
  // shell lives on the machine, and the view rejoins it.
  const [canTerminal, setCanTerminal] = useState(false)
  if (!canTerminal && host.status === 'ready' && host.info.scopes.includes('terminal')) setCanTerminal(true)
  // Images sent with messages are on the machine; each is read once and kept for the page.
  const loopback = useCallback(
    async (port: number, pathAndQuery: string) => (await (await connect(hostId)).call('http.loopbackGet', { port, pathAndQuery }, 30000)).status,
    [hostId],
  )
  const images = useRef(new Map<string, Promise<string>>())
  const where = useRef({ home: '', cwd: '' })
  where.current = { home, cwd: snap.session?.cwd ?? '' }
  const loadImage = useCallback(
    (given: string) => {
      // An agent may name a file by its place in the session's folder or in the home folder.
      const { home, cwd } = where.current
      const path = given.startsWith('~/') ? home + given.slice(1) : given.startsWith('/') ? given : `${cwd.replace(/\/+$/, '')}/${given.replace(/^\.\//, '')}`
      let hit = images.current.get(path)
      if (!hit && conn) {
        hit = conn
          .call('files.read', { path, encoding: 'base64', maxBytes: 8 << 20, allowOutsideHome: true }, 60000)
          .then(async (r) => {
            if (!r.exists) throw new Error('gone')
            const bytes = Uint8Array.from(atob(r.content), (c) => c.charCodeAt(0))
            const ext = path.split('.').pop()?.toLowerCase() ?? ''
            const type = { png: 'image/png', webp: 'image/webp', gif: 'image/gif', svg: 'image/svg+xml', avif: 'image/avif' }[ext] ?? 'image/jpeg'
            return URL.createObjectURL(new Blob([bytes], { type }))
          })
        hit.catch(() => images.current.get(path) === hit && images.current.delete(path))
        images.current.set(path, hit)
      }
      return hit ?? Promise.reject(new Error('offline'))
    },
    [conn],
  )
  // Each image read is an object URL; they go with the page.
  useEffect(() => {
    const cache = images.current
    return () => {
      for (const hit of cache.values()) void hit.then(URL.revokeObjectURL, () => {})
      cache.clear()
    }
  }, [])
  const box = useRef<HTMLDivElement>(null)
  const [boxWidth, setBoxWidth] = useState(320)
  useLayoutEffect(() => {
    const el = box.current
    if (!el || wide) return
    const update = () => setBoxWidth(el.clientWidth)
    update()
    const observer = new ResizeObserver(update)
    observer.observe(el)
    return () => observer.disconnect()
  }, [wide])
  // The model by the name its agent gives it ("Opus 5.5"), not its id.
  const [modelNames, setModelNames] = useState<Record<string, string>>({})
  const harness = snap.session?.harness
  const profile = snap.session?.profile
  useEffect(() => {
    if (!conn || !harness) return
    let live = true
    listModels(hostId, harness, profile).then(
      (r) => live && setModelNames(Object.fromEntries(r.models.map((m) => [m.id, m.label]))),
      () => {},
    )
    return () => {
      live = false
    }
  }, [conn, hostId, harness, profile])
  const modelName = snap.session?.model ? (modelNames[snap.session.model] ?? snap.session.model) : ''
  const measure = useRef<CanvasRenderingContext2D | null>(null)
  const { attachments, unattach, picker, attach } = useAttachments(session?.preparation ? undefined : conn, home, sessionId)
  const prefs = usePreferences()
  const debugEnabled = prefs.wireDebug === true
  const [debugSheet, setDebugSheet] = useState(false)
  const debugUnavailable = useWireCapture(host, sessionId, debugEnabled)
  const debugPanel = (shown: boolean) => <WireDebug sessionId={sessionId} conn={conn} shown={shown} unavailable={debugUnavailable} />
  // Messages sent while the agent works wait for the turn to end, rather than steering into it.
  const queueing = prefs.followUp === 'queue'
  const [renaming, setRenaming] = useState<string | null>(null)
  // Move to group, in the menu. Hidden until the groups have been read.
  const grouping = useSessionGroups(hostId, sessionId)
  const [deleting, setDeleting] = useState(false)
  const [removeWorktree, setRemoveWorktree] = useState(false)
  const [deleteBusy, setDeleteBusy] = useState(false)
  const [deleteError, setDeleteError] = useState('')
  const cleanup = sessionWorktree(session)
  // A machine with tidy-up removes a session's own clean worktree when it is deleted: nothing to ask.
  const tidies = !!machine?.capabilities?.includes('tidy.set')
  const canCleanup = !tidies && !!cleanup && host.status === 'ready' && host.info.scopes.includes('files') && machine?.capabilities?.includes('git.worktreeRemove')
  // Opening a session whose reminder has gone off is seeing it: the reminder is done.
  const reminderFired = snap.session?.reminder?.firedAt
  const canRemind = canSteer && !!machine?.capabilities?.includes('session.remind')
  useEffect(() => {
    if (reminderFired && canRemind) void command(hostId, 'session.remind', sessionId, {}).catch(() => {})
  }, [reminderFired, canRemind, hostId, sessionId])
  const navigate = useNavigate()
  // A named agent's profile and schedule are edited from its own menu, as from the Agents page.
  const activity = useActivity()
  const agentRow = activity.rows.find((r) => r.hostId === hostId && r.session.id === sessionId && r.session.agent)
  const agentHost = activity.hosts.find((h) => h.hostId === hostId)
  const agentEditor = useAgentEditor(() => navigate('/agents'))
  // Forking: the replies it can be done from, and the one being named in the dialog.
  const forkable = useMemo(() => (canSteer && snap.session ? forkPoints(snap.session, snap.items, snap.turns) : new Set<string>()), [canSteer, snap.session, snap.items, snap.turns])
  const [forking, setForking] = useState<{ itemId: string; title: string } | null>(null)
  // Read when the button is pressed, so a row kept from an earlier render still names the fork
  // after the session's current title.
  const titleNow = useRef('')
  titleNow.current = snap.session ? sessionTitle(snap.session) : ''
  const forkFrom = useCallback((item: Item) => (forkable.has(item.id) ? () => setForking({ itemId: item.id, title: titleNow.current }) : undefined), [forkable])

  const run = useCallback(
    (op: string, args: CommandArgs): Promise<boolean> =>
      command(hostId, op, sessionId, args).then(
        () => true,
        (e) => {
          toast.error(refusal(e))
          return false
        },
      ),
    [hostId, sessionId],
  )
  const reload = async () => {
    if (reloading) return
    setReloading(true)
    const toastId = toast.loading('Reloading harness…')
    const id = composer.reloadId ??= crypto.randomUUID()
    try {
      await command(hostId, 'session.reload', sessionId, {}, id)
      if (composer.reloadId === id) delete composer.reloadId
      toast.success('Harness reloaded', { id: toastId })
    } catch (e) {
      toast.error(refusal(e), { id: toastId })
    } finally {
      setReloading(false)
    }
  }

  const onQueued = useCallback((messageId: string, op: 'message.send_now' | 'message.remove') => run(op, { messageId }), [run])
  // The card that asked waits on this: refused or lost, it offers the choice again.
  const onAnswer = useCallback(
    (requestId: string, a: Answer) =>
      command(hostId, 'request.answer', sessionId, { requestId, ...a }).then(() => {
        if (linkedRequest === requestId) setSearch(params => {
          const next = new URLSearchParams(params)
          next.delete('request')
          return next
        }, { replace: true })
      }).catch((e) => {
        toast.error(refusal(e))
        throw e
      }),
    [hostId, sessionId, linkedRequest, setSearch],
  )
  // What the session is waiting on, oldest first. The oldest is held above the composer, for a
  // browser that may answer it; where it was asked it is only marked.
  const waitingOn = useMemo(
    () => {
      const childRequests = new Set(snap.items.filter(i => i.type === 'request' && i.parentItemId).map(i => i.body?.requestId))
      return [...snap.requests.values()]
        .filter((r) => r.status === 'pending' && !childRequests.has(r.id))
        .sort((a, b) => (a.createdAt && b.createdAt ? a.createdAt.localeCompare(b.createdAt) : 0))
    },
    [snap.requests, snap.items],
  )
  const target = requestTarget(linkedRequest ? snap.requests.get(linkedRequest) : undefined, items)
  const pinnedRequest = canSteer ? (linkedRequest
    ? (target.kind === 'parent' || (target.kind === 'missing' && !snap.hasMore) ? snap.requests.get(linkedRequest) : undefined)
    : waitingOn[0]) : undefined
  // How a sub-agent's own steps are drawn when it is opened in a panel of its own.
  const agentCtx = useMemo<Ctx>(
    () => ({
      children: (id) => snap.items.filter((i) => i.parentItemId === id),
      request: (id) => snap.requests.get(id),
      canSteer,
      onAnswer,
      image: loadImage,
      loopback,
      pinned: pinnedRequest?.id,
    }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [snap.items, snap.requests, canSteer, pinnedRequest?.id, onAnswer],
  )

  const canInbox = canSteer && !!machine?.capabilities?.includes('inbox.watch')
  // Remember when the person chose "Keep unread" during this visit so auto-read does not undo it.
  const [keptUnread, setKeptUnread] = useState(false)
  const markingReadSeq = useRef<number | undefined>(undefined)
  const sessionRef = useRef(session)
  sessionRef.current = session
  const older = useCallback(() => view.older(), [view])
  const onSeenLatest = useCallback(() => {
    const s = sessionRef.current
    if (!inboxOn || !canInbox || keptUnread || !s || !isUnreadWorker(s)) return
    const seq = s.unreadSeq ?? 0
    if (markingReadSeq.current === seq) return
    markingReadSeq.current = seq
    void markSessionRead(hostId, sessionId, s.unreadSeq).catch(() => {
      if (markingReadSeq.current === seq) markingReadSeq.current = undefined
    })
  }, [inboxOn, canInbox, keptUnread, hostId, sessionId])
  const { pane, away, restoring, toLatest, lastSeen } = useConversationReading(readingKey(accountSubject(), hostId, sessionId), snap, older, onSeenLatest)
  const top = useRef<HTMLDivElement>(null)
  // Older items are read when the top of the list comes into view.
  useEffect(() => {
    const el = top.current
    if (!el || !snap.hasMore || restoring) return
    const io = new IntersectionObserver((entries) => entries.some((e) => e.isIntersecting) && void view.older(), { root: pane.current, rootMargin: '400px 0px 0px 0px' })
    io.observe(el)
    return () => io.disconnect()
  }, [view, snap.hasMore, items.length, restoring])

  // A session still setting up its worktree reports 'starting', but has no turn to stop or steer yet.
  const working = !session?.preparation && (session?.status === 'running' || session?.status === 'starting')
  const stopShown = (working || session?.status === 'waiting') && canSteer
  // Desktop always puts the controls below the draft. On phones measure against the compact
  // row even while expanded, so the box doesn't flip back and forth as the draft reflows.
  const open = useMemo(() => {
    if (wide || draft.includes('\n')) return true
    if (!draft) return false
    const room = boxWidth - (stopShown ? 142 : 108)
    const ctx = (measure.current ??= document.createElement('canvas').getContext('2d'))
    if (!ctx) return draft.length > 34
    ctx.font = `13px ${getComputedStyle(box.current ?? document.body).fontFamily}`
    return ctx.measureText(draft).width > room
  }, [wide, draft, stopShown, boxWidth])
  const uploading = attachments.some((a) => !a.path && !a.error)
  const sendable = attachments.filter((a) => a.path)
  const canSend = canSteer && !!session && !session.preparation && !uploading && !sending && (draft.trim() !== '' || sendable.length > 0)
  // The message and its images stay in the box until the machine has taken them. If it does not,
  // they are still there to send again, and sending the same again reuses the same ids.
  const submit = async () => {
    if (!canSend) return
    toLatest()
    const text = draft.trim()
    const images = sendable.map((a) => a.path!)
    const key = JSON.stringify([text, images])
    const ids = composer.sending?.key === key ? composer.sending : { key, id: crypto.randomUUID(), messageId: 'msg_' + crypto.randomUUID() }
    composer.sending = ids
    setSending(true)
    const answeringMessage = linkedRequest && snap.requests.get(linkedRequest)?.answer === 'message'
    try {
      await command(hostId, 'turn.send', sessionId, { messageId: ids.messageId, text, images, delivery: queueing ? 'queue' : 'steer' }, ids.id)
      if (answeringMessage) setSearch(params => {
        const next = new URLSearchParams(params)
        next.delete('request')
        return next
      }, { replace: true })
      if (composer.sending === ids) composer.sending = undefined
      // Cleared even if this page has gone: the next visit must not offer it again.
      if (composer.draft.trim() === text) composer.draft = ''
      setDraftState(composer.draft)
      unattach(new Set(sendable.map((a) => a.id)))
    } catch (e) {
      toast.error(refusal(e))
    } finally {
      setSending(false)
    }
  }
  // Both agents take /compact as a turn of its own: the conversation so far, summarised.
  const compact = async () => {
    toLatest()
    try {
      await command(hostId, 'turn.send', sessionId, { messageId: 'msg_' + crypto.randomUUID(), text: '/compact', images: [], delivery: 'queue' })
    } catch (e) {
      toast.error(refusal(e))
      throw e
    }
  }
  // A tool server's sign-in: its link lands in the conversation too. Offered only by a machine
  // that has it, and to a browser that may steer.
  const signIn = canSteer && conn && machine?.capabilities?.includes('session.mcpSignIn')
    ? (server: string) => conn.call('session.mcpSignIn', { sessionId, server }, 90000)
    : undefined
  const reconnect = canSteer && conn && machine?.capabilities?.includes('session.mcpReconnect')
    ? (server: string) => conn.call('session.mcpReconnect', { sessionId, server }, 90000).then(() => undefined)
    : undefined
  // What this page does for an MCP App's view (Labs): reads a view its tool names from the
  // machine (once per view, while the page is open), runs its server's tools for it, and sends a
  // message the person agreed to. Offered only by a machine that has each, and acting on the
  // machine only from a browser that may steer.
  const canReadViews = Boolean(machine?.capabilities?.includes('session.mcpAppView'))
  const canCallForViews = Boolean(canSteer && machine?.capabilities?.includes('session.mcpAppCall'))
  const appHost = useMemo<McpAppHost | undefined>(() => {
    if (!appsOn || !conn) return undefined
    const views = new Map<string, Promise<{ html: string }>>()
    return {
      view: canReadViews
        ? (server, uri) => {
            const key = JSON.stringify([server, uri])
            let reading = views.get(key)
            if (!reading) {
              reading = conn.call('session.mcpAppView', { sessionId, server, uri }, 90000).then((v) => ({ html: v.html }))
              views.set(key, reading)
              reading.catch(() => views.delete(key)) // a failed reading is tried again
            }
            return reading
          }
        : undefined,
      call: canCallForViews
        ? (server, tool, args) => conn.call('session.mcpAppCall', { sessionId, server, tool, arguments: args }, 630000).then((r) => ({ content: r.content ?? [], structuredContent: r.structuredContent, isError: r.isError }))
        : undefined,
      send: canSteer
        ? (text) => command(hostId, 'turn.send', sessionId, { messageId: 'msg_' + crypto.randomUUID(), text, images: [], delivery: 'auto' }).then(() => undefined)
        : undefined,
    }
  }, [appsOn, conn, canReadViews, canCallForViews, canSteer, hostId, sessionId])
  // Read from storage only when the reading changes, not on every streamed update.
  const ctxUsed = session?.contextUsage?.used
  const ctxWindow = session?.contextUsage?.window
  const usage = useMemo(() => lastContext(sessionId, ctxUsed !== undefined && ctxWindow !== undefined ? { used: ctxUsed, window: ctxWindow } : null), [sessionId, ctxUsed, ctxWindow])
  const context = usage ? Math.min(100, Math.round((100 * usage.used) / usage.window)) : null
  const work = useSessionWork(items, session?.backgroundTasks ?? undefined, session?.recentTasks)
  // A background command's kept output, from a machine that keeps it.
  const keepsOutput = !!conn && !!machine?.capabilities?.includes('session.taskOutput')
  const loadOutput = useCallback((taskId: string) => conn!.call('session.taskOutput', { sessionId, taskId }), [conn, sessionId])
  const taskProps = { harness: session?.harness ?? 'claude', loadOutput: keepsOutput ? loadOutput : undefined } as const
  const setup = useLingeringSetup(session?.preparation)

  // Until the worktree exists there is nothing to message, browse or diff: the setup card holds the canvas.
  const preparing = !!session?.preparation

  const WIDTH = 'mx-auto w-full max-w-3xl px-4 md:max-w-none md:px-8'
  const stopChild = (item: Item, task?: AgentSelection['task']) => {
    if (item.body?.childSessionId) run('subagent.stop', { itemId: item.id })
    else if (task || item.body?.agentId) run('task.stop', { taskId: task?.id ?? item.body.agentId })
  }
  const openChild = (next: AgentSelection) => {
    setSelected(next)
    if (desktop) side.show('agents')
  }
  const closeChild = () => {
    setSelected(null)
    if (linkedRequest) setSearch(params => {
      const next = new URLSearchParams(params)
      next.delete('request')
      return next
    }, { replace: true })
    selected?.back?.()
  }
  // A tap is consumed once. Streaming, closing the panel or answering elsewhere must not
  // steal navigation. Read older pages until the request's own card and nearest agent exist.
  const visit = location.key + '\n' + (linkedRequest ?? '')
  const focus = useRef({ visit, done: false, pages: new Set<string>() })
  useEffect(() => {
    // Reset only for a committed navigation. A render during an answer can race the
    // previous visit's effect, which must keep its already-consumed target.
    if (focus.current.visit !== visit) focus.current = { visit, done: false, pages: new Set() }
    if (!linkedRequest || snap.phase !== 'live' || focus.current.done) return
    if (target.kind === 'missing' && snap.hasMore) {
      const cursor = items[0]?.id
      if (snap.loadingOlder || !conn) return
      if (cursor && !focus.current.pages.has(cursor)) {
        focus.current.pages.add(cursor)
        void view.older()
        return
      }
      toast.error('Couldn’t load the request’s conversation. Open it again to retry.')
    } else if (target.kind === 'child') {
      setSelected({ item: target.item, steps: [] })
      // Remember the tab even while the layout is still measuring its available width.
      side.show('agents')
    } else {
      setSelected(null)
      if (target.kind === 'ended') toast('This request is no longer waiting.')
    }
    focus.current.done = true
  }, [visit, linkedRequest, snap, target, items, conn, view, desktop, side])
  const childControls = !!machine?.capabilities?.includes('session.subagent.control')
  const childRoutes = !!machine?.capabilities?.includes('session.subagent.route')
  let child: React.ReactNode = null
  if (selected) {
    const currentTask = work.background.find((t) => t.id === selected.task?.id) ?? work.linked.get(selected.item.id)
    const item =
      items.find(
        (i) =>
          i.type === 'subagent' &&
          (i.id === selected.item.id || i.id === currentTask?.itemId || (selected.task && i.body?.agentId === selected.task.id)),
      ) ??
      (currentTask
        ? taskCard(currentTask)
        : selected.task && selected.item.status === 'running'
          ? { ...selected.item, status: 'completed' as const }
          : selected.item)
    const steps = items.filter((i) => i.parentItemId === item.id)
    const waiting = steps.some((s) => s.type === 'request' && snap.requests.get(s.body?.requestId)?.status === 'pending')
    const selection = { item: waiting ? { ...item, status: 'waiting' as const } : item, steps, task: currentTask }
    // Only a card the host stored can be sent to; a machine without routes takes direct sends only.
    const { route: offered, update } = offeredRoute(items.some((i) => i.id === item.id) ? childRoute(item, session?.harness) : undefined, {
      control: childControls,
      routes: childRoutes,
      steer: canSteer && !session?.archivedAt,
    })
    child = (
      <SubagentCanvas
        key={item.id}
        inline={desktop}
        selection={selection}
        ctx={agentCtx}
        onClose={closeChild}
        conn={conn}
        home={home}
        sessionId={sessionId}
        nativeId={machine?.capabilities?.includes('claude.sessions.agentHistory') ? session?.nativeId : undefined}
        requests={snap.requests}
        focusRequest={linkedRequest}
        focusVisit={location.key}
        older={snap.hasMore ? () => void view.older() : undefined}
        route={offered}
        unavailable={session?.archivedAt ? 'Reopen this session to message its agents' : undefined}
        update={update}
        relay={relayStatus(items, snap.turns, item)}
        send={
          offered
            ? (text, id, images) =>
                command(hostId, 'subagent.send', sessionId, offered === 'direct' ? { itemId: item.id, text, images } : { itemId: item.id, text, route: offered }, id)
            : undefined
        }
      />
    )
  }
  return (
    <RequestLocation.Provider value={hostId + '\n' + sessionId}>
    <SessionSenders rows={activity.rows}>
    <AgentNavigation.Provider value={{open:openChild,childControls,selected:selected?.item.id,linked:work.linked,harness:session?.harness,stop:canSteer ? stopChild : undefined}}>
    <div className="flex min-h-0 flex-1">
    <div className="flex min-w-0 flex-1 flex-col">
      <header className="shrink-0 border-b border-border" data-session-status={session?.status}>
        <div className={cn(WIDTH, 'flex items-center gap-2.5 py-2')}>
          {mobileMenu}
          <Link to={session?.agent ? '/agents' : '/activity'} aria-label={session?.agent ? 'Back to agents' : 'Activity'} className="-ml-1.5 hidden size-8 shrink-0 place-items-center rounded-lg text-muted-foreground hover:bg-elevated hover:text-foreground md:grid">
            <ChevronLeft className="size-4" />
          </Link>
          {session?.agent && <SessionIcon session={session} size="inline" working={session.status === 'starting' || session.status === 'running'} />}
          <div className="min-w-0 flex-1">
            <h1 className="truncate text-sm font-semibold leading-5">{session ? sessionTitle(session) : 'Session'}</h1>
            {session && (
              <p className="flex min-w-0 items-center gap-1.5 text-[11px] leading-4 text-muted-foreground">
                <span className="min-w-0 truncate">{(session.agent ? [session.agent.job, machine?.hostname] : [machine?.hostname, tilde(session.cwd, home)]).filter(Boolean).join(' · ')}</span>
                {/* Where the work is, and how much of it is uncommitted. */}
                {workspace.branch && (
                  <span data-testid="branch-chip" className="flex max-w-[40%] shrink-0 items-center gap-1 rounded-md border border-border px-1 font-mono text-[11px]" title={git?.worktree ? 'A worktree of its own' : 'Branch'}>
                    {git?.worktree ? <FolderGit2 className="size-3 shrink-0" /> : <GitBranch className="size-3 shrink-0" />}
                    <span className="truncate">{workspace.branch}</span>
                  </span>
                )}
                {git?.isRepo && git.files.length > 0 && (
                  <button
                    type="button"
                    data-testid="changes-chip"
                    onClick={() => (desktop ? side.show('changes') : setChanges(true))}
                    className="flex shrink-0 cursor-pointer items-center gap-1 rounded-md border border-border px-1 font-mono text-[11px] hover:bg-elevated"
                    aria-label={`${git.files.length} changed ${git.files.length === 1 ? 'file' : 'files'}`}
                  >
                    <FilePen className="size-3 shrink-0" />
                    {git.files.length}
                    {(git.additions > 0 || git.deletions > 0) && (
                      <>
                        <span className="text-success">+{git.additions}</span>
                        <span className="text-danger">−{git.deletions}</span>
                      </>
                    )}
                  </button>
                )}
              </p>
            )}
          </div>
          {!online && <StatusPill tone="muted">{host.status === 'connecting' ? (signingIn ? 'Signing in' : 'Connecting') : 'Offline'}</StatusPill>}
          {session && !preparing && (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="ghost" size="iconSm" className="-mr-1.5 shrink-0" aria-label="Session menu">
                  <Ellipsis />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                {/* On a desktop these live in the side pane; the menu is left with what acts. */}
                {!desktop && (
                  <>
                    <DropdownMenuItem onSelect={() => setSheet(true)}>
                      <Info /> Details
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => setFiles(true)}>
                      <FolderOpen /> Files
                    </DropdownMenuItem>
                    {debugEnabled && <DropdownMenuItem onSelect={() => setDebugSheet(true)}><Bug /> Debug</DropdownMenuItem>}
                    {git?.isRepo && (
                      <DropdownMenuItem onSelect={() => setChanges(true)}>
                        <FilePen /> Changes
                      </DropdownMenuItem>
                    )}
                  </>
                )}
                {agentRow && agentHost && canEditAgent(agentHost) && (
                  <DropdownMenuItem disabled={!!agentEditor.opening || agentRow.stale} onSelect={() => void agentEditor.edit(agentRow, agentHost)}>
                    {agentEditor.opening ? <LoaderCircle className="animate-spin" /> : <Pencil />} Edit agent
                  </DropdownMenuItem>
                )}
                {session?.agent && host.status === 'ready' && host.info.scopes.includes('admin') && machine?.capabilities?.includes('agents.setFavorite') && (
                  <DropdownMenuItem onSelect={() => void setAgentFavorite(hostId, sessionId, !session.agent?.favoritedAt).catch((e) => toast.error(refusal(e)))}>
                    <Star fill={session.agent.favoritedAt ? 'currentColor' : 'none'} /> {session.agent.favoritedAt ? 'Unfavorite' : 'Favorite'}
                  </DropdownMenuItem>
                )}
                <DropdownMenuItem onSelect={() => void savePreferences({ quiet: prefs.quiet === false }).catch(() => {})}>
                  {prefs.quiet === false ? <ListCollapse /> : <ListTree />} {prefs.quiet === false ? 'Fold the steps' : 'Show every step'}
                </DropdownMenuItem>
                {canSteer && host.info.host.capabilities?.includes('session.reload') && (
                  <DropdownMenuItem disabled={reloading} onSelect={() => void reload()}>
                    <RefreshCw /> {reloading ? 'Reloading…' : 'Reload harness'}
                  </DropdownMenuItem>
                )}
                {/* Ordinary sessions only: named agents stay in Agents. Groups are the account's, so
                    Move to group shows without steer; what acts on the session does not. */}
                {!session.agent && (canSteer || grouping.groups) && (
                  <>
                    {(canSteer || wide) && <DropdownMenuSeparator />}
                    {canSteer && (
                      <>
                        {inboxOn && canInbox && !session.archivedAt && session.status === 'idle' && (
                          <DropdownMenuItem
                            onSelect={() => {
                              setKeptUnread(true)
                              void markSessionUnread(hostId, sessionId)
                                .then(() => {
                                  navigate('/inbox')
                                })
                                .catch((e) => toast.error(refusal(e)))
                            }}
                          >
                            <Mail /> Mark as unread
                          </DropdownMenuItem>
                        )}
                        <DropdownMenuItem onSelect={() => setRenaming(sessionTitle(session))}>
                          <Pencil /> Rename
                        </DropdownMenuItem>
                      </>
                    )}
                    {grouping.groups && <MoveToGroup desktop={wide} groups={grouping.groups} />}
                    {canSteer && (
                      <>
                        {/* A phone lists the groups here; a hairline ends the list. */}
                        {grouping.groups && !wide && <DropdownMenuSeparator />}
                        <DropdownMenuItem
                          onSelect={() => {
                            run('session.archive', { archived: !session.archivedAt })
                            if (!session.archivedAt) {
                              navigate('/activity')
                            }
                          }}
                        >
                          {session.archivedAt ? <RotateCcw /> : <CircleCheck />} {session.archivedAt ? 'Reopen' : 'Mark complete'}
                        </DropdownMenuItem>
                        <DropdownMenuSeparator />
                        <DropdownMenuItem className="text-danger" onSelect={() => { setRemoveWorktree(false); setDeleteError(''); setDeleting(true) }}>
                          <Trash2 /> Delete
                        </DropdownMenuItem>
                      </>
                    )}
                  </>
                )}
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </div>
      </header>

      <div className="relative flex min-h-0 flex-1 flex-col">
      <div ref={pane} role="region" aria-label="Conversation" tabIndex={0} aria-busy={restoring} className="min-h-0 flex-1 overflow-y-auto overscroll-contain [overflow-anchor:none]">
        {/* Room under the last message for the controls that float over the bottom edge. */}
        <div className={cn(WIDTH, 'space-y-3 pb-12 pt-4')}>
          {/* While it is being retried the toast says so; this is for what trying again cannot fix. */}
          {host.status === 'error' && !host.retrying && (
            <Callout tone="danger">
              {host.message}
              <span className="mt-1 block font-mono text-xs text-muted-foreground">{host.reason}</span>
            </Callout>
          )}
          {snap.phase === 'missing' && <Callout tone="warning">This session is not on this machine any more.</Callout>}
          {snap.phase === 'error' && snap.error && <Callout tone="danger">{snap.error}</Callout>}
          <div ref={top} />
          {snap.hasMore && (
            <div className="flex justify-center">
              <Button variant="ghost" size="sm" disabled={snap.loadingOlder} aria-label={snap.loadingOlder ? 'Loading earlier messages' : 'Show earlier messages'} onClick={() => void view.older()}>
                {snap.loadingOlder ? <LoaderCircle className="animate-spin" /> : <ArrowUp />}
                Earlier
              </Button>
            </div>
          )}
          {setup.setup && <WorktreePreparation key={setup.setup.attempt} setup={setup.setup} ready={setup.ready} sessionId={sessionId} hostId={hostId} conn={conn} canSteer={canSteer} machine={machine?.hostname} />}
          {snap.phase === 'loading' && online && !preparing && <p className="py-12 text-center text-sm text-muted-foreground">Opening the session…</p>}
          {snap.phase === 'live' && items.length === 0 && !snap.hasMore && !setup.setup && <p className="py-12 text-center text-sm text-muted-foreground">Nothing here yet. Say what you want done.</p>}
          {session?.forkedFrom && snap.phase === 'live' && !snap.hasMore && (
            <p data-testid="forked-from" className="flex min-w-0 items-center gap-1.5 text-[11px] leading-4 text-faint-foreground">
              <GitFork className="size-3 shrink-0" />
              <span className="shrink-0">Forked from</span>
              {session.forkedFrom.sessionId ? (
                <Link to={`/machines/${encodeURIComponent(hostId)}/sessions/${session.forkedFrom.sessionId}`} className="min-w-0 truncate text-muted-foreground underline-offset-2 hover:text-foreground hover:underline">
                  {session.forkedFrom.title}
                </Link>
              ) : (
                // Imported with Fork: the original is a conversation outside Outpost.
                <span className="min-w-0 truncate text-muted-foreground">{session.forkedFrom.title}</span>
              )}
            </p>
          )}
<McpAppHostContext.Provider value={appHost}>
            <Conversation items={items} turns={snap.turns} requests={snap.requests} canSteer={canSteer} onAnswer={onAnswer} quiet={prefs.quiet !== false} image={loadImage} loopback={loopback} fork={forkFrom} pinned={pinnedRequest?.id} onQueued={queueing ? onQueued : undefined} onCommit={conn && session ? openCommit : undefined} onArtifact={artifactsOn ? setPreviewed : undefined} artifacts={artifactsOn} lastSeen={lastSeen} />
          </McpAppHostContext.Provider>
          {/* Only when the failed turn's own note is not already on screen. */}
          {session?.status === 'failed' && session.lastError && snap.turns.get(items.at(-1)?.turnId ?? '')?.status !== 'failed' && <FailureNote failure={session.lastError} />}
          {working && !items.some((i) => i.status === 'running') && !(prefs.quiet !== false && endsInLiveRun(items, snap.turns, snap.requests, artifactsOn, appsOn)) && (
            <p className="flex items-center gap-2 text-xs text-muted-foreground" role="status">
              <LoaderCircle className="size-3.5 animate-spin" />
              {session?.status === 'starting' ? 'Starting…' : 'Working…'}
            </p>
          )}
        </div>
      </div>
        {!desktop && <Agents
          {...taskProps}
          work={work}
          canSteer={canSteer}
          onStop={(taskId) => run('task.stop', { taskId })}
          ctx={agentCtx}
        />}
        {away && (
          <button
            type="button"
            aria-label="Jump to the latest message"
            title="Jump to the latest message"
            onClick={toLatest}
            className="absolute bottom-2 right-3 grid size-7 cursor-pointer place-items-center rounded-lg border border-border bg-card text-muted-foreground shadow-lg hover:text-foreground"
          >
            <ArrowDown className="size-3.5" />
          </button>
        )}
      </div>

      <PinnedRequest request={pinnedRequest} count={waitingOn.length} onAnswer={onAnswer} className={WIDTH} />
      <form
        className="shrink-0 border-t border-border bg-background pb-[max(0.5rem,env(safe-area-inset-bottom))] pt-1.5"
        onSubmit={(e) => {
          e.preventDefault()
          void submit()
        }}
        onDragOver={(e) => e.dataTransfer.types.includes('Files') && e.preventDefault()}
        onDrop={(e) => {
          const files = imagesIn(e.dataTransfer.files)
          if (!files.length) return
          e.preventDefault()
          attach(files)
        }}
      >
        <div className={WIDTH}>
          {/* Attached images wait just above the box, not in it, so the box never changes shape. */}
          {attachments.length > 0 && (
            <ul className="mb-1.5 flex flex-wrap gap-1.5 px-0.5" aria-label="Attached images">
              {attachments.map((a) => (
                <li key={a.id} className="group relative">
                  <img src={a.url} alt={a.name} className={cn('size-11 rounded-md border border-border object-cover', !a.path && !a.error && 'opacity-50', a.error && 'border-danger opacity-40')} title={a.error ?? a.name} />
                  {!a.path && !a.error && <LoaderCircle className="absolute inset-0 m-auto size-4 animate-spin" />}
                  <button
                    type="button"
                    aria-label={`Remove ${a.name}`}
                    onClick={() => unattach(new Set([a.id]))}
                    className="absolute -right-1 -top-1 grid size-4 cursor-pointer place-items-center rounded-md border border-border bg-card text-muted-foreground hover:text-foreground"
                  >
                    <X className="size-2.5" />
                  </button>
                </li>
              ))}
            </ul>
          )}
          {/* What this session is running with, to read at a glance: small, faint, and not a
              control. The cog in the box changes it. */}
          {session && (
            <p data-testid="session-status-line" className="mb-1 flex items-center gap-1.5 px-0.5 text-[11px] leading-4 text-faint-foreground">
              <HarnessIcon harness={session.harness} size="sm" dim className="size-3 bg-transparent" />
              <span className="min-w-0 truncate">
                {[modelName, effortLabel(session.effort)].filter(Boolean).join(' · ')}
                {(modelName || session.effort) && ' · '}
                <span className={cn(modeOf(session).yolo && 'text-danger')}>{modeOf(session).label}</span>
              </span>
              {context !== null && (
                <button type="button" onClick={() => (desktop ? side.show('details') : setSheet(true))} aria-label="Session details" className="ml-auto flex shrink-0 cursor-pointer items-center gap-1 rounded-md font-mono hover:text-muted-foreground" title={`${usage!.used.toLocaleString()} of ${usage!.window.toLocaleString()} tokens of context used`}>
                  <svg viewBox="0 0 16 16" className={cn('size-3 -rotate-90', context >= 85 ? 'text-danger' : context >= 65 ? 'text-warning' : 'text-muted-foreground')} aria-hidden>
                    <circle cx="8" cy="8" r="6" fill="none" stroke="currentColor" strokeOpacity="0.25" strokeWidth="2.5" />
                    <circle cx="8" cy="8" r="6" fill="none" stroke="currentColor" strokeWidth="2.5" strokeDasharray={`${(context / 100) * 37.7} 37.7`} />
                  </svg>
                  <span aria-label="Context used">{context}%</span>
                </button>
              )}
            </p>
          )}
          <div
            data-open={open || undefined}
            ref={box}
            className="relative flex flex-wrap items-center gap-0.5 rounded-lg border border-border bg-card p-1"
          >
            <CommandField
              key={sessionId}
              conn={machine?.capabilities?.includes('session.commands') ? conn : undefined}
              sessionId={sessionId} codex={session?.harness === 'codex'} setDraft={setDraft}
              rows={1}
              value={draft}
              disabled={!canSteer || !session || preparing}
              readOnly={sending}
              placeholder={!online ? 'Waiting for the machine…' : preparing ? 'Setting up the worktree…' : !canSteer ? 'This browser can only view this session' : working ? (queueing ? 'Add to the queue…' : 'Steer the agent…') : `Message ${session?.agent ? sessionTitle(session) : session?.harness === 'claude' ? 'Claude' : session ? harnessName(session.harness) : 'agent'}…`}
              className={cn('max-h-40 min-h-7 min-w-0 resize-none bg-transparent px-1.5 py-1 text-[13px] leading-5 outline-none [field-sizing:content] placeholder:text-faint-foreground disabled:opacity-50', open ? 'order-first basis-full px-1.5 pb-1 pt-1' : 'order-2 flex-1')}
              onPaste={(e) => {
                const files = imagesIn(e.clipboardData.files)
                if (!files.length) return
                e.preventDefault()
                attach(files)
              }}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                  e.preventDefault()
                  void submit()
                }
              }}
            />
            <div className="contents">
              <input ref={picker} type="file" accept="image/*" multiple hidden onChange={(e) => (attach(imagesIn(e.target.files)), (e.target.value = ''))} />
              <Button variant="ghost" size="iconSm" className="order-1" aria-label="Attach an image" title="Attach an image" disabled={!canSteer || !session || preparing} onClick={() => picker.current?.click()}>
                <Plus />
              </Button>
              <SessionSettings hostId={hostId} session={session} permissionModes={session ? machine?.[session.harness]?.permissionModes : undefined} desktop={desktop} disabled={!canSteer || preparing} onConfigure={(args) => run('session.configure', args)} />
              {open && <span className="order-3 flex-1" />}
              {stopShown && (
                <Button variant="ghost" size="iconSm" className="order-4" aria-label="Stop" title="Stop" onClick={() => run('turn.interrupt', {})}>
                  <Square className="fill-current" />
                </Button>
              )}
              <Button variant="ghost" size="iconSm" className="order-4" type="submit" aria-label="Send" disabled={!canSend}>
                {sending ? <LoaderCircle className="animate-spin" /> : <CornerDownLeft />}
              </Button>
            </div>
          </div>
        </div>
      </form>
    </div>
      {session && !preparing && (
        <SidePane
          pane={side}
          active={wide}
          onFits={setPaneFits}
          available={['details', ...(git?.isRepo ? (['changes'] as PaneTab[]) : []), ...(conn ? (['files'] as PaneTab[]) : []), ...(artifactsOn && (session.harness === 'claude' || artifacts.length) ? (['artifacts'] as PaneTab[]) : []), 'agents', 'jobs', ...(canTerminal ? (['terminal'] as PaneTab[]) : []), ...(debugEnabled ? (['debug'] as PaneTab[]) : [])]}
          badges={{ changes: git?.files.length || undefined, agents: work.working || work.agentCount || undefined, jobs: work.tasks.length || undefined }}
          render={(tab, shown) =>
            tab === 'details' ? <SessionSheet key={session.id + (session.reloadedAt ?? '')} inline shown={shown} passive={!!machine?.capabilities?.includes('session.inspect.ifRunning')} conn={conn} session={session} workspace={workspace} onClose={() => {}} onCompact={canSteer ? compact : undefined} onSignIn={signIn} onReconnect={reconnect} />
            : tab === 'changes' ? (conn && git ? <ChangesList conn={conn} cwd={session.cwd} git={git} shown={shown} onShown={() => setGitNonce((n) => n + 1)} /> : null)
            : tab === 'files' ? (conn ? <FolderPanel inline shown={shown} conn={conn} home={home} initial={session.cwd} recent={[]} title="Files" actions={fileOps} sessionFolders={[session.cwd]} onClose={() => {}} /> : null)
            : tab === 'artifacts' ? <ArtifactsPanel artifacts={artifacts} onPreview={setPreviewed} />
            : tab === 'debug' ? debugPanel(shown)
            : tab === 'terminal' ? <PaneTerminal key={session.id} hostId={hostId} cwd={session.cwd} shown={shown} />
            : tab === 'agents' && desktop && child ? child : <Agents {...taskProps} panel={tab} visible={shown} work={work} canSteer={canSteer} onStop={(taskId) => run('task.stop', { taskId })} ctx={agentCtx} />
          }
        />
      )}
      {artifactsOn && previewed && <ArtifactPreview conn={conn} artifact={previewed} onClose={() => setPreviewed(null)} />}
      {debugEnabled && !desktop && debugSheet && <Dialog open onOpenChange={setDebugSheet}>
        <DialogContent className="h-[80dvh] max-w-lg" aria-describedby={undefined}>
          <DialogHeader><DialogTitle>Debug</DialogTitle></DialogHeader>
          {debugPanel(true)}
        </DialogContent>
      </Dialog>}
      {!desktop && changes === true && conn && session && git && <ChangesPanel conn={conn} cwd={session.cwd} git={git} onClose={() => setChanges(false)} />}
      {/* A commit a git step made opens over either layout. */}
      {typeof changes === 'object' && conn && session && <ChangesPanel conn={conn} cwd={changes.cwd ?? session.cwd} commit={changes} onClose={() => setChanges(false)} />}
      {!desktop && files && conn && session && <FolderPanel conn={conn} home={home} initial={session.cwd} recent={[]} title="Files" actions={fileOps} sessionFolders={[session.cwd]} onClose={() => setFiles(false)} />}
      {!desktop && sheet && session && <SessionSheet key={session.reloadedAt} conn={conn} session={session} workspace={workspace} onClose={() => setSheet(false)} onCompact={canSteer ? compact : undefined} onSignIn={signIn} onReconnect={reconnect} />}
      {grouping.dialog}
      {renaming !== null && (
        <Dialog open onOpenChange={(open) => !open && setRenaming(null)}>
          <DialogContent className="max-w-md" aria-describedby={undefined}>
            <form
              className="contents"
              onSubmit={(e) => {
                e.preventDefault()
                if (!renaming.trim()) return
                run('session.rename', { title: renaming.trim() })
                setRenaming(null)
              }}
            >
              <DialogHeader>
                <DialogTitle>Rename session</DialogTitle>
              </DialogHeader>
              <DialogBody>
                <Input aria-label="Session name" autoFocus value={renaming} onChange={(e) => setRenaming(e.target.value)} onFocus={(e) => e.target.select()} />
              </DialogBody>
              <DialogFooter>
                <Button type="button" variant="outline" onClick={() => setRenaming(null)}>
                  Cancel
                </Button>
                <Button type="submit" variant="primary" disabled={!renaming.trim()}>
                  Rename
                </Button>
              </DialogFooter>
            </form>
          </DialogContent>
        </Dialog>
      )}
      {forking && (
        <ForkDialog
          hostId={hostId}
          sessionId={sessionId}
          title={forking.title}
          fromItemId={forking.itemId}
          onClose={() => setForking(null)}
          onForked={(id) => {
            setForking(null)
            navigate(chatPath(hostId, { id }))
          }}
        />
      )}
      <ConfirmDialog
        open={deleting}
        title="Delete this session?"
        description={tidies ? 'Its conversation is removed from the machine for good. A worktree the machine made for it goes too, if clean; commits stay on its branch.' : removeWorktree ? 'Its conversation and clean worktree folder are removed from the machine. Commits remain on its branch.' : 'Its conversation is removed from the machine for good. Files it changed stay as they are.'}
        busy={deleteBusy}
        error={deleteError}
        onCancel={() => setDeleting(false)}
        onConfirm={async () => {
          if (deleteBusy || !conn) return
          setDeleteBusy(true)
          setDeleteError('')
          try {
            if (removeWorktree && canCleanup) await removeSessionWorktree(conn, sessionId)
            await command(hostId, 'session.delete', sessionId, {})
            setDeleting(false)
            navigate('/activity')
          } catch (e) {
            setDeleteError(refusal(e))
          } finally {
            setDeleteBusy(false)
          }
        }}
      >
        {canCleanup && cleanup && (
          <label className="flex items-start gap-2 text-sm">
            <input type="checkbox" className="mt-1" checked={removeWorktree} disabled={deleteBusy} onChange={(e) => setRemoveWorktree(e.target.checked)} />
            <span>
              Remove this session's worktree folder
              <span className="mt-1 block break-all font-mono text-xs text-muted-foreground">{cleanup.path}</span>
              <span className="mt-1 block text-xs text-muted-foreground">Only if it is clean and unused by other sessions. The repository clone and branch are kept.</span>
            </span>
          </label>
        )}
      </ConfirmDialog>
      {agentEditor.dialogs}
      {!desktop && child}
    </div>
    </AgentNavigation.Provider>
    </SessionSenders>
    </RequestLocation.Provider>
  )
}
