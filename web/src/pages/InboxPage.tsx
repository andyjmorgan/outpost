import { useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react'
import { Navigate, useNavigate } from 'react-router-dom'
import { Archive, ArrowUp, ArrowUpRight, Bell, BellRing, CheckCheck, ChevronLeft, Inbox, Mail, MailOpen } from 'lucide-react'
import { toast } from 'sonner'
import { Button } from '../ui/components/button'
import { Segment, Segmented } from '../ui/components/segmented'
import { MobileMenuContext } from '../components/PageHeader'
import { SessionIcon } from '../components/HarnessIcon'
import { StatusPill } from '../components/StatusPill'
import { ListEmpty } from '../components/ListCard'
import { MachineImages, Prose } from '../session/controls'
import { sessionState, short } from '../session/SessionRow'
import { useActivity } from '../session/activity'
import { buildInboxItems, filterInboxItems, inboxCounts, previewMarkdown, type InboxFilter, type InboxItem } from '../session/inbox'
import { markAllNotesRead, updateInboxNote } from '../outpost/inbox'
import { chatPath, command, refusal } from '../outpost/sessions'
import { useFeature } from '../features'
import { absoluteTime, cn, DESKTOP, relativeTime, useMedia } from '../lib'
import { useHost } from './useHost'

/**
 * Durable Inbox for agent notifications, review notes, and fired session reminders.
 * Read messages stay visible for 7 days unless dismissed. Urgent approvals stay in the
 * global NeedsYou banner; unread worker sessions show their blue unread spot in Activity.
 */
export function InboxPage() {
  const inboxOn = useFeature('inbox')
  const { rows, notes, hosts, loaded } = useActivity()
  const desktop = useMedia(DESKTOP)
  const mobileMenu = useContext(MobileMenuContext)

  const [filter, setFilter] = useState<InboxFilter>('all')
  const [selectedKey, setSelectedKey] = useState<string | undefined>(undefined)

  const allItems = useMemo(() => buildInboxItems(rows, notes), [rows, notes])
  const visible = useMemo(() => filterInboxItems(allItems, filter), [allItems, filter])
  const counts = useMemo(() => inboxCounts(notes), [notes])
  const inboxHostIds = useMemo(() => hosts.filter((h) => h.inbox).map((h) => h.hostId), [hosts])

  const selected = useMemo(() => {
    if (selectedKey) {
      const hit = visible.find((i) => i.key === selectedKey) ?? allItems.find((i) => i.key === selectedKey)
      if (hit) return hit
    }
    return desktop ? visible[0] : undefined
  }, [selectedKey, visible, allItems, desktop])

  const selectItem = (item: InboxItem) => {
    setSelectedKey(item.key)
    if (item.unread) {
      void updateInboxNote(item.hostId, item.note.id, 'read').catch(() => {})
    }
  }

  const advanceAfter = (removedKey: string) => {
    const idx = visible.findIndex((i) => i.key === removedKey)
    const next = visible[idx + 1] ?? visible[idx - 1]
    setSelectedKey(next?.key)
  }

  const readAll = async () => {
    if (!inboxHostIds.length) return
    await markAllNotesRead(inboxHostIds)
  }

  if (!inboxOn) return <Navigate to="/activity" replace />

  const showMobileNote = !desktop && !!selected

  if (showMobileNote && selected) {
    return (
      <NoteDetail
        item={selected}
        onBack={() => setSelectedKey(undefined)}
        onDismissed={() => setSelectedKey(undefined)}
      />
    )
  }

  return (
    <div className="flex min-h-0 flex-1 overflow-hidden">
      {/* Left queue column (full width on phones, fixed split column on desktop). */}
      <section
        aria-label="Inbox queue"
        data-inbox-queue
        className={cn(
          'flex min-h-0 flex-col border-border bg-background',
          desktop ? 'w-80 shrink-0 border-r' : 'min-w-0 flex-1',
        )}
      >
        <header className="shrink-0 space-y-2.5 border-b border-border px-3.5 py-3">
          <div className="flex items-center justify-between gap-2">
            <div className="flex min-w-0 items-center gap-2">
              {!desktop && mobileMenu}
              <h1 className="truncate text-base font-semibold">Inbox</h1>
            </div>
            <Button
              variant="ghost"
              size="sm"
              disabled={counts.unread === 0 || !inboxHostIds.length}
              aria-label="Mark all read"
              onClick={() => void readAll()}
              className="text-xs text-muted-foreground hover:text-foreground"
            >
              <CheckCheck />
              <span>Read all</span>
            </Button>
          </div>
          <Segmented wide size="default" aria-label="Filter inbox">
            <Segment selected={filter === 'all'} onClick={() => setFilter('all')}>
              All{counts.total > 0 && <span className="font-mono text-[11px] text-faint-foreground">{counts.total}</span>}
            </Segment>
            <Segment selected={filter === 'unread'} onClick={() => setFilter('unread')}>
              Unread{counts.unread > 0 && <span className="font-mono text-[11px] text-faint-foreground">{counts.unread}</span>}
            </Segment>
          </Segmented>
        </header>

        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
          {!loaded ? (
            <p className="px-4 py-6 text-xs text-muted-foreground">Loading…</p>
          ) : visible.length === 0 ? (
            <ListEmpty
              icon={Inbox}
              title={filter === 'all' ? 'All caught up' : 'No unread messages'}
              hint={
                filter === 'all'
                  ? 'Agent notifications, review notes, and reminders show up here. Read messages stay for 7 days.'
                  : 'Read messages stay in All for 7 days unless you dismiss them.'
              }
            />
          ) : (
            <div className="divide-y divide-border/70">
              {visible.map((item) => (
                <QueueRow
                  key={item.key}
                  item={item}
                  selected={desktop && selected?.key === item.key}
                  onSelect={() => selectItem(item)}
                  onToggleRead={() => {
                    void updateInboxNote(item.hostId, item.note.id, item.unread ? 'read' : 'unread').catch((e) => toast.error(refusal(e)))
                  }}
                  onQuickDismiss={() => {
                    void updateInboxNote(item.hostId, item.note.id, 'dismiss')
                      .then(() => {
                        if (selected?.key === item.key) advanceAfter(item.key)
                      })
                      .catch((e) => toast.error(refusal(e)))
                  }}
                />
              ))}
            </div>
          )}
        </div>
      </section>

      {/* Right detail pane (desktop only). */}
      {desktop && (
        <section aria-label="Inbox detail" data-inbox-detail className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-background">
          {!selected ? (
            <div className="flex flex-1 items-center justify-center">
              <ListEmpty
                icon={Inbox}
                title="All caught up"
                hint="Agent notifications, review notes, and reminders show up here. Read messages stay for 7 days."
              />
            </div>
          ) : (
            <NoteDetail
              key={selected.key}
              item={selected}
              onDismissed={() => advanceAfter(selected.key)}
            />
          )}
        </section>
      )}
    </div>
  )
}

function QueueRow({
  item,
  selected,
  onSelect,
  onToggleRead,
  onQuickDismiss,
}: {
  item: InboxItem
  selected: boolean
  onSelect: () => void
  onToggleRead: () => void
  onQuickDismiss: () => void
}) {
  const ago = short(relativeTime(item.at))
  const isReminder = item.note.reason === 'reminder'
  const title = item.note.title || item.session?.title || (isReminder ? 'Reminder' : 'Agent note')
  const preview = previewMarkdown(item.note.body)
  const st = item.session ? sessionState(item.session.session, item.session.stale) : undefined
  return (
    <div
      data-inbox-item="note"
      data-read={!item.unread ? 'true' : undefined}
      className={cn(
        'group relative flex items-start gap-2.5 px-3.5 py-2.5 transition-colors',
        selected ? 'bg-accent-subtle' : 'hover:bg-elevated/70',
      )}
    >
      <button
        type="button"
        onClick={onSelect}
        className="flex min-w-0 flex-1 cursor-pointer items-start gap-2.5 text-left focus-visible:outline-offset-2"
      >
        <span className="mt-0.5 shrink-0">
          {item.session ? (
            <SessionIcon session={item.session.session} size="inline" working={st?.live} dim={!item.unread && !st?.live} className="size-6 bg-transparent" />
          ) : (
            <span className="grid size-6 place-items-center text-muted-foreground">
              {isReminder ? <BellRing className="size-4" /> : <Bell className="size-4" />}
            </span>
          )}
        </span>
        <span className="min-w-0 flex-1">
          <span className="flex items-center gap-1.5">
            {item.unread && <span aria-label="Unread" data-unread-spot className="size-1.5 shrink-0 rounded-full bg-info" />}
            <span className={cn('min-w-0 flex-1 truncate text-[13px] leading-5', item.unread ? 'font-semibold text-foreground' : 'font-medium text-muted-foreground')}>
              {title}
            </span>
            <span className="shrink-0 font-mono text-[11px] text-faint-foreground" title={absoluteTime(item.at)}>{ago}</span>
          </span>
          {preview && (
            <span className="mt-0.5 line-clamp-2 block text-xs leading-4 text-muted-foreground">{preview}</span>
          )}
          <span className="mt-1 flex items-center gap-1.5 text-[11px] text-faint-foreground">
            {item.unread ? (
              <span className="inline-flex items-center gap-1 font-medium text-foreground">
                {isReminder ? <BellRing className="size-3" /> : <Bell className="size-3" />}
                {isReminder ? 'Reminder' : 'Note'}
              </span>
            ) : (
              <StatusPill tone="muted" className="text-[11px] font-medium">Read</StatusPill>
            )}
            <span aria-hidden="true">·</span>
            <span className="truncate">{st?.live ? 'Still working' : item.machine}</span>
          </span>
        </span>
      </button>
      <div className="pointer-events-none absolute right-2 top-2 flex items-center gap-0.5 rounded-md border border-border-strong bg-card p-0.5 opacity-0 shadow-sm transition-opacity group-hover:pointer-events-auto group-hover:opacity-100 group-focus-within:pointer-events-auto group-focus-within:opacity-100">
        <button
          type="button"
          aria-label={item.unread ? `Mark ${title} read` : `Mark ${title} unread`}
          title={item.unread ? 'Mark as read' : 'Mark as unread'}
          onClick={(e) => { e.stopPropagation(); onToggleRead() }}
          className="grid size-6 cursor-pointer place-items-center rounded text-muted-foreground hover:bg-elevated hover:text-foreground"
        >
          {item.unread ? <MailOpen className="size-3.5" /> : <Mail className="size-3.5" />}
        </button>
        <button
          type="button"
          aria-label={`Dismiss ${title}`}
          title="Dismiss"
          onClick={(e) => { e.stopPropagation(); onQuickDismiss() }}
          className="grid size-6 cursor-pointer place-items-center rounded text-muted-foreground hover:bg-elevated hover:text-foreground"
        >
          <Archive className="size-3.5" />
        </button>
      </div>
    </div>
  )
}

/**
 * Stable review view for a durable agent note. Renders full Markdown (including local machine
 * images, Mermaid diagrams, and SVG drawings) over the encrypted host channel, plus a quick reply
 * box back to the linked session.
 */
function NoteDetail({
  item,
  onBack,
  onDismissed,
}: {
  item: InboxItem
  onBack?: () => void
  onDismissed: () => void
}) {
  const navigate = useNavigate()
  const host = useHost(item.hostId)
  const conn = host.status === 'ready' ? host.conn : undefined
  const home = host.status === 'ready' ? (host.info.host.home ?? '') : ''
  const canSteer = host.status === 'ready' && host.info.scopes.includes('steer')
  const cwd = item.session?.session.cwd ?? ''

  const [reply, setReply] = useState('')
  const [sending, setSending] = useState(false)

  // Load images referenced in the note's Markdown from the machine over E2EE files.read,
  // matching SessionPage's canvas image loader.
  const images = useRef(new Map<string, Promise<string>>())
  const where = useRef({ home, cwd })
  where.current = { home, cwd }
  const loadImage = useCallback(
    (given: string) => {
      const { home: h, cwd: c } = where.current
      const path = given.startsWith('~/') ? h + given.slice(1) : given.startsWith('/') ? given : `${c.replace(/\/+$/, '')}/${given.replace(/^\.\//, '')}`
      let hit = images.current.get(path)
      if (!hit && conn) {
        hit = conn
          .call('files.read', { path, encoding: 'base64', maxBytes: 8 << 20, allowOutsideHome: true }, 60000)
          .then(async (r) => {
            if (!r.exists) throw new Error('gone')
            const bytes = Uint8Array.from(atob(r.content), (ch) => ch.charCodeAt(0))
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
  useEffect(() => {
    const cache = images.current
    return () => {
      for (const hit of cache.values()) void hit.then(URL.revokeObjectURL, () => {})
      cache.clear()
    }
  }, [])

  const isReminder = item.note.reason === 'reminder'
  const title = item.note.title || item.session?.title || (isReminder ? 'Reminder' : 'Agent note')
  const linkedSession = item.session
  const linkedState = linkedSession ? sessionState(linkedSession.session, linkedSession.stale) : undefined

  const sendReply = async () => {
    const text = reply.trim()
    if (!text || !linkedSession || !canSteer || sending) return
    setSending(true)
    try {
      await command(item.hostId, 'turn.send', linkedSession.session.id, {
        messageId: 'msg_' + crypto.randomUUID(),
        text,
        images: [],
        delivery: 'steer',
      })
      setReply('')
      toast.success('Sent to session')
    } catch (e) {
      toast.error(refusal(e))
    } finally {
      setSending(false)
    }
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
      <header className="flex shrink-0 items-center justify-between gap-3 border-b border-border px-4 py-2.5 md:px-6">
        <div className="flex min-w-0 items-center gap-2">
          {onBack && (
            <Button variant="outline" size="iconSm" aria-label="Back to Inbox" onClick={onBack}>
              <ChevronLeft />
            </Button>
          )}
          <div className="min-w-0">
            <h2 className="truncate text-sm font-semibold leading-5">{title}</h2>
            <p className="truncate font-mono text-[11px] text-muted-foreground">
              {isReminder ? 'Reminder' : 'Note from agent'} · {item.machine} · {relativeTime(item.note.createdAt)}
            </p>
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          <Button
            variant="outline"
            size="sm"
            aria-label={item.unread ? 'Mark as read' : 'Keep unread'}
            onClick={() => void updateInboxNote(item.hostId, item.note.id, item.unread ? 'read' : 'unread').catch((e) => toast.error(refusal(e)))}
          >
            {item.unread ? <MailOpen /> : <Mail />}
            <span>{item.unread ? 'Mark read' : 'Keep unread'}</span>
          </Button>
          <Button
            variant="primary"
            size="sm"
            aria-label="Dismiss note"
            onClick={() =>
              void updateInboxNote(item.hostId, item.note.id, 'dismiss')
                .then(onDismissed)
                .catch((e) => toast.error(refusal(e)))
            }
          >
            <Archive />
            <span>Dismiss</span>
          </Button>
        </div>
      </header>

      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 py-5 md:px-6">
        <div className="mx-auto max-w-3xl space-y-4">
          <article data-inbox-note-card className="rounded-xl border border-border bg-card p-4 md:p-5">
            <div className="mb-3 flex items-center justify-between gap-2 border-b border-border pb-2.5 text-xs text-muted-foreground">
              <span className="inline-flex items-center gap-1.5 font-medium text-foreground">
                {isReminder ? <BellRing className="size-3.5" /> : <Bell className="size-3.5" />}
                {isReminder ? 'Session reminder' : 'Stable note for review'}
              </span>
              <span className="font-mono text-[11px] text-faint-foreground" title={absoluteTime(item.note.createdAt)}>
                {item.note.kind}
              </span>
            </div>
            <MachineImages.Provider value={loadImage}>
              <Prose text={item.note.body} className="text-sm leading-6 text-foreground" />
            </MachineImages.Provider>
          </article>

          {linkedSession && (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border bg-elevated px-3.5 py-2.5 text-xs text-muted-foreground">
              <div className="flex min-w-0 items-center gap-2.5">
                <SessionIcon session={linkedSession.session} size="inline" working={linkedState?.live} className="size-6 bg-transparent" />
                <span className="min-w-0 truncate">
                  <span className="font-medium text-foreground">{linkedSession.title}</span>
                  {linkedState && <> · {linkedState.label}</>}
                </span>
              </div>
              <Button
                variant="outline"
                size="sm"
                onClick={() => navigate(chatPath(item.hostId, linkedSession.session, item.note.requestId ?? linkedSession.session.pendingRequest?.id))}
              >
                <span>Open session</span>
                <ArrowUpRight />
              </Button>
            </div>
          )}
        </div>
      </div>

      {linkedSession && canSteer && !linkedSession.session.archivedAt && (
        <form
          onSubmit={(e) => {
            e.preventDefault()
            void sendReply()
          }}
          className="shrink-0 border-t border-border px-4 py-3 md:px-6"
        >
          <div className="mx-auto flex max-w-3xl items-center gap-2 rounded-xl border border-border-strong bg-card px-3 py-1.5 focus-within:border-accent focus-within:ring-[3px] focus-within:ring-accent/15">
            <input
              type="text"
              value={reply}
              onChange={(e) => setReply(e.target.value)}
              placeholder={`Reply to ${linkedSession.title}…`}
              aria-label={`Reply to ${linkedSession.title}`}
              className="h-8 min-w-0 flex-1 bg-transparent text-[13px] text-foreground outline-none placeholder:text-faint-foreground"
            />
            <Button type="submit" variant="primary" size="iconSm" disabled={!reply.trim() || sending} aria-label="Send reply">
              <ArrowUp />
            </Button>
          </div>
        </form>
      )}
    </div>
  )
}
