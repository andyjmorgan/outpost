import { Fragment, memo, useContext, useEffect, useMemo, useState } from 'react'
import { ChevronRight } from 'lucide-react'
import { cn } from '../lib'
import { usePreferences } from '../preferences'
import type { Item, Request, Turn } from '../outpost/sessions'
import { ItemControl, MachineImages, sameRow, TurnNote, type Ctx } from './controls'
import { ToolStack, WorkPhrase } from './ToolStack'
import { SenderMarks } from './senders'
import { serverIconsOf } from './toolIcons'
import { LastSeen } from './LastSeen'
import { operatorNote } from './operatorNote'
import { askedQuestion } from './questionRows'
import { artifactRow } from './artifactRow'
import { mcpApp } from './mcpApp'
import { useFeature } from '../features'
import { readingStamp, unseenOrdinal, type SeenPoint } from './readingPosition'

// The mechanics of a turn: what the agent did between the things it said. They are drawn as one
// run down a rule, and in quiet mode each run is a single line until it is opened.
const MECHANICS = new Set(['reasoning', 'command', 'file_change', 'tool', 'web_search', 'plan'])

/**
 * A run of work is folded unless something in it needs an answer. apps: the mcp_apps switch is
 * on, so a call that returned an MCP App's view stands outside the run, with its view under it.
 */
const isWork = (i: Item, requests: Map<string, Request>, artifacts?: boolean, apps = false) =>
  // A note the agent sent the person is the message, so it stands outside the run. So does a
  // question it filed for them.
  !operatorNote(i) &&
  !askedQuestion(i) &&
  // An artifact is something the agent made for the person, like a note: it stands outside too
  // (with Claude artifacts on in Labs; otherwise the call is an ordinary step).
  !(artifacts && artifactRow(i)) &&
  !(apps && mcpApp(i)) &&
  (MECHANICS.has(i.type) ||
    // An approval once given is part of the run it belonged to; one still waiting never is.
    (i.type === 'request' && (requests.get(i.body?.requestId)?.status ?? 'pending') !== 'pending'))

type Block = { kind: 'item'; item: Item } | { kind: 'work'; items: Item[] }

/** Empty replies and legacy MCP sign-in links are hidden and do not split a run. */
const hidden = (i: Item) =>
  (i.type === 'assistant_message' && !String(i.body?.text ?? '').trim()) ||
  (i.type === 'link' && i.body?.source === 'mcp')

// Older hosts gave repeated compaction progress updates separate rows. Each superseded
// row stayed open until the turn ended, overlapping the next update in the same turn.
function repeatedCompaction(previous: Item, next: Item): boolean {
  if (previous.type !== 'compaction' || next.type !== 'compaction' || previous.body?.before ||
      !next.turnId || previous.turnId !== next.turnId || previous.parentItemId !== next.parentItemId) return false
  return previous.status === 'running' ||
    (previous.status === 'completed' && Date.parse(previous.endedAt ?? '') > Date.parse(next.startedAt ?? ''))
}

const turnRunning = (turn?: Turn) => turn?.status === 'running' || turn?.status === 'starting'

/**
 * Whether the conversation already ends in a folded run that says it is working, so the session
 * needs no "Working…" line of its own under it.
 */
export function endsInLiveRun(items: Item[], turns: Map<string, Turn>, requests: Map<string, Request>, artifacts?: boolean, apps = false): boolean {
  // A turn's latest step, as Conversation draws it: a queued message after it does not count.
  const ids = new Set(items.map((i) => i.id))
  const latest = new Map<string, Item>()
  for (const i of items) if (i.turnId && !hidden(i) && !(i.parentItemId && ids.has(i.parentItemId))) latest.set(i.turnId, i)
  return [...latest].some(([turn, last]) => isWork(last, requests, artifacts, apps) && turnRunning(turns.get(turn)))
}

function clock(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000))
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  return m < 60 ? `${m}m ${s % 60}s` : `${Math.floor(m / 60)}h ${m % 60}m`
}

const REVEAL = 'outpost-reveal'

/** Scrolls the conversation to an item, opening the run of steps it is folded into. */
export function revealItem(id: string) {
  window.dispatchEvent(new CustomEvent(REVEAL, { detail: id }))
  const find = () => document.querySelector<HTMLElement>(`[data-item-id="${CSS.escape(id)}"]`)
  if (!find()) {
    // Not on screen: it may be in a run that opens on the event above, drawn on the next frame.
    let tries = 0
    const wait = () => {
      const el = find()
      if (el) return show(el)
      if (++tries < 10) requestAnimationFrame(wait)
    }
    requestAnimationFrame(wait)
    return
  }
  show(find()!)
}

function show(el: HTMLElement) {
  el.dispatchEvent(new Event('outpost-navigate', { bubbles: true }))
  el.scrollIntoView({ block: 'center', behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' })
  el.animate?.([{ backgroundColor: 'color-mix(in srgb, var(--accent) 18%, transparent)' }, { backgroundColor: 'transparent' }], { duration: 1400, easing: 'ease-out' })
}

/** working: its turn is running and this is the turn's latest block. turnRunning: its turn is running. */
type WorkProps = { items: Item[]; quiet: boolean; ctx: Ctx; working: boolean; turnRunning: boolean }

// A run is regrouped on every update, so its list is new each time; it draws again only when a
// step in it is a different object or reads something from ctx that changed.
const sameWork = (a: WorkProps, b: WorkProps) =>
  a.quiet === b.quiet && a.working === b.working && a.turnRunning === b.turnRunning && a.items.length === b.items.length && a.items.every((item, n) => sameRow({ item, ctx: a.ctx }, { item: b.items[n], ctx: b.ctx }))

/**
 * A run of steps. Quiet: one line, "Working for 1m 12s · 9 steps" or "Worked for 48s · 15 steps",
 * with its most used tools as icons at the end and, while it works, a cheeky line beneath.
 */
const Work = memo(function Work({ items, quiet, ctx, working, turnRunning }: WorkProps) {
  // Working while a step runs, and between steps while the turn goes on with nothing after this run yet.
  const live = working || items.some((i) => i.status === 'running')
  const phrases = usePreferences().workPhrases !== false
  const [open, setOpen] = useState(false)
  const [now, setNow] = useState(() => Date.now())
  // Opened when something asks to be taken to one of its steps.
  useEffect(() => {
    if (!quiet) return
    const on = (e: Event) => {
      const id = (e as CustomEvent<string>).detail
      if (items.some((i) => i.id === id)) setOpen(true)
    }
    window.addEventListener(REVEAL, on)
    return () => window.removeEventListener(REVEAL, on)
  }, [quiet, items])
  useEffect(() => {
    if (!live || !quiet) return
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [live, quiet])
  const renderRows = () => (
    <div className="ml-[5px] space-y-px border-l border-border pl-3">
      {items.map((i) => (
        <div key={i.id} data-item-id={i.id}>
          <ItemControl item={i} ctx={ctx} />
        </div>
      ))}
    </div>
  )
  if (!quiet) return renderRows()
  const start = Date.parse(items[0].startedAt ?? '')
  const last = items[items.length - 1]
  const end = live ? now : Date.parse(last.endedAt ?? last.startedAt ?? '')
  // Under a second is not worth a number.
  const took = Number.isFinite(start) && Number.isFinite(end) && end - start >= 1000 ? clock(end - start) : ''
  const steps = items.reduce((count, item) => count + Number(item.type !== 'request'), 0) || items.length
  // Announce failures in the summary and show their details on the expanded steps.
  const failed = items.reduce((count, item) => count + Number(item.status === 'failed'), 0)
  return (
    <div data-shape="work" data-status={live ? 'running' : 'completed'}>
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className="-mx-1.5 block w-fit max-w-[calc(100%+0.75rem)] cursor-pointer rounded-md px-1.5 py-1 text-left text-xs text-muted-foreground hover:bg-elevated/70"
      >
        <span className="flex min-w-0 flex-wrap items-center gap-x-2">
          <span className={cn('truncate font-medium tabular-nums', live && 'text-foreground')}>
            {live ? 'Working' : 'Worked'}
            {took && ` for ${took}`}
          </span>
          <span className="truncate">{`${steps} ${steps === 1 ? 'step' : 'steps'}`}</span>
          {failed > 0 && <span className="sr-only">{`, ${failed} failed`}</span>}
          <span className="flex shrink-0 items-center gap-2">
            <ToolStack items={items} serverIcons={ctx.serverIcons} />
            <ChevronRight className={cn('size-3 shrink-0 text-faint-foreground transition-transform', open && 'rotate-90')} />
          </span>
        </span>
        {phrases && <WorkPhrase live={live} turn={items[0].turnId} turnRunning={turnRunning} />}
      </button>
      {open && <div className="mt-1">{renderRows()}</div>}
    </div>
  )
}, sameWork)

/** Items as the canvas shows them: a note stands alone, and the steps around it stay one run. */
export function groupConversation(items: Item[], requests: Map<string, Request>, childWorking?: boolean, artifacts?: boolean, apps = false): { blocks: Block[]; kids: Map<string, Item[]> } {
  const ids = new Set(items.map((i) => i.id))
  const kids = new Map<string, Item[]>()
  const blocks: Block[] = []
  for (const i of items) {
    if (hidden(i)) continue
    // A child whose card is on an older page still belongs to that child's canvas.
    if (i.parentItemId && !ids.has(i.parentItemId) && childWorking === undefined) continue
    if (i.parentItemId && ids.has(i.parentItemId)) {
      const siblings = kids.get(i.parentItemId)
      if (siblings) siblings.push(i)
      else kids.set(i.parentItemId, [i])
      continue
    }
    const last = blocks[blocks.length - 1]
    if (last?.kind === 'item' && repeatedCompaction(last.item, i)) {
      last.item = i
      continue
    }
    const work = isWork(i, requests, artifacts, apps)
    if (work && last?.kind === 'work' && last.items[0].turnId === i.turnId) last.items.push(i)
    else blocks.push(work ? { kind: 'work', items: [i] } : { kind: 'item', item: i })
  }
  return { blocks, kids }
}

/**
 * A session's items as a conversation: what was said in full, what was done as runs of steps,
 * a card opening each sub-agent's own canvas, and a note where a turn ended in a way the items
 * do not show.
 */
export function Conversation({
  items,
  turns,
  requests,
  canSteer,
  onAnswer,
  quiet = false,
  childWorking,
  image,
  loopback,
  fork,
  pinned,
  onQueued,
  onCommit,
  onArtifact,
  artifacts,
  lastSeen,
}: {
  items: Item[]
  turns: Map<string, Turn>
  requests: Map<string, Request>
  canSteer: boolean
  onAnswer: Ctx['onAnswer']
  childWorking?: boolean
  /** Fold each run of steps into one line. */
  quiet?: boolean
  image?: (path: string) => Promise<string>
  loopback?: (port: number, pathAndQuery: string) => Promise<number>
  fork?: Ctx['fork']
  pinned?: string
  onQueued?: Ctx['onQueued']
  onCommit?: Ctx['onCommit']
  onArtifact?: Ctx['onArtifact']
  /** Claude artifacts (Labs): draw a call that made one as the artifact. */
  artifacts?: boolean
  lastSeen?: SeenPoint
}) {
  const apps = useFeature('mcp_apps')
  const { blocks, kids } = useMemo(() => groupConversation(items, requests, childWorking, artifacts, apps), [items, requests, childWorking, artifacts, apps])
  // Rebuilt only when an icon arrives or changes, so rows do not redraw on every update.
  const found = serverIconsOf(items)
  const iconSig = [...found].map(([s, i]) => s + '=' + i.light + '|' + (i.dark ?? '')).join(',')
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const serverIcons = useMemo(() => found, [iconSig])
  const senders = useContext(SenderMarks)
  const ctx = useMemo<Ctx>(
    () => ({
      children: (id) => kids.get(id) ?? [],
      request: (id) => requests.get(id),
      canSteer,
      onAnswer,
      image,
      loopback,
      fork,
      pinned,
      queued: (item) => !!item.turnId && turns.get(item.turnId)?.status === 'queued',
      onQueued,
      serverIcons,
      senders,
      onCommit,
      onArtifact,
      artifacts,
    }),
    [kids, requests, canSteer, onAnswer, image, loopback, fork, pinned, turns, onQueued, serverIcons, senders, onCommit, onArtifact, artifacts],
  )

  const turnOf = (b?: Block) => (b?.kind === 'item' ? b.item.turnId : b?.items[0].turnId)
  // Each turn's latest block: a queued message can sit between two runs of the same turn.
  const latest = new Map<string | undefined, number>()
  blocks.forEach((b, n) => latest.set(turnOf(b), n))
  const unseen = unseenOrdinal(items, lastSeen)
  const marker = unseen === undefined ? -1 : blocks.findIndex(b => {
    const end = b.kind === 'item' ? b.item.ordinal : b.items.at(-1)?.ordinal
    return end !== undefined && end >= unseen
  })
  return (
    <MachineImages.Provider value={image}>
      {blocks.map((b, n) => {
        const id = turnOf(b)
        const turn = id ? turns.get(id) : undefined
        const closes = turnOf(blocks[n + 1]) !== id
        const running = childWorking === undefined ? turnRunning(turn) : childWorking && n === blocks.length - 1
        const first = b.kind === 'item' ? b.item : b.items[0]
        const last = b.kind === 'item' ? b.item : b.items.at(-1)!
        return (
          <Fragment key={first.id}>
            {n === marker && <LastSeen />}
            <div id={b.kind === 'item' ? 'item-' + b.item.id : undefined} data-item-id={b.kind === 'item' ? b.item.id : undefined}
              data-reading-id={first.id} data-reading-ordinal={first.ordinal} data-reading-end={last.id}
              data-reading-end-ordinal={last.ordinal} data-reading-stamp={readingStamp(last)}
              data-reading-complete={last.status !== 'running' && last.body?.streaming !== true}
              className="space-y-3">
              {b.kind === 'item' ? (
                <ItemControl item={b.item} ctx={ctx} />
              ) : (
                <Work items={b.items} quiet={quiet} ctx={ctx} working={running && latest.get(id) === n} turnRunning={running} />
              )}
              {turn && closes && <TurnNote turn={turn} />}
            </div>
          </Fragment>
        )
      })}
    </MachineImages.Provider>
  )
}
