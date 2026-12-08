import { AgentIcon } from '../agents/AgentIcon'
import type { Session } from '../outpost/sessions'
import { cn } from '../lib'

// The harness marks ship with the web client.

import type { Harness } from '@wire/hostWire'
export type { Harness }

const NAMES: Record<Harness, string> = { claude: 'Claude Code', codex: 'Codex', antigravity: 'Gemini', grok: 'Grok' }
// Codex uses the OpenAI mark: white on dark, ink on light. Grok's is Outpost's own lettermark.
const MARK: Record<Harness, { dark: string; light: string }> = {
  claude: { dark: 'claude', light: 'claude' },
  antigravity: { dark: 'gemini', light: 'gemini' },
  codex: { dark: 'openai', light: 'openai-ink' },
  grok: { dark: 'grok', light: 'grok-ink' },
}
// A harness this build has not heard of: a machine can run a newer agent than an open tab knows.
const UNKNOWN = { dark: 'agent', light: 'agent-ink' }

/** What to call a harness. One this build does not know goes by its id. */
export function harnessName(harness: string): string {
  return Object.hasOwn(NAMES, harness) ? NAMES[harness as Harness] : harness
}
const FRAME = { inline: 'h-7 w-5 bg-transparent', sm: 'size-6 rounded-md', xs: 'size-7 rounded-lg', md: 'size-9 rounded-xl', lg: 'size-10 rounded-xl' }
const PX = { inline: 18, sm: 12, xs: 14, md: 18, lg: 24 }

/** An agent's own mark: sized in pixels, or by className (for drawing a step that runs that agent). */
export function HarnessGlyph({ harness, px, className }: { harness: Harness; px?: number; className?: string }) {
  const mark = Object.hasOwn(MARK, harness) ? MARK[harness] : UNKNOWN
  const size = px === undefined ? undefined : { width: px, height: px }
  const img = (name: string, cls = '') => <img src={`/harness/${name}.svg`} alt="" aria-hidden {...size} style={size} draggable={false} className={cn(className, cls) || undefined} />
  return mark.dark === mark.light ? img(mark.dark) : <>{img(mark.light, 'dark:hidden')}{img(mark.dark, 'hidden dark:block')}</>
}

export function HarnessLabel({ harness }: { harness: Harness }) {
  return (
    <span className="inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap font-medium">
      <HarnessGlyph harness={harness} px={16} />
      {harnessName(harness)}
    </span>
  )
}

/** Three bouncing dots: the agent is working. */
export function PulseDots({ className = 'bg-accent', size = 'size-1', label = 'working' }: { className?: string; size?: string; label?: string }) {
  return (
    <span className="dot-bounce inline-flex shrink-0 items-center gap-[2px]" role="status" aria-label={label}>
      <span className={cn('rounded-full', className, size)} />
      <span className={cn('rounded-full', className, size)} />
      <span className={cn('rounded-full', className, size)} />
    </span>
  )
}

type IconProps = {
  size?: keyof typeof FRAME
  dim?: boolean
  working?: boolean
  workingLabel?: string
  count?: number
  attention?: 'warning' | 'danger'
  className?: string
}

export function HarnessIcon({ harness, ...props }: IconProps & { harness: Harness }) {
  return <SessionIcon session={{ harness }} {...props} />
}

type IconSession = Pick<Session, 'harness'> & { title?: string | null; agent?: { iconUrl: string; iconColor?: string } }

export function SessionIcon({ session, size = 'md', dim = false, working = false, workingLabel, count = 0, attention, className }: IconProps & { session: IconSession }) {
  const { agent, harness } = session
  const label = agent ? session.title ?? '' : harnessName(harness)
  return (
    <span role="img" aria-label={label} title={label} className={cn('relative grid shrink-0 place-items-center', working && 'pb-1', FRAME[size], dim && '[&>img]:opacity-60', dim && harness === 'codex' && size === 'inline' && 'dark:[&>img]:opacity-75', className)}>
      {agent ? <AgentIcon name={label} iconUrl={agent.iconUrl} iconColor={agent.iconColor} px={PX[size]} /> : <HarnessGlyph harness={harness} px={PX[size]} />}
      {count > 0 && (
        <span data-testid="background-count" title={`${count} in background`} className="absolute -right-1 -top-1 grid h-3.5 min-w-3.5 place-items-center rounded-full bg-info px-[3px] font-mono text-[9px] font-semibold leading-none text-white ring-2 ring-background">
          {count}
        </span>
      )}
      {working && (
        <span className="pointer-events-none absolute inset-x-0 bottom-[2px] flex justify-center">
          <PulseDots size="size-[3px]" label={workingLabel} />
        </span>
      )}
      {attention && <span aria-hidden="true" data-attention={attention}
        className={cn('absolute -bottom-0.5 -right-0.5 grid size-[13px] place-items-center rounded-full text-[10px] font-bold leading-none text-black ring-2 ring-background',
          attention === 'danger' ? 'bg-danger' : 'bg-warning')}>!</span>}
    </span>
  )
}
