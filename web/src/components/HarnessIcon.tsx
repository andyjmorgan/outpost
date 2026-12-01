import { cn } from '../lib'

// The marks are served from this origin (the page's content policy allows no other).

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

export function HarnessIcon({
  harness,
  size = 'md',
  dim = false,
  working = false,
  count = 0,
  className,
}: {
  harness: Harness
  size?: keyof typeof FRAME
  dim?: boolean
  /** Shows the dots along the bottom of the tile, as Fabric does. */
  working?: boolean
  /** What it has running in the background, as a chip on the corner. */
  count?: number
  className?: string
}) {
  return (
    <span role="img" aria-label={NAME[harness]} title={NAME[harness]} className={cn('relative grid shrink-0 place-items-center', working && 'pb-1', TINT[harness], FRAME[size], dim && '[&>img]:opacity-60', dim && harness === 'codex' && size === 'inline' && 'dark:[&>img]:opacity-75', className)}>
      <HarnessMark harness={harness} px={PX[size]} />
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
