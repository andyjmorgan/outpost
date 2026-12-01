import { AgentIcon } from '../agents/AgentIcon'
import type { Session } from '../outpost/sessions'
import { cn } from '../lib'

// The harness marks ship with the web client.

export type Harness = 'claude' | 'codex'

const TINT: Record<Harness, string> = {
  claude: 'bg-plum/10 text-plum',
  codex: 'bg-info/10 text-info',
}
const NAME: Record<Harness, string> = { claude: 'Claude Code', codex: 'Codex' }
// Codex uses the OpenAI mark: white on dark, ink on light.
const MARK: Record<Harness, { dark: string; light: string }> = {
  claude: { dark: 'claude', light: 'claude' },
  codex: { dark: 'openai', light: 'openai-ink' },
}
const FRAME = { inline: 'h-7 w-5 bg-transparent', sm: 'size-6 rounded-md', xs: 'size-7 rounded-lg', md: 'size-9 rounded-xl', lg: 'size-10 rounded-xl' }
const PX = { inline: 18, sm: 12, xs: 14, md: 18, lg: 24 }

function HarnessMark({ harness, px }: { harness: Harness; px: number }) {
  const mark = MARK[harness]
  const img = (name: string, cls?: string) => <img src={`/harness/${name}.svg`} alt="" width={px} height={px} style={{ width: px, height: px }} draggable={false} className={cls} />
  return mark.dark === mark.light ? img(mark.dark) : <>{img(mark.light, 'dark:hidden')}{img(mark.dark, 'hidden dark:block')}</>
}

/** An agent's own mark, sized by className, for drawing a step that runs that agent. */
export function HarnessGlyph({ harness, className }: { harness: Harness; className?: string }) {
  const mark = MARK[harness]
  const img = (name: string, cls = '') => <img src={`/harness/${name}.svg`} alt="" aria-hidden draggable={false} className={cn(className, cls)} />
  return mark.dark === mark.light ? img(mark.dark) : <>{img(mark.light, 'dark:hidden')}{img(mark.dark, 'hidden dark:block')}</>
}

export function HarnessLabel({ harness }: { harness: Harness }) {
  return (
    <span className="inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap font-medium">
      <HarnessMark harness={harness} px={16} />
      {NAME[harness]}
    </span>
  )
}

/** Three bouncing dots: the agent is working. */
export function PulseDots({ className = 'bg-accent', size = 'size-1' }: { className?: string; size?: string }) {
  return (
    <span className="dot-bounce inline-flex shrink-0 items-center gap-[2px]" role="status" aria-label="working">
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
  count?: number
  className?: string
}

export function HarnessIcon({ harness, ...props }: IconProps & { harness: Harness }) {
  return <SessionIcon session={{ harness }} {...props} />
}

type IconSession = Pick<Session, 'harness'> & { title?: string | null; agent?: { iconUrl: string } }

export function SessionIcon({ session, size = 'md', dim = false, working = false, count = 0, className }: IconProps & { session: IconSession }) {
  const { agent, harness } = session
  const label = agent ? session.title ?? '' : NAME[harness]
  return (
    <span role="img" aria-label={label} title={label} className={cn('relative grid shrink-0 place-items-center', working && 'pb-1', !agent && TINT[harness], FRAME[size], dim && '[&>img]:opacity-60', dim && harness === 'codex' && size === 'inline' && 'dark:[&>img]:opacity-75', className)}>
      {agent ? <AgentIcon name={label} iconUrl={agent.iconUrl} px={PX[size]} /> : <HarnessMark harness={harness} px={PX[size]} />}
      {count > 0 && (
        <span data-testid="background-count" title={`${count} in background`} className="absolute -right-1 -top-1 grid h-3.5 min-w-3.5 place-items-center rounded-full bg-info px-[3px] font-mono text-[9px] font-semibold leading-none text-white ring-2 ring-background">
          {count}
        </span>
      )}
      {working && (
        <span className="pointer-events-none absolute inset-x-0 bottom-[2px] flex justify-center">
          <PulseDots size="size-[3px]" />
        </span>
      )}
    </span>
  )
}
