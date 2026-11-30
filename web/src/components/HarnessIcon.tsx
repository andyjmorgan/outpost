import { cn } from '../lib'

// Ported from Fabric's shared/harness/HarnessIcon: the agent as a tinted tile with its brand
// mark. The marks are served from this origin (the page's content policy allows no other).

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
const TILE = { xs: 'size-7 rounded-lg', md: 'size-9 rounded-xl', lg: 'size-10 rounded-xl' }
const PX = { xs: 14, md: 18, lg: 24 }

export function HarnessIcon({ harness, size = 'md', dim = false, className }: { harness: Harness; size?: keyof typeof TILE; dim?: boolean; className?: string }) {
  const px = PX[size]
  const mark = MARK[harness]
  const img = (name: string, cls?: string) => <img src={`/harness/${name}.svg`} alt="" width={px} height={px} style={{ width: px, height: px }} draggable={false} className={cls} />
  return (
    <span role="img" aria-label={NAME[harness]} title={NAME[harness]} className={cn('grid shrink-0 place-items-center', TILE[size], TINT[harness], dim && 'opacity-60', className)}>
      {mark.dark === mark.light ? (
        img(mark.dark)
      ) : (
        <>
          {img(mark.light, 'dark:hidden')}
          {img(mark.dark, 'hidden dark:block')}
        </>
      )}
    </span>
  )
}
