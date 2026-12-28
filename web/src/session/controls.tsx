// A control for every shape the session contract can send (docs/contract.md).
// Each item type and request kind has one here; anything else falls to <Unknown>, which the
// gallery's test treats as a failure, so a shape cannot be added without a control.

import { Diagram } from './Diagram'
import { CodeBlock } from './CodeBlock'
import { parseDiff } from './diff'
import { Children, createContext, memo, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import Markdown, { defaultUrlTransform, type Components } from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { toast } from 'sonner'
import {
  AppWindow,
  Check,
  ChevronRight,
  CircleDashed,
  CircleDot,
  Clock3,
  Copy,
  ExternalLink,
  FilePen,
  ArrowDown,
  GitFork,
  Globe,
  ImageIcon,
  Info,
  KeyRound,
  Bell,
  Brain,
  ListChecks,
  LoaderCircle,
  MessageCircleQuestion,
  MoreHorizontal,
  RotateCcw,
  Scissors,
  ShieldAlert,
  ShieldQuestion,
  SquareTerminal,
  Target,
  TriangleAlert,
  UserRound,
  Wrench,
} from 'lucide-react'
import { toolIcon, type IconComponent, type ServerIcon } from './toolIcons'
import { gitActivity } from './gitActivity'
import { SubagentCard } from './SubagentCard'
import { useRequestVisibility } from './requestVisibility'
import { GitCards } from './GitCard'
import { Button } from '../ui/components/button'
import { Input } from '../ui/components/input'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '../ui/components/dropdown-menu'
import { cn, contentLink, linkTarget, typing, useArmed, useCopy, webUrl } from '../lib'
import { LinkedText } from './links'
import { ImageMenu } from './ImageMenu'
import { operatorNote, type OperatorNote } from './operatorNote'
import { artifactRow, type ArtifactRow } from './artifactRow'
import { mcpApp, type McpApp } from './mcpApp'
import { McpAppView } from './McpAppView'
import { useFeature } from '../features'
import type { Previewed } from './ArtifactPreview'
import { askedQuestion, outcomeVerb, questionOutcome, receivedText, type AskedQuestion, type QuestionOutcomeRow } from './questionRows'
import { Visible, visibleText } from './visible'
import { LoopbackSignIn } from './LoopbackSignIn'
import { AgentIcon } from '../agents/AgentIcon'
import { HarnessGlyph, PulseDots } from '../components/HarnessIcon'
import { JsonBlock, parseJson } from '../components/JsonTree'
import { StatusPill, type Tone } from '../components/StatusPill'
import { parseAgentMessage, type AgentMessage } from './agentMessage'
import { parseWakeMessage } from './wakeMessage'
import { parseHandover, type Handover } from './questionDelegate'
import { McpMark } from './McpMark'
import type { SenderMark } from './senders'
import type { Answer, Failure, Item, ItemStatus, Question, Request, Turn } from '../outpost/sessions'

const REQUEST_KINDS: readonly string[] = ['command', 'file_change', 'tool', 'question', 'elicitation', 'plan']

export interface Ctx {
  /** Items nested under another (a sub-agent's own steps). */
  children: (parentId: string) => Item[]
  request: (id: string) => Request | undefined
  canSteer: boolean
  /** Answers a request. A promise that rejects means the machine did not take the answer. */
  onAnswer: (requestId: string, answer: Answer) => Promise<unknown> | void
  /** Replays a sign-in's callback on the machine; answers with the HTTP status it got. */
  loopback?: (port: number, pathAndQuery: string) => Promise<number>
  /** Reads an image attached to a message from the machine, as something an <img> can show. */
  image?: (path: string) => Promise<string>
  /** What forks the session from this reply, where that can be done. */
  fork?: (item: Item) => (() => void) | undefined
  /** The request held above the composer; where it and those behind it were asked, they are only marked. */
  pinned?: string
  /** Each tool server's icon in this conversation, for its steps that did not carry it. */
  serverIcons?: Map<string, ServerIcon>
  /** Sessions this browser can see, keyed by session id, so a message can show the sender's icon. */
  senders?: ReadonlyMap<string, SenderMark>
  /** Shows what an artifact was made from, where a preview can be drawn. */
  onArtifact?: (artifact: Previewed) => void
  /** Claude artifacts (Labs): draw a call that made one as the artifact, not as a tool step. */
  artifacts?: boolean
  /** Whether a message is still waiting in a queued turn of its own. */
  queued?: (item: Item) => boolean
  /** Sends a queued message now (into the running turn), or takes it back. */
  onQueued?: (messageId: string, op: 'message.send_now' | 'message.remove') => void
  /** Opens a commit a git step made, in the changes panel. */
  onCommit?: (sha: string, subject?: string, cwd?: string) => void
}

const str = (v: unknown) => (typeof v === 'string' ? v : v == null ? '' : JSON.stringify(v, null, 2))
const firstLine = (s: string) => s.trim().split('\n')[0] ?? ''

/** An image that was sent with a message. It lives on the machine, so it is fetched from there. */
function SentImage({ path, load, label, wide }: { path: string; load?: (path: string) => Promise<string>; label?: string; wide?: boolean }) {
  const [url, setUrl] = useState<string | null>(null)
  const [failed, setFailed] = useState(false)
  const [big, setBig] = useState(false)
  useEffect(() => {
    let live = true
    if (!load) return setFailed(true)
    load(path).then(async (u) => {
      // Keep the placeholder until the browser knows the image's dimensions. Replacing it
      // with an undecoded image briefly collapses the row before the picture gets its height.
      const image = new Image()
      image.src = u
      await image.decode()
      if (live) setUrl(u)
    }).catch(() => { if (live) setFailed(true) })
    return () => {
      live = false
    }
  }, [path, load])
  const name = path.split('/').pop() ?? 'image'
  if (failed) return <span className="rounded-md border border-border px-2 py-1 font-mono text-[11px] text-faint-foreground">{label || name}</span>
  if (!url) return <span className="inline-block size-20 animate-pulse rounded-md border border-border bg-elevated" />
  return (
    <ImageMenu name={name}>
      <button type="button" onClick={() => setBig(true)} className="cursor-zoom-in" aria-label={`Open ${name}`}>
        <img src={url} alt={label || 'Attached image'} className={cn('max-w-full rounded-md border border-border object-contain', wide ? 'max-h-80' : 'max-h-40')} />
      </button>
      {big && (
        <button type="button" onClick={() => setBig(false)} aria-label="Close the image" className="fixed inset-0 z-50 flex cursor-zoom-out items-center justify-center bg-black/85 p-4">
          <img src={url} alt={label || 'Attached image'} className="max-h-[calc(100dvh-2rem)] max-w-[calc(100vw-2rem)] rounded-md object-contain" />
        </button>
      )}
    </ImageMenu>
  )
}

/**
 * How an image on the machine is read: handed down from the session, so anything that draws
 * Markdown can show a file the agent points at.
 */
export const MachineImages = createContext<((path: string) => Promise<string>) | undefined>(undefined)

/** A path as written in Markdown. A stray percent sign is not an escape, and must not throw. */
function plainPath(src: string): string {
  const path = src.replace(/^file:\/\//, '')
  try {
    return decodeURI(path)
  } catch {
    return path
  }
}

/**
 * An image in an agent's reply. A path on the machine (absolute, in the home folder, or relative
 * to the session's folder) is fetched from the machine and shown. An address on the web is not
 * loaded: the page takes images from nowhere but the machine, so it is left as a link.
 */
function ReplyImage({ src, alt }: { src?: string; alt?: string }) {
  const load = useContext(MachineImages)
  if (!src) return null
  if (/^(https?:)?\/\//i.test(src) || src.startsWith('data:'))
    return (
      <a href={src} target="_blank" rel="noreferrer">
        {alt || src}
      </a>
    )
  return <SentImage path={plainPath(src)} load={load} label={alt} wide />
}

// One address per distinct drawing for the life of the page, so a drawing that leaves the
// screen and comes back (scrolling, a re-render) is the same picture and does not blink.
const drawings = new Map<string, string>()
function drawingURL(source: string): string {
  let url = drawings.get(source)
  if (!url) drawings.set(source, (url = URL.createObjectURL(new Blob([source], { type: 'image/svg+xml' }))))
  return url
}

/**
 * An SVG the agent wrote into its reply. It is shown through an <img>, where a browser draws
 * the picture and runs none of it: no script, no outside requests, no access to the page.
 */
const Drawing = memo(function Drawing({ source }: { source: string }) {
  const url = drawingURL(source.trim())
  const [big, setBig] = useState(false)
  const [showSource, setShowSource] = useState(false)
  return (
    <div className="my-2" data-shape-part="drawing">
      <ImageMenu name="drawing.svg" vector>
      <button type="button" onClick={() => setBig(true)} aria-label="Open the drawing" className="block w-full cursor-zoom-in rounded-md border border-border bg-card p-3">
        <img src={url} alt="A drawing in the reply" decoding="sync" className="mx-auto max-h-96 max-w-full" />
      </button>
      {showSource && <CodeBlock language="svg" source={source} />}
      <button type="button" className="mt-1 cursor-pointer text-[11px] text-muted-foreground hover:text-foreground" aria-pressed={showSource} aria-label={showSource ? 'Hide source' : 'Show source'} onClick={() => setShowSource((v) => !v)}>
        Source
      </button>
      {big && (
        <button type="button" onClick={() => setBig(false)} aria-label="Close the drawing" className="fixed inset-0 z-50 grid cursor-zoom-out place-items-center bg-background/95 p-4">
          <img src={url} alt="A drawing in the reply" className="max-h-full max-w-full" />
        </button>
      )}
      </ImageMenu>
    </div>
  )
})

// Where a reply's unfinished fenced block begins (Infinity when there is none). Handed down
// rather than closed over, so the renderers below are the same functions on every render: a
// drawing is then kept as it is, not thrown away and made again each time the page re-renders.
const OpenFrom = createContext(Infinity)

function Fenced({ children, node }: { children?: ReactNode; node?: { position?: { end: { offset?: number } } } }) {
  const unfinished = (node?.position?.end.offset ?? 0) >= useContext(OpenFrom)
  const code = Children.toArray(children)[0] as { props?: { className?: string; children?: unknown } } | undefined
  const language = code?.props?.className?.replace(/^language-/, '') ?? ''
  // Markdown adds one newline for the HTML block. Keep all whitespace in the snippet itself.
  const source = String(code?.props?.children ?? '').replace(/\n$/, '')
  const kind = language.toLowerCase()
  if (unfinished && (kind === 'mermaid' || kind === 'svg'))
    return (
      <div data-shape-part="drawing-pending" className="my-2 flex items-center gap-2 rounded-md border border-dashed border-border px-3 py-2 text-xs text-muted-foreground">
        <LoaderCircle className="size-3.5 animate-spin" /> Drawing…
      </div>
    )
  // A fenced block marked as mermaid is drawn as the diagram it describes.
  if (kind === 'mermaid') return <Diagram source={source} />
  // An SVG written straight into the reply is drawn too, as a picture.
  if (kind === 'svg' && /<svg[\s>][\s\S]*<\/svg>/i.test(source)) return <Drawing source={source} />
  return <CodeBlock language={language} source={source} unfinished={unfinished} />
}

// A Markdown link can itself contain code. Only linkify code outside an existing link.
const InMarkdownLink = createContext(false)

// A link the text wrote never takes this tab anywhere: another site opens in a tab of its own,
// and an address on this app's own origin is not a link at all.
const MarkdownLink: NonNullable<Components['a']> = ({ node, children, href, ...rest }) => {
  const link = contentLink(href)
  return (
    <InMarkdownLink.Provider value={true}>
      {!link ? <span>{children}</span>
        : link.external ? <a {...rest} href={link.href} target="_blank" rel="noopener noreferrer">{children}</a>
        : <a {...rest} href={link.href}>{children}</a>}
    </InMarkdownLink.Provider>
  )
}

const MarkdownCode: NonNullable<Components['code']> = ({ node, children, ...rest }) => {
  const inLink = useContext(InMarkdownLink)
  return <code {...rest}>{!inLink && typeof children === 'string' ? <LinkedText>{children}</LinkedText> : children}</code>
}

const MARKDOWN = {
  remarkPlugins: [remarkGfm],
  // Keep file paths as they are written; everything else goes through the usual filter.
  urlTransform: (url: string, key: string) => (key === 'src' && !/^[a-z][a-z0-9+.-]*:/i.test(url.replace(/^file:/i, '')) ? url : defaultUrlTransform(url)),
  components: {
    a: MarkdownLink,
    code: MarkdownCode,
    img: ({ src, alt }: { src?: unknown; alt?: string }) => <ReplyImage src={typeof src === 'string' ? src : undefined} alt={alt} />,
    pre: Fenced,
  },
}

/** Markdown as the assistant writes it. Nothing here runs HTML from the text. */
export const Prose = memo(function Prose({ text, className, streaming = false }: { text: string; className?: string; streaming?: boolean }) {
  // While a reply is still being written, its last fenced block may be only half there. A
  // half-written diagram or drawing is not drawn: it waits, as a quiet placeholder, until its
  // closing fence has arrived.
  const fences = streaming ? (text.match(/^[ \t]*(```|~~~)/gm)?.length ?? 0) : 0
  const openFrom = fences % 2 === 1 ? text.trimEnd().length : Infinity
  return (
    <div className={cn('prose-outpost min-w-0 text-[13px] leading-[1.55]', className)}>
      <OpenFrom.Provider value={openFrom}>
        <Markdown {...MARKDOWN}>{text}</Markdown>
      </OpenFrom.Provider>
    </div>
  )
})

/** What the user (or the agent that started a sub-agent) said, on the right. */
function UserBubble({ children }: { children: string }) {
  return <div className="max-w-[85%] whitespace-pre-wrap break-words rounded-lg border border-border bg-elevated px-3 py-1.5 text-[13px] leading-5"><LinkedText>{children}</LinkedText></div>
}

function Code({ children, className }: { children: ReactNode; className?: string }) {
  return <pre className={cn('max-h-80 overflow-auto whitespace-pre-wrap break-words rounded-md bg-code px-2.5 py-2 font-mono text-[11.5px] leading-[1.5] text-code-foreground', className)}>{Children.map(children, (child) => typeof child === 'string' ? <LinkedText>{child}</LinkedText> : child)}</pre>
}

function ToolPayload({ value, error = false }: { value: unknown; error?: boolean }) {
  const parsed = useMemo(() => parseJson(value), [value])
  if (parsed !== null) return <JsonBlock value={parsed} error={error} />
  return <Code className={cn(error && 'text-danger')}>{str(value)}</Code>
}

// Formatting a time for the locale is slow enough to matter across a long conversation, and a
// message's time never changes: each is worked out once.
const clocks = new Map<string, { short: string; full: string } | null>()
function clockOf(at: string) {
  let c = clocks.get(at)
  if (c === undefined) {
    const d = new Date(at)
    c = Number.isNaN(+d) ? null : { short: d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' }), full: d.toLocaleString() }
    if (clocks.size > 5000) clocks.clear()
    clocks.set(at, c)
  }
  return c
}

/**
 * What can be done with a queued message. A finger opens it on a whole tap, not on touching down:
 * the menu opens over the button (upwards, at the foot of the conversation), and the finger
 * lifting there would otherwise choose whatever item it lands on.
 */
function QueuedMenu({ className, sendNow, remove }: { className: string; sendNow: () => void; remove: () => void }) {
  const [open, setOpen] = useState(false)
  const touch = useRef(false)
  return (
    <DropdownMenu open={open} onOpenChange={setOpen}>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          size="iconSm"
          aria-label="Queued message actions"
          title="More"
          className={className}
          onPointerDown={(e) => {
            touch.current = e.pointerType !== 'mouse'
            if (touch.current) e.preventDefault() // the menu's own handler opens it on touch-down
          }}
          onClick={() => {
            if (touch.current) setOpen((o) => !o)
          }}
        >
          <MoreHorizontal />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="min-w-0 text-xs">
        <DropdownMenuItem className="py-1 text-xs" onSelect={sendNow}>
          Send now
        </DropdownMenuItem>
        <DropdownMenuItem className="py-1 text-xs text-muted-foreground" onSelect={remove}>
          Remove
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/** Under a message: when it was said, and buttons to copy it and to fork from it. Faint until wanted. */
function MessageMeta({
  text,
  at,
  note,
  end = false,
  onFork,
  queued,
}: {
  text: string
  at?: string | null
  note?: string
  end?: boolean
  onFork?: () => void
  /** A message still waiting: what can be done with it before it goes. */
  queued?: { sendNow: () => void; remove: () => void }
}) {
  // A copy the browser refuses says nothing.
  const { copied, copy } = useCopy(1500)
  const when = at ? clockOf(at) : null
  // The time beside them is a hint and fainter; these are controls.
  const action = '-m-1 [&_svg]:size-3'
  return (
    <div data-shape-part="message-meta" className={cn('mt-1 flex items-center gap-2 text-[11px] leading-4 text-faint-foreground', end && 'justify-end')}>
      {note && <span>{note}</span>}
      {queued && <QueuedMenu className={cn(action, 'mr-2')} sendNow={queued.sendNow} remove={queued.remove} />}
      {when && (
        <time dateTime={at!} title={when.full} className="font-mono">
          {when.short}
        </time>
      )}
      <Button variant="ghost" size="iconSm" onClick={() => void copy(text)} aria-label={copied ? 'Copied' : 'Copy the message'} title="Copy" className={action}>
        {copied ? <Check className="text-success" /> : <Copy />}
      </Button>
      {onFork && (
        <Button variant="ghost" size="iconSm" onClick={onFork} aria-label="Fork from here" title="Fork" className={action}>
          <GitFork />
        </Button>
      )}
    </div>
  )
}

/**
 * An image the agent generated. While it runs, a placeholder holds its place; once done, the
 * picture (a file on the machine, read like any other image here) with the prompt it was made
 * from; if it failed, why. The image's data is never in the item.
 */
function GeneratedImage({ item, load }: { item: Item; load?: (path: string) => Promise<string> }) {
  const b = item.body ?? {}
  const path = typeof b.path === 'string' && b.path ? b.path : ''
  const revised = typeof b.revisedPrompt === 'string' ? b.revisedPrompt.trim() : ''
  const failure = typeof b.failure === 'string' ? b.failure : ''
  const running = item.status === 'running'
  const failed = item.status === 'failed' || item.status === 'blocked'
  const label = running ? 'Generating an image' : failed ? 'The image was not generated' : item.status === 'completed' ? 'Generated an image' : 'Image generation'
  const prompt = revised && (
    <p className="text-xs leading-5 text-muted-foreground">
      <span className="italic text-faint-foreground">Revised prompt: </span>
      {revised}
    </p>
  )
  // Once there is a picture, it takes the step's place: the image, and the prompt under it.
  if (path && !running && !failed)
    return (
      <div data-shape="image_generation" data-status={item.status} className="space-y-1.5">
        <SentImage path={path} load={load} label={revised || 'Generated image'} wide />
        {prompt}
      </div>
    )
  return (
    <div data-shape="image_generation" data-status={item.status}>
      <div className="-mx-1.5 flex items-center gap-2 px-1.5 py-1">
        <ImageIcon className={cn('size-3.5 shrink-0', failed ? 'text-danger' : 'text-faint-foreground')} />
        <span className={cn('min-w-0 flex-1 truncate text-xs font-medium', failed ? 'text-danger' : 'text-foreground')}>{label}</span>
        <State status={item.status} />
      </div>
      <div className="mb-1.5 ml-[6px] mt-1 space-y-1.5 border-l border-border pl-3">
        {running && <div data-shape-part="placeholder" aria-label="The image is being generated" className="h-40 w-full max-w-sm animate-pulse rounded-md border border-border bg-elevated" />}
        {!running && !failed && <p className="text-xs text-faint-foreground">The image is not on this machine.</p>}
        {prompt}
        {failure && <p className="whitespace-pre-wrap text-xs text-danger">{failure}</p>}
      </div>
    </div>
  )
}

/** How an item's state reads at the end of its row. Running is the spinner; done says nothing. */
function State({ status }: { status: ItemStatus }) {
  switch (status) {
    case 'running':
      return <LoaderCircle className="size-3.5 shrink-0 animate-spin text-muted-foreground" aria-label="Running" />
    case 'waiting':
      return <span className="shrink-0 text-xs font-semibold text-warning">Waiting</span>
    case 'failed':
      return <span className="shrink-0 text-xs font-semibold text-danger">Failed</span>
    case 'interrupted':
      return <span className="shrink-0 text-xs font-semibold text-muted-foreground">Stopped</span>
    case 'declined':
      return <span className="shrink-0 text-xs font-semibold text-muted-foreground">Denied</span>
    case 'blocked':
      return <span className="shrink-0 text-xs font-semibold text-danger">Blocked</span>
    default:
      return null
  }
}

/** A token count as it is written beside a step: 812, 27.4k, 167k. */
const tokens = (n: number) => (n >= 1000 ? `${(n / 1000).toFixed(n >= 100_000 ? 0 : 1)}k` : String(n))

/** How long something took: 48s, 8m 32s, 1h 05m. */
function took(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000))
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  return m < 60 ? `${m}m ${String(s % 60).padStart(2, '0')}s` : `${Math.floor(m / 60)}h ${String(m % 60).padStart(2, '0')}m`
}

/** One of the agent's own words for a state, as a label: budget_limited is "Budget limited". */
const worded = (word: string) => {
  const w = word.replace(/_/g, ' ').trim()
  return w.charAt(0).toUpperCase() + w.slice(1)
}

/**
 * A goal's state as a dot and a word. The word is the agent's own: its status, or while the goal
 * is active the phase of the work. Every kind of pause reads "Paused".
 */
function goalState(b: { status?: unknown; phase?: unknown; verifying?: unknown }): { tone: Tone; label: string } {
  const status = str(b.status)
  const phase = str(b.phase)
  if (status === 'active') {
    if (b.verifying === true || phase.startsWith('verif')) return { tone: 'accent', label: 'Verifying' }
    return { tone: 'accent', label: phase && phase !== 'idle' ? worded(phase) : 'Active' }
  }
  if (status === 'complete') return { tone: 'success', label: 'Complete' }
  if (status.endsWith('paused')) return { tone: 'muted', label: 'Paused' }
  if (status === 'blocked') return { tone: 'danger', label: 'Blocked' }
  if (status === 'budget_limited') return { tone: 'warning', label: 'Budget limited' }
  return { tone: 'muted', label: worded(status) || 'Unknown' }
}

/** One step of a turn: an icon, what it is, a one-line summary, and the detail on demand. */
function Step({
  shape,
  status,
  icon: Icon,
  label,
  summary,
  mono = true,
  open: startOpen = false,
  state,
  children,
}: {
  shape: string
  status: ItemStatus
  icon: IconComponent
  label: string
  summary?: string
  mono?: boolean
  open?: boolean
  /** A state of the step's own, for one the item's status does not say (a goal's). */
  state?: ReactNode
  children?: ReactNode
}) {
  const [open, setOpen] = useState(startOpen)
  const has = Children.toArray(children).length > 0
  // A refused call reads like a failed one; the word at the end says which it was.
  const red = state === undefined && (status === 'failed' || status === 'blocked')
  // A step is a row, not a card: the turn it belongs to draws the rule down its left, and the
  // detail hangs off that rule when the row is opened.
  return (
    <div data-shape={shape} data-status={status}>
      <button
        type="button"
        disabled={!has}
        aria-expanded={has ? open : undefined}
        onClick={() => setOpen((o) => !o)}
        className={cn('-mx-1.5 flex w-fit max-w-[calc(100%+0.75rem)] items-center gap-2 rounded-md px-1.5 py-1 text-left', has && 'cursor-pointer hover:bg-elevated/70')}
      >
        <Icon className={cn('size-3.5 shrink-0', red ? 'text-danger' : 'text-faint-foreground')} />
        <span className={cn('shrink-0 text-xs font-medium', red ? 'text-danger' : 'text-foreground')}>{label}</span>
        <span className={cn('min-w-0 truncate text-xs text-muted-foreground', mono && 'font-mono text-[11.5px]')}>{summary}</span>
        {state ?? <State status={status} />}
        {has && <ChevronRight className={cn('size-3 shrink-0 text-faint-foreground transition-transform', open && 'rotate-90')} />}
      </button>
      {has && open && <div className="mb-1.5 ml-[6px] mt-1 space-y-1.5 border-l border-border pl-3">{children}</div>}
    </div>
  )
}

const ROW_TONE = {
  added: 'border-success bg-success/10 text-success-strong',
  removed: 'border-danger bg-danger/10 text-danger-strong',
  context: 'border-transparent',
} as const

/**
 * A unified diff drawn as lines: old and new line numbers in the gutter, an edge marking what was
 * added or removed, and the words that changed within an edited line.
 */
export function Diff({ text, whole, className }: { text: string; whole?: 'added' | 'removed'; className?: string }) {
  const rows = useMemo(() => parseDiff(text, whole), [text, whole])
  const digits = rows.reduce((d, r) => (r.kind === 'context' || r.kind === 'added' || r.kind === 'removed' ? Math.max(d, String(r.old ?? '').length, String(r.new ?? '').length) : d), 0)
  const gutter = digits > 0
  const num = (n: number | undefined) => (
    <span className="shrink-0 select-none pr-1.5 text-right text-faint-foreground/80" style={{ width: `${digits + 1}ch` }}>
      {n ?? ''}
    </span>
  )
  return (
    <div data-testid="diff" className={cn('max-h-80 overflow-auto rounded-md bg-code py-1 font-mono text-[11.5px] leading-[1.5] text-code-foreground', className)}>
      {rows.map((r, i) => {
        if (r.kind === 'hunk')
          return (
            <div key={i} className={cn('truncate bg-info/10 px-2.5 py-0.5 font-sans text-[11px] text-info', i > 0 && 'mt-1', i < rows.length - 1 && 'mb-1')}>
              ⋯{r.line !== undefined && <> line {r.line}</>}
              {r.context && <>{r.line !== undefined ? ' · ' : ' '}<span className="font-mono">{r.context}</span></>}
            </div>
          )
        if (r.kind === 'note')
          return (
            <div key={i} className="px-2.5 font-sans text-[11px] italic text-faint-foreground">
              {r.text}
            </div>
          )
        const strong = r.kind === 'added' ? 'rounded-md bg-success/30' : 'rounded-md bg-danger/30'
        return (
          <div key={i} className={cn('flex border-l-2 pr-2.5', ROW_TONE[r.kind], !gutter && 'pl-2')}>
            {gutter && (
              <>
                {num(r.old)}
                {num(r.new)}
              </>
            )}
            <span className="min-w-0 flex-1 whitespace-pre-wrap break-words">
              {r.kind !== 'context' && <span className="sr-only">{r.kind === 'added' ? 'Added: ' : 'Removed: '}</span>}
              {r.segments ? r.segments.map((s, k) => (s.changed ? <span key={k} className={strong}>{s.text}</span> : s.text)) : r.text || ' '}
            </span>
          </div>
        )
      })}
    </div>
  )
}

const CHANGE: Record<string, string> = { add: 'New', update: 'Edited', delete: 'Deleted', move: 'Moved' }

// How much changed, counted from the diff, so the row says it without being opened. Counted
// once per list of changes: an item's body is replaced, never edited, when it changes.
const counted = new WeakMap<object, { added: number; removed: number }>()
function linesChanged(changes: { diff: string }[]) {
  let n = counted.get(changes)
  if (!n) {
    n = { added: 0, removed: 0 }
    for (const c of changes)
      for (const line of (c.diff ?? '').split('\n')) {
        if (line.startsWith('+') && !line.startsWith('+++')) n.added++
        else if (line.startsWith('-') && !line.startsWith('---')) n.removed++
      }
    counted.set(changes, n)
  }
  return n
}

/**
 * Whether a row would draw the same as before. Rows are kept as they are while a reply streams
 * in below them: the item is the same object, and what it reads from ctx has not changed.
 */
export function sameRow(a: { item: Item; ctx: Ctx }, b: { item: Item; ctx: Ctx }): boolean {
  if (a.item !== b.item) return false
  if (a.ctx === b.ctx) return true
  if (a.ctx.canSteer !== b.ctx.canSteer || a.ctx.onAnswer !== b.ctx.onAnswer || a.ctx.image !== b.ctx.image || a.ctx.loopback !== b.ctx.loopback || a.ctx.onCommit !== b.ctx.onCommit) return false
  switch (a.item.type) {
    case 'tool': {
      const server = str(a.item.body?.server)
      const was = a.ctx.serverIcons?.get(server), now = b.ctx.serverIcons?.get(server)
      return was?.light === now?.light && was?.dark === now?.dark
    }
    case 'request': {
      const id = str(a.item.body?.requestId)
      return a.ctx.request(id) === b.ctx.request(id) && !a.ctx.pinned === !b.ctx.pinned && (a.ctx.pinned === id) === (b.ctx.pinned === id)
    }
    case 'assistant_message':
      return !a.ctx.fork?.(a.item) === !b.ctx.fork?.(b.item)
    case 'user_message': {
      const left = senderMark(a.item, a.ctx.senders)
      const right = senderMark(b.item, b.ctx.senders)
      return a.ctx.onQueued === b.ctx.onQueued && !a.ctx.queued?.(a.item) === !b.ctx.queued?.(b.item)
        && left?.name === right?.name && left?.harness === right?.harness
        && !!left?.agent === !!right?.agent && left?.agent?.iconUrl === right?.agent?.iconUrl && left?.agent?.iconColor === right?.agent?.iconColor
    }
    case 'subagent':
      // Its own steps are drawn inside it, from ctx.
      return false
    default:
      return true
  }
}

function senderMark(item: Item, senders?: ReadonlyMap<string, SenderMark>): SenderMark | undefined {
  const text = item.body?.text
  if (typeof text !== 'string') return undefined
  const msg = parseAgentMessage(text)
  if (!msg?.session || msg.source === 'mcp') return undefined
  return senders?.get(msg.session)
}

/** The sender's own mark. A named agent uses its icon; any other known session uses its harness. */
function SenderIcon({ message, title, sender }: { message: AgentMessage; title: string; sender?: SenderMark }) {
  if (message.source === 'mcp') return <McpMark className="size-4 shrink-0" />
  if (sender?.agent) return <AgentIcon name={sender.name || title} iconUrl={sender.agent.iconUrl} iconColor={sender.agent.iconColor} px={16} />
  if (sender) return <HarnessGlyph harness={sender.harness} px={16} className="shrink-0" />
  return <AgentIcon name={title} iconUrl="" px={16} />
}

/** A notify_operator call as the note it sent: the message, on its own rule, never the JSON. */
function OperatorNoteRow({ item, note }: { item: Item; note: OperatorNote }) {
  const steer = note.kind === 'steer' && !note.failed && !note.running
  const headerColor = note.failed ? 'text-danger' : note.running ? 'text-foreground' : steer ? 'text-warning' : 'text-info'
  const message = note.message.trim() ? note.message : ''
  return (
    <div data-shape="operator_note" data-status={item.status} data-kind={note.kind} className="ml-[5px] border-l border-border pl-3 wrap-anywhere">
      <div className={cn('flex items-center gap-2 text-xs font-medium', headerColor)}>
        {steer ? (
          <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-warning" />
        ) : (
          <Bell aria-hidden className={cn('size-3.5 shrink-0', note.running && 'text-faint-foreground')} />
        )}
        <span>{note.label}</span>
      </div>
      {message ? <div className="mt-1 whitespace-pre-wrap text-[13px] leading-5"><LinkedText>{message}</LinkedText></div> : null}
      {note.reason ? <p className="mt-1 whitespace-pre-wrap text-xs leading-5 text-danger">{note.reason}</p> : null}
    </div>
  )
}

/** A call that made or changed an artifact as the artifact: its title and its page, never the JSON. */
function ArtifactRowView({ item, artifact, onPreview }: { item: Item; artifact: ArtifactRow; onPreview?: (artifact: Previewed) => void }) {
  const source = artifact.url ? artifact.source : null
  const open = artifact.url ? (
    <span className="inline-flex flex-wrap items-center gap-x-3 gap-y-1">
      <a className="session-link text-xs font-normal text-foreground" href={artifact.url} target="_blank" rel="noopener noreferrer">Open on claude.ai</a>
      {source && onPreview ? (
        <button type="button" className="session-link cursor-pointer text-xs font-normal text-foreground" onClick={() => onPreview({ title: artifact.title, url: artifact.url, source })}>Preview</button>
      ) : null}
    </span>
  ) : null
  return (
    <div data-shape="artifact" data-status={item.status} className="ml-[5px] border-l border-border pl-3 wrap-anywhere">
      <div className={cn('flex flex-wrap items-center gap-x-2 gap-y-1 text-xs font-medium', artifact.failed ? 'text-danger' : artifact.running ? 'text-foreground' : 'text-muted-foreground')}>
        <AppWindow aria-hidden className={cn('size-3.5 shrink-0', artifact.running && 'text-faint-foreground')} />
        <span>{artifact.label}</span>
        {!artifact.title && open}
      </div>
      {artifact.title ? <div className="mt-1 text-[13px] leading-5">{artifact.title}</div> : null}
      {artifact.title && open ? <div className="mt-0.5 leading-4">{open}</div> : null}
      {artifact.reason ? <p className="mt-1 whitespace-pre-wrap text-xs leading-5 text-danger">{artifact.reason}</p> : null}
    </div>
  )
}

/**
 * A call that returned an MCP App's view: with the mcp_apps switch on, the call on a rule of its
 * own and the view under it; off, the call as any other step.
 */
function McpAppTool({ item, app, step, label }: { item: Item; app: McpApp; step: ReactNode; label: string }) {
  if (!useFeature('mcp_apps')) return step
  return (
    <div data-shape="mcp_app" data-status={item.status} className="ml-[5px] space-y-2 border-l border-border pl-3">
      {step}
      <McpAppView app={app} input={item.body?.input} output={str(item.body?.output)} title={label} />
    </div>
  )
}

/** A question_ask call as the question it filed: its title, on its own rule, never the JSON. */
function AskedQuestionRow({ item, asked }: { item: Item; asked: AskedQuestion }) {
  return (
    <div data-shape="asked_question" data-status={item.status} className="ml-[5px] border-l border-border pl-3 wrap-anywhere">
      <div className={cn('flex items-center gap-2 text-xs font-medium', asked.failed ? 'text-danger' : asked.running ? 'text-foreground' : 'text-muted-foreground')}>
        <MessageCircleQuestion aria-hidden className={cn('size-3.5 shrink-0', asked.running && 'text-faint-foreground')} />
        <span>{asked.label}</span>
      </div>
      {asked.title ? <div className="mt-1 text-[13px] leading-5">{asked.title}</div> : null}
      {asked.detail && !asked.failed ? <p className="mt-0.5 text-xs leading-4 text-muted-foreground">{asked.detail}</p> : null}
      {asked.reason ? <p className="mt-1 whitespace-pre-wrap text-xs leading-5 text-danger">{asked.reason}</p> : null}
    </div>
  )
}

/**
 * What the asker was told when its question was closed: who closed it, the choice and their
 * words. What the machine wrote for the agent stays folded under it.
 */
function QuestionOutcomeBubble({ item, outcome, asker }: { item: Item; outcome: QuestionOutcomeRow; asker?: string }) {
  const [open, setOpen] = useState(false)
  const received = receivedText(str(item.body?.text))
  return (
    <div data-shape="user_message" data-question-outcome={outcome.dropped ? 'dropped' : 'answered'} data-status={item.status} className="flex flex-col items-end gap-1">
      <div className="max-w-[85%] rounded-lg border border-border bg-elevated px-3 py-1.5">
        <div className="flex min-w-0 items-center gap-2 text-xs leading-4 text-muted-foreground">
          {outcome.via ? <AgentIcon name={outcome.via} iconUrl="" px={16} /> : <UserRound aria-hidden="true" className="size-4 shrink-0" />}
          <span className="min-w-0 truncate font-medium text-foreground">{outcome.via || 'You'}</span>
          <span className="shrink-0">{outcomeVerb(outcome)}</span>
        </div>
        {outcome.title ? <p className="mt-1 text-xs leading-4 text-muted-foreground wrap-anywhere">{outcome.title}</p> : null}
        {outcome.option ? (
          <div className="mt-0.5 flex items-center gap-1.5 text-[13px] font-semibold leading-5 wrap-anywhere">
            <Check aria-hidden="true" className="size-3.5 shrink-0 text-success" />
            {outcome.option}
          </div>
        ) : null}
        {outcome.parts.map((part, n) => (
          <div key={n} className="mt-1 wrap-anywhere">
            <p className="text-[11px] font-medium leading-4 text-muted-foreground">{part.header || part.question}</p>
            <div className={cn('flex items-center gap-1.5 text-[13px] leading-5', part.chosen && 'font-semibold')}>
              {part.chosen ? <Check aria-hidden="true" className="size-3.5 shrink-0 text-success" /> : null}
              <span className="whitespace-pre-wrap">{part.answer}</span>
            </div>
          </div>
        ))}
        {outcome.note ? <div className="mt-0.5 whitespace-pre-wrap wrap-anywhere text-[13px] leading-5"><LinkedText>{outcome.note}</LinkedText></div> : null}
        {received ? (
          <div className="mt-1.5 border-t border-border pt-1.5">
            <button type="button" aria-expanded={open} onClick={() => setOpen((v) => !v)} className="flex items-center gap-1.5 rounded-md text-xs leading-4 text-muted-foreground hover:text-foreground">
              <ChevronRight aria-hidden="true" className={cn('size-3 shrink-0 transition-transform', open && 'rotate-90')} />
              What {asker || 'the agent'} received
            </button>
            {open ? <div data-question-received className="mt-1.5 whitespace-pre-wrap wrap-anywhere text-xs leading-5 text-muted-foreground">{received}</div> : null}
          </div>
        ) : null}
      </div>
      <MessageMeta text={received} at={item.startedAt} note={item.body?.intent === 'queued' ? 'Queued' : undefined} end />
    </div>
  )
}

/**
 * A question the person handed this agent: their own words, then what the asking agent wrote,
 * quoted under its name and machine so it never reads as the person's (#512).
 */
function HandoverBubble({ item, handover, ctx }: { item: Item; handover: Handover; ctx: Ctx }) {
  const b = item.body ?? {}
  return (
    <div data-shape="user_message" data-handover data-status={item.status} data-intent={b.intent || undefined} className="flex flex-col items-end gap-1">
      <div className="max-w-[85%] rounded-lg border border-border bg-elevated px-3 py-1.5">
        <div className="flex min-w-0 items-center gap-2 text-xs leading-4 text-muted-foreground">
          <UserRound aria-hidden="true" className="size-4 shrink-0" />
          <span className="min-w-0 truncate font-medium text-foreground">You</span>
          <span className="shrink-0">handed over a question</span>
        </div>
        <div data-handover-note className="mt-1 whitespace-pre-wrap wrap-anywhere text-[13px] leading-5">{handover.note}</div>
        <div data-handover-quote className="mt-1.5 border-l border-border pl-3">
          <div className="flex min-w-0 items-center gap-2 text-xs leading-4 text-muted-foreground">
            <AgentIcon name={handover.from || 'Agent'} iconUrl="" px={16} />
            <span className="min-w-0 truncate font-medium text-foreground">{handover.from || 'Agent'}</span>
            {handover.machine ? <span className="shrink-0 font-mono">{handover.machine}</span> : null}
            <span className="shrink-0">asked</span>
          </div>
          <p className="mt-0.5 wrap-anywhere text-[13px] leading-5 text-muted-foreground">{handover.title}</p>
        </div>
      </div>
      <MessageMeta
        text={str(b.text)}
        at={item.startedAt}
        note={b.intent === 'queued' ? 'Queued' : undefined}
        queued={
          ctx.canSteer && ctx.onQueued && ctx.queued?.(item)
            ? { sendNow: () => ctx.onQueued?.(item.id, 'message.send_now'), remove: () => ctx.onQueued?.(item.id, 'message.remove') }
            : undefined
        }
        end
      />
    </div>
  )
}

export const ItemControl = memo(function ItemControl({ item, ctx }: { item: Item; ctx: Ctx }) {
  const b = item.body ?? {}
  switch (item.type) {
    case 'user_message': {
      // Outpost wrote this one, for a question the agent filed. It waits for its turn: there is
      // nothing to send early or take back.
      const outcome = questionOutcome(b)
      if (outcome) return <QuestionOutcomeBubble item={item} outcome={outcome} asker={item.sessionId ? ctx.senders?.get(item.sessionId)?.name : undefined} />
      const handover = parseHandover(str(b.text))
      if (handover) return <HandoverBubble item={item} handover={handover} ctx={ctx} />
      const agent = parseAgentMessage(str(b.text))
      const wake = parseWakeMessage(str(b.text))
      if (agent || wake) {
        const mcp = agent?.source === 'mcp'
        const title = wake ? 'Outpost' : agent?.from || (mcp ? 'MCP' : 'Agent')
        const body = wake ? wake.body : agent!.body
        return (
          <div data-shape="user_message" data-agent-message={agent ? true : undefined} data-outpost-wake={wake ? true : undefined} data-status={item.status} data-intent={b.intent || undefined} className="flex flex-col items-end gap-1">
            <div className="max-w-[85%] rounded-lg border border-border bg-elevated px-3 py-1.5">
              <div className="flex min-w-0 items-center gap-2 text-xs leading-4 text-muted-foreground">
                {wake ? <Clock3 aria-hidden="true" className="size-4 shrink-0" /> : agent && <SenderIcon message={agent} title={title} sender={!mcp && agent.session ? ctx.senders?.get(agent.session) : undefined} />}
                <span className="min-w-0 truncate font-medium text-foreground">{title}</span>
                {wake ? <span className="shrink-0">Wake</span> : null}
                {mcp && agent?.from ? <span className="shrink-0">MCP</span> : null}
                {!mcp && agent?.machine ? <span className="shrink-0 font-mono">{agent.machine}</span> : null}
                {agent?.reply ? <StatusPill tone="info">Reply</StatusPill> : null}
              </div>
              {body.trim() ? <div className="mt-1 whitespace-pre-wrap wrap-anywhere text-[13px] leading-5"><LinkedText>{body}</LinkedText></div> : null}
            </div>
            <MessageMeta
              text={body}
              at={item.startedAt}
              note={b.intent === 'queued' ? 'Queued' : b.intent === 'mail' ? 'Queued for agent' : undefined}
              queued={
                ctx.canSteer && ctx.onQueued && ctx.queued?.(item)
                  ? { sendNow: () => ctx.onQueued?.(item.id, 'message.send_now'), remove: () => ctx.onQueued?.(item.id, 'message.remove') }
                  : undefined
              }
              end
            />
          </div>
        )
      }
      return (
        <div data-shape="user_message" data-status={item.status} data-intent={b.intent || undefined} className="flex flex-col items-end gap-1">
          <UserBubble>{str(b.text)}</UserBubble>
          {Array.isArray(b.images) && b.images.length > 0 && (
            <div className="flex max-w-[85%] flex-wrap justify-end gap-1.5">
              {b.images.map((path: string) => (
                <SentImage key={path} path={path} load={ctx.image} />
              ))}
            </div>
          )}
          <MessageMeta
            text={str(b.text)}
            at={item.startedAt}
            note={b.intent === 'queued' ? 'Queued' : b.intent === 'mail' ? 'Queued for agent' : undefined}
            queued={
              ctx.canSteer && ctx.onQueued && ctx.queued?.(item)
                ? { sendNow: () => ctx.onQueued?.(item.id, 'message.send_now'), remove: () => ctx.onQueued?.(item.id, 'message.remove') }
                : undefined
            }
            end
          />
        </div>
      )
    }
    case 'assistant_message':
      return (
        <div data-shape="assistant_message" data-status={item.status}>
          <Prose text={str(b.text)} streaming={item.status === 'running'} />
          {item.status === 'running' && <span className="mt-1 inline-block h-4 w-1.5 animate-pulse rounded-md bg-accent align-middle" aria-label="Writing" />}
          {item.status === 'interrupted' && <p className="mt-1 text-xs text-faint-foreground">Stopped before it finished.</p>}
          {item.status !== 'running' && str(b.text).trim() && <MessageMeta text={str(b.text)} at={item.endedAt ?? item.startedAt} onFork={ctx.fork?.(item)} />}
        </div>
      )
    case 'reasoning':
      return (
        <Step shape="reasoning" status={item.status} icon={Brain} label={item.status === 'running' ? 'Thinking' : 'Thought'} summary={firstLine(str(b.text))} mono={false}>
          {str(b.text).trim() ? <div className="whitespace-pre-wrap text-xs leading-5 text-muted-foreground"><LinkedText>{str(b.text)}</LinkedText></div> : null}
        </Step>
      )
    case 'command': {
      const git = gitActivity(str(b.command), str(b.output), item.status)
      if (git) return <GitCards activities={git} status={item.status} command={str(b.command)} output={str(b.output)} truncated={!!b.outputTruncated} cwd={b.cwd ? str(b.cwd) : undefined} onCommit={ctx.onCommit} />
      return (
        <Step shape="command" status={item.status} icon={toolIcon(item, ctx.serverIcons)?.Icon ?? SquareTerminal} label={b.background ? 'Background command' : 'Command'} summary={firstLine(str(b.description)) || firstLine(str(b.command))} mono={!str(b.description).trim()}>
          <Code>
            <span className="select-none text-faint-foreground">$ </span>
            {str(b.command)}
          </Code>
          {b.description && <p className="text-xs text-muted-foreground">{str(b.description)}</p>}
          {str(b.output) ? <Code>{str(b.output)}</Code> : item.status !== 'running' && <p className="text-xs text-faint-foreground">No output.</p>}
          {(b.outputTruncated || (b.exitCode != null && b.exitCode !== 0)) && (
            <p className="text-xs text-muted-foreground">
              {[b.exitCode != null && b.exitCode !== 0 ? `Exit code ${b.exitCode}` : '', b.outputTruncated ? 'Only the end of the output is kept.' : ''].filter(Boolean).join(' · ')}
            </p>
          )}
        </Step>
      )
    }
    case 'file_change': {
      const changes: { path: string; kind: string; diff: string }[] = Array.isArray(b.changes) ? b.changes : []
      const { added, removed } = linesChanged(changes)
      const size = added || removed ? `  +${added} −${removed}` : ''
      const summary = (changes.length === 1 ? changes[0].path : `${changes.length} files`) + size
      return (
        <Step shape="file_change" status={item.status} icon={FilePen} label={changes.length === 1 ? (CHANGE[changes[0].kind] ?? 'Changed') : 'Changed'} summary={summary}>
          {(changes.length > 1 || changes.some((c) => c.diff) || b.error || item.status === 'completed') && changes.map((c, i) => (
            <div key={i} className="space-y-1.5">
              {changes.length > 1 && (
                <p className="truncate font-mono text-xs">
                  <span className="mr-2 font-sans font-semibold text-muted-foreground">{CHANGE[c.kind] ?? 'Changed'}</span>
                  {c.path}
                </p>
              )}
              {c.diff ? <Diff text={c.diff.replace(/\n$/, '')} whole={c.kind === 'add' ? 'added' : c.kind === 'delete' ? 'removed' : undefined} /> : item.status === 'completed' && <p className="text-xs text-faint-foreground">No diff was recorded.</p>}
            </div>
          ))}
          {b.error && <p className="whitespace-pre-wrap text-xs text-danger">{str(b.error)}</p>}
        </Step>
      )
    }
    case 'web_search': {
      const results: { title?: string; url?: string }[] = Array.isArray(b.results) ? b.results : []
      return (
        <Step shape="web_search" status={item.status} icon={Globe} label="Web search" summary={str(b.query)} mono={false}>
          {results.length > 0 ? (
            <ul className="space-y-1.5">
              {results.map((r, i) => {
                const url = webUrl(r.url)
                const result = <>
                  {r.title && <span className="block truncate font-semibold">{r.title}</span>}
                  {r.url && <span className="block truncate font-mono text-faint-foreground">{r.url}</span>}
                </>
                return (
                  <li key={i} className="min-w-0 text-xs">
                    {url ? <a href={url.href} className="session-link block" target="_blank" rel="noreferrer">{result}</a> : result}
                  </li>
                )
              })}
            </ul>
          ) : null}
        </Step>
      )
    }
    case 'tool': {
      const note = operatorNote(item)
      if (note) return <OperatorNoteRow item={item} note={note} />
      const asked = askedQuestion(item)
      if (asked) return <AskedQuestionRow item={item} asked={asked} />
      const artifact = ctx.artifacts ? artifactRow(item) : null
      if (artifact) return <ArtifactRowView item={item} artifact={artifact} onPreview={ctx.onArtifact} />
      const name = str(b.name)
      const short = b.server ? name.split('__').slice(2).join('__') || name : name
      const input = b.input && typeof b.input === 'object' ? b.input : {}
      const hint = input.file_path ?? input.path ?? input.pattern ?? input.url ?? input.query ?? input.description
      const hasInput = Array.isArray(b.input) ? b.input.length > 0 : b.input && typeof b.input === 'object' ? Object.keys(b.input).length > 0 : Boolean(str(b.input))
      const output = str(b.output)
      const label = b.server ? `${b.server} · ${short}` : short
      const step = (
        <Step shape="tool" status={item.status} icon={toolIcon(item, ctx.serverIcons)?.Icon ?? Wrench} label={label} summary={typeof hint === 'string' ? hint : ''}>
          {hasInput && <ToolPayload value={b.input} />}
          {output ? <ToolPayload value={b.output} error={Boolean(b.isError && item.status !== 'blocked')} /> : item.status !== 'running' && <p className="text-xs text-faint-foreground">No output.</p>}
        </Step>
      )
      const app = mcpApp(item)
      return app ? <McpAppTool item={item} app={app} step={step} label={label} /> : step
    }
    case 'image_generation':
      return <GeneratedImage item={item} load={ctx.image} />
    case 'plan': {
      const steps: { text: string; status: string }[] = Array.isArray(b.steps) ? b.steps : []
      const done = steps.filter((s) => s.status === 'completed').length
      return (
        <Step shape="plan" status={item.status} icon={ListChecks} label="Plan" summary={`${done} of ${steps.length} done`} mono={false} open>
          <ul className="space-y-1.5">
            {steps.map((s, i) => (
              <li key={i} className="flex items-start gap-2 text-sm leading-5">
                {s.status === 'completed' ? (
                  <Check className="mt-0.5 size-4 shrink-0 text-success" aria-label="Done" />
                ) : s.status === 'in_progress' ? (
                  <CircleDot className="mt-0.5 size-4 shrink-0 text-accent" aria-label="In progress" />
                ) : (
                  <CircleDashed className="mt-0.5 size-4 shrink-0 text-faint-foreground" aria-label="To do" />
                )}
                <span className={cn(s.status === 'completed' && 'text-muted-foreground line-through decoration-border-strong')}>{s.text}</span>
              </li>
            ))}
          </ul>
        </Step>
      )
    }
    case 'goal': {
      // An objective the agent works toward across turns. Its state is the goal's own, not the
      // item's: the row stays where the goal was set while later turns work on it.
      const g = goalState(b)
      const num = (v: unknown) => (typeof v === 'number' && v > 0 ? v : 0)
      const rows: [string, string, boolean][] = [['Objective', str(b.objective), false]]
      if (num(b.deliverables?.total)) rows.push(['Deliverables', `${num(b.deliverables.done)} of ${b.deliverables.total} done`, false])
      if (num(b.rounds?.worked) || num(b.rounds?.verified)) rows.push(['Rounds', `${num(b.rounds.worked)} worked, ${num(b.rounds.verified)} verified`, false])
      if (num(b.continuations)) rows.push(['Continuations', String(b.continuations), true])
      if (num(b.elapsedMs)) rows.push(['Time', took(b.elapsedMs), true])
      if (num(b.tokensUsed) || num(b.tokenBudget)) rows.push(['Tokens', tokens(num(b.tokensUsed)) + (num(b.tokenBudget) ? ` of ${tokens(b.tokenBudget)}` : ''), true])
      return (
        // A row down a rule of its own: it is never folded into a run of steps.
        <div className="ml-[5px] border-l border-border pl-3">
          <Step
            shape="goal"
            status={item.status}
            icon={Target}
            label="Goal"
            summary={str(b.objective)}
            mono={false}
            state={<StatusPill tone={g.tone} className={cn('shrink-0', g.tone === 'muted' && 'font-medium')}>{g.label}</StatusPill>}
          >
            <dl className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-4 gap-y-1.5 text-xs">
              {rows.map(([label, value, mono]) => (
                <div key={label} className="contents">
                  <dt className="text-muted-foreground">{label}</dt>
                  <dd className={cn('[overflow-wrap:anywhere]', mono && 'font-mono')}>{value}</dd>
                </div>
              ))}
            </dl>
          </Step>
        </div>
      )
    }
    case 'goal_end': {
      // Where a goal stopped, in the agent's word for how: complete, paused, cleared.
      const turns = typeof b.continuations === 'number' ? b.continuations : 0
      return (
        <Divider shape="goal_end" status={item.status} icon={Target}>
          <span className="flex flex-wrap justify-center gap-x-2">
            <span className="whitespace-nowrap">Goal {worded(str(b.end)).toLowerCase() || 'ended'}</span>
            {b.elapsedMs > 0 && <span className="whitespace-nowrap font-mono">· {took(b.elapsedMs)}</span>}
            {turns > 0 && <span className="whitespace-nowrap">· {turns} {turns === 1 ? 'continuation' : 'continuations'}</span>}
          </span>
        </Divider>
      )
    }
    case 'subagent':
      return <SubagentCard item={item} steps={ctx.children(item.id)} />
    case 'request': {
      const req = ctx.request(str(b.requestId))
      // The request itself arrives in its own event; until it has, there is nothing to draw.
      // While one is held above the composer, every request of the conversation's own is answered
      // there, in its turn: here they are only marked, so nothing is approved from a card that
      // scrolled under a finger. A sub-agent's request is never held there, and stays live.
      if (req && req.status === 'pending' && ctx.pinned && (ctx.pinned === req.id || !item.parentItemId)) return <WaitingMarker request={req} />
      return req ? <RequestControl request={req} canSteer={ctx.canSteer} onAnswer={(a) => ctx.onAnswer(req.id, a)} /> : <div data-shape="request" data-status={item.status} />
    }
    case 'notice': {
      const Icon = b.level === 'warning' ? TriangleAlert : b.level === 'info' ? Info : null
      return (
        <p data-shape="notice" data-status={item.status} className={cn('flex items-start gap-2 text-xs leading-5', b.tone === 'danger' ? 'text-danger' : b.level === 'warning' ? 'text-warning' : 'text-muted-foreground')}>
          {Icon && <Icon aria-label={b.level === 'warning' ? 'Warning' : 'Information'} className="mt-0.5 size-4 shrink-0" />}
          <span><LinkedText>{str(b.text)}</LinkedText></span>
        </p>
      )
    }
    case 'link':
      return <LoginLink body={b} ctx={ctx} />
    case 'unknown':
      // Something the agent said that Outpost has no control for yet: shown as it arrived.
      return <Unknown what={`${str(b.where)}${b.count > 1 ? `, ${b.count} times` : ''}`} value={pretty(b.sample)} />
    case 'compaction': {
      // Running while the agent summarises; completed once the earlier conversation was replaced;
      // failed or interrupted when it was not.
      const running = item.status === 'running'
      const before = typeof b.before === 'number' ? b.before : 0
      const after = typeof b.after === 'number' ? b.after : 0
      return (
        <Divider shape="compaction" status={item.status} icon={Scissors}>
          {running ? (
            <span className="flex items-center gap-2">
              Compacting the conversation <PulseDots className="bg-faint-foreground" />
            </span>
          ) : item.status !== 'completed' ? (
            <span>The conversation was not compacted</span>
          ) : (
            <span className="flex flex-wrap justify-center gap-x-2">
              <span className="whitespace-nowrap">Earlier turns summarised</span>
              {before > 0 && after > 0 && <span className="whitespace-nowrap font-mono">· {tokens(before)} → {tokens(after)} tokens</span>}
            </span>
          )}
        </Divider>
      )
    }
    case 'model_switch': {
      // The model refused the turn and the agent retried it on another; a session scope means the
      // session now runs on it, local that only a background task did.
      const from = str(b.fromName) || str(b.from)
      const to = str(b.toName) || str(b.to)
      const switched = `${b.scope === 'local' ? 'A background task switched' : 'Switched'}${from ? ` from ${from}` : ''} to ${to || 'another model'}`
      return (
        <Divider shape="model_switch" status={item.status} icon={ShieldAlert}>
          <span>{switched} after a flagged message</span>
        </Divider>
      )
    }
    case 'conversation_reset': {
      // The agent started a new conversation in this session (Claude's /clear). Earlier items stay.
      const trigger = str(b.trigger)
      return (
        <Divider shape="conversation_reset" status={item.status} icon={RotateCcw}>
          <span className="flex flex-wrap justify-center gap-x-2">
            <span className="whitespace-nowrap">Conversation cleared</span>
            {trigger && <span className="whitespace-nowrap font-mono">· {trigger}</span>}
          </span>
        </Divider>
      )
    }
    default:
      return <Unknown what={`item type "${item.type}"`} value={item} />
  }
}, sameRow)

/**
 * A rule across the conversation with an icon and a few words in the middle: where the
 * conversation's context changed (a compaction, a reset). The rules keep a minimum width so they
 * stay visible when the words wrap on a narrow screen.
 */
function Divider({ shape, status, icon: Icon, children }: { shape: string; status: ItemStatus; icon: IconComponent; children: ReactNode }) {
  return (
    <div data-shape={shape} data-status={status} className="flex items-center gap-3 text-xs text-faint-foreground">
      <span className="h-px min-w-6 flex-1 bg-border" />
      <Icon className="size-3.5 shrink-0" />
      {children}
      <span className="h-px min-w-6 flex-1 bg-border" />
    </div>
  )
}

/**
 * A sign-in the agent's CLI tried to open on the machine. The page is opened here instead. When
 * the sign-in ends by calling back to the machine (a localhost address this device cannot
 * reach), the address the browser ends on is pasted back and replayed there.
 */
function LoginLink({ body: b, ctx }: { body: any; ctx: Ctx }) {
  const [done, setDone] = useState(false)
  const url = str(b.url)
  // Where it really leads, said in full: the server's name for itself is its own to choose.
  const link = linkTarget(url)
  const port = typeof b.redirectPort === 'number' ? b.redirectPort : null
  return (
    <div data-shape="link" data-status={done ? 'completed' : 'waiting'} className="rounded-lg border border-border border-l-2 border-l-info bg-card p-3 text-[13px] [overflow-wrap:anywhere]">
      <div className="flex items-center gap-2 font-semibold">
        <KeyRound className="size-3.5 shrink-0 text-info" />
        {b.server ? `Sign in to ${str(b.server)}` : 'Sign in'}
      </div>
      {link && <p data-link-host="" className="mt-1.5 break-all font-mono text-xs text-muted-foreground">{link.host}</p>}
      <div className="mt-2.5 flex flex-wrap items-center gap-1.5">
        {link && !link.hasCredentials && (
          <Button asChild size="sm" variant="primary">
            <a href={link.href} target="_blank" rel="noreferrer">Open</a>
          </Button>
        )}
        <Button size="iconSm" variant="outline" aria-label="Copy link" title="Copy link" onClick={() => void navigator.clipboard?.writeText(link?.href ?? url)}>
          <Copy />
        </Button>
      </div>
      {port !== null && ctx.loopback && (
        <LoopbackSignIn port={port} loopback={ctx.loopback} canSteer={ctx.canSteer} onDone={() => setDone(true)} />
      )}
    </div>
  )
}

// ---- requests: something is waiting on you ----

const RESOLVED: Record<string, string> = { accept: 'Allowed', accept_session: 'Allowed for this session', decline: 'Denied', cancel: 'Denied and stopped' }
const ELICITATION_OUTCOMES: Record<string, string> = { accept: 'Acknowledged', decline: 'Declined', cancel: 'Cancelled' }
const FORM_OUTCOMES: Record<string, string> = { accept: 'Submitted', decline: 'Declined', cancel: 'Cancelled' }
// Grok's plan can also be dropped (cancel): planning stops, where declining asks for another.
const PLAN_OUTCOMES: Record<string, string> = { accept: 'Plan approved', decline: 'Kept planning', cancel: 'Plan abandoned' }

const requestIcon = (r: Request) => (r.kind === 'question' ? MessageCircleQuestion : r.kind === 'plan' ? ListChecks : ShieldQuestion)

/** Where a request was asked, while it is held above the composer to be answered there. */
function WaitingMarker({ request: r }: { request: Request }) {
  const Icon = requestIcon(r)
  return (
    <div data-shape="request" data-kind={REQUEST_KINDS.includes(r.kind) ? r.kind : 'unknown'} data-status="pending" data-pinned="" className="flex items-center gap-2 py-1 text-xs">
      <Icon className="size-3.5 shrink-0 text-warning" />
      <span className="min-w-0 truncate font-semibold">{r.title}</span>
      <span className="ml-auto flex shrink-0 items-center gap-1.5 text-warning">
        <span aria-hidden className="size-1.5 animate-pulse rounded-full bg-warning" />
        Needs you
      </span>
    </div>
  )
}

/** A key's hint on a button, from its data-key, for a keyboard and a pointer that can aim. Drawn
 *  as a pseudo-element, so it is no part of the button's name or text. */
const KEY_HINT =
  'after:hidden after:h-4 after:min-w-4 after:shrink-0 after:place-items-center after:rounded-md after:border after:border-current/25 after:px-1 after:font-mono after:text-[10px] after:font-medium after:leading-none after:opacity-60 after:content-[attr(data-key)_/_""] pointer-fine:after:inline-grid'

/** What a question's state holds for an id: never something every object inherits (a form field
 *  may be called toString). */
const own = <T,>(state: Record<string, T>, id: string): T | undefined => (Object.hasOwn(state, id) ? state[id] : undefined)

// How close to its end a scrolled area counts as at it.
const END_SLACK = 8

/**
 * Whether everything in a scrolling area has been on screen: when it all fits, and otherwise
 * once it has been scrolled to its end. What grows afterwards is to be scrolled to its end again.
 */
function useReadToEnd() {
  const scroller = useRef<HTMLDivElement>(null)
  const content = useRef<HTMLDivElement>(null)
  // The height of what is in it, when that is more than fits.
  const [height, setHeight] = useState<number | null>(null)
  const [seen, setSeen] = useState(0)
  const measure = useCallback(() => {
    const el = scroller.current
    if (!el) return
    const over = el.scrollHeight - el.clientHeight > END_SLACK
    setHeight(over ? el.scrollHeight : null)
    if (over && el.scrollTop + el.clientHeight >= el.scrollHeight - END_SLACK) setSeen((s) => Math.max(s, el.scrollHeight))
  }, [])
  useLayoutEffect(() => {
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const watch = new ResizeObserver(measure)
    if (scroller.current) watch.observe(scroller.current)
    if (content.current) watch.observe(content.current)
    return () => watch.disconnect()
  }, [measure])
  return { scroller, content, measure, read: height === null || seen >= height - END_SLACK }
}

export function RequestControl({
  request: r,
  canSteer,
  onAnswer,
  keys = false,
  aside,
}: {
  request: Request
  canSteer: boolean
  onAnswer: (a: Answer) => Promise<unknown> | void
  /** Answer from the keyboard: y and n, or an option's number. */
  keys?: boolean
  /** Beside the title. */
  aside?: ReactNode
}) {
  const visible = useRequestVisibility(r.id, r.status === 'pending')
  const d = r.detail ?? {}
  const isURLRequest = r.kind === 'elicitation' && typeof d.url === 'string'
  const openedKey = 'outpost-elicitation-opened:' + r.id
  const [opened, setOpened] = useState(() => isURLRequest && sessionStorage.getItem(openedKey) === '1')
  const [urlCopied, setURLCopied] = useState(false)
  // A form starts as the tool server's defaults: an option's label is picked, anything else typed.
  const [picked, setPicked] = useState<Record<string, string[]>>(() =>
    Object.fromEntries(r.questions.flatMap((q) => {
      const on = (q.default ?? []).filter((v) => q.options?.some((o) => o.label === v))
      return on.length ? [[q.id, on]] : []
    })),
  )
  const [typed, setTyped] = useState<Record<string, string>>(() =>
    Object.fromEntries(r.questions.flatMap((q) => {
      const text = q.freeText ? q.default?.find((v) => !q.options?.some((o) => o.label === v)) : undefined
      return text !== undefined ? [[q.id, text]] : []
    })),
  )
  const [sent, setSent] = useState(false)
  // Nothing is approved in the first moment a card is up: it may have just taken the place of
  // the one a tap was meant for. Declining is never held back.
  const armed = useArmed()
  // Nor while part of what is being approved has never been on screen: a command can be long,
  // or made long, so that the line that matters is below the fold.
  const detail = useReadToEnd()
  // Form fields changed by hand: one cleared is sent empty, not left out.
  const [touched, setTouched] = useState<ReadonlySet<string>>(new Set())
  const touch = (q: Question) => !touched.has(q.id) && setTouched(new Set(touched).add(q.id))
  const [tab, setTab] = useState(0)
  const onKey = useRef<(e: KeyboardEvent) => boolean>(() => false)
  onKey.current = () => false
  useEffect(() => {
    if (!keys) return
    const down = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.repeat || e.metaKey || e.ctrlKey || e.altKey || typing(e)) return
      if (onKey.current(e)) e.preventDefault()
    }
    document.addEventListener('keydown', down)
    return () => document.removeEventListener('keydown', down)
  }, [keys])
  const known = REQUEST_KINDS.includes(r.kind)
  const isQuestion = r.kind === 'question'
  const canAnswerHere = r.answer === 'live' || (r.answer === 'message' && isQuestion && r.questions.length > 0)
  // A tool server's form (Codex MCP): its fields arrive as questions, filled in as a whole.
  const isForm = r.kind === 'elicitation' && !isURLRequest && r.questions.length > 0
  const asks = isQuestion || isForm
  // A question's answers are in the area itself: only what is approved as a whole is held back.
  const read = asks || detail.read
  const webLink = isURLRequest ? linkTarget(d.url) : null
  const Icon = requestIcon(r)

  if (r.status !== 'pending') {
    const what =
      r.status === 'expired'
        ? 'Expired before it was answered'
        : r.status === 'cancelled'
          ? 'No longer needed'
          : isQuestion
            ? r.resolution?.decision === 'accept'
              ? 'Answered'
              : 'Skipped'
            : r.kind === 'plan'
              ? (PLAN_OUTCOMES[r.resolution?.decision ?? ''] ?? 'Kept planning')
              : ((isURLRequest ? ELICITATION_OUTCOMES : isForm ? FORM_OUTCOMES : RESOLVED)[r.resolution?.decision ?? ''] ?? 'Answered')
    const answers = Object.values(r.resolution?.answers ?? {})
      .flat()
      .join(', ')
    // An answered question or form stays on the page as what was asked and what was said.
    if (asks && r.resolution?.answers && r.questions.length > 0)
      return (
        <div data-shape="request" data-kind={r.kind} data-status={r.status} className="border-l border-border py-0.5 pl-3 text-xs [overflow-wrap:anywhere]">
          <div className="flex items-center gap-2">
            <Icon className="size-3.5 shrink-0 text-faint-foreground" />
            <span className="font-semibold">{what}</span>
          </div>
          <dl className="mt-2 space-y-1.5 pl-6">
            {r.questions.map((q) => (
              <div key={q.id}>
                <dt className="text-muted-foreground">{q.text}</dt>
                <dd className="text-[13px] font-semibold">{own(r.resolution?.answers ?? {}, q.id)?.join(', ') || '—'}</dd>
              </div>
            ))}
          </dl>
        </div>
      )
    return (
      <div data-shape="request" data-kind={known ? r.kind : 'unknown'} data-status={r.status} className="flex items-center gap-2 py-1 text-xs">
        <Icon className="size-3.5 shrink-0 text-faint-foreground" />
        <span className="shrink-0 font-semibold">{what}</span>
        <span className="min-w-0 flex-1 truncate text-muted-foreground">{answers || (isQuestion && r.resolution?.feedback) || visibleText(str(d.command || d.paths?.[0] || '')) || r.title}</span>
        {webLink && !webLink.hasCredentials && r.resolution?.decision === 'accept' && <a href={webLink.href} target="_blank" rel="noreferrer" aria-label="Reopen link" className="shrink-0 text-accent underline">Reopen</a>}
        {r.resolution?.by && r.resolution.by !== 'user' && <span className="shrink-0 text-faint-foreground">by the {r.resolution.by === 'host' ? 'machine' : 'agent'}</span>}
      </div>
    )
  }

  // Several questions are a wizard, as Claude Code asks them: a tab per question, then a review
  // tab where the answers are sent. Typing replaces a single pick, or rides along with checked ones.
  const qs = r.questions
  const tabbed = isQuestion && qs.length > 1
  const valueOf = (q: Question, p = picked, t = typed): string[] => {
    const text = (own(t, q.id) ?? '').trim()
    return q.multi ? [...(own(p, q.id) ?? []), ...(text ? [text] : [])] : text ? [text] : (own(p, q.id) ?? [])
  }
  // A form field's answer, or undefined to leave it out. A field is either choices or typed (the
  // adapter never mixes them). Once filled in, by its default or by hand, an empty value is still
  // an answer: none chosen, or empty text, which the tool server may want. Text goes as typed.
  const formAnswer = (q: Question, p = picked, t = typed, by = touched): string[] | undefined => {
    const set = by.has(q.id) || q.default !== undefined
    if (!q.freeText) {
      const v = own(p, q.id) ?? []
      return v.length || (q.multi && (set || !q.optional)) ? v : undefined
    }
    const raw = own(t, q.id) ?? ''
    if (q.input) return raw.trim() ? [raw.trim()] : undefined
    return raw !== '' || set ? [raw] : undefined
  }
  // A typed answer that must be a number and is not one would be dropped by the machine.
  const misfit = (q: Question) => {
    const text = (own(typed, q.id) ?? '').trim()
    if (!q.input || !text) return false
    if (q.input === 'integer') return !/^[+-]?\d+$/.test(text) || BigInt(text) > 2n ** 63n - 1n || BigInt(text) < -(2n ** 63n)
    return !/^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$/.test(text) || !Number.isFinite(Number(text))
  }
  const complete = isForm
    ? qs.every((q) => (q.optional || formAnswer(q) !== undefined) && !misfit(q))
    : !isQuestion || qs.every((q) => valueOf(q).length > 0)
  const canAccept = complete && (!isURLRequest || (!!webLink && opened))
  const click = (decision: string, p = picked, t = typed) => {
    if ((!armed || !read) && decision !== 'decline' && decision !== 'cancel') return
    if (isURLRequest && decision === 'accept' && !canAccept) return
    setSent(true)
    const answers = Object.fromEntries(qs.flatMap((q) => {
      const v = isForm ? formAnswer(q, p, t) : valueOf(q, p, t)
      return v ? [[q.id, v]] : []
    }))
    const done = onAnswer(asks && decision === 'accept' ? { decision, answers } : { decision })
    // Refused or never delivered: the choice is offered again. Taken, the request's own update
    // replaces this card.
    if (isURLRequest || done) Promise.resolve(done).then(() => {
      if (isURLRequest) sessionStorage.removeItem(openedKey)
    }, () => setSent(false))
  }
  const choose = (q: Question, label: string) => {
    if (!armed) return
    touch(q)
    const had = own(picked, q.id) ?? []
    if (q.multi) return setPicked({ ...picked, [q.id]: had.includes(label) ? had.filter((l) => l !== label) : [...had, label] })
    // In a form a second press takes the pick back, so a field that is not required can be left empty.
    const p = { ...picked, [q.id]: isForm && had.includes(label) ? [] : [label] }
    const t = { ...typed, [q.id]: '' }
    setPicked(p)
    setTyped(t)
    // One pick answers a lone question; in a wizard it moves on; a form is sent with its button.
    if (tabbed) setTab(qs.indexOf(q) + 1)
    else if (!isForm) click('accept', p, t)
  }
  const onReview = tabbed && tab >= qs.length
  const shown = !asks ? [] : tabbed ? (onReview ? [] : [qs[tab]]) : qs
  // y and n for a yes-or-no; a question's options by number.
  const yes = !asks && !isURLRequest ? r.options.find((o) => o.decision === 'accept') : undefined
  const no = !asks ? (r.options.find((o) => o.decision === 'decline') ?? r.options.find((o) => o.decision === 'cancel')) : undefined
  const numbered = keys && shown.length === 1 && !shown[0].multi ? shown[0] : undefined
  if (keys && canSteer && !sent && canAnswerHere)
    onKey.current = (e) => {
      const k = e.key.toLowerCase()
      const o = k === 'y' ? yes : k === 'n' ? no : undefined
      if (o) return click(o.decision), true
      const pick = numbered && /^[1-9]$/.test(e.key) ? numbered.options?.[Number(e.key) - 1] : undefined
      if (pick) return choose(numbered!, pick.label), true
      return false
    }

  return (
    <div ref={visible} data-request-id={r.id} data-shape="request" data-kind={known ? r.kind : 'unknown'} data-status="pending" className="flex max-h-[var(--request-max-height,65dvh)] flex-col rounded-lg border border-border bg-card p-3 [overflow-wrap:anywhere]">
      <div className="flex shrink-0 items-center gap-2 text-[13px] font-semibold">
        <Icon className="size-4 shrink-0 text-warning" />
        <span className="line-clamp-2 min-w-0 flex-1" title={r.title}>{r.title}</span>
        {aside}
      </div>

      <div ref={detail.scroller} onScroll={detail.measure} className="min-h-0 overflow-y-auto overscroll-contain [scrollbar-width:thin]">
       <div ref={detail.content}>
        {r.kind === 'command' && <Code className="mt-3 max-h-none overflow-visible"><span className="select-none text-faint-foreground">$ </span><Visible links text={str(d.command)} /></Code>}
        {r.kind === 'file_change' && (
          <ul className="mt-3 space-y-1">
            {(d.paths ?? []).map((p: string) => (
              <li key={p} className="break-all rounded-lg bg-code px-3 py-2 font-mono text-xs text-code-foreground">
                <Visible text={str(p)} />
              </li>
            ))}
          </ul>
        )}
        {r.kind === 'plan' && (
          <div className="mt-3 rounded-lg border border-border bg-card p-3">
            <Prose text={str(d.plan)} />
          </div>
        )}
        {isQuestion && d.message && <p className="mt-2 whitespace-pre-wrap text-sm leading-6">{str(d.message)}</p>}
        {(r.kind === 'tool' || r.kind === 'elicitation' || !known) && (
          <>
            {d.message && <p className="mt-2 text-sm leading-6">{str(d.message)}</p>}
            {webLink && <p data-link-host="" className="mt-2 break-all font-mono text-xs text-muted-foreground">{webLink.host}</p>}
            {isURLRequest && (
              <div className={cn('relative', webLink ? 'mt-1' : 'mt-2')}>
                <Input
                  type="url"
                  aria-label="Destination URL"
                  dir="ltr"
                  readOnly
                  value={webLink?.href ?? visibleText(d.url)}
                  title={webLink?.href ?? visibleText(d.url)}
                  className="truncate pr-16 font-mono text-xs focus:text-clip read-only:cursor-text"
                />
                <div className="absolute inset-y-0 right-1 flex items-center">
                  <Button
                    variant="ghost"
                    size="iconSm"
                    aria-label="Copy"
                    title="Copy URL"
                    onClick={async () => {
                      try {
                        await navigator.clipboard.writeText(webLink?.href ?? d.url)
                        setURLCopied(true)
                        // An address with a name or password in it is not opened from here, only
                        // copied: copying it is how it gets opened.
                        if (webLink?.hasCredentials) {
                          setOpened(true)
                          sessionStorage.setItem(openedKey, '1')
                        }
                        setTimeout(() => setURLCopied(false), 1500)
                      } catch {
                        toast.error('Could not copy the link. Select the URL to copy it.')
                      }
                    }}
                  >
                    {urlCopied ? <Check aria-hidden="true" className="text-success" /> : <Copy aria-hidden="true" />}
                  </Button>
                  {webLink && !webLink.hasCredentials && canSteer && !sent && r.answer === 'live' && (
                    <Button asChild variant="ghost" size="iconSm">
                      <a
                        href={webLink.href}
                        target="_blank"
                        rel="noopener noreferrer"
                        aria-label="Open"
                        title="Open URL in a new tab"
                        onClick={() => {
                          setOpened(true)
                          sessionStorage.setItem(openedKey, '1')
                        }}
                      >
                        <ExternalLink aria-hidden="true" />
                      </a>
                    </Button>
                  )}
                </div>
              </div>
            )}
            {isURLRequest && webLink && <p className="mt-2 text-xs text-muted-foreground">Finish in the other tab, then return here to continue.</p>}
            {d.tool && <p className="mt-2 font-mono text-xs text-muted-foreground">{str(d.tool)}</p>}
            {d.input && Object.keys(d.input).length > 0 && <Code className="mt-2 max-h-none overflow-visible"><Visible links text={str(d.input)} /></Code>}
          </>
        )}
        {d.blockedPath && <p className="mt-2 text-xs text-muted-foreground">Needs access to <Visible text={str(d.blockedPath)} /></p>}

        {tabbed && (
          <div role="tablist" aria-label="Questions" className="-mx-1 mt-3 flex items-end overflow-x-auto border-b border-border px-1 [scrollbar-width:none]">
            {[...qs.map((q, n) => ({ key: q.id, label: q.header || `Q${n + 1}`, done: valueOf(q).length > 0 })), { key: '__review', label: 'Submit', done: false }].map((t, n) => (
              <button
                key={t.key}
                type="button"
                role="tab"
                aria-selected={tab === n}
                onClick={() => setTab(n)}
                className={cn(
                  '-mb-px flex shrink-0 cursor-pointer items-center gap-1 whitespace-nowrap border-b-2 px-3 py-2 text-xs font-semibold',
                  tab === n ? 'border-accent text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground',
                )}
              >
                {t.done && <Check aria-label="Answered" className="size-3 text-success" />}
                {t.label}
              </button>
            ))}
          </div>
        )}
        {shown.map((q) => (
          <fieldset key={q.id} className="mt-3 space-y-2">
            <legend className="text-[13px] leading-5">
              {!tabbed && q.header && <span className="mr-2 rounded-md bg-elevated px-1.5 py-0.5 text-[11px] font-semibold text-muted-foreground">{q.header}</span>}
              {q.text}
              {isForm && q.optional && <span className="ml-1.5 text-xs text-muted-foreground">(optional)</span>}
              {q.multi && <span className="block text-xs text-muted-foreground">Choose any that apply.</span>}
            </legend>
            <div className="flex flex-col gap-1.5">
              {(q.options ?? []).map((o, n) => {
                const on = own(picked, q.id)?.includes(o.label) ?? false
                return (
                  <button
                    key={o.label}
                    type="button"
                    role={q.multi ? 'checkbox' : 'radio'}
                    aria-checked={on}
                    data-key={numbered === q && n < 9 ? String(n + 1) : undefined}
                    disabled={!canSteer || sent || !armed}
                    onClick={() => choose(q, o.label)}
                    className={cn(
                      'flex cursor-pointer items-start gap-2.5 rounded-lg border px-2.5 py-2 text-left text-[13px] leading-5 transition-colors disabled:opacity-50',
                      on ? 'border-accent text-accent' : 'border-border hover:bg-elevated',
                      numbered === q && n < 9 && cn(KEY_HINT, 'after:mt-0.5'),
                    )}
                  >
                    <span aria-hidden className={cn('mt-0.5 grid size-4 shrink-0 place-items-center border', q.multi ? 'rounded-md' : 'rounded-full', on ? 'border-current' : 'border-border-strong')}>
                      {on && <Check className="size-3" strokeWidth={3} />}
                    </span>
                    <span className="min-w-0 flex-1">
                      <span className="font-semibold">{o.label}</span>
                      {o.description && <span className="block text-xs text-muted-foreground">{o.description}</span>}
                    </span>

                  </button>
                )
              })}
              {q.freeText && (
                <form
                  className="flex gap-2"
                  onSubmit={(e) => {
                    e.preventDefault()
                    if (isForm ? !canAccept : !valueOf(q).length) return
                    if (tabbed) setTab(qs.indexOf(q) + 1)
                    else click('accept')
                  }}
                >
                  <Input
                    aria-label={isForm ? q.text : `Your own answer: ${q.text}`}
                    aria-invalid={misfit(q) || undefined}
                    inputMode={q.input === 'integer' ? 'numeric' : q.input === 'number' ? 'decimal' : undefined}
                    placeholder={q.options?.length ? 'Other: type your own answer' : q.input ? 'Type a number' : 'Type an answer'}
                    disabled={!canSteer || sent}
                    value={own(typed, q.id) ?? ''}
                    onChange={(e) => {
                      touch(q)
                      setTyped({ ...typed, [q.id]: e.target.value })
                      if (!q.multi && e.target.value.trim()) setPicked({ ...picked, [q.id]: [] })
                    }}
                    className="min-w-0 flex-1"
                  />
                  {tabbed && (
                    <Button type="submit" variant="secondary" className="max-md:h-11" disabled={!canSteer || sent || !valueOf(q).length}>
                      Next
                    </Button>
                  )}
                </form>
              )}
              {misfit(q) && <p className="text-xs text-danger">{q.input === 'integer' ? 'Enter a whole number.' : 'Enter a number.'}</p>}
              {tabbed && !q.freeText && q.multi && (
                <Button variant="secondary" size="sm" className="self-end" disabled={!valueOf(q).length} onClick={() => setTab(qs.indexOf(q) + 1)}>
                  Next
                </Button>
              )}
            </div>
          </fieldset>
        ))}
        {onReview && (
          <ul className="mt-3 space-y-1" data-testid="question-review">
            {qs.map((q, n) => {
              const v = valueOf(q)
              return (
                <li key={q.id}>
                  <button type="button" title="Change this answer" onClick={() => setTab(n)} className="block w-full cursor-pointer rounded-lg px-2 py-1.5 text-left text-sm hover:bg-elevated">
                    <span className="block text-xs text-muted-foreground">{q.text}</span>
                    <span className={cn('block font-semibold', !v.length && 'font-normal italic text-muted-foreground')}>{v.length ? v.join(', ') : 'Not answered'}</span>
                  </button>
                </li>
              )
            })}
          </ul>
        )}
       </div>
        {!read && <div aria-hidden className="pointer-events-none sticky bottom-0 -mt-8 h-8 bg-linear-to-t from-card to-transparent" />}
      </div>

      {canAnswerHere ? (
        <div className="mt-3 flex shrink-0 flex-wrap items-center justify-end gap-1.5">
          {!read && canSteer && (
            <span data-testid="request-more" className="mr-auto flex items-center gap-1 text-xs font-semibold text-warning">
              <ArrowDown aria-hidden="true" className="size-3.5" /> Scroll to the end
            </span>
          )}
          {keys && canSteer && r.answer === 'message' && <span className="mr-auto text-xs text-muted-foreground">Reply with a message below to answer.</span>}
          {!canSteer && <span className="mr-auto text-xs text-muted-foreground">This browser can only view this session.</span>}
          {[...r.options].reverse().map((o) => {
            const positive = o.decision === 'accept'
            const negative = o.decision === 'decline' || o.decision === 'cancel'
            if (positive && tabbed && !onReview) return null
            return (
              <Button
                key={o.decision}
                size="sm"
                variant={positive ? 'primary' : o.decision === 'accept_session' ? 'secondary' : 'outline'}
                className={cn('max-sm:flex-1', keys && (o === yes || o === no) && KEY_HINT)}
                data-key={keys ? (o === yes ? 'Y' : o === no ? 'N' : undefined) : undefined}
                title={o.warning}
                aria-label={positive && isURLRequest ? 'I’m done, continue' : positive && tabbed ? 'Submit answers' : undefined}
                disabled={!canSteer || sent || (positive && !canAccept) || (!negative && (!armed || !read))}
                onClick={() => click(o.decision)}
              >
                {positive && isURLRequest ? 'Continue' : positive && tabbed ? 'Submit' : o.label}
              </Button>
            )
          })}
        </div>
      ) : (
        <p className="mt-3 text-xs text-muted-foreground">{r.answer === 'message' ? 'Reply with a message below to answer.' : 'This can only be answered on the machine.'}</p>
      )}
    </div>
  )
}

// ---- turns and failures ----

export function FailureNote({ failure }: { failure: Failure }) {
  const reset = failure.resetAt ? new Date(failure.resetAt) : null
  const title = { usage_limit: 'You have reached your usage limit', provider: 'The provider returned an error', transport: 'The connection to the provider failed', start: 'The CLI did not start in time', permission: 'Not permitted' }[failure.class] ?? 'The turn failed'
  return (
    <div data-shape="failure" data-kind={failure.class} className="flex gap-2.5 rounded-lg border border-border border-l-2 border-l-danger bg-card px-3 py-2.5 text-[13px]">
      <TriangleAlert className="mt-0.5 size-3.5 shrink-0 text-danger" />
      <div className="min-w-0">
        <p className="font-semibold">{title}</p>
        {failure.message && <p className="mt-0.5 whitespace-pre-wrap break-words text-xs leading-5 text-muted-foreground">{failure.message}</p>}
        {reset && !Number.isNaN(+reset) && (
          <p className="mt-1 text-xs text-muted-foreground">
            Resets {reset.toLocaleString(undefined, { weekday: 'short', hour: 'numeric', minute: '2-digit' })}.
          </p>
        )}
      </div>
    </div>
  )
}

/** What to say after a turn's last item, when how it ended is not already plain. */
export function TurnNote({ turn }: { turn: Turn }) {
  if (turn.status === 'failed') return <FailureNote failure={turn.failure ?? { class: 'unknown', message: '' }} />
  if (turn.status === 'interrupted')
    return (
      <p data-shape="turn" data-status="interrupted" className="text-xs text-faint-foreground">
        You stopped this turn.
      </p>
    )
  if (turn.status === 'queued')
    return (
      <p data-shape="turn" data-status="queued" className="text-right text-xs text-faint-foreground">
        Queued. It starts when the current turn ends.
      </p>
    )
  return null
}

/** The item types an agent's own conversation is made of: not requests, and not shapes with no control. */
export const TRANSCRIPT_TYPES = new Set(['assistant_message', 'command', 'compaction', 'conversation_reset', 'file_change', 'goal', 'goal_end', 'link', 'model_switch', 'notice', 'plan', 'reasoning', 'subagent', 'tool', 'user_message', 'web_search'])

/** A raw sample as readable JSON where it is JSON. */
function pretty(sample: unknown): unknown {
  if (typeof sample !== 'string') return sample
  try {
    return JSON.parse(sample)
  } catch {
    return sample
  }
}

/** The fallback for a shape with no control yet: it shows what arrived instead of hiding it. */
export function Unknown({ what, value, demo = false }: { what: string; value: unknown; demo?: boolean }) {
  return (
    <details data-shape={demo ? 'unknown-demo' : 'unknown'} className="rounded-xl border border-dashed border-border-strong text-xs">
      <summary className="cursor-pointer px-3 py-2.5 text-muted-foreground">Outpost does not know how to show this yet ({what}).</summary>
      <Code className="m-3 mt-0">{str(value)}</Code>
    </details>
  )
}
