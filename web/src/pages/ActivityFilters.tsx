import { useId, useMemo, useRef, useState, type ReactNode } from 'react'
import * as Dialog from '@radix-ui/react-dialog'
import { Flag, Funnel, Search, X } from 'lucide-react'
import { Button } from '../ui/components/button'
import { cn, DESKTOP, useMedia } from '../lib'
import type { Activity, ActivityRow } from '../session/activity'
import { activityFilterOptions, activityFilterSummary, emptyActivityFilter, filterActivity, hasActivityFilter, type ActivityFilter, type FilterOption } from '../session/activityFilters'

type Category = 'machines' | 'repositories'
const categories: Category[] = ['machines', 'repositories']

export function ActivityFilters({ rows, hosts, value, onApply, isFlagged, disabled = false }: {
  rows: ActivityRow[]
  hosts: Activity['hosts']
  value: ActivityFilter
  onApply: (value: ActivityFilter) => void
  /** Given, the panel offers Flagged only. */
  isFlagged?: (row: ActivityRow) => boolean
  disabled?: boolean
}) {
  const desktop = useMedia(DESKTOP)
  const [open, setOpen] = useState(false)
  const [draft, setDraft] = useState(value)
  const [tab, setTab] = useState<Category>('machines')
  const [queries, setQueries] = useState({ machines: '', repositories: '' })
  const closeButton = useRef<HTMLButtonElement>(null)
  const tabButtons = useRef<Partial<Record<Category, HTMLButtonElement | null>>>({})
  const drag = useRef<{ x: number; y: number } | null>(null)
  const id = useId()
  const options = useMemo(() => activityFilterOptions(rows, hosts, {
    machines: [...new Set([...value.machines, ...draft.machines])],
    repositories: [...new Set([...value.repositories, ...draft.repositories])],
  }), [rows, hosts, value, draft])
  const summaries = categories.map(category => activityFilterSummary(value[category], options[category])).filter(summary => summary.short)
  const count = value.machines.length + value.repositories.length + (value.flagged ? 1 : 0)
  const flaggedCount = useMemo(() => isFlagged ? filterActivity(rows, { machines: [], repositories: [], flagged: true }, isFlagged).length : 0, [rows, isFlagged])
  if (value.flagged) summaries.unshift({ short: 'Flagged', full: 'Flagged' })
  const summaryShort = summaries.map(summary => summary.short).join(' · ')
  const summaryFull = summaries.map(summary => summary.full).join(' · ')
  const matches = useMemo(() => filterActivity(rows, draft, isFlagged).length, [rows, draft, isFlagged])
  const filtered = hasActivityFilter(value)

  function changeOpen(next: boolean) {
    if (next) {
      setDraft({ machines: [...value.machines], repositories: [...value.repositories], flagged: value.flagged })
      setQueries({ machines: '', repositories: '' })
    }
    // Dismissal never commits the draft. Radix restores focus to the trigger.
    setOpen(next)
  }

  function toggle(category: Category, choice: string) {
    setDraft(current => ({ ...current, [category]: current[category].includes(choice) ? current[category].filter(item => item !== choice) : [...current[category], choice] }))
  }

  function choices(category: Category) {
    const query = queries[category].trim().toLowerCase()
    const shown = options[category].filter(option => `${option.label} ${option.detail ?? ''} ${option.id}`.toLowerCase().includes(query))
    const title = category === 'machines' ? 'Machines' : 'GitHub repositories'
    return (
      <section
        key={category}
        hidden={!desktop && tab !== category}
        role={desktop ? undefined : 'tabpanel'}
        id={`${id}-${category}-panel`}
        aria-labelledby={desktop ? `${id}-${category}-heading` : `${id}-${category}-tab`}
        className="min-w-0 md:space-y-3"
      >
        <h3 id={`${id}-${category}-heading`} className="mb-3 hidden text-sm font-semibold md:block">{title}</h3>
        {(category === 'repositories' || options.machines.length > 6) && (
          <label className="mb-3 flex items-center gap-2 rounded-lg border border-border bg-background px-3 focus-within:ring-2 focus-within:ring-accent/40">
            <Search className="size-3.5 shrink-0 text-faint-foreground" />
            <input
              type="search"
              aria-label={`Search ${category}`}
              placeholder={category === 'machines' ? 'Find a machine' : 'Find a repository'}
              value={queries[category]}
              onChange={event => setQueries(current => ({ ...current, [category]: event.target.value }))}
              className="h-10 min-w-0 flex-1 bg-transparent text-base outline-none placeholder:text-faint-foreground md:text-xs"
            />
          </label>
        )}
        <div className="space-y-0.5">
          {shown.map(option => <Choice key={option.id} option={option} checked={draft[category].includes(option.id)} onChange={() => toggle(category, option.id)} />)}
          {!shown.length && <p className="px-2 py-4 text-xs text-muted-foreground">{query ? `No matching ${category}.` : `No ${category} available.`}</p>}
        </div>
      </section>
    )
  }

  // Flagged is not a machine or a repository, so on a phone it sits above the tabs.
  const flags = isFlagged && <section aria-label="Flags" className={desktop ? 'border-b border-border pb-6' : 'mx-5 mb-1 shrink-0'}>
              <Choice option={{ id: ':flagged', label: 'Flagged only', detail: flaggedCount === 1 ? '1 session' : `${flaggedCount} sessions` }} icon={<Flag className="size-3.5 shrink-0 fill-current text-warning" />} checked={!!draft.flagged} onChange={() => setDraft(current => ({ ...current, flagged: !current.flagged }))} />
            </section>

  return (
    <Dialog.Root open={open} onOpenChange={changeOpen}>
      <Dialog.Trigger asChild>
        <Button
          variant="outline"
          disabled={disabled}
          data-activity-filters
          aria-description={summaryShort || undefined}
          title={summaryFull ? `Filters: ${summaryFull}` : 'Filters'}
          className={cn('relative', filtered && 'border-accent bg-accent-subtle text-accent hover:bg-accent-subtle hover:text-accent-strong')}
        >
          <Funnel aria-hidden="true" />
          <span>Filters</span>
          {count > 0 && (
            <span
              data-filter-badge
              aria-hidden="true"
              className="pointer-events-none absolute -right-1 -top-1 grid h-3.5 min-w-3.5 place-items-center rounded-full bg-accent px-[3px] font-mono text-[9px] font-semibold leading-none text-on-accent ring-2 ring-background"
            >
              {count}
            </span>
          )}
        </Button>
      </Dialog.Trigger>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-[60] bg-black/30 motion-safe:animate-overlay-in md:bg-black/15 dark:md:bg-black/25" />
        <Dialog.Content
          aria-describedby={`${id}-description`}
          onOpenAutoFocus={event => { event.preventDefault(); closeButton.current?.focus() }}
          className="activity-filter-panel fixed inset-x-0 bottom-0 z-[60] flex max-h-[82dvh] flex-col overflow-hidden rounded-t-[22px] border border-b-0 border-border bg-card text-foreground shadow-2xl outline-none md:inset-y-0 md:left-auto md:right-0 md:h-dvh md:max-h-dvh md:w-[370px] md:rounded-none md:border-y-0 md:border-r-0"
        >
          <div
            aria-hidden="true"
            className="flex h-6 shrink-0 touch-none items-center justify-center md:hidden"
            onPointerDown={event => { drag.current = { x: event.clientX, y: event.clientY }; event.currentTarget.setPointerCapture(event.pointerId) }}
            onPointerUp={event => {
              if (drag.current && event.clientY - drag.current.y > 60 && Math.abs(event.clientX - drag.current.x) < 60) changeOpen(false)
              drag.current = null
            }}
            onPointerCancel={() => { drag.current = null }}
          ><span className="h-1 w-8 rounded-full bg-border-strong" /></div>
          <header className="flex shrink-0 items-center justify-between px-5 pb-3 md:border-b md:border-border md:px-6 md:py-5">
            <Dialog.Title className="text-lg font-semibold tracking-tight">Filters</Dialog.Title>
            <Dialog.Description id={`${id}-description`} className="sr-only">Choose machines and GitHub repositories, then show matching sessions. Closing discards your changes.</Dialog.Description>
            <Dialog.Close asChild><Button ref={closeButton} variant="ghost" size="icon" className="size-10 md:size-8" aria-label="Close filters"><X /></Button></Dialog.Close>
          </header>
          {!desktop && flags}
          {!desktop && <div role="tablist" aria-label="Filter category" className="mx-5 flex shrink-0 border-b border-border">
            {categories.map(category => <button
              key={category}
              type="button"
              ref={element => { tabButtons.current[category] = element }}
              role="tab"
              id={`${id}-${category}-tab`}
              aria-controls={`${id}-${category}-panel`}
              aria-selected={tab === category}
              tabIndex={tab === category ? 0 : -1}
              onClick={() => setTab(category)}
              onKeyDown={event => {
                if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
                event.preventDefault()
                const next = event.key === 'Home' ? 'machines' : event.key === 'End' ? 'repositories' : category === 'machines' ? 'repositories' : 'machines'
                setTab(next)
                tabButtons.current[next]?.focus()
              }}
              className={cn('flex min-h-11 flex-1 cursor-pointer items-center justify-center gap-2 border-b-2 border-transparent text-xs font-medium text-muted-foreground', tab === category && 'border-accent text-accent')}
            >{category === 'machines' ? 'Machines' : 'Repositories'}{draft[category].length > 0 && <span className="text-[10px]">{draft[category].length}</span>}</button>)}
          </div>}
          <div className="min-h-0 overflow-y-auto overscroll-contain px-5 py-4 md:flex-1 md:space-y-6 md:px-6 md:py-5">
            {desktop && flags}
            {categories.map(choices)}
          </div>
          <footer className="flex shrink-0 items-center justify-between gap-3 border-t border-border px-5 pt-4 pb-[max(1.25rem,env(safe-area-inset-bottom))] md:px-6 md:py-4">
            <Button variant="ghost" className="h-11 px-0 text-xs md:h-9" onClick={() => { setDraft(emptyActivityFilter()); setQueries({ machines: '', repositories: '' }) }}>Reset all</Button>
            <Button variant="primary" className="h-11 px-4 md:h-9" onClick={() => { onApply(draft); setOpen(false) }}>Show {matches} {matches === 1 ? 'session' : 'sessions'}</Button>
          </footer>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}

function Choice({ option, icon, checked, onChange }: { option: FilterOption; icon?: ReactNode; checked: boolean; onChange: () => void }) {
  return <label className={cn('flex min-h-11 cursor-pointer items-center gap-3 rounded-lg px-2.5 py-2 hover:bg-elevated', checked && 'bg-accent-subtle hover:bg-accent-subtle')}>
    <input type="checkbox" aria-label={option.detail && option.id.includes('/') ? option.id : option.label} checked={checked} onChange={onChange} className="size-4 shrink-0 cursor-pointer accent-accent focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent" />
    {icon}
    <span className="min-w-0 flex-1">
      <span className={cn('block truncate text-sm', checked && 'text-accent-strong')} title={option.label}>{option.label}</span>
      {option.detail && <span className="block truncate text-[11px] text-muted-foreground">{option.detail}</span>}
    </span>
  </label>
}
