import { ChevronsUpDown, Gauge } from 'lucide-react'
import { Fragment } from 'react'
import { DropdownMenu, DropdownMenuContent, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuTrigger } from '../ui/components/dropdown-menu'
import { HarnessGlyph, type Harness } from './HarnessIcon'

/** An agent, or the one with the most headroom on the machine when a session starts. */
export type AgentChoice = Harness | 'lowest-usage'

/** An agent's own mark, or a gauge for the most headroom: grey, as a mark that is simply there. */
export function AgentMark({ agent, px = 16 }: { agent: AgentChoice; px?: number }) {
  if (agent === 'lowest-usage') return <Gauge aria-hidden className="shrink-0 text-muted-foreground" style={{ width: px, height: px }} />
  return <HarnessGlyph harness={agent} px={px} />
}

/**
 * A choice of agent in a settings row: the chosen one's mark and name, opening a menu of each
 * with its mark, the most headroom first. shown overrides what the closed control says (a choice still being made, or one
 * that cannot start here), and has no mark without an agent.
 */
export function AgentPick({
  label,
  value,
  options,
  onChange,
  disabled,
  shown,
  describedBy,
  menuClassName,
}: {
  label: string
  value: AgentChoice | undefined
  options: [AgentChoice, string][]
  onChange: (agent: AgentChoice) => void
  disabled?: boolean
  shown?: { agent?: AgentChoice; text: string }
  describedBy?: string
  menuClassName?: string
}) {
  // The most headroom leads, apart from the agents by a hairline.
  const ordered = [...options.filter(([id]) => id === 'lowest-usage'), ...options.filter(([id]) => id !== 'lowest-usage')]
  const chosen = options.find(([id]) => id === value)
  const face = shown ?? (chosen ? { agent: chosen[0], text: chosen[1] } : { text: 'Choose' })
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        aria-label={label}
        aria-describedby={describedBy}
        disabled={disabled}
        className="flex min-w-0 cursor-pointer items-center gap-1.5 rounded-md py-0.5 pl-1 text-[13px] font-medium disabled:cursor-not-allowed disabled:opacity-50"
      >
        {face.agent && <AgentMark agent={face.agent} />}
        <span className="truncate">{face.text}</span>
        <ChevronsUpDown className="size-3.5 shrink-0 text-faint-foreground" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className={menuClassName ?? 'min-w-52'}>
        <DropdownMenuRadioGroup
          value={value ?? ''}
          onValueChange={(id) => {
            const option = options.find(([o]) => o === id)
            if (option) onChange(option[0])
          }}
        >
          {ordered.map(([id, text], i) => (
            <Fragment key={id}>
              <DropdownMenuRadioItem value={id}>
                <AgentMark agent={id} />
                <span className="flex-1 truncate">{text}</span>
              </DropdownMenuRadioItem>
              {id === 'lowest-usage' && i < ordered.length - 1 && <DropdownMenuSeparator />}
            </Fragment>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
