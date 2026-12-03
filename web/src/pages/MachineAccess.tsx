import { useEffect, useState } from 'react'
import { Activity, ChevronDown } from 'lucide-react'
import { toast } from 'sonner'
import { Button } from '../ui/components/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '../ui/components/dropdown-menu'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { Cell, ListBar, ListCard, ListEmpty, ListHead, ListRow, ListRows } from '../components/ListCard'
import { StatusPill } from '../components/StatusPill'
import { listAccessEvents, setMachineLevel, type AccessEvent, type MachineLevel, type RelayHost } from '../outpost/hosts'
import { absoluteTime, cn, relativeTime } from '../lib'

export const levels: Record<MachineLevel, string> = { view: 'View', steer: 'Steer', terminal: 'Terminal' }

const danger: Record<'steer' | 'terminal', string> = {
  steer: "This machine's agents can start and drive sessions on your other machines, including unsupervised full-access ones, and anything those sessions can reach.",
  terminal: "This machine's agents can also open terminals and read and write files on your other machines.",
}

export const accessNotes: Record<string, string> = {
  waiting: 'Waiting for machine',
  update: 'Update Outpost here',
  changed: 'Key changed: reset to View',
  applied: 'Applied',
}

/** A machine's level, and what stops it applying. Steer and Terminal sit in a danger zone and ask first. */
export function LevelControl({ row, label, onChanged }: { row: RelayHost; label: string; onChanged: (level: MachineLevel) => void }) {
  const level = row.level ?? 'view'
  const [asking, setAsking] = useState<'steer' | 'terminal' | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  const note = row.access ? accessNotes[row.access] : undefined
  const apply = async (next: MachineLevel) => {
    setBusy(true)
    setError(undefined)
    try {
      await setMachineLevel(row.hostId, next)
      onChanged(next)
      setAsking(null)
    } catch (e) {
      if (asking) setError(`It could not be set: ${(e as Error).message}`)
      else toast.error(`Could not set ${label} to ${levels[next]}: ${(e as Error).message}`)
    } finally {
      setBusy(false)
    }
  }
  return (
    <span className="flex min-w-0 flex-col items-start" onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="sm" className={cn('-ml-2 h-7 gap-1 px-2 text-sm', level !== 'view' && 'text-warning')} aria-label={`Access for ${label}: ${levels[level]}`}>
            {levels[level]} <ChevronDown className="size-3.5" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start" className="w-64">
          <DropdownMenuItem onSelect={() => (level !== 'view' || row.access === 'changed') && void apply('view')}>
            <span className="flex flex-col">
              <span>View</span>
              <span className="text-xs text-muted-foreground">Read sessions, folders and status</span>
            </span>
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuLabel className="text-xs text-danger">Danger zone</DropdownMenuLabel>
          {(['steer', 'terminal'] as const).map((l) => (
            <DropdownMenuItem key={l} onSelect={() => level !== l && setAsking(l)}>
              <span className="flex flex-col">
                <span>{levels[l]}</span>
                <span className="text-xs text-muted-foreground">{l === 'steer' ? 'Start and drive sessions' : 'Terminals and files too'}</span>
              </span>
            </DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
      {note && row.access !== 'applied' && <span className={cn('truncate text-xs', row.access === 'changed' ? 'text-warning' : 'text-muted-foreground')}>{note}</span>}
      <ConfirmDialog
        open={!!asking}
        title={`Give ${label} ${asking ? levels[asking] : ''} access?`}
        description={asking ? danger[asking] : undefined}
        confirmLabel={asking ? `Set to ${levels[asking]}` : 'Set'}
        busy={busy}
        error={error}
        onCancel={() => { setAsking(null); setError(undefined) }}
        onConfirm={() => asking && void apply(asking)}
      />
    </span>
  )
}

const ACTIVITY_COLS = 'minmax(0,1fr) minmax(0,1fr) minmax(0,1.4fr) 130px 70px'

/** What your machines did to each other, and what was refused, newest first. */
export function AccessActivity({ names }: { names: Map<string, string> }) {
  const [events, setEvents] = useState<AccessEvent[] | null>(null)
  const [error, setError] = useState(false)
  useEffect(() => {
    let live = true
    const load = () =>
      listAccessEvents()
        .then((e) => live && (setEvents(e), setError(false)))
        .catch(() => live && setError(true))
    void load()
    const timer = setInterval(load, 10000)
    return () => {
      live = false
      clearInterval(timer)
    }
  }, [])
  const name = (id: string) => names.get(id) ?? id
  return (
    <ListCard>
      <ListBar>
        <span>{events ? `${events.length} recent` : error ? 'Could not load activity' : 'Loading…'}</span>
      </ListBar>
      <ListHead cols={ACTIVITY_COLS}>
        <span>From</span>
        <span>To</span>
        <span>What</span>
        <span>Outcome</span>
        <span>When</span>
      </ListHead>
      <ListRows>
        {events?.length === 0 && <ListEmpty icon={Activity} title="No activity yet" hint="Calls between your machines show here." />}
        {events?.map((e, i) => (
          <ListRow key={i} cols={ACTIVITY_COLS}>
            <Cell label="From"><span className="truncate text-sm">{name(e.source)}</span></Cell>
            <Cell label="To"><span className="truncate text-sm">{name(e.target)}</span></Cell>
            <Cell label="What">
              <span className="truncate font-mono text-xs">{e.method}{e.count > 1 ? ` ×${e.count}` : ''}</span>
            </Cell>
            <Cell label="Outcome">
              <StatusPill tone={e.outcome === 'allowed' ? 'success' : 'danger'}>{e.outcome === 'allowed' ? 'Allowed' : `Refused${e.outcome.startsWith('refused:') ? ` (${e.outcome.slice(8)})` : ''}`}</StatusPill>
            </Cell>
            <Cell label="When">
              <span className="font-mono text-xs text-muted-foreground" title={absoluteTime(e.at)}>{relativeTime(e.at)}</span>
            </Cell>
          </ListRow>
        ))}
      </ListRows>
    </ListCard>
  )
}
