import { useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react'
import { Navigate, useNavigate, useSearchParams } from 'react-router-dom'
import { AlarmClock, Archive, ArrowUp, ArrowUpRight, Bell, BellRing, CalendarClock, CheckCheck, ChevronLeft, Clock, CornerUpRight, Inbox, Mail, MailOpen, RotateCcw, Sunrise, X } from 'lucide-react'
import { toast } from 'sonner'
import { Button } from '../ui/components/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '../ui/components/dropdown-menu'
import { Segment, Segmented } from '../ui/components/segmented'
import { MobileMenuContext } from '../components/PageHeader'
import { SessionIcon } from '../components/HarnessIcon'
import { AgentIcon } from '../agents/AgentIcon'
import { StatusPill } from '../components/StatusPill'
import { ListEmpty } from '../components/ListCard'
import { MachineImages, Prose } from '../session/controls'
import { sessionState, short } from '../session/SessionRow'
import { useActivity } from '../session/activity'
import { buildInboxItems, filterInboxItems, inboxCounts, inboxReply, previewMarkdown, questionItemKey, questionSize, questionStatus, type InboxFilter, type InboxItem, type InboxNoteItem, type InboxQuestionItem } from '../session/inbox'
import { QuestionHandedOver, QuestionOutcome, QuestionPanel } from '../session/QuestionCard'
import { canDecide, chosenDelegate, handoverMessage, type DelegateAgent } from '../session/questionDelegate'
import { answerQuestion, delegateQuestion, dropQuestion, markAllNotesRead, snoozeQuestion, updateInboxNote, type InboxQuestion } from '../outpost/inbox'
import { usePreferences } from '../preferences'
import { ReminderDialog } from '../session/ReminderDialog'
import { inAnHour, reminderLabel, tomorrowMorning } from '../session/reminders'
import type { HostConnection } from '../outpost/connection'
import { chatPath, command, refusal } from '../outpost/sessions'
import { useFeature, useFeaturesSettled } from '../features'
import { absoluteTime, cn, DESKTOP, relativeTime, useMedia } from '../lib'
import { useHost } from './useHost'

/**
 * Inbox: the questions named agents filed for the person, then durable agent notifications,
 * review notes, and fired session reminders. Read messages stay visible for 7 days unless
 * dismissed, and a closed question for 7 days under Questions. Urgent approvals stay in the
 * global NeedsYou banner; unread worker sessions show their blue unread spot in Activity.
 */
export function InboxPage() {
  const inboxOn = useFeature('inbox')
  const settled = useFeaturesSettled()
  const { rows, notes, questions, hosts, loaded } = useActivity()
  const desktop = useMedia(DESKTOP)
  const mobileMenu = useContext(MobileMenuContext)
  const [params, setParams] = useSearchParams()

  const [filter, setFilter] = useState<InboxFilter>('all')
  const [selectedKey, setSelectedKey] = useState<string | undefined>(undefined)

  const allItems = useMemo(() => buildInboxItems(rows, notes, questions), [rows, notes, questions])
  const visible = useMemo(() => filterInboxItems(allItems, filter), [allItems, filter])
  const counts = useMemo(() => inboxCounts(notes, questions), [notes, questions])
  const inboxHostIds = useMemo(() => hosts.filter((h) => h.inbox).map((h) => h.hostId), [hosts])
  const answerHostIds = useMemo(() => new Set(hosts.filter((h) => h.answerQuestions).map((h) => h.hostId)), [hosts])
  const snoozeHostIds = useMemo(() => new Set(hosts.filter((h) => h.snoozeQuestions).map((h) => h.hostId)), [hosts])
  const delegateHostIds = useMemo(() => new Set(hosts.filter((h) => h.delegateQuestions).map((h) => h.hostId)), [hosts])
  // The one agent chosen in Preferences to decide for the person, while it can be reached.
  const { questionDelegate } = usePreferences()
  const delegate = useMemo(() => chosenDelegate(questionDelegate, rows), [questionDelegate, rows])

  // An alert for a question opens its card: ?question=<machine>/<id>, taken once.
  const wanted = params.get('question')
  useEffect(() => {
    if (!wanted) return
    const cut = wanted.indexOf('/')
    if (cut > 0) setSelectedKey(questionItemKey(wanted.slice(0, cut), wanted.slice(cut + 1)))
    setParams((was) => {
      const next = new URLSearchParams(was)
      next.delete('question')
      return next
    }, { replace: true })
  }, [wanted, setParams])

  const selected = useMemo(() => {
    if (selectedKey) {
      const hit = visible.find((i) => i.key === selectedKey) ?? allItems.find((i) => i.key === selectedKey)
      if (hit) return hit
    }
    return desktop ? visible[0] : undefined
  }, [selectedKey, visible, allItems, desktop])

  const selectItem = (item: InboxItem) => {
    setSelectedKey(item.key)
    if (item.kind === 'note' && item.unread) {
      void updateInboxNote(item.hostId, item.note.id, 'read').catch(() => {})
    }
  }

  const advanceAfter = (removedKey: string) => {
    const idx = visible.findIndex((i) => i.key === removedKey)
    const next = visible[idx + 1] ?? visible[idx - 1]
    setSelectedKey(next?.key)
  }

  // Once a question is settled the next open one opens by itself; with none left, a phone goes
  // back to the list and a wide window stays on the card, now showing what was decided.
  const nextQuestion = (settledKey: string) => {
    const open = allItems.filter((i) => i.kind === 'question' && i.open && !i.snoozed && !i.question.delegate && i.key !== settledKey)
    const at = allItems.findIndex((i) => i.key === settledKey)
    const next = open.find((i) => allItems.indexOf(i) > at) ?? open[0]
    if (next) setSelectedKey(next.key)
    else if (!desktop) setSelectedKey(undefined)
  }

  const readAll = async () => {
    if (!inboxHostIds.length) return
    await markAllNotesRead(inboxHostIds)
  }

  // Opened cold (a reload, or an alert's link), the switches are not read yet: wait for them.
  if (!inboxOn) return settled ? <Navigate to="/activity" replace /> : null

  const showMobileNote = !desktop && !!selected

  const detail = (item: InboxItem, onBack?: () => void) =>
    item.kind === 'question' ? (
      <QuestionDetail key={item.key} item={item} canAnswer={answerHostIds.has(item.hostId)} canSnooze={snoozeHostIds.has(item.hostId)} delegate={delegateHostIds.has(item.hostId) ? delegate : undefined} onBack={onBack} onSettled={() => nextQuestion(item.key)} />
    ) : (
      <NoteDetail key={item.key} item={item} onBack={onBack} onDismissed={() => (onBack ? setSelectedKey(undefined) : advanceAfter(item.key))} />
    )

  if (showMobileNote && selected) return detail(selected, () => setSelectedKey(undefined))

  // All shows what still matters in two groups; the other filters are one list.
  const groups: { label?: string; items: InboxItem[] }[] =
    filter === 'all' && counts.questions > 0
      ? [
          { label: 'Questions', items: visible.filter((i) => i.kind === 'question') },
          { label: 'Notes', items: visible.filter((i) => i.kind === 'note') },
        ].filter((g) => g.items.length > 0)
      : [{ items: visible }]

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
            <Segment selected={filter === 'questions'} onClick={() => setFilter('questions')}>
              Questions{counts.questions > 0 && <span className="font-mono text-[11px] text-faint-foreground">{counts.questions}</span>}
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
              title={filter === 'all' ? 'All caught up' : filter === 'questions' ? 'No questions' : 'No unread messages'}
              hint={
                filter === 'all'
                  ? 'Questions from your agents, notifications, review notes, and reminders show up here. Read messages stay for 7 days.'
                  : filter === 'questions'
                    ? 'A named agent that needs a decision files it here and carries on. Closed questions stay for 7 days.'
                    : 'Read messages stay in All for 7 days unless you dismiss them.'
              }
            />
          ) : (
            groups.map((group) => (
              <div key={group.label ?? 'all'} data-inbox-group={group.label}>
                {group.label && (
                  <h2 className="flex items-center gap-1.5 border-b border-border/70 bg-background px-3.5 py-1.5 text-xs font-medium text-muted-foreground">
                    {group.label}
                    <span className="font-mono text-[11px] text-faint-foreground">{group.items.length}</span>
                  </h2>
                )}
                <div className="divide-y divide-border/70 border-b border-border/70">
                  {group.items.map((item) =>
                    item.kind === 'question' ? (
                      <QuestionRow key={item.key} item={item} selected={desktop && selected?.key === item.key} onSelect={() => selectItem(item)} />
                    ) : (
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
                    ),
                  )}
                </div>
              </div>
            ))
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
                hint="Questions from your agents, notifications, review notes, and reminders show up here. Read messages stay for 7 days."
              />
            </div>
          ) : (
            detail(selected)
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
  item: InboxNoteItem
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
 * Loads the images a note's or a question's Markdown names from the machine, over the
 * encrypted channel (files.read), as SessionPage's canvas does. Paths are the machine's own.
 */
function useMachineImages(conn: HostConnection | undefined, home: string, cwd: string) {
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

  return loadImage
}

/**
 * Stable review view for a durable agent note. Renders full Markdown (including local machine
 * images, Mermaid diagrams, and SVG drawings) over the encrypted host channel, plus a quick reply
 * that quotes the note back to the linked session.
 */
function NoteDetail({
  item,
  onBack,
  onDismissed,
}: {
  item: InboxNoteItem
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
  const loadImage = useMachineImages(conn, home, cwd)

  const isReminder = item.note.reason === 'reminder'
  const quote = previewMarkdown(item.note.body)
  const linkedSession = item.session
  const linkedState = linkedSession ? sessionState(linkedSession.session, linkedSession.stale) : undefined
  const noteTitle = item.note.title?.trim()
  const title = noteTitle || linkedSession?.title || (isReminder ? 'Reminder' : 'Agent note')
  // A note with its own title keeps that as the heading. The session name then sits on the line under it.
  const sessionOnOwnLine = !!linkedSession && !!noteTitle && noteTitle !== linkedSession.title
  const status = isReminder
    ? { tone: 'muted' as const, label: 'Reminder' }
    : linkedState && linkedState.label !== 'Idle'
      ? linkedState
      : item.note.kind === 'steer'
        ? { tone: 'warning' as const, label: 'Needs you' }
        : linkedState

  const sendReply = async () => {
    const text = inboxReply(item.note.body, reply)
    if (!reply.trim() || !text || !linkedSession || !canSteer || sending) return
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
          {linkedSession && (
            <SessionIcon session={linkedSession.session} size="inline" working={linkedState?.live} className="size-6 bg-transparent" />
          )}
          <div className="min-w-0">
            <h2 className="truncate text-sm font-semibold leading-5">{title}</h2>
            <p className="mt-0.5 flex min-w-0 items-center gap-1.5">
              {sessionOnOwnLine && linkedSession && <span className="min-w-0 truncate text-xs font-medium text-foreground">{linkedSession.title}</span>}
              {status && <StatusPill tone={status.tone} className="shrink-0 text-[11px]">{status.label}</StatusPill>}
              <span className="shrink-0 font-mono text-[11px] text-muted-foreground" title={absoluteTime(item.note.createdAt)}>
                <span className={sessionOnOwnLine ? 'hidden md:inline' : undefined}>{item.machine} · </span>
                {short(relativeTime(item.note.createdAt))}
              </span>
            </p>
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          {linkedSession && (
            <Button
              variant="outline"
              size="sm"
              aria-label="Open session"
              onClick={() => navigate(chatPath(item.hostId, linkedSession.session, item.note.requestId ?? linkedSession.session.pendingRequest?.id))}
            >
              <span className="max-md:hidden">Open</span>
              <ArrowUpRight />
            </Button>
          )}
          <Button
            variant="outline"
            size="sm"
            aria-label={item.unread ? 'Mark as read' : 'Keep unread'}
            onClick={() => void updateInboxNote(item.hostId, item.note.id, item.unread ? 'read' : 'unread').catch((e) => toast.error(refusal(e)))}
          >
            {item.unread ? <MailOpen /> : <Mail />}
            <span className="max-md:hidden">{item.unread ? 'Mark read' : 'Keep unread'}</span>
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
            <span className="max-md:hidden">Dismiss</span>
          </Button>
        </div>
      </header>

      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 py-5 md:px-6">
        <div className="mx-auto max-w-3xl">
          <article data-inbox-note-card className="rounded-xl border border-border bg-card p-4 md:p-5">
            <MachineImages.Provider value={loadImage}>
              <Prose text={item.note.body} className="text-sm leading-6 text-foreground" />
            </MachineImages.Provider>
          </article>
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
          <div className="mx-auto max-w-3xl rounded-xl border border-border-strong bg-card px-3 py-1.5 focus-within:border-accent focus-within:ring-[3px] focus-within:ring-accent/15">
            {quote && (
              <p id="inbox-reply-quote" className="mb-1.5 line-clamp-2 border-l-2 border-border-strong pl-2.5 text-xs leading-4 text-muted-foreground">
                {quote}
              </p>
            )}
            <div className="flex items-center gap-2">
              <input
                type="text"
                value={reply}
                onChange={(e) => setReply(e.target.value)}
                placeholder={`Reply to ${linkedSession.title}…`}
                aria-label={`Reply to ${linkedSession.title}`}
                aria-describedby={quote ? 'inbox-reply-quote' : undefined}
                className="h-8 min-w-0 flex-1 bg-transparent text-[13px] text-foreground outline-none placeholder:text-faint-foreground"
              />
              <Button type="submit" variant="primary" size="iconSm" disabled={!reply.trim() || sending} aria-label="Send reply">
                <ArrowUp />
              </Button>
            </div>
          </div>
        </form>
      )}
    </div>
  )
}

/** The agent's own mark when its chat is known here, else a plain tile with its initial. */
function AskerIcon({ item, dim = false }: { item: InboxQuestionItem; dim?: boolean }) {
  const linked = item.session
  if (linked) {
    const st = sessionState(linked.session, linked.stale)
    return <SessionIcon session={linked.session} size="inline" working={st.live} dim={dim && !st.live} className="size-6 bg-transparent" />
  }
  return (
    <span className="grid size-6 place-items-center">
      <AgentIcon name="Agent" iconUrl="" px={18} />
    </span>
  )
}

const askerName = (item: InboxQuestionItem) => item.session?.title ?? 'Agent'

function QuestionRow({ item, selected, onSelect }: { item: InboxQuestionItem; selected: boolean; onSelect: () => void }) {
  const q = item.question
  const status = questionStatus(q)
  const preview = previewMarkdown(q.body ?? '')
  return (
    <div
      data-inbox-item="question"
      data-state={q.state}
      className={cn('group relative flex items-start gap-2.5 px-3.5 py-2.5 transition-colors', selected ? 'bg-accent-subtle' : 'hover:bg-elevated/70')}
    >
      <button type="button" onClick={onSelect} className="flex min-w-0 flex-1 cursor-pointer items-start gap-2.5 text-left focus-visible:outline-offset-2">
        <span className="mt-0.5 shrink-0">
          <AskerIcon item={item} dim={!item.open} />
        </span>
        <span className="min-w-0 flex-1">
          <span className="flex items-center gap-1.5">
            <span className={cn('min-w-0 flex-1 truncate text-[13px] leading-5', item.open ? 'font-semibold text-foreground' : 'font-medium text-muted-foreground')}>{q.title}</span>
            <span className="shrink-0 font-mono text-[11px] text-faint-foreground" title={absoluteTime(q.askedAt)}>{short(relativeTime(q.askedAt))}</span>
          </span>
          {preview && <span className="mt-0.5 line-clamp-2 block text-xs leading-4 text-muted-foreground">{preview}</span>}
          <span className="mt-1 flex items-center gap-1.5 text-[11px] text-faint-foreground">
            <StatusPill tone={status.tone} className="text-[11px]">{status.label}</StatusPill>
            <span aria-hidden="true">·</span>
            <span className="truncate">{askerName(item)}</span>
            <span aria-hidden="true">·</span>
            <span className="shrink-0">{questionSize(q)}</span>
          </span>
        </span>
      </button>
    </div>
  )
}

/**
 * A question a named agent filed: what it needs decided, the options, and Answer. Nothing is
 * sent on a pick. A closed question shows what was decided and its history, read from the
 * machine. Without steer on the machine the card can only be read.
 */
function QuestionDetail({ item, canAnswer, canSnooze, delegate, onBack, onSettled }: { item: InboxQuestionItem; canAnswer: boolean; canSnooze: boolean; delegate?: DelegateAgent; onBack?: () => void; onSettled: () => void }) {
  const navigate = useNavigate()
  const host = useHost(item.hostId)
  const conn = host.status === 'ready' ? host.conn : undefined
  const home = host.status === 'ready' ? (host.info.host.home ?? '') : ''
  const q = item.question
  const loadImage = useMachineImages(conn, home, item.session?.session.cwd ?? '')
  const status = questionStatus(q)
  const [dropping, setDropping] = useState(false)
  const [handing, setHanding] = useState(false)
  const [choosingTime, setChoosingTime] = useState(false)
  // Handed to an agent, the question waits on it: the card says so in place of the options.
  const handed = item.open ? q.delegate : undefined

  // The history is the machine's record of who did what: read when the question is closed, or
  // handed to an agent.
  const [history, setHistory] = useState<InboxQuestion['history']>()
  useEffect(() => {
    if ((item.open && !handed) || !conn) return
    let live = true
    conn
      .call('questions.read', { id: q.id })
      .then((read) => live && setHistory(read.history))
      .catch(() => {})
    return () => {
      live = false
    }
  }, [conn, item.open, handed, q.id, q.updatedAt])

  const refused = (e: unknown) => {
    const reason = (e as { data?: { reason?: string } })?.data?.reason
    toast.error(reason === 'revision' ? 'The agent changed this question. Read it again before answering.' : reason === 'closed' ? 'This question is already closed.' : refusal(e))
  }
  const send = async (answer: Parameters<typeof answerQuestion>[2]) => {
    try {
      await answerQuestion(item.hostId, q, answer)
      toast.success(`Answer sent to ${askerName(item)}`)
      onSettled()
    } catch (e) {
      refused(e)
    }
  }
  // Until a time, or with null back now. Put aside, the next open question opens by itself.
  const snooze = async (until: Date | null) => {
    try {
      await snoozeQuestion(item.hostId, q, until)
      if (until) {
        toast.success(`Snoozed until ${reminderLabel(until, new Date())}`)
        onSettled()
      }
    } catch (e) {
      refused(e)
    }
  }
  // Hands the question to the agent chosen in Preferences, then tells that agent in its chat.
  // The message is only a nudge; if it cannot be sent, the question is taken back, so nothing
  // waits on an agent that was never told.
  const handOver = async (to: DelegateAgent) => {
    if (handing) return
    // The person's words carry only ids the app can check; refuse rather than send odd ones.
    const text = handoverMessage(q, askerName(item), item.machine, item.hostId)
    if (!text) {
      toast.error('This question cannot be handed over: its machine sent an id Outpost does not accept.')
      return
    }
    setHanding(true)
    try {
      await delegateQuestion(item.hostId, q, to)
      try {
        await command(to.hostId, 'turn.send', to.sessionId, {
          messageId: 'msg_' + crypto.randomUUID(),
          text,
          images: [],
          delivery: 'queue',
        })
        toast.success(`Handed to ${to.name}`)
        onSettled()
      } catch (e) {
        await delegateQuestion(item.hostId, q, null).catch(() => {})
        toast.error(`${to.name} could not be told: ${refusal(e)}`)
      }
    } catch (e) {
      refused(e)
    } finally {
      setHanding(false)
    }
  }
  const takeBack = async () => {
    if (handing) return
    setHanding(true)
    try {
      await delegateQuestion(item.hostId, q, null)
    } catch (e) {
      refused(e)
    } finally {
      setHanding(false)
    }
  }
  const drop = async () => {
    if (dropping) return
    setDropping(true)
    try {
      await dropQuestion(item.hostId, q)
      toast.success('Question dropped')
      onSettled()
    } catch (e) {
      refused(e)
    } finally {
      setDropping(false)
    }
  }

  return (
    <div data-inbox-question={q.id} className="flex min-h-0 flex-1 flex-col overflow-hidden">
      <header className="flex shrink-0 items-center justify-between gap-3 border-b border-border px-4 py-2.5 md:px-6">
        <div className="flex min-w-0 items-center gap-2">
          {onBack && (
            <Button variant="outline" size="iconSm" aria-label="Back to Inbox" onClick={onBack}>
              <ChevronLeft />
            </Button>
          )}
          <AskerIcon item={item} />
          <div className="min-w-0">
            <h2 className="truncate text-sm font-semibold leading-5">{q.title}</h2>
            <p className="mt-0.5 flex min-w-0 items-center gap-1.5">
              <span className="min-w-0 truncate text-xs font-medium text-foreground">{askerName(item)}</span>
              <StatusPill tone={status.tone} className="shrink-0 text-[11px]">{status.label}</StatusPill>
              {item.snoozed && q.snoozedUntil ? (
                <span data-question-snoozed-until className="min-w-0 truncate font-mono text-[11px] text-muted-foreground" title={absoluteTime(q.snoozedUntil)}>
                  until {reminderLabel(new Date(q.snoozedUntil), new Date())}
                </span>
              ) : (
                <span className="shrink-0 font-mono text-[11px] text-muted-foreground" title={absoluteTime(q.askedAt)}>
                  <span className="hidden md:inline">{item.machine} · </span>
                  asked {short(relativeTime(q.askedAt))} ago
                </span>
              )}
            </p>
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          {item.session && (
            <Button variant="outline" size="sm" aria-label="Open the agent's chat" onClick={() => navigate(chatPath(item.hostId, item.session!.session))}>
              <span className="max-md:hidden">Open</span>
              <ArrowUpRight />
            </Button>
          )}
          {handed && canAnswer && (
            <Button variant="outline" size="sm" aria-label="Take the question back" disabled={handing} onClick={() => void takeBack()}>
              <RotateCcw />
              <span>Take back</span>
            </Button>
          )}
          {item.open && !handed && canAnswer && canSnooze && (
            <SnoozeMenu snoozedUntil={item.snoozed ? q.snoozedUntil : undefined} onSnooze={(until) => void snooze(until)} onCustom={() => setChoosingTime(true)} />
          )}
          {item.open && !handed && canAnswer && canDecide(delegate, q) && (
            <Button variant="outline" size="sm" data-question-hand-over aria-label={`Let ${delegate.name} decide`} disabled={handing} onClick={() => void handOver(delegate)}>
              <CornerUpRight />
              <span className="max-w-24 truncate max-md:hidden">{delegate.name}</span>
            </Button>
          )}
          {item.open && !handed && canAnswer && (
            <Button variant="secondary" size="sm" aria-label="Drop this question" disabled={dropping} onClick={() => void drop()}>
              <X />
              {/* The word stays on a phone: an X alone reads as close, and Drop cannot be undone. */}
              <span>Drop</span>
            </Button>
          )}
        </div>
      </header>

      {choosingTime && (
        <ReminderDialog
          title={q.title}
          heading="Snooze until"
          outcome="The question comes back then, with one alert. The agent is not told."
          action="Snooze"
          onSet={(at) => {
            setChoosingTime(false)
            void snooze(at)
          }}
          onClose={() => setChoosingTime(false)}
        />
      )}

      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 py-5 md:px-6">
        <div className="mx-auto max-w-3xl space-y-3">
          {q.body?.trim() && (
            <article data-inbox-note-card className="rounded-xl border border-border bg-card p-4 md:p-5">
              <MachineImages.Provider value={loadImage}>
                <Prose text={q.body} className="text-sm leading-6 text-foreground" />
              </MachineImages.Provider>
            </article>
          )}
          {!item.open && <QuestionOutcome question={q} history={history} />}
          {handed && <QuestionHandedOver name={handed.name} history={history} />}
        </div>
      </div>

      {item.open && !handed && (
        <div className="shrink-0 border-t border-border px-4 py-3 md:px-6">
          <div className="mx-auto max-w-3xl">
            {canAnswer ? (
              <QuestionPanel key={`${q.id}/${q.revision}`} question={q} onSend={send} />
            ) : (
              <ReadOnlyOptions question={q} machine={item.machine} />
            )}
          </div>
        </div>
      )}
    </div>
  )
}

/**
 * Snooze, with the times a session's reminder offers. A snoozed question leaves the waiting
 * list until then and can be brought back at once.
 */
function SnoozeMenu({ snoozedUntil, onSnooze, onCustom }: { snoozedUntil?: string; onSnooze: (until: Date | null) => void; onCustom: () => void }) {
  const now = new Date()
  const hour = inAnHour(now)
  const morning = tomorrowMorning(now)
  const hint = 'ml-auto pl-3 font-mono text-[11px] text-faint-foreground'
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="outline" size="sm" aria-label={snoozedUntil ? 'Change the snooze' : 'Snooze this question'}>
          <AlarmClock />
          <span className="max-md:hidden">Snooze</span>
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-60">
        <DropdownMenuLabel className="pb-1 text-[11px] font-medium text-faint-foreground">Snooze until</DropdownMenuLabel>
        <DropdownMenuItem onSelect={() => onSnooze(hour)}>
          <Clock /> In an hour<span className={hint}>{reminderLabel(hour, now)}</span>
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => onSnooze(morning)}>
          <Sunrise /> Tomorrow<span className={hint}>{reminderLabel(morning, now).replace('Tomorrow ', '')}</span>
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={onCustom}><CalendarClock /> Custom…</DropdownMenuItem>
        {snoozedUntil && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem onSelect={() => onSnooze(null)}>
              <Inbox /> Bring back now
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/** The options as a list to read, where this browser may not answer on the machine. */
function ReadOnlyOptions({ question: q, machine }: { question: InboxQuestion; machine: string }) {
  const parts = q.questions?.length ? q.questions : [{ id: '', text: '', options: q.options, recommended: q.recommended }]
  return (
    <div data-question-readonly className="rounded-xl border border-border bg-card p-3 text-[13px] leading-5">
      {parts.map((p) => (
        <div key={p.id} className="mb-2">
          {p.text && <p className="mb-1 text-xs text-muted-foreground">{p.text}</p>}
          <ul className="space-y-1">
            {p.options.map((o) => (
              <li key={o.id}>
                <span className="font-semibold">{o.label}</span>
                {o.description && <span className="text-muted-foreground"> {o.description}</span>}
                {p.recommended === o.id && <span className="ml-1.5 text-[11px] font-medium text-muted-foreground">Recommended</span>}
              </li>
            ))}
          </ul>
        </div>
      ))}
      <p className="text-xs text-muted-foreground">This browser can only read on {machine}, or {machine} needs an Outpost update to take answers here.</p>
    </div>
  )
}
